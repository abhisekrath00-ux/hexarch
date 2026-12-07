package main

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/hexmon/hexarch/internal/core"
)

// runNetcfg prints the static configuration for this host, or applies it with a rollback timer.
func runNetcfg(args []string) {
	fs := flag.NewFlagSet("netcfg", flag.ExitOnError)
	iface := fs.String("interface", "", "network interface name")
	addr := fs.String("address", "", "IPv4 address with prefix, 192.168.10.20/24")
	gw := fs.String("gateway", "", "default gateway (optional)")
	dns := fs.String("dns", "", "DNS servers, comma separated (optional)")
	mtu := fs.Int("mtu", 0, "MTU (optional)")
	vlan := fs.Int("vlan", 0, "VLAN id (optional, 802.1Q tag)")
	apply := fs.Bool("apply", false, "apply now (otherwise only print what would be written)")
	yes := fs.Bool("yes", false, "do not wait for confirmation (no rollback)")
	secs := fs.Int("confirm-seconds", 90, "seconds to confirm before rollback")
	fs.Parse(args)
	c := core.NetConfig{Interface: *iface, Address: *addr, Gateway: *gw, MTU: *mtu, VLAN: *vlan}
	for _, d := range strings.Split(*dns, ",") {
		if d = strings.TrimSpace(d); d != "" {
			c.DNS = append(c.DNS, d)
		}
	}
	if err := c.Validate(); err != nil {
		fmt.Fprintln(os.Stderr, "invalid:", err)
		os.Exit(2)
	}
	mgr := core.DetectNetManager()
	files, cmds, err := c.Render(mgr)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if !*apply {
		fmt.Println("network manager:", mgr)
		var names []string
		for n := range files {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			fmt.Printf("--- %s\n%s", n, files[n])
		}
		fmt.Println("--- commands")
		for _, c := range cmds {
			fmt.Println(c)
		}
		return
	}
	_, err = core.ApplyStaticNetwork(c, func() bool {
		if *yes {
			return true
		}
		fmt.Printf("Applied. Reach this server on %s, then press Enter within %d seconds to keep it (otherwise it rolls back)... ", c.Address, *secs)
		done := make(chan bool, 1)
		go func() { bufio.NewReader(os.Stdin).ReadString('\n'); done <- true }()
		select {
		case <-done:
			return true
		case <-time.After(time.Duration(*secs) * time.Second):
			return false
		}
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	fmt.Println("static address kept")
}
