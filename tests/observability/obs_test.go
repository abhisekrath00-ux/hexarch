// Package observability checks the observability profile as a set of files that must agree
// with each other and with the program: dashboards and alert rules may only reference metrics
// the server actually exports, the Vector config may only pipe from sources that exist, and
// the log profile must be reachable from the provisioning Grafana reads.
//
// The metric names are read out of internal/core/observe.go, so a dashboard that drifts from
// the code fails here instead of showing an empty panel on a customer's screen.
package observability

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var (
	metricDecl   = regexp.MustCompile(`p\.(?:gauge|counter|sample)\("(hexarch_[a-z0-9_]+)"`)
	metricInExpr = regexp.MustCompile(`hexarch_[a-z0-9_]+`)
	sectionHdr   = regexp.MustCompile(`^\[([a-z0-9_.]+)\]\s*$`)
	inputList    = regexp.MustCompile(`^inputs\s*=\s*\[(.*)\]`)
)

func root() string { return filepath.Join("..", "..") }

func exportedMetrics(t *testing.T) map[string]bool {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root(), "internal", "core", "observe.go"))
	if err != nil {
		t.Fatalf("read observe.go: %v", err)
	}
	out := map[string]bool{}
	for _, m := range metricDecl.FindAllStringSubmatch(string(b), -1) {
		out[m[1]] = true
	}
	if len(out) < 20 {
		t.Fatalf("found only %d metric names in observe.go; the pattern has drifted", len(out))
	}
	return out
}

type dashboard struct {
	Title  string `json:"title"`
	UID    string `json:"uid"`
	Panels []struct {
		ID         int    `json:"id"`
		Title      string `json:"title"`
		Datasource string `json:"datasource"`
		GridPos    struct {
			X, Y, W, H int
		} `json:"gridPos"`
		Targets []struct {
			Expr string `json:"expr"`
		} `json:"targets"`
	} `json:"panels"`
}

func TestDashboardsReferenceRealMetrics(t *testing.T) {
	known := exportedMetrics(t)
	files, err := filepath.Glob(filepath.Join(root(), "container", "monitoring", "grafana", "dashboards", "*.json"))
	if err != nil || len(files) < 3 {
		t.Fatalf("expected the shipped dashboards, got %v (%v)", files, err)
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("read %s: %v", f, err)
		}
		var d dashboard
		if err := json.Unmarshal(b, &d); err != nil {
			t.Errorf("%s is not valid JSON: %v", f, err)
			continue
		}
		if d.Title == "" || d.UID == "" {
			t.Errorf("%s: dashboard needs a title and a uid", f)
		}
		ids := map[int]bool{}
		for _, p := range d.Panels {
			if ids[p.ID] {
				t.Errorf("%s: duplicate panel id %d", f, p.ID)
			}
			ids[p.ID] = true
			if p.GridPos.W == 0 || p.GridPos.H == 0 {
				t.Errorf("%s: panel %q has no gridPos size", f, p.Title)
			}
			if len(p.Targets) == 0 {
				t.Errorf("%s: panel %q has no query", f, p.Title)
			}
			for _, tg := range p.Targets {
				if strings.TrimSpace(tg.Expr) == "" {
					t.Errorf("%s: panel %q has an empty query", f, p.Title)
				}
				if p.Datasource == "Loki" {
					continue // log queries are LogQL, not PromQL
				}
				for _, name := range metricInExpr.FindAllString(tg.Expr, -1) {
					if !known[name] {
						t.Errorf("%s: panel %q queries %s, which the server does not export", f, p.Title, name)
					}
				}
			}
		}
	}
}

func TestAlertsReferenceRealMetrics(t *testing.T) {
	known := exportedMetrics(t)
	b, err := os.ReadFile(filepath.Join(root(), "container", "monitoring", "alerts.yml"))
	if err != nil {
		t.Fatalf("read alerts.yml: %v", err)
	}
	rules := 0
	for _, line := range strings.Split(string(b), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "- alert:") {
			rules++
		}
		if !strings.HasPrefix(trimmed, "expr:") {
			continue
		}
		for _, name := range metricInExpr.FindAllString(trimmed, -1) {
			if !known[name] {
				t.Errorf("alert rule queries %s, which the server does not export: %s", name, trimmed)
			}
		}
	}
	if rules < 10 {
		t.Errorf("expected the shipped alert rules, found %d", rules)
	}
}

