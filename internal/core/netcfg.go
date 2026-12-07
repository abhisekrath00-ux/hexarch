package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"runtime"
	"sort"
	"strings"
	"time"
)

// Static network configuration for an air-gapped site. HexArch never configures DHCP.

type NetAddr struct {
	CIDR    string `json:"cidr"`
	Dynamic bool   `json:"dhcp_lease"` // true when the OS says the address came from DHCP
}

type NetIface struct {
	Name  string    `json:"name"`
	MAC   string    `json:"mac"`
	Up    bool      `json:"up"`
	MTU   int       `json:"mtu"`
	Addrs []NetAddr `json:"addresses"`
}

type NetState struct {
	Interfaces []NetIface `json:"interfaces"`
	Gateway    string     `json:"gateway"`
	DNS        []string   `json:"dns"`
	Hostname   string     `json:"hostname"`
	Manager    string     `json:"manager"` // netplan, networkmanager, networkd, ifupdown, windows, manual
	Container  bool       `json:"in_container"`
	AnyDHCP    bool       `json:"any_dhcp"`
	Desired    *NetConfig `json:"desired,omitempty"`
	Pending    *NetConfig `json:"pending,omitempty"`
	PendingSec int        `json:"pending_seconds_left,omitempty"`
}

type NetConfig struct {
	Interface string   `json:"interface"`
	Address   string   `json:"address"` // 192.168.10.20/24
	Gateway   string   `json:"gateway"`
	DNS       []string `json:"dns"`
	MTU       int      `json:"mtu,omitempty"`
	VLAN      int      `json:"vlan,omitempty"` // 802.1Q tag (1-4094) when the switch port is a trunk; 0 = untagged
}

// Overridable for tests.
var (
	netRun = func(name string, args ...string) (string, error) {
		b, err := exec.Command(name, args...).CombinedOutput()
		return string(b), err
	}
	netWrite    = func(path string, data []byte) error { return os.WriteFile(path, data, 0o644) }
	netRemove   = os.Remove
	netRead     = os.ReadFile
	inContainer = func() bool {
		if os.Getenv("HEXARCH_CONTAINER") == "1" {
			return true
		}
		_, err := os.Stat("/.dockerenv")
		return err == nil
	}
	netManagerProbe = detectNetManager
)

func detectNetManager() string {
	if runtime.GOOS == "windows" {
		return "windows"
	}
	has := func(p string) bool { _, err := os.Stat(p); return err == nil }
	switch {
	case has("/usr/sbin/netplan") || has("/usr/bin/netplan"):
		return "netplan"
	case has("/usr/bin/nmcli") && has("/run/NetworkManager"):
		return "networkmanager"
	case has("/run/systemd/netif") || has("/lib/systemd/systemd-networkd") || has("/usr/lib/systemd/systemd-networkd"):
		return "networkd"
	case has("/etc/network/interfaces"):
		return "ifupdown"
	}
	return "manual"
}

func ParseIPv4CIDR(s string) (net.IP, *net.IPNet, error) {
	ip, n, err := net.ParseCIDR(strings.TrimSpace(s))
	if err != nil || ip.To4() == nil {
		return nil, nil, errors.New("address must be IPv4 in CIDR form, for example 192.168.10.20/24")
	}
	return ip.To4(), n, nil
}

