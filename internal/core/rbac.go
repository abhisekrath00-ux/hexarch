package core

import (
	"errors"
	"regexp"
	"sort"
	"strings"
)

// Permission is one named capability. Roles are sets of permissions.
type Permission struct {
	Key   string `json:"key"`
	Group string `json:"group"`
	Desc  string `json:"description"`
}

// Permissions is the catalog every role is built from.
var Permissions = []Permission{
	{"files.read", "Files", "Search and download files of projects the user is granted (and their own project)"},
	{"files.read_all", "Files", "Read every project without a grant"},
	{"files.write", "Files", "Upload, edit metadata, create folders, restore versions in granted projects"},
	{"files.write_all", "Files", "Write to every project without a grant"},
	{"files.delete", "Files", "Delete files and purge the recycle bin"},
	{"audit.read", "Audit", "View and verify the audit log, alerts history and reports"},
	{"reports.export", "Audit", "Export compliance and audit reports"},
	{"users.manage", "Administration", "Create, edit, disable and delete users, reset passwords, force logout"},
	{"roles.manage", "Administration", "Create and edit roles and their permissions"},
	{"storage.manage", "Administration", "Disks, sets, enclosures, rebuilds, jobs, scrubs"},
	{"config.manage", "Administration", "Settings, policies, templates, ingest endpoints, integrations"},
	{"ha.manage", "Administration", "High availability, takeover, catalog backup and restore"},
	{"keys.manage", "Administration", "Encryption keys and BitLocker records"},
}

// Role is a named permission set. Built-in roles cannot be deleted.
type Role struct {
	Name    string   `json:"name"`
	Desc    string   `json:"description"`
	Perms   []string `json:"permissions"`
	Builtin bool     `json:"builtin"`
	Users   int      `json:"users"`
}

var roleNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{1,31}$`)

var builtinRoles = []Role{
	{Name: "admin", Desc: "Full control of the system", Perms: []string{"*"}, Builtin: true},
	{Name: "standard", Desc: "Works with files in granted projects", Perms: []string{"files.read", "files.write"}, Builtin: true},
	{Name: "auditor", Desc: "Read-only access to everything, audit log and reports", Perms: []string{"files.read_all", "audit.read", "reports.export"}, Builtin: true},
}

func (a *App) seedRoles() {
	for _, r := range builtinRoles {
		a.DB.Exec(`INSERT OR IGNORE INTO roles(name,description,perms,builtin) VALUES(?,?,?,1)`, r.Name, r.Desc, strings.Join(r.Perms, ","))
	}
}

func validPerm(p string) bool {
	if p == "*" {
		return true
	}
	for _, x := range Permissions {
		if x.Key == p {
			return true
		}
	}
	return false
}

func (a *App) ListRoles() []Role {
	rows, err := a.DB.Query(`SELECT name,description,perms,builtin FROM roles ORDER BY builtin DESC, name`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []Role
	for rows.Next() {
		var r Role
		var ps string
		var b int
		rows.Scan(&r.Name, &r.Desc, &ps, &b)
		r.Builtin = b == 1
		r.Perms = splitPerms(ps)
		a.DB.QueryRow(`SELECT count(*) FROM users WHERE role=?`, r.Name).Scan(&r.Users)
		out = append(out, r)
	}
	return out
}

func splitPerms(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func (a *App) GetRole(name string) (*Role, error) {
	var r Role
	var ps string
	var b int
	if err := a.DB.QueryRow(`SELECT name,description,perms,builtin FROM roles WHERE name=?`, name).Scan(&r.Name, &r.Desc, &ps, &b); err != nil {
		return nil, errors.New("no such role")
	}
	r.Builtin = b == 1
	r.Perms = splitPerms(ps)
	return &r, nil
}

// SaveRole creates a role or updates a custom one. Built-in roles are fixed.
func (a *App) SaveRole(name, desc string, perms []string) error {
	name = strings.ToLower(strings.TrimSpace(name))
	if !roleNameRe.MatchString(name) {
		return errors.New("role name: 2-32 characters, lower case letters, digits, - or _")
	}
	if ex, err := a.GetRole(name); err == nil && ex.Builtin {
		return errors.New("built-in roles cannot be changed; create a custom role instead")
	}
	seen := map[string]bool{}
	var clean []string
	for _, p := range perms {
		if !validPerm(p) || p == "*" {
			return errors.New("unknown capability: " + p)
		}
		if !seen[p] {
			seen[p] = true
			clean = append(clean, p)
		}
	}
	sort.Strings(clean)
	if _, err := a.DB.Exec(`INSERT OR REPLACE INTO roles(name,description,perms,builtin) VALUES(?,?,?,0)`, name, desc, strings.Join(clean, ",")); err != nil {
		return err
	}
	a.permCache.Delete(name)
	return nil
}

func (a *App) DeleteRole(name string) error {
	r, err := a.GetRole(name)
	if err != nil {
		return err
	}
	if r.Builtin {
		return errors.New("built-in roles cannot be deleted")
	}
	var n int
	a.DB.QueryRow(`SELECT count(*) FROM users WHERE role=?`, name).Scan(&n)
	if n > 0 {
		return errors.New("role is still assigned to users; move them first")
	}
	a.DB.Exec(`DELETE FROM roles WHERE name=?`, name)
	a.permCache.Delete(name)
	return nil
}

func (a *App) rolePerms(role string) map[string]bool {
	if v, ok := a.permCache.Load(role); ok {
		return v.(map[string]bool)
	}
	m := map[string]bool{}
	if r, err := a.GetRole(role); err == nil {
		for _, p := range r.Perms {
			m[p] = true
		}
	}
	a.permCache.Store(role, m)
	return m
}

// Has reports whether the user holds a permission. Admin ("*") holds all.
func (a *App) Has(u *User, perm string) bool {
	if u == nil {
		return false
	}
	m := a.rolePerms(u.Role)
	return m["*"] || m[perm]
}

// PermsOf lists the effective permissions of a user.
func (a *App) PermsOf(u *User) []string {
	var out []string
	for p := range a.rolePerms(u.Role) {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// Session is one signed-in browser or API session.
type Session struct {
	ID       string `json:"id"`
	IP       string `json:"ip"`
	Created  int64  `json:"created"`
	LastSeen int64  `json:"last_seen"`
	Expires  int64  `json:"expires"`
}

func (a *App) Sessions(uid int64) []Session {
	rows, err := a.DB.Query(`SELECT token,ip,created,last_seen,expires FROM sessions WHERE user_id=? ORDER BY created DESC`, uid)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []Session
	for rows.Next() {
		var s Session
		rows.Scan(&s.ID, &s.IP, &s.Created, &s.LastSeen, &s.Expires)
		if len(s.ID) > 12 {
			s.ID = s.ID[:12]
		}
		out = append(out, s)
	}
	return out
}

func (a *App) ForceLogout(uid int64) {
	a.DB.Exec(`DELETE FROM sessions WHERE user_id=?`, uid)
}

func (a *App) Unlock(uid int64) {
	a.DB.Exec(`UPDATE users SET failed=0, locked_until=0 WHERE id=?`, uid)
}

// LoginEntry is one sign-in attempt from the audit log.
type LoginEntry struct {
	TS     int64  `json:"ts"`
	IP     string `json:"ip"`
	Result string `json:"result"`
	Detail string `json:"detail"`
}

func (a *App) LoginHistory(name string, limit int) []LoginEntry {
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	rows, err := a.DB.Query(`SELECT ts,ip,result,detail FROM audit WHERE action='auth.login' AND object=? ORDER BY id DESC LIMIT ?`, name, limit)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []LoginEntry
	for rows.Next() {
		var e LoginEntry
		rows.Scan(&e.TS, &e.IP, &e.Result, &e.Detail)
		out = append(out, e)
	}
	return out
}
