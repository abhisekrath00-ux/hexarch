package main

import (
	"bufio"
	"crypto/tls"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/hexmon/hexarch/internal/core"
)

const (
	cR = "\x1b[0m"
	cB = "\x1b[1m"
	cD = "\x1b[2m"
	cC = "\x1b[38;5;75m"
	cP = "\x1b[38;5;141m"
	cG = "\x1b[38;5;78m"
	cY = "\x1b[38;5;221m"
	cE = "\x1b[38;5;203m"
)

var wordmark = []string{
	` _   _               _             _     `,
	`| | | | _____  __   / \   _ __ ___| |__  `,
	`| |_| |/ _ \ \/ /  / _ \ | '__/ __| '_ \ `,
	`|  _  |  __/>  <  / ___ \| | | (__| | | |`,
	`|_| |_|\___/_/\_\/_/   \_\_|  \___|_| |_|`,
}

func banner(animate bool) {
	fmt.Print("\x1b[2J\x1b[H")
	grad := []string{"\x1b[38;5;69m", "\x1b[38;5;105m", "\x1b[38;5;141m", "\x1b[38;5;177m", "\x1b[38;5;213m"}
	for i, l := range wordmark {
		fmt.Println(grad[i%len(grad)] + cB + l + cR)
		if animate {
			time.Sleep(70 * time.Millisecond)
		}
	}
	fmt.Println(cD + "  archival storage " + version + cR)
	fmt.Println(cD + "  Made with ❤️  by Hexmon Technology" + cR)
	fmt.Println()
}

func spinner(msg string, d time.Duration) {
	fr := []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
	end := time.Now().Add(d)
	for i := 0; time.Now().Before(end); i++ {
		fmt.Printf("\r  %s%s%s %s", cC, fr[i%len(fr)], cR, msg)
		time.Sleep(80 * time.Millisecond)
	}
	fmt.Printf("\r  %s✓%s %s\n", cG, cR, msg)
}

func sh(name string, args ...string) string {
	out, _ := exec.Command(name, args...).CombinedOutput()
	return strings.TrimSpace(string(out))
}

func serviceActive() string {
	if runtime.GOOS == "windows" {
		o := sh("sc", "query", "HexArch")
		if strings.Contains(o, "RUNNING") {
			return "active"
		}
		return "inactive"
	}
	return sh("systemctl", "is-active", "hexarch")
}

func healthy(cfg *core.Config) bool {
	c := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	sch := "https"
	if cfg.NoTLS {
		sch = "http"
	}
	host := cfg.Listen
	if strings.HasPrefix(host, ":") {
		host = "127.0.0.1" + host
	}
	r, err := c.Get(sch + "://" + host + "/api/v1/health")
	if err != nil {
		return false
	}
	r.Body.Close()
	return r.StatusCode == 200
}

func menu(path string) {
	cfg, err := core.LoadConfig(path)
	if err != nil {
		fmt.Println(cE+"Cannot read config:"+cR, err)
		os.Exit(1)
	}
	in := bufio.NewReader(os.Stdin)
	banner(true)
	spinner("checking the HexArch service", 700*time.Millisecond)
	for {
		st := serviceActive()
		col := cE
		if st == "active" {
			col = cG
		}
		ok := cE + "not answering" + cR
		if healthy(cfg) {
			ok = cG + "answering" + cR
		}
		host := cfg.PublicHost
		if host == "" {
			host = "<this-server>"
		}
		sch := "https"
		if cfg.NoTLS {
			sch = "http"
		}
		fmt.Printf("\n  Service %s%s%s · web %s · open %s%s://%s%s%s\n\n", col, st, cR, ok, cC, sch, host, cfg.Listen, cR)
		for _, l := range [][2]string{{"1", "Status of disks, sets and alerts"}, {"2", "Add an administrator"}, {"3", "Reset a user password"}, {"4", "Take over disks from another server"}, {"5", "Release disks (planned switchover)"}, {"6", "Write a catalog snapshot now"}, {"7", "Rebuild catalog from the disks"}, {"8", "Verify the audit log"}, {"9", "Restart the service"}, {"l", "Show recent log"}, {"c", "Show CA certificate path (install on clients)"}, {"q", "Quit"}} {
			fmt.Printf("   %s%s%s  %s\n", cP+cB, l[0], cR, l[1])
		}
		fmt.Print("\n  " + cC + "›" + cR + " ")
		line, _ := in.ReadString('\n')
		switch strings.TrimSpace(line) {
		case "1":
			cli("status", path, nil)
		case "2":
			fmt.Print("  user name: ")
			n, _ := in.ReadString('\n')
			fmt.Print("  password: ")
			p, _ := in.ReadString('\n')
			os.Setenv("HEXARCH_PASSWORD", strings.TrimSpace(p))
			cli("user", path, []string{"add", strings.TrimSpace(n), "admin"})
		case "3":
			fmt.Print("  user name: ")
			n, _ := in.ReadString('\n')
			fmt.Print("  new password: ")
			p, _ := in.ReadString('\n')
			os.Setenv("HEXARCH_PASSWORD", strings.TrimSpace(p))
			cli("user", path, []string{"reset", strings.TrimSpace(n)})
		case "4":
			fmt.Println(cY + "  Only continue if the other server is powered OFF." + cR)
			cli("takeover", path, nil)
		case "5":
			cli("release", path, nil)
		case "6":
			cli("backup", path, nil)
		case "7":
			cli("rebuild-catalog", path, nil)
		case "8":
			cli("verify-audit", path, nil)
		case "9":
			if runtime.GOOS == "windows" {
				sh("sc", "stop", "HexArch")
				sh("sc", "start", "HexArch")
			} else {
				sh("systemctl", "restart", "hexarch")
			}
			spinner("restarting", 2*time.Second)
		case "l":
			if runtime.GOOS != "windows" {
				fmt.Println(sh("journalctl", "-u", "hexarch", "-n", "30", "--no-pager"))
			}
		case "c":
			fmt.Println("  " + cfg.DataDir + "/tls/ca.crt")
		case "q", "Q", "":
			if strings.TrimSpace(line) != "" || line == "" {
				fmt.Println(cD + "  bye" + cR)
				return
			}
		}
	}
}