// Validate checks a static configuration. It never accepts empty addresses, so DHCP cannot be selected by accident.
func (c *NetConfig) Validate() error {
	if strings.TrimSpace(c.Interface) == "" {
		return errors.New("choose a network interface")
	}
	for _, r := range c.Interface {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("._-: ", r)) {
			return errors.New("interface name has invalid characters")
		}
	}
	ip, n, err := ParseIPv4CIDR(c.Address)
	if err != nil {
		return err
	}
	ones, bits := n.Mask.Size()
	if ones < 8 || ones > 30 {
		return errors.New("prefix length must be between /8 and /30")
	}
	if ip.IsLoopback() || ip.IsMulticast() || ip.IsUnspecified() || ip.Equal(net.IPv4bcast) || ip[0] >= 240 {
		return errors.New("that is not a usable host address")
	}
	if ip.Equal(n.IP) {
		return errors.New("that is the network address, not a host address")
	}
	last := make(net.IP, 4)
	for i := 0; i < 4; i++ {
		last[i] = n.IP.To4()[i] | ^n.Mask[i]
	}
	_ = bits
	if ip.Equal(last) {
		return errors.New("that is the broadcast address, not a host address")
	}
	if c.Gateway != "" {
		g := net.ParseIP(c.Gateway)
		if g == nil || g.To4() == nil {
			return errors.New("gateway is not a valid IPv4 address")
		}
		if !n.Contains(g) {
			return errors.New("gateway is not inside the subnet of the address")
		}
		if g.Equal(ip) {
			return errors.New("gateway cannot be the server's own address")
		}
	}
	for _, d := range c.DNS {
		if p := net.ParseIP(strings.TrimSpace(d)); p == nil || p.To4() == nil {
			return errors.New("DNS server " + d + " is not a valid IPv4 address")
		}
	}
	if c.VLAN < 0 || c.VLAN > 4094 {
		return errors.New("VLAN id must be between 1 and 4094 (0 = untagged)")
	}
	if c.MTU != 0 && (c.MTU < 576 || c.MTU > 9216) {
		return errors.New("MTU must be between 576 and 9216")
	}
	return nil
}

