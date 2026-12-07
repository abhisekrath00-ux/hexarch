package core

import (
	"os"
	"testing"
)

// Real `ip` against a dummy interface inside a private network namespace.
// Run: HEXARCH_NETNS=1 unshare -Urn go test -run VIPRealIP ./internal/core
func TestVIPRealIP(t *testing.T) {
	if os.Getenv("HEXARCH_NETNS") == "" {
		t.Skip("set HEXARCH_NETNS=1 and run under 'unshare -Urn'")
	}
	for _, c := range [][]string{{"link", "add", "d0", "type", "dummy"}, {"link", "set", "d0", "up"}, {"addr", "add", "10.9.9.1/24", "dev", "d0"}} {
		if out, err := defaultRunner("ip", c...); err != nil {
			t.Fatalf("ip %v: %v %s", c, err, out)
		}
	}
	a := newTestApp(t, 0)
	a.DB.SetSetting("ha_vip_cidr", "10.9.9.50/24")
	a.DB.SetSetting("ha_vip_iface", "d0")
	if st := a.VIPReconcile(defaultRunner); !st.Held || !vipHas(defaultRunner, "d0", "10.9.9.50/24") {
		t.Fatalf("active node did not get the VIP: %+v", st)
	}
	a.mu.Lock()
	a.ha.Mode = "standby"
	a.mu.Unlock()
	if st := a.VIPReconcile(defaultRunner); st.Held || vipHas(defaultRunner, "d0", "10.9.9.50/24") {
		t.Fatalf("standby kept the VIP: %+v", st)
	}
}
