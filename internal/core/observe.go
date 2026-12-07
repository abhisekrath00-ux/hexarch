package core

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ---------- log manager: every log line goes to stderr and into the catalog database ----------

type logWriter struct {
	a  *App
	ch chan string
}

func (w *logWriter) Write(p []byte) (int, error) {
	os.Stderr.Write(p)
	select {
	case w.ch <- strings.TrimRight(string(p), "\n"):
	default: // never block the caller; a dropped line is still on stderr
	}
	return len(p), nil
}

func logLevel(line string) string {
	u := strings.ToUpper(line)
	switch {
	case strings.Contains(u, "ALERT CRITICAL"), strings.Contains(u, "PANIC"), strings.Contains(u, "FATAL"):
		return "CRITICAL"
	case strings.Contains(u, "ALERT WARNING"), strings.Contains(u, "WARN"), strings.Contains(u, "ERROR"), strings.Contains(u, "FAIL"):
		return "WARNING"
	}
	return "INFO"
}

// startLogStore redirects a.Log into the database and runs the writer and pruner.
func (a *App) startLogStore() {
	w := &logWriter{a: a, ch: make(chan string, 4096)}
	a.Log.SetOutput(w)
	a.Go(func(ctx context.Context) {
		t := time.NewTicker(2 * time.Second)
		defer t.Stop()
		prune := time.NewTicker(time.Hour)
		defer prune.Stop()
		var batch []string
		flush := func() {
			for _, l := range batch {
				// strip "[hexarch] 2026/12/07 20:23:03 " prefix
				msg := l
				if i := strings.Index(l, "] "); i >= 0 && strings.HasPrefix(l, "[") {
					msg = l[i+2:]
					if len(msg) > 20 && msg[4] == '/' {
						msg = msg[20:]
					}
				}
				a.DB.Exec(`INSERT INTO logs(ts,level,src,msg) VALUES(?,?,?,?)`, now(), logLevel(l), "app", msg)
			}
			batch = batch[:0]
		}
		for {
			select {
			case <-ctx.Done():
				for len(w.ch) > 0 {
					batch = append(batch, <-w.ch)
				}
				flush()
				return
			case l := <-w.ch:
				batch = append(batch, l)
				if len(batch) >= 200 {
					flush()
				}
			case <-t.C:
				flush()
			case <-prune.C:
				days := a.DB.SettingInt("log_retention_days")
				if days > 0 {
					a.DB.Exec(`DELETE FROM logs WHERE ts<?`, now()-int64(days)*86400)
				}
				a.DB.Exec(`DELETE FROM metrics WHERE ts<?`, now()-int64(a.DB.SettingInt("metrics_retention_days"))*86400)
			}
		}
	})
}

type LogRow struct {
	ID    int64  `json:"id"`
	TS    int64  `json:"ts"`
	Level string `json:"level"`
	Src   string `json:"src"`
	Msg   string `json:"message"`
}

// QueryLogs filters the stored log. q is a case-insensitive substring; level is a minimum (INFO, WARNING, CRITICAL).
func (a *App) QueryLogs(q, level string, since, until int64, limit int) []LogRow {
	if limit <= 0 || limit > 5000 {
		limit = 200
	}
	where := []string{"1=1"}
	var args []any
	if q != "" {
		where = append(where, "msg LIKE ?")
		args = append(args, "%"+q+"%")
	}
	switch strings.ToUpper(level) {
	case "WARNING":
		where = append(where, "level IN ('WARNING','CRITICAL')")
	case "CRITICAL":
		where = append(where, "level='CRITICAL'")
	}
	if since > 0 {
		where = append(where, "ts>=?")
		args = append(args, since)
	}
	if until > 0 {
		where = append(where, "ts<=?")
		args = append(args, until)
	}
	args = append(args, limit)
	rows, err := a.DB.Query(`SELECT id,ts,level,src,msg FROM logs WHERE `+strings.Join(where, " AND ")+` ORDER BY id DESC LIMIT ?`, args...)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []LogRow
	for rows.Next() {
		var r LogRow
		rows.Scan(&r.ID, &r.TS, &r.Level, &r.Src, &r.Msg)
		out = append(out, r)
	}
	return out
}