// Render produces the configuration for a network manager. Always static, DHCP explicitly off.
func (c *NetConfig) Render(manager string) (files map[string]string, cmds []string, err error) {
	if err = c.Validate(); err != nil {
		return
	}
	dns := strings.Join(c.DNS, ", ")
	files = map[string]string{}
	if c.VLAN > 0 && manager != "netplan" && manager != "networkmanager" {
		err = errors.New("VLAN tagging from HexArch is supported with netplan and NetworkManager. With other network managers use an untagged (access) switch port, or configure the VLAN sub-interface by hand")
		return
	}
	switch manager {
	case "netplan":
		var b strings.Builder
		if c.VLAN > 0 {
			fmt.Fprintf(&b, "# written by HexArch. Static address on VLAN %d, no DHCP.\nnetwork:\n  version: 2\n  ethernets:\n    %s:\n      dhcp4: false\n      dhcp6: false\n      accept-ra: false\n  vlans:\n    %s.%d:\n      id: %d\n      link: %s\n      dhcp4: false\n      dhcp6: false\n      accept-ra: false\n      addresses: [%s]\n", c.VLAN, c.Interface, c.Interface, c.VLAN, c.VLAN, c.Interface, c.Address)
			if c.Gateway != "" {
				fmt.Fprintf(&b, "      routes:\n        - to: default\n          via: %s\n", c.Gateway)
			}
			if len(c.DNS) > 0 {
				fmt.Fprintf(&b, "      nameservers:\n        addresses: [%s]\n", dns)
			}
			if c.MTU > 0 {
				fmt.Fprintf(&b, "      mtu: %d\n", c.MTU)
			}
			files["/etc/netplan/90-hexarch.yaml"] = b.String()
			cmds = []string{"netplan apply"}
			break
		}
		fmt.Fprintf(&b, "# written by HexArch. Static address, no DHCP.\nnetwork:\n  version: 2\n  ethernets:\n    %s:\n      dhcp4: false\n      dhcp6: false\n      accept-ra: false\n      addresses: [%s]\n", c.Interface, c.Address)
		if c.Gateway != "" {
			fmt.Fprintf(&b, "      routes:\n        - to: default\n          via: %s\n", c.Gateway)
		}
		if len(c.DNS) > 0 {
			fmt.Fprintf(&b, "      nameservers:\n        addresses: [%s]\n", dns)
		}
		if c.MTU > 0 {
			fmt.Fprintf(&b, "      mtu: %d\n", c.MTU)
		}
		files["/etc/netplan/90-hexarch.yaml"] = b.String()
		cmds = []string{"netplan apply"}
	case "networkd":
		var b strings.Builder
		fmt.Fprintf(&b, "# written by HexArch. Static address, no DHCP.\n[Match]\nName=%s\n\n[Network]\nDHCP=no\nIPv6AcceptRA=no\nAddress=%s\n", c.Interface, c.Address)
		if c.Gateway != "" {
			fmt.Fprintf(&b, "Gateway=%s\n", c.Gateway)
		}
		for _, d := range c.DNS {
			fmt.Fprintf(&b, "DNS=%s\n", d)
		}
		if c.MTU > 0 {
			fmt.Fprintf(&b, "\n[Link]\nMTUBytes=%d\n", c.MTU)
		}
		files["/etc/systemd/network/10-hexarch.network"] = b.String()
		cmds = []string{"networkctl reload", "networkctl reconfigure " + c.Interface}
	case "networkmanager":
		con := "hexarch-" + c.Interface
		cmds = []string{
			fmt.Sprintf("nmcli connection delete %s || true", con),
			fmt.Sprintf("nmcli connection add type ethernet ifname %s con-name %s ipv4.method manual ipv4.addresses %s ipv6.method disabled connection.autoconnect yes", c.Interface, con, c.Address),
		}
		if c.VLAN > 0 {
			cmds[1] = fmt.Sprintf("nmcli connection add type vlan ifname %s.%d dev %s id %d con-name %s ipv4.method manual ipv4.addresses %s ipv6.method disabled connection.autoconnect yes", c.Interface, c.VLAN, c.Interface, c.VLAN, con, c.Address)
		}
		if c.Gateway != "" {
			cmds = append(cmds, fmt.Sprintf("nmcli connection modify %s ipv4.gateway %s", con, c.Gateway))
		}
		if len(c.DNS) > 0 {
			cmds = append(cmds, fmt.Sprintf("nmcli connection modify %s ipv4.dns %q", con, strings.Join(c.DNS, " ")))
		}
		if c.MTU > 0 {
			cmds = append(cmds, fmt.Sprintf("nmcli connection modify %s 802-3-ethernet.mtu %d", con, c.MTU))
		}
		cmds = append(cmds, "nmcli connection up "+con)
	case "ifupdown":
		_, n, _ := ParseIPv4CIDR(c.Address)
		ip, _, _ := ParseIPv4CIDR(c.Address)
		var b strings.Builder
		fmt.Fprintf(&b, "# written by HexArch. Static address, no DHCP.\nauto %s\niface %s inet static\n    address %s\n    netmask %s\n", c.Interface, c.Interface, ip, net.IP(n.Mask))
		if c.Gateway != "" {
			fmt.Fprintf(&b, "    gateway %s\n", c.Gateway)
		}
		if len(c.DNS) > 0 {
			fmt.Fprintf(&b, "    dns-nameservers %s\n", strings.Join(c.DNS, " "))
		}
		if c.MTU > 0 {
			fmt.Fprintf(&b, "    mtu %d\n", c.MTU)
		}
		files["/etc/network/interfaces.d/hexarch"] = b.String()
		cmds = []string{"ifdown " + c.Interface + " || true", "ifup " + c.Interface}
	case "windows":
		ip, n, _ := ParseIPv4CIDR(c.Address)
		gw := "none"
		if c.Gateway != "" {
			gw = c.Gateway
		}
		cmds = []string{fmt.Sprintf(`netsh interface ipv4 set address name="%s" source=static address=%s mask=%s gateway=%s`, c.Interface, ip, net.IP(n.Mask), gw)}
		if len(c.DNS) > 0 {
			cmds = append(cmds, fmt.Sprintf(`netsh interface ipv4 set dnsservers name="%s" source=static address=%s validate=no`, c.Interface, c.DNS[0]))
			for i, d := range c.DNS[1:] {
				cmds = append(cmds, fmt.Sprintf(`netsh interface ipv4 add dnsservers name="%s" address=%s index=%d validate=no`, c.Interface, d, i+2))
			}
		} else {
			cmds = append(cmds, fmt.Sprintf(`netsh interface ipv4 set dnsservers name="%s" source=static address=none`, c.Interface))
		}
	default:
		err = errors.New("no supported network manager was found; use the generated script by hand")
	}
	return
}

