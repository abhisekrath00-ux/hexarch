package main

// install-check: the self-check an operator can run on the machine that was installed,
// with no credentials and no network login. It answers one question: does what is on this
// box add up to a working install right now? Installers run it as their last step and
// refuse to print "installed" when a check fails.
//
// It is deliberately local: it reads the config file, the data directory, the TLS material
// and the service manager, and it dials the listen address. The end-to-end checks that need
// an administrator login and a disk are in `hexarch verify-install`.

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"flag"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/hexmon/hexarch/internal/core"
)

type installCheck struct {
	pass, fail, warn int
	lines            []string
}

func (r *installCheck) rec(level, id, name, detail string) {
	switch level {
	case "PASS":
		r.pass++
	case "FAIL":
		r.fail++
	case "WARN":
		r.warn++
	}
	l := fmt.Sprintf("[%-4s] %s %-38s", level, id, name)
	if detail != "" {
		l += " | " + detail
	}
	r.lines = append(r.lines, l)
	fmt.Println(l)
}

func (r *installCheck) ok(id, name, detail string)  { r.rec("PASS", id, name, detail) }
func (r *installCheck) bad(id, name, detail string) { r.rec("FAIL", id, name, detail) }
func (r *installCheck) wrn(id, name, detail string) { r.rec("WARN", id, name, detail) }

