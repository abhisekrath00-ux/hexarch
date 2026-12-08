package core

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// CmdRunner runs an OS command. Tests replace it.
type CmdRunner func(name string, args ...string) (string, error)

func defaultRunner(name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	return string(out), err
}

// VIPStatus describes the floating service address.
type VIPStatus struct {
	Configured bool   `json:"configured"`
	CIDR       string `json:"cidr"`
	Iface      string `json:"iface"`
	Held       bool   `json:"held_by_this_node"`
	Message    string `json:"message"`
}

// vipHas reports whether the VIP is currently on the interface.
func vipHas(run CmdRunner, iface, cidr string) bool {
	ip, _, err := net.ParseCIDR(cidr)
	if err != nil {
		return false
	}
	if runtime.GOOS == "windows" {
		_, err := run("powershell", "-NoProfile", "-Command",
			fmt.Sprintf("exit [int](-not (Get-NetIPAddress -InterfaceAlias '%s' -IPAddress '%s' -ErrorAction SilentlyContinue))", iface, ip.String()))
		return err == nil
	}
	out, err := run("ip", "-o", "addr", "show", "dev", iface)
	return err == nil && strings.Contains(out, ip.String()+"/")
}

// vipAdd and vipDel move the VIP on or off the interface. On Windows the interface is the
// adapter alias from Get-NetAdapter (for example "Ethernet"); adding an address makes Windows
// announce it (gratuitous ARP / neighbor advertisement) by itself.
func vipAdd(run CmdRunner, iface, cidr string) (string, error) {
	if runtime.GOOS == "windows" {
		ip, n, _ := net.ParseCIDR(cidr)
		ones, _ := n.Mask.Size()
		return run("powershell", "-NoProfile", "-Command",
			fmt.Sprintf("New-NetIPAddress -InterfaceAlias '%s' -IPAddress '%s' -PrefixLength %d -ErrorAction Stop | Out-Null", iface, ip.String(), ones))
	}
	out, err := run("ip", "addr", "add", cidr, "dev", iface)
	if err == nil {
		ip, _, _ := net.ParseCIDR(cidr)
		run("arping", "-U", "-c", "3", "-I", iface, ip.String()) // tell the switch and neighbours (best effort)
	}
	return out, err
}

func vipDel(run CmdRunner, iface, cidr string) (string, error) {
	if runtime.GOOS == "windows" {
		ip, _, _ := net.ParseCIDR(cidr)
		return run("powershell", "-NoProfile", "-Command",
			fmt.Sprintf("Remove-NetIPAddress -InterfaceAlias '%s' -IPAddress '%s' -Confirm:$false -ErrorAction Stop", iface, ip.String()))
	}
	return run("ip", "addr", "del", cidr, "dev", iface)
}

// VIPReconcile makes the interface match the node role: the ACTIVE node holds the VIP,
// a standby or frozen-for-switchover node releases it. It is idempotent.
func (a *App) VIPReconcile(run CmdRunner) VIPStatus {
	cidr, iface := a.haSetting("ha_vip_cidr"), a.haSetting("ha_vip_iface")
	st := VIPStatus{CIDR: cidr, Iface: iface}
	if cidr == "" || iface == "" {
		st.Message = "VIP not configured"
		return st
	}
	ip, _, err := net.ParseCIDR(cidr)
	if err != nil || ip.To4() == nil {
		st.Message = "ha_vip_cidr must be an IPv4 address with prefix, for example 192.168.10.50/24"
		return st
	}
	st.Configured = true
	want := !a.IsStandby()
	ok, _ := a.Ready()
	want = want && ok
	has := vipHas(run, iface, cidr)
	switch {
	case want && !has:
		if out, err := vipAdd(run, iface, cidr); err != nil {
			st.Message = "could not add VIP: " + strings.TrimSpace(out)
			a.Alert("ERROR", "ha.vip", iface, st.Message, "Linux: the node needs the interface and NET_ADMIN. Windows: run the service as an administrator.", "ha.vip.add")
			return st
		}
		a.Audit("system", "", "ha.vip.acquire", cidr, "ok", iface)
		has = true
	case !want && has:
		if out, err := vipDel(run, iface, cidr); err != nil {
			st.Message = "could not remove VIP: " + strings.TrimSpace(out)
			return st
		}
		a.Audit("system", "", "ha.vip.release", cidr, "ok", iface)
		has = false
	}
	st.Held = has
	if has {
		st.Message = "this node holds the VIP"
	} else {
		st.Message = "VIP is not on this node"
	}
	return st
}