type LogBucket struct {
	TS       int64 `json:"ts"`
	Info     int   `json:"info"`
	Warning  int   `json:"warning"`
	Critical int   `json:"critical"`
}

// LogHistogram counts log lines per bucket, for the log visualiser.
func (a *App) LogHistogram(hours int, bucketMin int) []LogBucket {
	if hours <= 0 {
		hours = 24
	}
	if bucketMin <= 0 {
		bucketMin = 60
	}
	since := now() - int64(hours)*3600
	rows, err := a.DB.Query(`SELECT ts,level FROM logs WHERE ts>=?`, since)
	if err != nil {
		return nil
	}
	defer rows.Close()
	bs := int64(bucketMin) * 60
	m := map[int64]*LogBucket{}
	for rows.Next() {
		var ts int64
		var lv string
		rows.Scan(&ts, &lv)
		k := ts / bs * bs
		b := m[k]
		if b == nil {
			b = &LogBucket{TS: k}
			m[k] = b
		}
		switch lv {
		case "CRITICAL":
			b.Critical++
		case "WARNING":
			b.Warning++
		default:
			b.Info++
		}
	}
	var out []LogBucket
	for k := now() / bs * bs; k >= since/bs*bs; k -= bs {
		if b := m[k]; b != nil {
			out = append(out, *b)
		} else {
			out = append(out, LogBucket{TS: k})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].TS < out[j].TS })
	return out
}

// ---------- host monitor: CPU load, memory, temperatures, with over-temperature shutdown ----------

type HostStats struct {
	Load1      float64            `json:"load1"`
	CPUs       int                `json:"cpus"`
	MemTotalMB int64              `json:"mem_total_mb"`
	MemAvailMB int64              `json:"mem_available_mb"`
	Temps      map[string]float64 `json:"temps_c"`
	MaxTempC   float64            `json:"max_temp_c"`
	UptimeSec  int64              `json:"uptime_s"`
	Source     string             `json:"source"`
}

// Overridable for tests.
var (
	hostRoot    = "/"
	runShutdown = func(cmd string) error {
		if runtime.GOOS == "windows" {
			if cmd == "systemctl poweroff" {
				cmd = "shutdown /s /t 30 /c \"HexArch: over-temperature shutdown\""
			}
			return exec.Command("cmd", "/C", cmd).Run()
		}
		return exec.Command("sh", "-c", cmd).Run()
	}
	hostTempExtra = func() map[string]float64 { return nil } // ipmitool / lm-sensors plug-in point
)

func readFileStr(p string) string { b, _ := os.ReadFile(p); return strings.TrimSpace(string(b)) }

func (a *App) HostStats() HostStats {
	h := HostStats{CPUs: runtime.NumCPU(), Temps: map[string]float64{}, Source: "linux /proc and /sys"}
	if runtime.GOOS != "linux" {
		h.Source = "limited on " + runtime.GOOS
	}
	if f := strings.Fields(readFileStr(hostRoot + "proc/loadavg")); len(f) > 0 {
		h.Load1, _ = strconv.ParseFloat(f[0], 64)
	}
	for _, l := range strings.Split(readFileStr(hostRoot+"proc/meminfo"), "\n") {
		f := strings.Fields(l)
		if len(f) < 2 {
			continue
		}
		kb, _ := strconv.ParseInt(f[1], 10, 64)
		switch f[0] {
		case "MemTotal:":
			h.MemTotalMB = kb / 1024
		case "MemAvailable:":
			h.MemAvailMB = kb / 1024
		}
	}
	if f := strings.Fields(readFileStr(hostRoot + "proc/uptime")); len(f) > 0 {
		u, _ := strconv.ParseFloat(f[0], 64)
		h.UptimeSec = int64(u)
	}
	// thermal zones and hwmon sensors (CPU, chipset, memory, PSU where the board exposes them)
	for _, base := range []string{"sys/class/thermal/thermal_zone*", "sys/class/hwmon/hwmon*/temp*_input"} {
		for _, p := range globAbs(hostRoot + base) {
			var name, val string
			if strings.Contains(base, "thermal") {
				name = readFileStr(p + "/type")
				val = readFileStr(p + "/temp")
			} else {
				dir := p[:strings.LastIndex(p, "/")]
				lbl := strings.TrimSuffix(p[strings.LastIndex(p, "/")+1:], "_input")
				name = readFileStr(dir+"/name") + "/" + lbl
				if l := readFileStr(dir + "/" + lbl + "_label"); l != "" {
					name = readFileStr(dir+"/name") + "/" + l
				}
				val = readFileStr(p)
			}
			if v, err := strconv.ParseFloat(val, 64); err == nil && v > 0 {
				h.Temps[name] = v / 1000
			}
		}
	}
	for k, v := range hostTempExtra() {
		h.Temps[k] = v
	}
	for _, v := range h.Temps {
		if v > h.MaxTempC {
			h.MaxTempC = v
		}
	}
	return h
}

