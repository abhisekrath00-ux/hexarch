// Command hexarch is the HexArch archival storage server and admin CLI.
package main

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/hexmon/hexarch/internal/api"
	"github.com/hexmon/hexarch/internal/core"
	"github.com/hexmon/hexarch/internal/ingest"
	"github.com/hexmon/hexarch/internal/tlsutil"
	"github.com/hexmon/hexarch/internal/upgrade"
	"github.com/hexmon/hexarch/web"
)

var version = "1.23.0"

// stopCh lets the Windows service wrapper ask serve to shut down.
var stopCh = make(chan struct{})

const defaultConfig = "/etc/hexarch/config.json"

func main() {
	if len(os.Args) < 2 && !isWindowsService() {
		usage()
		return
	}
	if runAsWindowsService() {
		return
	}
	cmd := os.Args[1]
	if cmd == "lab" {
		lab(os.Args[2:])
		return
	}
	if cmd == "bench" {
		bench(os.Args[2:])
		return
	}
	if cmd == "decrypt" {
		runDecrypt(os.Args[2:])
		return
	}
	if cmd == "import" {
		runImport(os.Args[2:])
		return
	}
	if cmd == "release-keygen" { // its own flags, parsed before the shared -config set
		releaseKeygen(os.Args[2:])
		return
	}
	if cmd == "netcfg" {
		runNetcfg(os.Args[2:])
		return
	}
	if cmd == "selftest" {
		selftest(os.Args[2:])
		return
	}
	if cmd == "verify-ha" {
		runVerifyHA(os.Args[2:])
		return
	}
	if cmd == "install-check" {
		runInstallCheck(os.Args[2:])
		return
	}
	if cmd == "verify-install" {
		runVerifyInstall(os.Args[2:])
		return
	}
	if cmd == "migrate-db" {
		runMigrateDB(os.Args[2:])
		return
	}
	if cmd == "upgrade" {
		runUpgrade(os.Args[2:])
		return
	}
	if cmd == "healthcheck" {
		healthcheck()
		return
	}
	fs := flag.NewFlagSet(cmd, flag.ExitOnError)
	cfgPath := fs.String("config", envOr("HEXARCH_CONFIG", defaultConfig), "config file")
	fs.Parse(os.Args[2:])
	args := fs.Args()
	switch cmd {
	case "version", "--version", "-v":
		fmt.Println("HexArch", version)
	case "serve":
		serve(*cfgPath)
	case "menu":
		menu(*cfgPath)

	case "config-check":
		cfg, err := core.LoadConfig(*cfgPath)
		if err != nil {
			fmt.Println("[FAIL] cannot read config:", err)
			os.Exit(2)
		}
		bad := false
		for _, c := range cfg.Validate() {
			mark := "[ ok ]"
			if !c.OK {
				mark = "[" + strings.ToUpper(c.Level) + "]"
				bad = bad || c.Level == "error"
			}
			fmt.Printf("%-8s %-22s %s\n", mark, c.Name, c.Detail)
		}
		if bad {
			os.Exit(2)
		}
	case "diagnose":
		out := "hexarch-diagnostics-" + time.Now().UTC().Format("20060102-150405") + ".tar.gz"
		if len(args) > 0 {
			out = args[0]
		}
		a := openApp(*cfgPath)
		defer a.Close()
		f, err := os.Create(out)
		check(err)
		check(a.WriteDiagnostics(f, version))
		check(f.Close())
		fmt.Println("support bundle written to", out, "(no passwords, no file contents; safe to send to support)")
	case "help", "--help", "-h":
		usage()
	default:
		cli(cmd, *cfgPath, args)
	}
}

