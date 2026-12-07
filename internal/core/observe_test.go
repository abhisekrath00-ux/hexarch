package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNTPServerAndClient(t *testing.T) {
	a := newTestApp(t, 0)
	a.DB.SetSetting("ntp_server_enabled", "true")
	a.DB.SetSetting("ntp_server_listen", "127.0.0.1:0")
	a.syncNTPServer()
	ts := a.TimeStatus()
	if ts.ServerAddr == "" {
		t.Fatalf("server not started: %+v", ts)
	}
	off, stratum, err := SNTPQuery(ts.ServerAddr, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if off > 50*time.Millisecond || off < -50*time.Millisecond || stratum != 10 {
		t.Fatalf("offset %v stratum %d", off, stratum)
	}
	// client mode against our own server: synced, no drift alert
	a.DB.SetSetting("time_mode", "ntp")
	a.DB.SetSetting("ntp_servers", ts.ServerAddr)
	a.timeCheck()
	st := a.TimeStatus()
	if !st.Synced || st.Reachable != 1 || st.ServerStratum != 3 {
		t.Fatalf("status %+v", st)
	}
	if !strings.Contains(a.ChronyConf(), "server 127.0.0.1") {
		t.Fatal("chrony conf")
	}
	// unreachable server raises a warning, not a crash
	a.DB.SetSetting("ntp_servers", "127.0.0.1:1")
	a.timeCheck()
	if a.TimeStatus().Reachable != 0 {
		t.Fatal("should be unreachable")
	}
	found := false
	for _, al := range a.ListAlerts("open", 50) {
		if al.Kind == "time.unreachable" {
			found = true
		}
	}
	if !found {
		t.Fatal("no unreachable alert")
	}
	// disabling stops the server
	a.DB.SetSetting("ntp_server_enabled", "false")
	a.syncNTPServer()
	if a.TimeStatus().ServerAddr != "" {
		t.Fatal("server still running")
	}
	// host mode ignores servers
	a.DB.SetSetting("time_mode", "host")
	a.timeCheck()
	if !a.TimeStatus().Synced {
		t.Fatal("host mode is synced by definition")
	}
}

func TestHostMonitorOverTemperatureShutdown(t *testing.T) {
	a := newTestApp(t, 0)
	root := t.TempDir() + "/"
	os.MkdirAll(filepath.Join(root, "proc"), 0o755)
	os.WriteFile(root+"proc/loadavg", []byte("0.50 0.4 0.3 1/100 1"), 0o644)
	os.WriteFile(root+"proc/meminfo", []byte("MemTotal: 8192000 kB\nMemAvailable: 4096000 kB\n"), 0o644)
	os.WriteFile(root+"proc/uptime", []byte("1000.5 100"), 0o644)
	z := filepath.Join(root, "sys/class/thermal/thermal_zone0")
	os.MkdirAll(z, 0o755)
	os.WriteFile(z+"/type", []byte("x86_pkg_temp"), 0o644)
	os.WriteFile(z+"/temp", []byte("95000"), 0o644)
	oldRoot, oldRun := hostRoot, runShutdown
	defer func() { hostRoot, runShutdown = oldRoot, oldRun }()
	hostRoot = root
	var ran string
	runShutdown = func(c string) error { ran = c; return nil }
	h := a.HostStats()
	if h.MaxTempC != 95 || h.MemTotalMB != 8000 || h.Load1 != 0.5 {
		t.Fatalf("stats %+v", h)
	}
	a.DB.SetSetting("over_temp_shutdown", "true")
	a.DB.SetSetting("shutdown_command", "echo graceful-poweroff")
	over := 0
	a.hostTick(&over)
	a.hostTick(&over)
	if ran != "" || a.Frozen() != "" {
		t.Fatal("must not shut down before 3 consecutive readings")
	}
	a.hostTick(&over)
	if ran != "echo graceful-poweroff" || a.Frozen() == "" {
		t.Fatalf("shutdown not triggered: ran=%q frozen=%q", ran, a.Frozen())
	}
	// cooling down clears the alert and counter
	a.Unfreeze()
	os.WriteFile(z+"/temp", []byte("45000"), 0o644)
	a.hostTick(&over)
	if over != 0 {
		t.Fatal("counter not reset")
	}
}

func TestLogManagerAndMetrics(t *testing.T) {
	a := newTestApp(t, 0)
	a.Log.Printf("ALERT CRITICAL test.thing: disk exploded")
	a.Log.Printf("hello from the log manager")
	time.Sleep(2600 * time.Millisecond)
	rows := a.QueryLogs("exploded", "", 0, 0, 10)
	if len(rows) != 1 || rows[0].Level != "CRITICAL" {
		t.Fatalf("rows %+v", rows)
	}
	if n := len(a.QueryLogs("", "WARNING", 0, 0, 100)); n < 1 {
		t.Fatalf("min level filter returned %d", n)
	}
	if len(a.LogHistogram(1, 5)) == 0 {
		t.Fatal("histogram empty")
	}
	p := a.PrometheusText()
	for _, want := range []string{"hexarch_up 1", "hexarch_files", "hexarch_host_load1", "hexarch_alerts_open", "hexarch_clock_offset_seconds"} {
		if !strings.Contains(p, want) {
			t.Errorf("metrics missing %s", want)
		}
	}
}
