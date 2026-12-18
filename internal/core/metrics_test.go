package core

// Tests for the observability surface: the Prometheus exposition (names, types, escaping,
// values a Prometheus can actually parse) and the structured log line a shipper reads.

import (
	"encoding/json"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// promLine matches a sample line: name{labels} value. Label values may contain escaped quotes.
var (
	promSample = regexp.MustCompile(`^([a-zA-Z_:][a-zA-Z0-9_:]*)(\{.*\})? (-?(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)(?:[eE][+-]?[0-9]+)?|[+-]Inf|NaN)$`)
	promLabel  = regexp.MustCompile(`([a-zA-Z_][a-zA-Z0-9_]*)="((?:[^"\\]|\\.)*)"`)
)

// TestPrometheusTextParses checks the exposition the way a scraper would: every sample line
// has a declared family, a name, valid labels and a numeric value, and no family is declared
// twice. A metric that a dashboard references must also exist, so the list is asserted.
func TestPrometheusTextParses(t *testing.T) {
	a := newTestApp(t, 3)
	ids := []string{}
	for _, d := range a.ListDisks(false)[:2] {
		ids = append(ids, d.DiskID)
	}
	if _, err := a.CreateSet("P1", ids, "admin", "test"); err != nil {
		t.Fatalf("create set: %v", err)
	}
	putStr(t, a, "Proj", "one.txt", "hello observability")
	// A node id with a quote and a backslash: label values must be escaped, not break the line.
	a.Cfg.NodeID = `node"with\odd name`

	body := a.PrometheusText()
	if body == "" {
		t.Fatal("empty exposition")
	}
	declared := map[string]string{}

	counts := map[string]int{}
	for _, line := range strings.Split(strings.TrimRight(body, "\n"), "\n") {
		switch {
		case strings.HasPrefix(line, "# HELP "):
			f := strings.Fields(line)
			if len(f) < 4 {
				t.Errorf("malformed HELP line: %q", line)
				continue
			}
			if _, dup := declared[f[2]]; dup {
				t.Errorf("family %s declared twice (HELP)", f[2])
			}
			declared[f[2]] = ""
		case strings.HasPrefix(line, "# TYPE "):
			f := strings.Fields(line)
			if len(f) != 4 || (f[3] != "gauge" && f[3] != "counter" && f[3] != "histogram" && f[3] != "summary") {
				t.Errorf("malformed TYPE line: %q", line)
				continue
			}
			if declared[f[2]] != "" {
				t.Errorf("family %s has two TYPE lines", f[2])
			}
			declared[f[2]] = f[3]
		case strings.HasPrefix(line, "#"):
			continue
		case line == "":
			continue
		default:
			m := promSample.FindStringSubmatch(line)
			if m == nil {
				t.Errorf("not a valid sample line: %q", line)
				continue
			}
			name := m[1]
			if declared[name] == "" {
				t.Errorf("sample %s has no # TYPE line", name)
			}
			if _, err := strconv.ParseFloat(m[3], 64); err != nil {
				t.Errorf("value of %s is not a number: %q", name, m[3])
			}
			if m[2] != "" {
				inner := strings.TrimSuffix(strings.TrimPrefix(m[2], "{"), "}")
				for _, kv := range strings.Split(inner, ",") {
					if kv == "" {
						continue
					}
					if !promLabel.MatchString(kv) {
						t.Errorf("bad label in %s: %q", name, kv)
					}
				}
			}
			counts[name]++
		}
	}
	for name, typ := range declared {
		if typ == "" {
			t.Errorf("family %s declared without a TYPE", name)
		}
		if counts[name] == 0 {
			t.Errorf("family %s is declared but has no sample", name)
		}
	}
	// The names a shipped dashboard or alert rule references.
	for _, want := range []string{
		"hexarch_up", "hexarch_build_info", "hexarch_uptime_seconds", "hexarch_catalog_replica",
		"hexarch_files", "hexarch_files_bytes", "hexarch_set_healthy", "hexarch_set_files",
		"hexarch_disk_state", "hexarch_disk_free_bytes", "hexarch_disk_size_bytes",
		"hexarch_disk_temp_celsius", "hexarch_disk_errors_total", "hexarch_disk_smart_ok",
		"hexarch_disks_total", "hexarch_disks_online",
		"hexarch_pool_size_bytes", "hexarch_pool_free_bytes", "hexarch_pool_used_bytes",
		"hexarch_write_bytes_total", "hexarch_read_bytes_total",
		"hexarch_jobs", "hexarch_job_errors_total", "hexarch_jobs_queued_oldest_seconds",
		"hexarch_alerts_open", "hexarch_alerts", "hexarch_log_lines", "hexarch_ingest_endpoints_enabled",
		"hexarch_host_load1", "hexarch_host_memory_total_bytes", "hexarch_clock_offset_seconds",
	} {
		if counts[want] == 0 {
			t.Errorf("metric %s is missing from the exposition", want)
		}
	}
	// Counters are named _total; gauges are not, except the ones Prometheus conventions allow.
	for name, typ := range declared {
		if typ == "counter" && !strings.HasSuffix(name, "_total") {
			t.Errorf("counter %s does not end in _total", name)
		}
	}
}

// TestLogLineJSON checks the structured line a shipper reads: one JSON object, level and
// message as fields, and the same line still stored for the in-app log view.
func TestLogLineJSON(t *testing.T) {
	old := os.Stderr
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stderr = w
	defer func() { os.Stderr = old }()

	lw := &logWriter{ch: make(chan string, 4), json: true}
	lw.Write([]byte("[hexarch] 2026/12/18 08:00:00 ALERT WARNING disk bay04 is missing\n"))
	w.Close()
	buf := make([]byte, 4096)
	n, _ := r.Read(buf)
	line := strings.TrimSpace(string(buf[:n]))

	var rec map[string]string
	if err := json.Unmarshal([]byte(line), &rec); err != nil {
		t.Fatalf("log line is not one JSON object: %v (%q)", err, line)
	}
	if rec["level"] != "warning" {
		t.Errorf("level = %q, want warning", rec["level"])
	}
	if rec["msg"] != "ALERT WARNING disk bay04 is missing" {
		t.Errorf("msg = %q, want the message without the logger prefix", rec["msg"])
	}
	if rec["service"] != "hexarch" || rec["ts"] == "" {
		t.Errorf("missing service or ts: %v", rec)
	}
	// the catalog row keeps the plain text, so the in-app log view is unchanged
	select {
	case stored := <-lw.ch:
		if !strings.Contains(stored, "disk bay04 is missing") {
			t.Errorf("stored line lost the message: %q", stored)
		}
	default:
		t.Error("line was not queued for the catalog")
	}
}

// TestLogLinePlainByDefault makes sure the default output is still plain text: a site without
// the observability profile sees exactly what it saw before.
func TestLogLinePlainByDefault(t *testing.T) {
	old := os.Stderr
	r, w, _ := os.Pipe()
	os.Stderr = w
	defer func() { os.Stderr = old }()
	lw := &logWriter{ch: make(chan string, 4)}
	lw.Write([]byte("plain line\n"))
	w.Close()
	buf := make([]byte, 256)
	n, _ := r.Read(buf)
	if got := string(buf[:n]); got != "plain line\n" {
		t.Errorf("default output = %q, want the plain line", got)
	}
}