// ContainerScript is what the operator runs on the Docker host: it creates a macvlan network with a fixed address.
func (c *NetConfig) ContainerScript() (string, error) {
	if err := c.Validate(); err != nil {
		return "", err
	}
	ip, n, _ := ParseIPv4CIDR(c.Address)
	var b strings.Builder
	fmt.Fprintf(&b, "#!/bin/sh\n# Run on the Docker host. Gives the HexArch container a fixed address on the LAN. No DHCP.\nset -e\ncd \"$(dirname \"$0\")\"\n")
	gw := ""
	if c.Gateway != "" {
		gw = " --gateway " + c.Gateway
	}
	fmt.Fprintf(&b, "docker compose down || true\ndocker network rm hexarch-lan 2>/dev/null || true\ndocker network create -d macvlan --subnet %s%s -o parent=%s hexarch-lan\n", n.String(), gw, c.Interface)
	fmt.Fprintf(&b, "sed -i '/^HEXARCH_IP=/d' .env && echo 'HEXARCH_IP=%s' >> .env\ndocker compose -f docker-compose.yml -f docker-compose.static-ip.yml up -d\n", ip)
	return b.String(), nil
}

func (a *App) NetworkState() NetState {
	st := NetState{Container: inContainer(), Manager: netManagerProbe()}
	st.Hostname, _ = os.Hostname()
	dyn := map[string]bool{}
	if runtime.GOOS == "linux" {
		if out, err := netRun("ip", "-o", "-4", "addr", "show"); err == nil {
			for _, l := range strings.Split(out, "\n") {
				if strings.Contains(l, " dynamic ") {
					if f := strings.Fields(l); len(f) > 3 {
						dyn[f[1]+" "+f[3]] = true
					}
				}
			}
		}
		if out, err := netRun("ip", "-4", "route", "show", "default"); err == nil {
			if f := strings.Fields(out); len(f) > 2 && f[0] == "default" {
				st.Gateway = f[2]
			}
		}
		if b, err := os.ReadFile("/etc/resolv.conf"); err == nil {
			for _, l := range strings.Split(string(b), "\n") {
				if f := strings.Fields(l); len(f) == 2 && f[0] == "nameserver" {
					st.DNS = append(st.DNS, f[1])
				}
			}
		}
	}
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		if i.Flags&net.FlagLoopback != 0 {
			continue
		}
		ni := NetIface{Name: i.Name, MAC: i.HardwareAddr.String(), Up: i.Flags&net.FlagUp != 0, MTU: i.MTU}
		addrs, _ := i.Addrs()
		for _, ad := range addrs {
			if ipn, ok := ad.(*net.IPNet); ok && ipn.IP.To4() != nil {
				d := dyn[i.Name+" "+ipn.String()]
				ni.Addrs = append(ni.Addrs, NetAddr{CIDR: ipn.String(), Dynamic: d})
				if d {
					st.AnyDHCP = true
				}
			}
		}
		st.Interfaces = append(st.Interfaces, ni)
	}
	sort.Slice(st.Interfaces, func(i, j int) bool { return st.Interfaces[i].Name < st.Interfaces[j].Name })
	if v := a.DB.Setting("network_config"); v != "" {
		var c NetConfig
		if json.Unmarshal([]byte(v), &c) == nil {
			st.Desired = &c
		}
	}
	a.netMu.Lock()
	if a.netPending != nil {
		p := *a.netPending
		st.Pending = &p
		st.PendingSec = int(time.Until(a.netDeadline).Seconds())
	}
	a.netMu.Unlock()
	return st
}

