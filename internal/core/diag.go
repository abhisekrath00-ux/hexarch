package core

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Check is one line of a validation or readiness report.
type Check struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Level  string `json:"level"` // error or warning when not ok
	Detail string `json:"detail"`
}

// Validate checks the static configuration without opening anything. Used by `hexarch config-check`
// and at startup so a typo fails with a clear message instead of a crash later.
func (c *Config) Validate() []Check {
	var out []Check
	add := func(name string, ok bool, lvl, detail string) { out = append(out, Check{name, ok, lvl, detail}) }
	add("role", c.Role == "active" || c.Role == "standby", "error", "role must be active or standby, got "+c.Role)
	if _, _, err := net.SplitHostPort(c.Listen); err != nil {
		add("listen", false, "error", "listen must look like :8443 or 10.0.0.5:8443 ("+err.Error()+")")
	} else {
		add("listen", true, "", c.Listen)
	}
	if c.DatabaseURL != "" {
		u, err := url.Parse(c.DatabaseURL)
		add("database_url", err == nil && (u.Scheme == "postgres" || u.Scheme == "postgresql") && u.Host != "" || (err == nil && u.Query().Get("host") != ""), "error", "database_url must be postgres://user:pass@host:5432/db")
	} else {
		if c.Database == "sqlite" || os.Getenv("HEXARCH_DATABASE") == "sqlite" || os.Getenv("HEXARCH_DATABASE_URL") != "" {
			add("database", true, "", "catalog: "+map[bool]string{true: "SQLite (explicit opt-in; move to PostgreSQL with `hexarch migrate-db`)", false: "PostgreSQL from HEXARCH_DATABASE_URL"}[os.Getenv("HEXARCH_DATABASE_URL") == ""])
		} else {
			add("database", false, "error", "no catalog database: set database_url to a PostgreSQL URL (standard), or \"database\": \"sqlite\" for a tiny install")
		}
	}
	if st, err := os.Stat(c.DataDir); err != nil {
		add("data_dir", false, "warning", c.DataDir+" does not exist yet; it is created at start if the parent is writable")
	} else {
		add("data_dir", st.IsDir(), "error", c.DataDir+" is not a directory")
	}
	if len(c.DiskGlobs) == 0 {
		add("disk_globs", false, "warning", "no disk_globs: no disk can be discovered")
	}
	for _, g := range c.DiskGlobs {
		if _, err := filepath.Match(g, "x"); err != nil {
			add("disk_globs", false, "error", "bad pattern "+g)
		}
	}
	seen := map[int]bool{}
	for _, e := range c.Ingest {
		if !e.Enabled {
			continue
		}
		if e.Port < 1 || e.Port > 65535 || seen[e.Port] {
			add("ingest."+e.Name, false, "error", fmt.Sprintf("port %d is invalid or used twice", e.Port))
		}
		seen[e.Port] = true
		if e.Protocol != "" && e.Protocol != "sftp" && e.Protocol != "ftps" && e.Protocol != "ftp" {
			add("ingest."+e.Name, false, "error", "protocol must be sftp, ftps or ftp")
		}
	}
	for _, e := range c.Enclosures {
		add("enclosure."+e.ID, e.Bays > 0 && e.Cols > 0, "error", "bays and cols must be positive")
	}
	if c.Role == "standby" && c.PeerToken == "" {
		add("peer_token", false, "warning", "standby without peer_token cannot check the active server")
	}
	if len(out) == 0 || !anyBad(out) {
		add("config", true, "", "no problems found")
	}
	return out
}

func anyBad(cs []Check) bool {
	for _, c := range cs {
		if !c.OK {
			return true
		}
	}
	return false
}

// ConfigErrors returns only the blocking problems.
func ConfigErrors(cs []Check) []string {
	var e []string
	for _, c := range cs {
		if !c.OK && c.Level == "error" {
			e = append(e, c.Name+": "+c.Detail)
		}
	}
	return e
}

