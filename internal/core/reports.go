package core

import (
	"encoding/csv"
	"fmt"
	"html"
	"io"
	"strconv"
	"strings"
	"time"
)

// WriteAuditCSV streams audit records between from and to (unix seconds, 0 = open) as CSV.
func (a *App) WriteAuditCSV(w io.Writer, from, to int64) (int, error) {
	cw := csv.NewWriter(w)
	cw.Write([]string{"id", "time_utc", "user", "address", "action", "object", "result", "detail", "hash"})
	q := `SELECT id,ts,user,ip,action,object,result,detail,hash FROM audit WHERE 1=1`
	var args []any
	if from > 0 {
		q += ` AND ts>=?`
		args = append(args, from*1000)
	}
	if to > 0 {
		q += ` AND ts<=?`
		args = append(args, to*1000)
	}
	q += ` ORDER BY id`
	rows, err := a.DB.Query(q, args...)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var r AuditRec
		if err := rows.Scan(&r.ID, &r.TS, &r.User, &r.IP, &r.Action, &r.Object, &r.Result, &r.Detail, &r.Hash); err != nil {
			return n, err
		}
		cw.Write([]string{strconv.FormatInt(r.ID, 10), time.UnixMilli(r.TS).UTC().Format(time.RFC3339), csvSafe(r.User), r.IP, r.Action, csvSafe(r.Object), r.Result, csvSafe(r.Detail), r.Hash})
		n++
	}
	cw.Flush()
	return n, cw.Error()
}

