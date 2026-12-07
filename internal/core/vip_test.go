package core

import (
	"fmt"
	"strings"
	"testing"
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
	// off by default: never counts
	if n := a.autoFailoverStep(0, dead); n != 0 {
		t.Fatal("auto failover must be off by default")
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