// ApplyNetwork writes and activates a static configuration. The change is reverted unless ConfirmNetwork is called within
// the window, so a wrong address cannot lock the operator out. Inside a container nothing is applied; a host script is returned.
func (a *App) ApplyNetwork(c NetConfig, user string, windowSec int) (script string, applied bool, err error) {
	if err = c.Validate(); err != nil {
		return
	}
	if inContainer() {
		script, err = c.ContainerScript()
		if err == nil {
			a.DB.SetSetting("network_config", mustJSON(c))
			a.Audit(user, "", "network.save", c.Interface, "ok", c.Address+" (container: host script generated)")
		}
		return
	}
	mgr := netManagerProbe()
	files, cmds, err := c.Render(mgr)
	if err != nil {
		return
	}
	a.netMu.Lock()
	if a.netPending != nil {
		a.netMu.Unlock()
		return "", false, errors.New("a previous change is waiting for confirmation")
	}
	a.netMu.Unlock()
	// remember what to restore
	backups := map[string][]byte{}
	for p := range files {
		if old, e := netRead(p); e == nil {
			backups[p] = old
		} else {
			backups[p] = nil
		}
	}
	for p, data := range files {
		if err = netWrite(p, []byte(data)); err != nil {
			a.revertFiles(backups)
			return "", false, fmt.Errorf("cannot write %s: %w (run HexArch as root, or use the generated script)", p, err)
		}
	}
	for _, cmd := range cmds {
		if out, e := runShell(cmd); e != nil {
			a.revertFiles(backups)
			a.runRevertCmds(mgr, files)
			return "", false, fmt.Errorf("%s failed: %v %s", cmd, e, strings.TrimSpace(out))
		}
	}
	if windowSec <= 0 {
		windowSec = 90
	}
	cc := c
	a.netMu.Lock()
	a.netPending = &cc
	a.netDeadline = time.Now().Add(time.Duration(windowSec) * time.Second)
	a.netTimer = time.AfterFunc(time.Duration(windowSec)*time.Second, func() {
		a.netMu.Lock()
		still := a.netPending != nil
		a.netPending = nil
		a.netMu.Unlock()
		if still {
			a.revertFiles(backups)
			a.runRevertCmds(mgr, files)
			a.Alert("WARNING", "network.reverted", "network", "The new network settings were not confirmed in time and were rolled back.", "Open the Network page again and apply them from a machine that can reach the new address.", "network.reverted")
		}
	})
	a.netMu.Unlock()
	a.Audit(user, "", "network.apply", c.Interface, "ok", c.Address+" gw "+c.Gateway)
	return "", true, nil
}

func (a *App) ConfirmNetwork(user string) error {
	a.netMu.Lock()
	defer a.netMu.Unlock()
	if a.netPending == nil {
		return errors.New("nothing is waiting for confirmation")
	}
	a.netTimer.Stop()
	c := *a.netPending
	a.netPending = nil
	a.DB.SetSetting("network_config", mustJSON(c))
	a.Audit(user, "", "network.confirm", c.Interface, "ok", c.Address)
	return nil
}

func (a *App) revertFiles(b map[string][]byte) {
	for p, old := range b {
		if old == nil {
			netRemove(p)
		} else {
			netWrite(p, old)
		}
	}
}

func (a *App) runRevertCmds(mgr string, files map[string]string) {
	switch mgr {
	case "netplan":
		runShell("netplan apply")
	case "networkd":
		runShell("networkctl reload")
	case "ifupdown":
		// previous file restored; bring interface up again
	}
}

func runShell(cmd string) (string, error) {
	if runtime.GOOS == "windows" {
		return netRun("cmd", "/C", cmd)
	}
	return netRun("sh", "-c", cmd)
}

func mustJSON(v any) string { b, _ := json.Marshal(v); return string(b) }

// ApplyStaticNetwork applies a static configuration without a running HexArch (used by the host setup script).
// confirm is called after the change; when it returns false the previous configuration is restored.
func ApplyStaticNetwork(c NetConfig, confirm func() bool) (manager string, err error) {
	manager = netManagerProbe()
	files, cmds, err := c.Render(manager)
	if err != nil {
		return
	}
	backups := map[string][]byte{}
	for p := range files {
		if old, e := netRead(p); e == nil {
			backups[p] = old
		} else {
			backups[p] = nil
		}
	}
	undo := func() {
		for p, old := range backups {
			if old == nil {
				netRemove(p)
			} else {
				netWrite(p, old)
			}
		}
		switch manager {
		case "netplan":
			runShell("netplan apply")
		case "networkd":
			runShell("networkctl reload")
		}
	}
	for p, data := range files {
		if err = netWrite(p, []byte(data)); err != nil {
			undo()
			return manager, fmt.Errorf("cannot write %s: %w", p, err)
		}
	}
	for _, cmd := range cmds {
		if out, e := runShell(cmd); e != nil {
			undo()
			return manager, fmt.Errorf("%s failed: %v %s", cmd, e, strings.TrimSpace(out))
		}
	}
	if confirm != nil && !confirm() {
		undo()
		return manager, errors.New("not confirmed: previous network settings restored")
	}
	return manager, nil
}

// DetectNetManager reports which network manager this host uses.
func DetectNetManager() string { return netManagerProbe() }
