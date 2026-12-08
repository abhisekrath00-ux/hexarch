package core

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type fakeIP struct {
	has  bool
	cmds []string
}

func (f *fakeIP) run(name string, args ...string) (string, error) {
	f.cmds = append(f.cmds, name+" "+strings.Join(args, " "))
	switch {
	case name == "ip" && args[0] == "-o":
		if f.has {
			return "2: eth0    inet 192.168.10.50/24 scope global secondary eth0\n", nil
		}
		return "2: eth0    inet 192.168.10.11/24 scope global eth0\n", nil
	case name == "ip" && args[0] == "addr" && args[1] == "add":
		f.has = true
	case name == "ip" && args[0] == "addr" && args[1] == "del":
		f.has = false
	}
	return "", nil
}

func TestVIPFollowsRole(t *testing.T) {
	a := newTestApp(t, 0)
	a.DB.SetSetting("ha_vip_cidr", "192.168.10.50/24")
	a.DB.SetSetting("ha_vip_iface", "eth0")
	f := &fakeIP{}
	st := a.VIPReconcile(f.run)
	if !st.Held || !f.has {
		t.Fatalf("active node should take the VIP: %+v %v", st, f.cmds)
	}
	n := len(f.cmds)
	a.VIPReconcile(f.run) // idempotent: no add again
	for _, c := range f.cmds[n:] {
		if strings.Contains(c, "addr add") {
			t.Fatal("added twice")
		}
	}
	a.mu.Lock()
	a.ha.Mode = "standby"
	a.mu.Unlock()
	st = a.VIPReconcile(f.run)
	if st.Held || f.has {
		t.Fatalf("standby must release VIP: %+v", st)
	}
	a.DB.SetSetting("ha_vip_cidr", "not-an-ip")
	if st := a.VIPReconcile(f.run); st.Configured {
		t.Fatal("bad cidr accepted")
	}
}

func TestAutoFailoverRules(t *testing.T) {
	a := newTestApp(t, 0)
	a.mu.Lock()
	a.ha.Mode = "standby"
	a.mu.Unlock()
	dead := func(string) bool { return false }
	// no peer url configured: never counts
	if n := a.autoFailoverStep(0, dead); n != 0 {
		t.Fatal("no peer configured: must not count")
	}
	// auto takeover off by default: counts and alerts, but never takes over
	a.DB.SetSetting("ha_peer_url", "https://peer:8443")
	n0 := 0
	for i := 0; i < 4; i++ {
		n0 = a.autoFailoverStep(n0, dead)
	}
	if n0 != 4 || !a.IsStandby() {
		t.Fatalf("auto off: must count failures and stay standby, n=%d", n0)
	}
	var downAlerts int
	a.DB.QueryRow(`SELECT count(*) FROM alerts WHERE kind='ha.peer.down'`).Scan(&downAlerts)
	if downAlerts == 0 {
		t.Fatal("auto off: dead peer must raise ha.peer.down")
	}
	// peer back: counter resets and the alert clears
	if n0 = a.autoFailoverStep(n0, func(string) bool { return true }); n0 != 0 {
		t.Fatal("alive peer should reset")
	}
	a.DB.QueryRow(`SELECT count(*) FROM alerts WHERE kind='ha.peer.down' AND state IN ('open','ack')`).Scan(&downAlerts)
	if downAlerts != 0 {
		t.Fatal("recovered peer should clear ha.peer.down")
	}
	a.DB.SetSetting("ha_auto_takeover", "true")
	a.DB.SetSetting("ha_peer_url", "http://peer:8080")
	a.DB.SetSetting("ha_peer_failures", "3")
	n := 0
	for i := 0; i < 2; i++ {
		n = a.autoFailoverStep(n, dead)
	}
	if n != 2 || !a.IsStandby() {
		t.Fatalf("must keep waiting below threshold, n=%d", n)
	}
	// threshold reached but no fence command: must NOT take over
	n = a.autoFailoverStep(n, dead)
	if !a.IsStandby() {
		t.Fatal("took over without a fence command")
	}
	// a live peer resets the counter
	if n = a.autoFailoverStep(n, func(string) bool { return true }); n != 0 {
		t.Fatal("alive peer should reset")
	}
}

func TestKeepalivedConf(t *testing.T) {
	a := newTestApp(t, 0)
	a.DB.SetSetting("ha_vip_cidr", "10.1.1.5/24")
	a.DB.SetSetting("ha_vip_iface", "ens3")
	c := a.KeepalivedConf(150, "MASTER")
	for _, w := range []string{"state MASTER", "interface ens3", "priority 150", "10.1.1.5/24", "/api/v1/ready"} {
		if !strings.Contains(c, w) {
			t.Fatalf("missing %q in\n%s", w, c)
		}
	}
	_ = fmt.Sprint
}

func TestPeerAliveSelfSigned(t *testing.T) {
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/health" {
			w.WriteHeader(200)
			return
		}
		w.WriteHeader(404)
	}))
	defer s.Close()
	if !peerAlive(s.URL) {
		t.Fatal("healthy self-signed peer must count as alive (regression: TLS verify made every peer look dead)")
	}
	if peerAlive("https://127.0.0.1:1") {
		t.Fatal("closed port must count as dead")
	}
}

func TestAlertEphemeralDedupe(t *testing.T) {
	a := newTestApp(t, 0)
	n := a.Notifier.(*noopNotifier)
	a.alertMu.Lock()
	a.alertEphemeral("WARNING", "ha.peer.down", "n", "peer dead", "take over", "ha.peer.down")
	a.alertEphemeral("WARNING", "ha.peer.down", "n", "peer dead", "take over", "ha.peer.down")
	a.alertEphemeral("WARNING", "other", "n", "x", "", "other")
	a.alertMu.Unlock()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && len(n.got) < 2 {
		time.Sleep(10 * time.Millisecond)
	}
	if len(n.got) != 2 {
		t.Fatalf("expected 2 notifications (dedupe window), got %d", len(n.got))
	}
	kinds := map[string]AlertRec{}
	for _, r := range n.got {
		kinds[r.Kind] = r
	}
	if r, ok := kinds["ha.peer.down"]; !ok || r.State != "open" || r.Message != "peer dead" {
		t.Fatalf("missing/altered peer-down rec: %+v", n.got)
	}
}