func runInstallCheck(args []string) {
	fs := flag.NewFlagSet("install-check", flag.ExitOnError)
	cfgPath := fs.String("config", envOr("HEXARCH_CONFIG", defaultConfig), "config file")
	svcName := fs.String("service", "HexArch", "service name to check")
	out := fs.String("out", "", "also write the report to this file")
	fs.Parse(args)

	r := &installCheck{}
	r.rec("INFO", "C00", "install-check", fmt.Sprintf("version=%s os=%s config=%s", version, runtime.GOOS, *cfgPath))

	// C01 the config file is there and parses. LoadConfig tolerates a BOM, so read the raw
	// bytes first: a BOM is written by the wrong tool, and the next writer may not tolerate it.
	raw, rawErr := os.ReadFile(*cfgPath)
	cfg, err := core.LoadConfig(*cfgPath)
	if err != nil {
		r.bad("C01", "config file loads", err.Error())
		finishInstallCheck(r, *out)
		return
	}
	r.ok("C01", "config file loads", *cfgPath)
	if rawErr == nil {
		if bytes.HasPrefix(raw, []byte{0xEF, 0xBB, 0xBF}) {
			r.wrn("C02", "config file has no byte-order mark", "a UTF-8 BOM is present; rewrite the file without one (Set-Content -Encoding UTF8 adds it on PowerShell 5.1)")
		} else {
			r.ok("C02", "config file has no byte-order mark", "")
		}
		if !bytes.HasSuffix(raw, []byte("\n")) {
			r.wrn("C02b", "config file ends with a newline", "no trailing newline; harmless, but a hand edit may then break the last line")
		}
	}
	if runtime.GOOS != "windows" && rawErr == nil {
		if st, err := os.Stat(*cfgPath); err == nil {
			if st.Mode().Perm()&0o007 != 0 {
				r.wrn("C03", "config file is not world-readable", fmt.Sprintf("mode %04o: it can contain the catalog password; chmod 640 keeps it readable by the service group only", st.Mode().Perm()))
			} else {
				r.ok("C03", "config file is not world-readable", fmt.Sprintf("mode %04o", st.Mode().Perm()))
			}
		}
	}

	// C04 static validation, the same lines `hexarch config-check` prints.
	bad, warns := 0, 0
	for _, c := range cfg.Validate() {
		switch {
		case c.OK:
		case c.Level == "error":
			bad++
			r.bad("C04", "config validates: "+c.Name, c.Detail)
		default:
			warns++
			r.wrn("C04", "config validates: "+c.Name, c.Detail)
		}
	}
	if bad == 0 && warns == 0 {
		r.ok("C04", "config validates", "no errors, no warnings")
	}

	// C05 the data directory exists and takes a write. This is the check that catches a
	// service account that cannot write its own data directory, which otherwise shows up
	// as a service that starts and immediately stops.
	if st, err := os.Stat(cfg.DataDir); err != nil {
		r.bad("C05", "data directory exists", cfg.DataDir+": "+err.Error())
	} else if !st.IsDir() {
		r.bad("C05", "data directory exists", cfg.DataDir+" is not a directory")
	} else if f, err := os.CreateTemp(cfg.DataDir, ".install-check-*"); err != nil {
		r.bad("C05", "data directory is writable", cfg.DataDir+": "+err.Error())
	} else {
		name := f.Name()
		f.Close()
		os.Remove(name)
		r.ok("C05", "data directory is writable", cfg.DataDir)
	}

	// C06 TLS material: present, loadable, not about to expire. A cert that expired stops
	// every client, so it is checked here rather than discovered by a browser warning.
	if cfg.NoTLS {
		r.wrn("C06", "TLS material", "no_tls is set in the config: development only, never for a real install")
	} else {
		dir := filepath.Join(cfg.DataDir, "tls")
		pair, err := tls.LoadX509KeyPair(filepath.Join(dir, "server.crt"), filepath.Join(dir, "server.key"))
		if err != nil {
			r.bad("C06", "TLS certificate and key load", dir+": "+err.Error())
		} else {
			leaf, _ := x509.ParseCertificate(pair.Certificate[0])
			left := time.Until(leaf.NotAfter)
			switch {
			case left < 0:
				r.bad("C06", "TLS certificate and key load", "the server certificate expired "+leaf.NotAfter.Format("2006-01-02"))
			case left < 30*24*time.Hour:
				r.wrn("C06", "TLS certificate and key load", fmt.Sprintf("expires in %d days (%s); a restart renews it", int(left.Hours()/24), leaf.NotAfter.Format("2006-01-02")))
			default:
				r.ok("C06", "TLS certificate and key load", fmt.Sprintf("expires %s", leaf.NotAfter.Format("2006-01-02")))
			}
			if _, err := os.Stat(filepath.Join(dir, "ca.crt")); err != nil {
				r.wrn("C06b", "CA certificate for clients", filepath.Join(dir, "ca.crt")+": not found")
			} else {
				r.ok("C06b", "CA certificate for clients", filepath.Join(dir, "ca.crt"))
			}
		}
	}

	// C07 the catalog endpoint is reachable. This is a TCP reachability check, not a login:
	// the running server proves the credentials when it answers C09. A standby's PostgreSQL
	// is read-only, so this must not write to the catalog.
	if cfg.DatabaseURL != "" {
		u, err := url.Parse(cfg.DatabaseURL)
		if err == nil && u.Host != "" {
			host := u.Host
			if u.Port() == "" {
				host = net.JoinHostPort(u.Hostname(), "5432")
			}
			if c, err := net.DialTimeout("tcp", host, 4*time.Second); err != nil {
				r.bad("C07", "catalog endpoint reachable", "postgresql at "+host+": "+err.Error())
			} else {
				c.Close()
				r.ok("C07", "catalog endpoint reachable", "postgresql at "+host)
			}
		} else {
			r.wrn("C07", "catalog endpoint reachable", "database_url does not name a host")
		}
	} else {
		file := filepath.Join(cfg.DataDir, "catalog.db")
		if _, err := os.Stat(file); err == nil {
			r.ok("C07", "catalog file present", file+" (SQLite; PostgreSQL is the standard catalog)")
		} else {
			r.wrn("C07", "catalog file present", file+" does not exist yet: it is created at first start (SQLite; PostgreSQL is the standard catalog)")
		}
	}

	// C08 the server answers a TLS handshake on its listen address. This is the check that
	// would have caught "service is stopped" followed by ERR_CONNECTION_REFUSED.
	_, port, perr := net.SplitHostPort(cfg.Listen)
	if perr != nil {
		r.bad("C08", "server answers on its listen address", "listen "+cfg.Listen+": "+perr.Error())
	} else {
		tried := []string{}
		hosts := []string{"127.0.0.1"}
		if h, _, _ := net.SplitHostPort(cfg.Listen); h != "" && h != "0.0.0.0" && h != "::" {
			hosts = []string{h, "127.0.0.1"}
		}
		okDial, lastErr := false, error(nil)
		for _, h := range hosts {
			addr := net.JoinHostPort(h, port)
			tried = append(tried, addr)
			c, err := tls.DialWithDialer(&net.Dialer{Timeout: 4 * time.Second}, "tcp", addr, &tls.Config{InsecureSkipVerify: true})
			if err != nil {
				lastErr = err
				continue
			}
			c.Close()
			okDial = true
			r.ok("C08", "server answers on its listen address", addr+" accepted a TLS connection")
			break
		}
		if !okDial {
			r.bad("C08", "server answers on its listen address", fmt.Sprintf("nothing accepted a connection on %s: %v", strings.Join(tried, ", "), lastErr))
		}
	}

	// C09 the service manager agrees. A config that loads and a port that answers can still
	// belong to a stale process, so the registered service state is reported on its own.
	switch runtime.GOOS {
	case "windows":
		o, err := exec.Command("sc.exe", "query", *svcName).CombinedOutput()
		txt := string(o)
		switch {
		case err != nil && strings.Contains(txt, "1060"):
			r.bad("C09", "service is registered", "no service named "+*svcName+": run install.ps1 as Administrator")
		case err != nil:
			r.bad("C09", "service is registered", strings.TrimSpace(txt))
		case strings.Contains(txt, "RUNNING"):
			r.ok("C09", "service is registered and running", *svcName)
		default:
			r.bad("C09", "service is registered and running", *svcName+" is not RUNNING; see the service log, then: Start-Service "+*svcName)
		}
	default:
		switch {
		case os.Getenv("HEXARCH_CONTAINER") == "1":
			r.wrn("C09", "service is running", "container install: the container runtime supervises the app, so there is no systemd unit to check here")
		default:
			if _, err := exec.LookPath("systemctl"); err != nil {
				r.wrn("C09", "service is running", "no systemd on this machine: start the server yourself and keep it supervised")
				break
			}
			o, err := exec.Command("systemctl", "is-active", "hexarch").CombinedOutput()
			state := strings.TrimSpace(string(o))
			installed := false
			if _, statErr := os.Stat("/etc/systemd/system/hexarch.service"); statErr == nil {
				installed = true
			}
			switch {
			case err == nil && state == "active":
				r.ok("C09", "service is running", "systemd unit hexarch is active")
			case !installed:
				r.wrn("C09", "service is running", "no systemd unit named hexarch on this machine: the app is supervised some other way (container, or started by hand)")
			default:
				r.bad("C09", "service is running", "systemd unit hexarch is "+state+"; see: journalctl -u hexarch -n 40")
			}
		}
	}

	// C10 the release signing key. Absent is not a broken install, but no release can be
	// signed without it, so it is reported rather than assumed.
	keyFile := filepath.Join(cfg.DataDir, "release.key")
	pubFile := filepath.Join(cfg.DataDir, "release.pub")
	if _, err := os.Stat(keyFile); err != nil {
		r.wrn("C10", "release signing key", keyFile+" not created yet: POST /api/v1/system/release-key, or hexarch release-keygen")
	} else if b, err := os.ReadFile(pubFile); err != nil {
		r.wrn("C10", "release signing key", keyFile+" exists but "+pubFile+" does not: regenerate it")
	} else if blk, _ := pem.Decode(b); blk == nil {
		r.wrn("C10", "release signing key", pubFile+" is not a PEM public key: regenerate it")
	} else {
		r.ok("C10", "release signing key", keyFile+" and "+pubFile)
	}

	// C11 the disk globs match something. WARN, not FAIL: a fresh install legitimately has no
	// archive disk attached yet, and disks are added from the web UI.
	total := 0
	for _, g := range cfg.DiskGlobs {
		m, _ := filepath.Glob(g)
		total += len(m)
	}
	if len(cfg.DiskGlobs) == 0 {
		r.wrn("C11", "disk globs match a disk", "no disk_globs in the config")
	} else if total == 0 {
		r.wrn("C11", "disk globs match a disk", fmt.Sprintf("%s matched nothing: attach and mount the archive disks, then reload", strings.Join(cfg.DiskGlobs, " ")))
	} else {
		r.ok("C11", "disk globs match a disk", fmt.Sprintf("%d path(s) matched", total))
	}

	// C12 the service log directory. On Windows the service writes its own log file; if that
	// directory is not writable the next failure has no evidence at all.
	if runtime.GOOS == "windows" {
		logDir := filepath.Join(filepath.Dir(*cfgPath), "logs")
		if f, err := os.CreateTemp(logDir, ".install-check-*"); err != nil {
			r.bad("C12", "service log directory is writable", logDir+": "+err.Error())
		} else {
			name := f.Name()
			f.Close()
			os.Remove(name)
			r.ok("C12", "service log directory is writable", logDir)
		}
	}

	finishInstallCheck(r, *out)
}

func finishInstallCheck(r *installCheck, out string) {
	fmt.Printf("\ninstall-check: %d passed, %d failed, %d warnings\n", r.pass, r.fail, r.warn)
	if r.fail > 0 {
		fmt.Println("Nothing above is reported as ready until every [FAIL] line is fixed.")
		fmt.Println("Next: fix the first [FAIL] line, then run this command again.")
	} else {
		fmt.Println("Local install state is consistent. For end-to-end checks with an administrator login: hexarch verify-install")
	}
	if out != "" {
		body := strings.Join(r.lines, "\n") + fmt.Sprintf("\n\n%d passed, %d failed, %d warnings\n", r.pass, r.fail, r.warn)
		if err := os.WriteFile(out, []byte(body), 0o644); err != nil {
			fmt.Println("could not write the report to", out+":", err)
		} else {
			fmt.Println("report written to", out)
		}
	}
	if r.fail > 0 {
		os.Exit(2)
	}
}