// Ready reports whether the service can do useful work right now (used by /api/v1/ready and
// container health checks). It is cheap and does not touch the archive disks' data.
func (a *App) Ready() (bool, []Check) {
	var out []Check
	add := func(name string, ok bool, detail string) {
		out = append(out, Check{Name: name, OK: ok, Level: "error", Detail: detail})
	}
	if err := a.DB.Ping(); err != nil {
		add("catalog", false, "database not reachable: "+err.Error())
	} else {
		add("catalog", true, "reachable")
	}
	ha := a.HAStatus()
	add("mode", ha.Mode == "active" || ha.Mode == "", "mode is "+ha.Mode+" "+ha.Message)
	if ha.Frozen != "" {
		add("writes", false, "writes are frozen: "+ha.Frozen)
	} else {
		add("writes", true, "accepting writes")
	}
	online := 0
	for _, d := range a.ListDisks(false) {
		if diskReadable(d) {
			online++
		}
	}
	add("disks", online > 0 || len(a.ListDisks(false)) == 0, fmt.Sprintf("%d disks online", online))
	ok := true
	for _, c := range out {
		ok = ok && c.OK
	}
	return ok, out
}

var secretKeys = []string{"password", "secret", "token", "key", "community"}

func redact(k, v string) string {
	lk := strings.ToLower(k)
	for _, s := range secretKeys {
		if strings.Contains(lk, s) && v != "" {
			return "***"
		}
	}
	return v
}

// WriteDiagnostics writes a support bundle (tar.gz) with no secrets and no file contents:
// version, host facts, redacted settings and config, disks, sets, alerts, jobs, last logs, audit chain result.
func (a *App) WriteDiagnostics(w io.Writer, version string) error {
	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)
	put := func(name string, v any) {
		var b []byte
		switch x := v.(type) {
		case string:
			b = []byte(x)
		default:
			b, _ = json.MarshalIndent(v, "", "  ")
		}
		tw.WriteHeader(&tar.Header{Name: "hexarch-diagnostics/" + name, Mode: 0o644, Size: int64(len(b)), ModTime: time.Now()})
		tw.Write(b)
	}
	host, _ := os.Hostname()
	put("about.json", map[string]any{"version": version, "generated": time.Now().UTC().Format(time.RFC3339), "host": host, "os": runtime.GOOS, "arch": runtime.GOARCH, "go": runtime.Version(),
		"cpus": runtime.NumCPU(), "started": a.StartedAt.UTC().Format(time.RFC3339), "node": a.Cfg.NodeID, "role": a.Cfg.Role})
	cfg := *a.Cfg
	cfg.PeerToken = redact("token", cfg.PeerToken)
	cfg.DatabaseURL = redactURL(cfg.DatabaseURL)
	put("config.json", cfg)
	put("config-check.json", cfg.Validate())
	set := a.DB.AllSettings()
	for k, v := range set {
		set[k] = redact(k, v)
	}
	put("settings.json", set)
	ok, rd := a.Ready()
	put("ready.json", map[string]any{"ready": ok, "checks": rd})
	put("disks.json", a.ListDisks(false))
	put("sets.json", a.ListSets())
	put("alerts-open.json", a.ListAlerts("open", 500))
	put("ha.json", a.HAStatus())
	put("host.json", a.HostStats())
	put("search.json", a.SearchStatus())
	put("time.json", a.TimeStatus())
	id, n, err := a.VerifyAudit()
	put("audit-chain.json", map[string]any{"records": n, "broken_at": id, "intact": err == nil})
	var sb strings.Builder
	for _, l := range a.QueryLogs("", "", 0, 0, 5000) {
		fmt.Fprintf(&sb, "%s %-8s %-10s %s\n", time.Unix(l.TS, 0).UTC().Format(time.RFC3339), l.Level, l.Src, l.Msg)
	}
	put("logs.txt", sb.String())
	if err := tw.Close(); err != nil {
		return err
	}
	return gz.Close()
}

func redactURL(s string) string {
	u, err := url.Parse(s)
	if err != nil || u.User == nil {
		return s
	}
	u.User = url.UserPassword(u.User.Username(), "***")
	return u.String()
}