func globAbs(pattern string) []string {
	m, _ := filepath.Glob(pattern)
	sort.Strings(m)
	return m
}

// hostTick samples the host once and applies the over-temperature policy.
func (a *App) hostTick(over *int) {
	h := a.HostStats()
	t := now()
	a.DB.Exec(`INSERT INTO metrics(ts,k,v) VALUES(?,?,?)`, t, "host.load1", h.Load1)
	if h.MemTotalMB > 0 {
		a.DB.Exec(`INSERT INTO metrics(ts,k,v) VALUES(?,?,?)`, t, "host.mem_used_pct", 100*float64(h.MemTotalMB-h.MemAvailMB)/float64(h.MemTotalMB))
	}
	if h.MaxTempC > 0 {
		a.DB.Exec(`INSERT INTO metrics(ts,k,v) VALUES(?,?,?)`, t, "host.temp_max_c", h.MaxTempC)
	}
	warn := float64(a.DB.SettingInt("host_temp_warn_c"))
	crit := float64(a.DB.SettingInt("host_temp_crit_c"))
	switch {
	case h.MaxTempC >= crit && crit > 0:
		*over++
		a.Alert("CRITICAL", "host.overtemp", "host", fmt.Sprintf("Server temperature is %.0f C (limit %.0f C).", h.MaxTempC, crit), "Check cooling and the room temperature.", "host.overtemp")
		if *over >= 3 && a.DB.SettingBool("over_temp_shutdown") {
			a.Freeze("over-temperature shutdown")
			a.Audit("system", "", "host.shutdown", "host", "ok", fmt.Sprintf("%.0f C", h.MaxTempC))
			a.Log.Printf("ALERT CRITICAL over-temperature %.0f C: stopping writes and shutting down", h.MaxTempC)
			if cmd := a.DB.Setting("shutdown_command"); cmd != "" {
				time.Sleep(2 * time.Second) // let in-flight writes finish and the log flush
				runShutdown(cmd)
			}
		}
	case h.MaxTempC >= warn && warn > 0:
		*over = 0
		a.Alert("WARNING", "host.temp", "host", fmt.Sprintf("Server temperature is %.0f C (warning at %.0f C).", h.MaxTempC, warn), "Check cooling.", "host.temp")
		a.ClearAlert("host.overtemp")
	default:
		*over = 0
		a.ClearAlert("host.temp")
		a.ClearAlert("host.overtemp")
	}
	if h.MemTotalMB > 0 && float64(h.MemAvailMB)/float64(h.MemTotalMB) < 0.05 {
		a.Alert("WARNING", "host.memory", "host", "Less than 5% of server memory is available.", "Check for a runaway process.", "host.memory")
	} else {
		a.ClearAlert("host.memory")
	}
}

