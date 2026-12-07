package core

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestNetworkValidation(t *testing.T) {
	ok := NetConfig{Interface: "eth0", Address: "192.168.10.20/24", Gateway: "192.168.10.1", DNS: []string{"192.168.10.2"}}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	bad := []NetConfig{
		{Interface: "eth0", Address: ""},                                      // empty means DHCP: refused
		{Interface: "eth0", Address: "dhcp"},                                  // word, not address
		{Interface: "eth0", Address: "192.168.10.0/24"},                       // network address
		{Interface: "eth0", Address: "192.168.10.255/24"},                     // broadcast
		{Interface: "eth0", Address: "127.0.0.1/8"},                           // loopback
		{Interface: "eth0", Address: "10.0.0.5/31"},                           // prefix too long
		{Interface: "eth0", Address: "192.168.10.20/24", Gateway: "10.1.1.1"}, // gateway outside subnet
		{Interface: "eth0", Address: "192.168.10.20/24", Gateway: "192.168.10.20"},
		{Interface: "eth0", Address: "192.168.10.20/24", DNS: []string{"nope"}},
		{Interface: "", Address: "192.168.10.20/24"},
		{Interface: "eth0;reboot", Address: "192.168.10.20/24"}, // injection attempt
		{Interface: "eth0", Address: "fe80::1/64"},
		{Interface: "eth0", Address: "192.168.10.20/24", MTU: 10},
	}
	for i, c := range bad {
		if c.Validate() == nil {
			t.Errorf("case %d should be refused: %+v", i, c)
		}
	}
}

func TestNetworkRender(t *testing.T) {
	c := NetConfig{Interface: "ens3", Address: "10.20.30.40/24", Gateway: "10.20.30.1", DNS: []string{"10.20.30.2", "10.20.30.3"}, MTU: 9000}
	f, cmds, err := c.Render("netplan")
	y := f["/etc/netplan/90-hexarch.yaml"]
	if err != nil || !strings.Contains(y, "dhcp4: false") || !strings.Contains(y, "10.20.30.40/24") || !strings.Contains(y, "via: 10.20.30.1") || cmds[0] != "netplan apply" {
		t.Fatalf("netplan: %v\n%s", err, y)
	}
	f, _, _ = c.Render("networkd")
	n := f["/etc/systemd/network/10-hexarch.network"]
	if !strings.Contains(n, "DHCP=no") || !strings.Contains(n, "Address=10.20.30.40/24") || !strings.Contains(n, "MTUBytes=9000") {
		t.Fatal(n)
	}
	f, _, _ = c.Render("ifupdown")
	if v := f["/etc/network/interfaces.d/hexarch"]; !strings.Contains(v, "inet static") || !strings.Contains(v, "netmask 255.255.255.0") {
		t.Fatal(v)
	}
	_, cmds, _ = c.Render("networkmanager")
	if !strings.Contains(strings.Join(cmds, "\n"), "ipv4.method manual") {
		t.Fatal(cmds)
	}
	_, cmds, _ = c.Render("windows")
	if !strings.Contains(cmds[0], "source=static") || !strings.Contains(cmds[0], "mask=255.255.255.0") {
		t.Fatal(cmds)
	}
	if _, _, err := c.Render("manual"); err == nil {
		t.Fatal("manual manager must error")
	}
	s, _ := c.ContainerScript()
	if !strings.Contains(s, "macvlan --subnet 10.20.30.0/24 --gateway 10.20.30.1 -o parent=ens3") || !strings.Contains(s, "HEXARCH_IP=10.20.30.40") {
		t.Fatal(s)
	}
}

type fakeNet struct {
	mu    sync.Mutex
	files map[string]string
	cmds  []string
	fail  string
}

func installFakeNet(t *testing.T, mgr string, cont bool) *fakeNet {
	f := &fakeNet{files: map[string]string{}}
	oR, oW, oD, oC, oM, oRd := netRun, netWrite, netRemove, inContainer, netManagerProbe, netRead
	t.Cleanup(func() { netRun, netWrite, netRemove, inContainer, netManagerProbe, netRead = oR, oW, oD, oC, oM, oRd })
	netRead = func(p string) ([]byte, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if v, ok := f.files[p]; ok {
			return []byte(v), nil
		}
		return nil, errors.New("absent")
	}
	netRun = func(n string, args ...string) (string, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		c := n + " " + strings.Join(args, " ")
		f.cmds = append(f.cmds, c)
		if f.fail != "" && strings.Contains(c, f.fail) {
			return "boom", errors.New("exit 1")
		}
		return "", nil
	}
	netWrite = func(p string, d []byte) error { f.mu.Lock(); f.files[p] = string(d); f.mu.Unlock(); return nil }
	netRemove = func(p string) error { f.mu.Lock(); delete(f.files, p); f.mu.Unlock(); return nil }
	inContainer = func() bool { return cont }
	netManagerProbe = func() string { return mgr }
	return f
}