// peerAlive asks the other node's health endpoint.
func atoiDefault(s string, d int) int {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n <= 0 {
		return d
	}
	return n
}

func peerAlive(url string) bool {
	// Node certificates are self-signed; the shared peer_token, not the
	// certificate, is the credential (same model as peerHTTP).
	c := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}} //nolint:gosec
	resp, err := c.Get(strings.TrimRight(url, "/") + "/api/v1/health")
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == 200
}

// autoFailoverStep is one check on a standby node. It takes over only when ALL hold:
// ha_auto_takeover is on, a fence command is set, and the peer failed N checks in a row.
// With auto takeover off, a peer that failed N checks raises a ha.peer.down warning
// instead, so an unplanned death of the active server is never silent.
// It returns the new failure count.
func (a *App) autoFailoverStep(fails int, alive func(string) bool) int {
	url := a.haSetting("ha_peer_url")
	if url == "" || !a.IsStandby() {
		return 0
	}
	if alive(url) {
		if fails > 0 {
			a.ClearAlert("ha.peer.down")
		}
		return 0
	}
	fails++
	need := atoiDefault(a.haSetting("ha_peer_failures"), 3)
	if need < 2 {
		need = 2
	}
	if fails < need {
		return fails
	}
	if a.haSetting("ha_auto_takeover") != "true" {
		a.Alert("WARNING", "ha.peer.down", a.Cfg.NodeID, fmt.Sprintf("The other server has not answered %d health checks in a row. Automatic takeover is off (ha_auto_takeover).", fails), "If the other server is really down, take over from the High availability page. If it is still running, fix the network between the servers instead: two active servers can corrupt the archive.", "ha.peer.down")
		return fails
	}
	if a.haSetting("ha_fence_command") == "" {
		a.Alert("ERROR", "ha.auto", a.Cfg.NodeID, "The active node looks dead but automatic takeover is blocked: no fence command is set.", "Set ha_fence_command, or take over by hand on the HA page.", "ha.auto.nofence")
		return fails
	}
	rep, err := a.Takeover(TakeoverReq{}, "system")
	if err != nil {
		a.Alert("ERROR", "ha.auto", a.Cfg.NodeID, fmt.Sprintf("Automatic takeover failed: %v", err), "Take over by hand on the HA page.", "ha.auto.fail")
		return fails
	}
	a.Audit("system", "", "ha.auto-takeover", a.Cfg.NodeID, "ok", rep.Fence)
	return 0
}

func (a *App) vipLoop(ctx context.Context) {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	fails := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			a.VIPReconcile(defaultRunner)
			fails = a.autoFailoverStep(fails, peerAlive)
		}
	}
}

// KeepalivedConf returns a keepalived configuration for sites that prefer VRRP.
// HexArch's own VIP manager and keepalived must not both be enabled.
func (a *App) KeepalivedConf(priority int, state string) string {
	cidr, iface := a.haSetting("ha_vip_cidr"), a.haSetting("ha_vip_iface")
	if state != "MASTER" {
		state = "BACKUP"
	}
	return fmt.Sprintf(`# generated by HexArch. Use EITHER this OR the built-in VIP manager, not both.
vrrp_script chk_hexarch {
    script "/usr/bin/curl -fsS http://127.0.0.1:8080/api/v1/ready"
    interval 3
    fall 2
    rise 2
}
vrrp_instance HEXARCH {
    state %s
    interface %s
    virtual_router_id 51
    priority %d
    advert_int 1
    track_script { chk_hexarch }
    virtual_ipaddress { %s }
}
`, state, iface, priority, cidr)
}

// VIPInfo reads the VIP state without changing anything.
func (a *App) VIPInfo() VIPStatus {
	cidr, iface := a.haSetting("ha_vip_cidr"), a.haSetting("ha_vip_iface")
	st := VIPStatus{CIDR: cidr, Iface: iface, Configured: cidr != "" && iface != ""}
	if !st.Configured {
		st.Message = "VIP not configured"
		return st
	}
	st.Held = vipHas(defaultRunner, iface, cidr)
	return st
}