func (a *App) hostLoop(ctx context.Context) {
	over := 0
	sec := a.DB.SettingInt("host_poll_seconds")
	if sec < 1 {
		sec = 30
	}
	t := time.NewTicker(time.Duration(sec) * time.Second)
	defer t.Stop()
	a.hostTick(&over)
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			a.hostTick(&over)
		}
	}
}

type MetricPoint struct {
	TS int64   `json:"ts"`
	V  float64 `json:"v"`
}

func (a *App) MetricHistory(k string, hours int) []MetricPoint {
	if hours <= 0 {
		hours = 24
	}
	rows, err := a.DB.Query(`SELECT ts,v FROM metrics WHERE k=? AND ts>=? ORDER BY ts`, k, now()-int64(hours)*3600)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []MetricPoint
	for rows.Next() {
		var p MetricPoint
		rows.Scan(&p.TS, &p.V)
		out = append(out, p)
	}
	return out
}

// ---------- Prometheus text exposition ----------

func (a *App) PrometheusText() string {
	var b bytes.Buffer
	g := func(name, help string, v float64, labels string) {
		fmt.Fprintf(&b, "# HELP %s %s\n# TYPE %s gauge\n%s%s %g\n", name, help, name, name, labels, v)
	}
	line := func(name string, v float64, labels string) { fmt.Fprintf(&b, "%s%s %g\n", name, labels, v) }
	g("hexarch_up", "1 when the service answers", 1, "")
	g("hexarch_uptime_seconds", "Seconds since the service started", time.Since(a.StartedAt).Seconds(), "")
	var files, users, alertsOpen, jobsRun int
	a.DB.QueryRow(`SELECT count(*) FROM files WHERE deleted=0 AND is_current=1`).Scan(&files)
	a.DB.QueryRow(`SELECT count(*) FROM users`).Scan(&users)
	a.DB.QueryRow(`SELECT count(*) FROM alerts WHERE state='open'`).Scan(&alertsOpen)
	a.DB.QueryRow(`SELECT count(*) FROM jobs WHERE state='running'`).Scan(&jobsRun)
	g("hexarch_files", "Current files in the archive", float64(files), "")
	g("hexarch_users", "User accounts", float64(users), "")
	g("hexarch_alerts_open", "Open alerts", float64(alertsOpen), "")
	g("hexarch_jobs_running", "Running jobs", float64(jobsRun), "")
	fmt.Fprintf(&b, "# TYPE hexarch_disk_state gauge\n# TYPE hexarch_disk_free_bytes gauge\n# TYPE hexarch_disk_size_bytes gauge\n# TYPE hexarch_disk_temp_celsius gauge\n")
	for _, d := range a.ListDisks(false) {
		l := fmt.Sprintf(`{disk="%s",bay="%d",state="%s"}`, d.DiskID, d.Bay, d.State)
		ok := 0.0
		if d.State == "ONLINE" {
			ok = 1
		}
		line("hexarch_disk_state", ok, l)
		l2 := fmt.Sprintf(`{disk="%s"}`, d.DiskID)
		line("hexarch_disk_free_bytes", float64(d.FreeBytes), l2)
		line("hexarch_disk_size_bytes", float64(d.SizeBytes), l2)
		line("hexarch_disk_temp_celsius", d.TempC, l2)
	}
	h := a.HostStats()
	g("hexarch_host_load1", "Host 1 minute load", h.Load1, "")
	g("hexarch_host_memory_available_bytes", "Host memory available", float64(h.MemAvailMB)*1048576, "")
	g("hexarch_host_memory_total_bytes", "Host memory total", float64(h.MemTotalMB)*1048576, "")
	fmt.Fprintf(&b, "# TYPE hexarch_host_temp_celsius gauge\n")
	for k, v := range h.Temps {
		line("hexarch_host_temp_celsius", v, fmt.Sprintf(`{sensor=%q}`, k))
	}
	ts := a.TimeStatus()
	g("hexarch_clock_offset_seconds", "Offset of this server clock against the reference (0 when unknown)", ts.OffsetSec, "")
	return b.String()
}

var _ = io.Discard
var _ sync.Mutex