func TestNetworkApplyConfirmAndRollback(t *testing.T) {
	a := newTestApp(t, 0)
	c := NetConfig{Interface: "eth0", Address: "192.168.50.10/24", Gateway: "192.168.50.1"}
	f := installFakeNet(t, "netplan", false)
	// 1. applied, then confirmed: stays
	_, applied, err := a.ApplyNetwork(c, "admin", 30)
	if err != nil || !applied {
		t.Fatal(err)
	}
	if !strings.Contains(f.files["/etc/netplan/90-hexarch.yaml"], "192.168.50.10/24") {
		t.Fatal("file not written")
	}
	if a.NetworkState().Pending == nil {
		t.Fatal("should be pending")
	}
	if _, _, err := a.ApplyNetwork(c, "admin", 30); err == nil {
		t.Fatal("second apply while pending must be refused")
	}
	if err := a.ConfirmNetwork("admin"); err != nil {
		t.Fatal(err)
	}
	if a.NetworkState().Desired == nil || a.NetworkState().Desired.Address != c.Address {
		t.Fatal("desired config not stored")
	}
	if a.ConfirmNetwork("admin") == nil {
		t.Fatal("nothing to confirm now")
	}
	// 2. not confirmed in time: rolled back to the previous file content and an alert is raised
	prev := f.files["/etc/netplan/90-hexarch.yaml"]
	c2 := NetConfig{Interface: "eth0", Address: "192.168.60.10/24", Gateway: "192.168.60.1"}
	if _, applied, err := a.ApplyNetwork(c2, "admin", 1); err != nil || !applied {
		t.Fatal(err)
	}
	time.Sleep(1600 * time.Millisecond)
	if f.files["/etc/netplan/90-hexarch.yaml"] != prev {
		t.Fatal("not rolled back")
	}
	found := false
	for _, al := range a.ListAlerts("open", 50) {
		if al.Kind == "network.reverted" {
			found = true
		}
	}
	if !found || a.NetworkState().Pending != nil {
		t.Fatal("rollback not reported")
	}
	// 3. a failing apply command restores the files immediately
	f.fail = "netplan apply"
	prev = f.files["/etc/netplan/90-hexarch.yaml"]
	if _, applied, err := a.ApplyNetwork(c2, "admin", 30); err == nil || applied {
		t.Fatal("must fail")
	}
	if f.files["/etc/netplan/90-hexarch.yaml"] != prev {
		t.Fatal("files not restored after failure")
	}
}

func TestNetworkInContainerGeneratesHostScript(t *testing.T) {
	a := newTestApp(t, 0)
	f := installFakeNet(t, "netplan", true)
	s, applied, err := a.ApplyNetwork(NetConfig{Interface: "eno1", Address: "172.16.5.9/24", Gateway: "172.16.5.1"}, "admin", 0)
	if err != nil || applied || !strings.Contains(s, "macvlan") {
		t.Fatalf("%v %v %s", err, applied, s)
	}
	if len(f.files) != 0 || len(f.cmds) != 0 {
		t.Fatal("a container must not touch host network files")
	}
	if a.NetworkState().Desired == nil {
		t.Fatal("desired state not saved")
	}
}

func TestNetworkStateDetectsDHCP(t *testing.T) {
	a := newTestApp(t, 0)
	installFakeNet(t, "netplan", false)
	st := a.NetworkState()
	if st.Manager != "netplan" || st.Hostname == "" {
		t.Fatalf("%+v", st)
	}
}

func TestNetworkVLAN(t *testing.T) {
	c := NetConfig{Interface: "eno1", Address: "10.20.30.5/24", Gateway: "10.20.30.1", VLAN: 120}
	f, cmds, err := c.Render("netplan")
	if err != nil || !strings.Contains(f["/etc/netplan/90-hexarch.yaml"], "id: 120") || !strings.Contains(f["/etc/netplan/90-hexarch.yaml"], "link: eno1") || len(cmds) == 0 {
		t.Fatalf("netplan vlan: %v %v", f, err)
	}
	if strings.Contains(f["/etc/netplan/90-hexarch.yaml"], "dhcp4: true") {
		t.Fatal("dhcp must stay off")
	}
	_, cmds, err = c.Render("networkmanager")
	if err != nil || !strings.Contains(strings.Join(cmds, "\n"), "type vlan ifname eno1.120") {
		t.Fatalf("nm vlan: %v %v", cmds, err)
	}
	if _, _, err = c.Render("ifupdown"); err == nil {
		t.Fatal("unsupported manager must say so")
	}
	c.VLAN = 5000
	if c.Validate() == nil {
		t.Fatal("bad vlan accepted")
	}
}