// csvSafe stops spreadsheet formula injection from user-controlled text.
func csvSafe(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

type Compliance struct {
	Generated  string            `json:"generated_utc"`
	Org        string            `json:"organisation"`
	Version    string            `json:"software_version"`
	AuditChain map[string]any    `json:"audit_chain"`
	Users      []map[string]any  `json:"users"`
	Roles      []Role            `json:"roles"`
	Logins30d  map[string]int    `json:"logins_30_days"`
	Files      map[string]int64  `json:"files_by_type"`
	FileTotal  int64             `json:"files_total"`
	Encrypted  int64             `json:"files_encrypted"`
	Disks      map[string]int    `json:"disks_by_state"`
	AlertsOpen int               `json:"alerts_open"`
	Alerts30d  map[string]int    `json:"alerts_30_days_by_level"`
	Integrity  map[string]any    `json:"last_integrity_check"`
	Controls   []string          `json:"iso27001_controls_supported"`
	Settings   map[string]string `json:"security_settings"`
}

func (a *App) ComplianceReport() Compliance {
	c := Compliance{Generated: time.Now().UTC().Format(time.RFC3339), Org: a.DB.Setting("org_name"), Version: Version}
	id, n, err := a.VerifyAudit()
	c.AuditChain = map[string]any{"records": n, "intact": err == nil, "first_broken_id": id}
	for _, u := range a.ListUsers() {
		last := ""
		if u.LastLogin > 0 {
			last = time.Unix(u.LastLogin, 0).UTC().Format(time.RFC3339)
		}
		c.Users = append(c.Users, map[string]any{"name": u.Name, "role": u.Role, "disabled": u.Disabled, "last_login_utc": last})
	}
	c.Roles = a.ListRoles()
	c.Logins30d = map[string]int{}
	since := now() - 30*86400
	for _, res := range []string{"ok", "fail"} {
		var k int
		a.DB.QueryRow(`SELECT count(*) FROM audit WHERE action='auth.login' AND result=? AND ts>=?`, res, since).Scan(&k)
		c.Logins30d[res] = k
	}
	c.Files = map[string]int64{}
	rows, err2 := a.DB.Query(`SELECT doctype,count(*) FROM files WHERE deleted=0 AND is_current=1 GROUP BY doctype`)
	if err2 == nil {
		for rows.Next() {
			var t string
			var k int64
			rows.Scan(&t, &k)
			c.Files[t] = k
			c.FileTotal += k
		}
		rows.Close()
	}
	a.DB.QueryRow(`SELECT count(*) FROM files WHERE deleted=0 AND is_current=1 AND enc=1`).Scan(&c.Encrypted)
	c.Disks = map[string]int{}
	for _, d := range a.ListDisks(false) {
		c.Disks[d.State]++
	}
	a.DB.QueryRow(`SELECT count(*) FROM alerts WHERE state='open'`).Scan(&c.AlertsOpen)
	c.Alerts30d = map[string]int{}
	if r, err := a.DB.Query(`SELECT level,count(*) FROM alerts WHERE ts>=? GROUP BY level`, since); err == nil {
		for r.Next() {
			var l string
			var k int
			r.Scan(&l, &k)
			c.Alerts30d[l] = k
		}
		r.Close()
	}
	c.Integrity = map[string]any{}
	var kind, state, msg string
	var fin int64
	if a.DB.QueryRow(`SELECT kind,state,message,COALESCE(finished,0) FROM jobs WHERE kind IN ('scrub','verify') ORDER BY id DESC LIMIT 1`).Scan(&kind, &state, &msg, &fin) == nil {
		c.Integrity = map[string]any{"kind": kind, "state": state, "message": msg, "finished": fin}
	}
	c.Controls = []string{"A.5.15 Access control (RBAC, roles, per-project grants)", "A.5.17 Authentication (password policy, lockout, forced change)", "A.8.5 Secure authentication (argon2id, sessions, timeouts)", "A.8.13 Backup (catalog snapshots on disks, mirrored copies)", "A.8.15 Logging (hash-chained audit log, log store)", "A.8.16 Monitoring (health, host sensors, alerts)", "A.8.24 Cryptography (AES-256-GCM at rest, TLS in transit)", "A.8.17 Clock synchronisation (host or NTP, drift alerts)", "A.7.14 Secure disposal (retired disks keep plain readable data; wipe is an operator step)"}
	c.Settings = map[string]string{}
	for _, k := range []string{"password_min_length", "lockout_failures", "lockout_minutes", "session_timeout_min", "filesystem_policy", "time_mode", "over_temp_shutdown", "log_retention_days", "scrub_interval_days", "trash_days"} {
		c.Settings[k] = a.DB.Setting(k)
	}
	return c
}

// HTML renders the report as a printable page (use the browser's print to PDF).
func (c Compliance) HTML() string {
	var b strings.Builder
	e := html.EscapeString
	fmt.Fprintf(&b, `<!doctype html><meta charset="utf-8"><title>HexArch compliance report</title><style>body{font:14px system-ui,sans-serif;max-width:900px;margin:30px auto;color:#111}h1{font-size:22px}h2{font-size:16px;margin-top:26px;border-bottom:1px solid #ccc;padding-bottom:4px}table{border-collapse:collapse;width:100%%}td,th{border:1px solid #ddd;padding:5px 8px;text-align:left}.ok{color:#0a7d32}.bad{color:#b3261e}</style><h1>%s: compliance and audit report</h1><p>Generated %s UTC by HexArch %s</p>`, e(c.Org), e(c.Generated), e(c.Version))
	cls, txt := "ok", "intact"
	if c.AuditChain["intact"] != true {
		cls, txt = "bad", "BROKEN"
	}
	fmt.Fprintf(&b, `<h2>Audit log</h2><p>%v records. Hash chain: <b class="%s">%s</b>.</p>`, c.AuditChain["records"], cls, txt)
	fmt.Fprintf(&b, `<h2>Sign-ins, last 30 days</h2><p>%d successful, %d failed.</p><h2>Users</h2><table><tr><th>User</th><th>Role</th><th>Status</th><th>Last sign-in</th></tr>`, c.Logins30d["ok"], c.Logins30d["fail"])
	for _, u := range c.Users {
		st := "active"
		if u["disabled"] == true {
			st = "disabled"
		}
		fmt.Fprintf(&b, `<tr><td>%s</td><td>%s</td><td>%s</td><td>%s</td></tr>`, e(fmt.Sprint(u["name"])), e(fmt.Sprint(u["role"])), st, e(fmt.Sprint(u["last_login_utc"])))
	}
	b.WriteString(`</table><h2>Roles</h2><table><tr><th>Role</th><th>Users</th><th>Permissions</th></tr>`)
	for _, r := range c.Roles {
		fmt.Fprintf(&b, `<tr><td>%s</td><td>%d</td><td>%s</td></tr>`, e(r.Name), r.Users, e(strings.Join(r.Perms, ", ")))
	}
	fmt.Fprintf(&b, `</table><h2>Archive</h2><p>%d current files, %d encrypted.</p><table><tr><th>Type</th><th>Files</th></tr>`, c.FileTotal, c.Encrypted)
	for t, k := range c.Files {
		fmt.Fprintf(&b, `<tr><td>%s</td><td>%d</td></tr>`, e(t), k)
	}
	b.WriteString(`</table><h2>Disks</h2><table><tr><th>State</th><th>Disks</th></tr>`)
	for s, k := range c.Disks {
		fmt.Fprintf(&b, `<tr><td>%s</td><td>%d</td></tr>`, e(s), k)
	}
	fmt.Fprintf(&b, `</table><h2>Alerts</h2><p>%d open.</p><h2>Security settings</h2><table>`, c.AlertsOpen)
	for k, v := range c.Settings {
		fmt.Fprintf(&b, `<tr><td>%s</td><td>%s</td></tr>`, e(k), e(v))
	}
	b.WriteString(`</table><h2>ISO 27001 Annex A controls supported by the software</h2><ul>`)
	for _, k := range c.Controls {
		fmt.Fprintf(&b, `<li>%s</li>`, e(k))
	}
	b.WriteString(`</ul><p>Organisational controls (physical security, policies, training) are outside the software.</p>`)
	return b.String()
}