func envOr(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

func usage() {
	fmt.Print(`HexArch ` + version + `  archival storage

  hexarch serve               run the server (web UI + API + ingest)
  hexarch menu                interactive admin menu
  hexarch lab                 demo with simulated disks (no hardware)
  hexarch bench -dir A,B,C    measure disk and archive throughput against a target (default 200 Mbps)
  hexarch migrate-db -from catalog.db -to postgres://...   move a SQLite catalog to PostgreSQL
  hexarch verify-ha -a URL -b URL [-vip URL] [-switchover]   check a two-node install and test the switchover
  hexarch install-check                    check this machine's install with no login: config, data dir,
                                           TLS, catalog reachability, port, service, release key
  hexarch verify-install -user NAME -disk-dir D:\\ARCH1   run the install checks and write a report
  hexarch import -src DIR     bulk import an existing archive (resumable; keeps capture dates)
  hexarch setting list|get K|set K V   read or change a setting from the command line
  hexarch status              node, disks, sets, alerts
  hexarch user add NAME ROLE  create a user (role admin|standard|auditor); password is prompted
  hexarch user reset NAME     reset a password
  hexarch backup              write a catalog snapshot to every disk
  hexarch takeover            adopt disks plugged in from another server (offline)
  hexarch release             planned switchover: release the disks
  hexarch rebuild-catalog     rebuild the catalog from the manifests on the disks
  hexarch verify-audit        verify the audit hash chain
  hexarch standalone-check [deep]   can each single disk be read alone on a Windows PC? (deep re-reads every file)
  hexarch decrypt -in F -out O      free offline decrypt tool for encrypted files
  hexarch netcfg --interface IF --address IP/NN [--gateway GW] [--dns A,B] [--apply]
                              show or apply a static IP (never DHCP), with automatic rollback
  hexarch healthcheck         exit 0 when the local server is healthy (used by containers)
  hexarch version

Options: --config FILE (default ` + defaultConfig + `, env HEXARCH_CONFIG)
`)
}

func openApp(path string) *core.App {
	cfg, err := core.LoadConfig(path)
	if err != nil {
		log.Fatalf("cannot load config: %v", err)
	}
	if errs := core.ConfigErrors(cfg.Validate()); len(errs) > 0 {
		log.Fatalf("configuration problems (run `hexarch config-check`):\n  %s", strings.Join(errs, "\n  "))
	}
	a, err := core.New(cfg)
	if err != nil {
		log.Fatalf("cannot start: %v", err)
	}
	return a
}

func serve(path string) {
	a := openApp(path)
	a.Start()
	defer a.Close()
	static := web.FS()
	srv := api.New(a, static, version)
	a.Go(srv.CleanUploads)
	a.Go((&ingest.Server{App: a}).Run)
	hosts := []string{a.Cfg.PublicHost, a.Cfg.NodeID}
	h := &http.Server{Addr: a.Cfg.Listen, Handler: srv.Handler(), ReadHeaderTimeout: 15 * time.Second, IdleTimeout: 120 * time.Second}
	errc := make(chan error, 1)
	if a.Cfg.NoTLS {
		log.Printf("HexArch %s listening on http://%s (TLS disabled: development only)", version, a.Cfg.Listen)
		go func() { errc <- h.ListenAndServe() }()
	} else {
		dir := filepath.Join(a.Cfg.DataDir, "tls")
		if err := tlsutil.Ensure(dir, hosts); err != nil {
			log.Fatalf("tls: %v", err)
		}
		tc, err := tlsutil.Config(dir)
		if err != nil {
			log.Fatalf("tls: %v", err)
		}
		h.TLSConfig = tc
		_ = tls.VersionTLS13
		log.Printf("HexArch %s listening on https://%s (TLS 1.3). CA certificate: %s", version, a.Cfg.Listen, filepath.Join(dir, "ca.crt"))
		go func() { errc <- h.ListenAndServeTLS("", "") }()
	}
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	select {
	case e := <-errc:
		log.Fatalf("server: %v", e)
	case <-sig:
	case <-stopCh:
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	h.Shutdown(ctx)
	log.Print("stopped cleanly")
}

func prompt(q string) string {
	fmt.Print(q)
	s, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	return strings.TrimSpace(s)
}

func cli(cmd, path string, args []string) {
	a := openApp(path)
	defer a.Close()
	pj := func(v any) { b, _ := json.MarshalIndent(v, "", "  "); fmt.Println(string(b)) }
	switch cmd {
	case "status":
		fmt.Printf("node %s  epoch %d  mode %s\n", a.Cfg.NodeID, a.Epoch(), a.HAStatus().Mode)
		for _, d := range a.ListDisks(false) {
			fmt.Printf("  disk %-14s %-8s set=%-12s %s\n", d.DiskID, d.State, d.SetID, d.MountPath)
		}
		for _, s := range a.ListSets() {
			fmt.Printf("  set  %-14s %-6s %-9s %s\n", s.SetID, s.Profile, s.State, s.Level)
		}
		fmt.Printf("  open alerts: %d\n", len(a.ListAlerts("open", 1000)))
	case "setting":
		// hexarch setting get KEY | setting set KEY VALUE | setting list   (offline, for install scripts)
		if len(args) >= 1 && args[0] == "list" {
			all := a.DB.AllSettings()
			keys := make([]string, 0, len(all))
			for k := range all {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				fmt.Printf("%s=%s\n", k, all[k])
			}
			return
		}
		if len(args) < 2 || (args[0] == "set" && len(args) < 3) || (args[0] != "get" && args[0] != "set") {
			log.Fatal("usage: hexarch setting list | get KEY | set KEY VALUE")
		}
		if _, ok := core.Defaults[args[1]]; !ok {
			log.Fatalf("unknown setting: %s", args[1])
		}
		if args[0] == "get" {
			fmt.Println(a.DB.Setting(args[1]))
			return
		}
		if a.DB.Replica {
			log.Fatalf("the catalog is a read-only replica: set shared settings on the ACTIVE node (they replicate here). Node-local HA hooks (ha_mount_command, ha_umount_command, ha_fence_command, ha_promote_command, ha_vip_*, ha_peer_*) go in node_settings in the config file")
		}
		check(a.DB.SetSetting(args[1], args[2]))
		fmt.Println(args[1], "=", args[2])
	case "user":
		if len(args) < 2 {
			log.Fatal("usage: hexarch user add NAME ROLE | user reset NAME")
		}
		pw := os.Getenv("HEXARCH_PASSWORD")
		if pw == "" {
			pw = prompt("password: ")
		}
		switch args[0] {
		case "add":
			role := "admin"
			if len(args) > 2 {
				role = args[2]
			}
			u, err := a.CreateUser(args[1], "", pw, role, "", false)
			if err != nil {
				log.Fatal(err)
			}
			fmt.Println("created", u.Name, u.Role)
		case "reset":
			u, err := a.GetUserByName(args[1])
			if err != nil {
				log.Fatal(err)
			}
			if err := a.ChangePassword(u.ID, "", pw, false); err != nil {
				log.Fatal(err)
			}
			fmt.Println("password reset for", u.Name)
		}
	case "backup":
		n, err := a.BackupCatalog("cli")
		check(err)
		fmt.Println("snapshot", n)
	case "takeover":
		a.Start()
		conf := os.Getenv("HEXARCH_CONFIRM")
		if conf == "" {
			conf = prompt("Is the other server powered OFF? type SERVER-OFF (or RELEASED after a planned release): ")
		}
		r, err := a.Takeover(core.TakeoverReq{Confirm: conf}, "cli")
		check(err)
		pj(r)
	case "release":
		a.Start()
		check(a.Release("cli"))
		fmt.Println("released: it is now safe to move the JBOD")
	case "switchover", "failback":
		a.Start()
		check(a.Switchover("cli"))
		fmt.Println("switchover complete: the peer took over (failback done)")
	case "rebuild-catalog":
		a.Start()
		r, err := a.RebuildCatalog("cli")
		check(err)
		pj(r)
	case "standalone-check":
		// hexarch standalone-check [deep] : can each single disk be read alone on a Windows PC?
		a.Start()
		deep := len(args) > 0 && args[0] == "deep"
		bad := 0
		for _, r := range a.StandaloneCheckAll(deep, "cli") {
			mark := "PASS"
			if !r.OK {
				mark = "FAIL"
				bad++
			}
			fmt.Printf("%s  %s  set %s  %d/%d files  %s\n", mark, r.DiskID, r.SetID, r.Present, r.Expected, r.Verdict)
			for _, i := range append(append(r.Missing, r.Damaged...), r.NTFSIssues...) {
				fmt.Printf("      %s: %s\n", i.Path, i.Reason)
			}
		}
		if bad > 0 {
			os.Exit(2)
		}
	case "verify-audit":
		id, n, err := a.VerifyAudit()
		if err != nil {
			fmt.Printf("BROKEN at record %d: %v\n", id, err)
			os.Exit(2)
		}
		fmt.Printf("audit chain intact, %d records\n", n)
	default:
		usage()
		os.Exit(1)
	}
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

// healthcheck is the container HEALTHCHECK: it asks the local server for /api/v1/health.
// Certificate checks are skipped because it only ever talks to 127.0.0.1.
func healthcheck() {
	addr := envOr("HEXARCH_HEALTH_ADDR", "127.0.0.1:8443")
	c := &http.Client{Timeout: 4 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	for _, scheme := range []string{"https", "http"} {
		resp, err := c.Get(scheme + "://" + addr + "/api/v1/health")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == 200 {
				return
			}
		}
	}
	os.Exit(1)
}

// runUpgrade installs a signed release package offline, with automatic rollback.
func runUpgrade(args []string) {
	fs := flag.NewFlagSet("upgrade", flag.ExitOnError)
	pkg := fs.String("package", "", "release archive (.tar.gz or .zip)")
	sums := fs.String("sums", "", "SHA256SUMS file (default: next to the package)")
	pubf := fs.String("pub", "", "public key file (default: key built into this binary)")
	target := fs.String("target", "", "installed binary to replace (default: this binary)")
	restart := fs.String("restart", "", "command that restarts the service, e.g. 'systemctl restart hexarch'")
	health := fs.String("health", "http://127.0.0.1:8080/api/v1/health", "health URL checked after restart")
	cfg := fs.String("config", envOr("HEXARCH_CONFIG", defaultConfig), "config file (for the catalog backup)")
	noBackup := fs.Bool("skip-backup", false, "do not back up the catalog first (not recommended)")
	verifyOnly := fs.Bool("verify-only", false, "only check signature and checksum")
	fs.Parse(args)
	if *pkg == "" {
		fmt.Fprintln(os.Stderr, "usage: hexarch upgrade -package hexarch-X-linux-amd64.tar.gz [-restart 'systemctl restart hexarch'] [-verify-only]")
		os.Exit(2)
	}
	dir := filepath.Dir(*pkg)
	if *sums == "" {
		*sums = filepath.Join(dir, "SHA256SUMS")
	}
	pub := upgrade.EmbeddedPublicKey()
	if *pubf != "" {
		b, err := os.ReadFile(*pubf)
		check(err)
		pub, _ = hex.DecodeString(strings.TrimSpace(string(b)))
	}
	check(upgrade.Verify(*pkg, *sums, *sums+".sig", pub))
	fmt.Println("signature and checksum OK")
	if *verifyOnly {
		return
	}
	if *target == "" {
		exe, err := os.Executable()
		check(err)
		*target = exe
	}
	tmp, err := os.MkdirTemp("", "hexarch-upgrade")
	check(err)
	defer os.RemoveAll(tmp)
	nb, err := upgrade.ExtractBinary(*pkg, tmp)
	check(err)
	out, err := exec.Command(nb, "version").CombinedOutput()
	if err != nil {
		check(fmt.Errorf("the new binary does not run on this machine: %v", err))
	}
	fmt.Println("new binary reports:", strings.TrimSpace(string(out)))
	o := upgrade.Options{Target: *target, NewBin: nb, Log: func(f string, a ...any) { fmt.Printf(f+"\n", a...) }}
	if !*noBackup {
		o.Backup = func() error {
			c := exec.Command(*target, "backup", "-config", *cfg)
			c.Stdout, c.Stderr = os.Stdout, os.Stderr
			return c.Run()
		}
	}
	if *restart != "" {
		o.Restart = func() error {
			c := exec.Command("sh", "-c", *restart)
			c.Stdout, c.Stderr = os.Stdout, os.Stderr
			return c.Run()
		}
	}
	if *restart != "" && *health != "" {
		o.Health = func() error {
			cl := &http.Client{Timeout: 3 * time.Second}
			resp, err := cl.Get(*health)
			if err != nil {
				return err
			}
			resp.Body.Close()
			if resp.StatusCode != 200 {
				return fmt.Errorf("health returned %d", resp.StatusCode)
			}
			return nil
		}
	}
	res, err := upgrade.Apply(o)
	if err != nil {
		fmt.Fprintln(os.Stderr, "ERROR:", err)
		os.Exit(1)
	}
	fmt.Println("done. Previous binary kept at", res.BackupPath)
}
