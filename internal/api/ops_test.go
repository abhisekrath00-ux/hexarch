package api

import (
	"strings"
	"testing"
	"time"
)

func TestOpsEndpoints(t *testing.T) {
	c, _ := setup(t)
	c.must(200, "POST", "/api/v1/setup", map[string]any{"name": "admin", "password": "Adm1n-Passw0rd!"})
	adm := login(t, c, "admin", "Adm1n-Passw0rd!")

	m := adm.must(200, "PUT", "/api/v1/time", map[string]any{"mode": "host", "ntp_server_enabled": true, "ntp_server_listen": "127.0.0.1:0"})
	if m["ntp_server_addr"] == "" || m["ntp_server_addr"] == nil {
		t.Fatalf("ntp server not running: %v", m)
	}
	adm.must(400, "PUT", "/api/v1/time", map[string]any{"mode": "magic"})
	adm.must(200, "PUT", "/api/v1/time", map[string]any{"ntp_server_enabled": false})
	if code, b := adm.do("GET", "/api/v1/time/chrony", nil, nil); code != 200 || !strings.Contains(string(b), "makestep") {
		t.Fatalf("chrony %d %s", code, b)
	}
	adm.must(200, "GET", "/api/v1/host", nil)
	adm.must(200, "GET", "/api/v1/network", nil)
	adm.must(400, "POST", "/api/v1/network/validate", map[string]any{"interface": "eth0", "address": "dhcp"})
	v := adm.must(200, "POST", "/api/v1/network/validate", map[string]any{"interface": "eth0", "address": "10.1.2.3/24", "gateway": "10.1.2.1"})
	if v["valid"] != true {
		t.Fatal(v)
	}
	adm.must(400, "POST", "/api/v1/network/apply", map[string]any{"interface": "eth0", "address": "10.1.2.0/24"})
	adm.must(400, "POST", "/api/v1/network/confirm", nil)

	time.Sleep(2500 * time.Millisecond) // log writer flush
	code, b := adm.do("GET", "/api/v1/logs?q=a&limit=5", nil, nil)
	if code != 200 {
		t.Fatalf("logs %d", code)
	}
	_ = b
	adm.must(200, "GET", "/api/v1/logs/histogram?hours=1", nil)
	if code, b := adm.do("GET", "/api/v1/metrics", nil, nil); code != 200 || !strings.Contains(string(b), "hexarch_up 1") {
		t.Fatalf("metrics %d %s", code, b)
	}
	t.Setenv("HEXARCH_METRICS_TOKEN", "prom-token-0123456789abcdef")
	anon := &cl{t: t, url: c.url, tok: "prom-token-0123456789abcdef"}
	if code, b := anon.do("GET", "/api/v1/metrics", nil, nil); code != 200 || !strings.Contains(string(b), "hexarch_up") {
		t.Fatalf("scrape token %d", code)
	}
	anon.tok = "wrong-token-0123456789abcdef"
	anon.must(401, "GET", "/api/v1/metrics", nil)
	anon.tok = "prom-token-0123456789abcdef"
	anon.must(401, "GET", "/api/v1/users", nil) // the token opens nothing else
	if code, b := adm.do("GET", "/api/v1/reports/audit", nil, nil); code != 200 || !strings.HasPrefix(string(b), "id,time_utc,user") || !strings.Contains(string(b), "auth.login") {
		t.Fatalf("audit csv %d %.200s", code, b)
	}
	rep := adm.must(200, "GET", "/api/v1/reports/compliance", nil)
	if rep["audit_chain"].(map[string]any)["intact"] != true || len(rep["iso27001_controls_supported"].([]any)) < 5 {
		t.Fatalf("compliance %v", rep)
	}
	if code, b := adm.do("GET", "/api/v1/reports/compliance?format=html", nil, nil); code != 200 || !strings.Contains(string(b), "<h1>") || !strings.Contains(string(b), "intact") {
		t.Fatalf("html report %d", code)
	}
	// permissions: a standard user cannot see logs, metrics or the network page
	adm.must(200, "POST", "/api/v1/users", map[string]any{"name": "bob", "password": "Temp-Passw0rd!1", "role": "standard"})
	bob := login(t, c, "bob", "Temp-Passw0rd!1")
	bob.must(403, "GET", "/api/v1/logs", nil) // must-change blocks first: still 403
	bob.must(403, "GET", "/api/v1/network", nil)
}