// TestVectorConfigIsConnected checks the parts of the Vector config that a typo would break:
// every section is well formed, and every inputs list points at a section that exists.
func TestVectorConfigIsConnected(t *testing.T) {
	path := filepath.Join(root(), "container", "monitoring", "vector.toml")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read vector.toml: %v", err)
	}
	sections := map[string]bool{}
	inputs := map[string][]string{}
	current := ""
	inBlockString := false
	for i, line := range strings.Split(string(b), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.Count(trimmed, "'''") == 1 {
			inBlockString = !inBlockString
			continue
		}
		if inBlockString || strings.HasPrefix(trimmed, "#") || trimmed == "" {
			continue
		}
		if m := sectionHdr.FindStringSubmatch(trimmed); m != nil {
			current = m[1]
			sections[current] = true
			continue
		}
		if m := inputList.FindStringSubmatch(trimmed); m != nil {
			for _, part := range strings.Split(m[1], ",") {
				name := strings.Trim(strings.TrimSpace(part), `"`)
				if name != "" {
					inputs[current] = append(inputs[current], name)
				}
			}
			continue
		}
		if !strings.Contains(trimmed, "=") {
			t.Errorf("vector.toml line %d is not a section, a key or a comment: %q", i+1, trimmed)
		}
	}
	for _, want := range []string{"sources.hexarch_logs", "transforms.parse", "sinks.loki"} {
		if !sections[want] {
			t.Errorf("vector.toml is missing section [%s]", want)
		}
	}
	for sec, ins := range inputs {
		for _, in := range ins {
			if !sections["sources."+in] && !sections["transforms."+in] {
				t.Errorf("[%s] reads from %q, which is not defined", sec, in)
			}
		}
	}
	if !strings.Contains(string(b), "http://loki:3100") {
		t.Error("vector.toml does not point its Loki sink at the loki service")
	}
}

// TestLogProfileIsWired makes sure the log tier can actually start: the compose file names the
// two images, turns structured logging on for the app, and Grafana is provisioned with the
// datasource the logs dashboard uses.
func TestLogProfileIsWired(t *testing.T) {
	compose, err := os.ReadFile(filepath.Join(root(), "container", "docker-compose.logs.yml"))
	if err != nil {
		t.Fatalf("read docker-compose.logs.yml: %v", err)
	}
	for _, want := range []string{"grafana/loki:", "timberio/vector:", "HEXARCH_LOG_JSON", "./monitoring/loki-config.yml", "./monitoring/vector.toml"} {
		if !strings.Contains(string(compose), want) {
			t.Errorf("docker-compose.logs.yml is missing %s", want)
		}
	}
	ds, err := os.ReadFile(filepath.Join(root(), "container", "monitoring", "grafana", "provisioning", "datasources", "loki.yml"))
	if err != nil {
		t.Fatalf("read the Loki datasource: %v", err)
	}
	if !strings.Contains(string(ds), "name: Loki") || !strings.Contains(string(ds), "http://loki:3100") {
		t.Error("the Grafana Loki datasource is not named and pointed at the loki service")
	}
	dash, err := os.ReadFile(filepath.Join(root(), "container", "monitoring", "grafana", "dashboards", "logs.json"))
	if err != nil {
		t.Fatalf("read the logs dashboard: %v", err)
	}
	if !strings.Contains(string(dash), `"Loki"`) {
		t.Error("the logs dashboard does not use the Loki datasource")
	}
	loki, err := os.ReadFile(filepath.Join(root(), "container", "monitoring", "loki-config.yml"))
	if err != nil {
		t.Fatalf("read loki-config.yml: %v", err)
	}
	for _, want := range []string{"filesystem", "retention_period", "retention_enabled: true"} {
		if !strings.Contains(string(loki), want) {
			t.Errorf("loki-config.yml is missing %s", want)
		}
	}
}
