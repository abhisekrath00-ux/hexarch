package core

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"golang.org/x/crypto/argon2"
)

type User struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	FullName    string `json:"full_name"`
	Role        string `json:"role"` // admin standard auditor
	MustChange  bool   `json:"must_change"`
	Disabled    bool   `json:"disabled"`
	Created     int64  `json:"created"`
	LastLogin   int64  `json:"last_login"`
	LockedUntil int64  `json:"locked_until"`
	Email       string `json:"email"`
	// TokenScope is set when the request came in with a scoped API key: read, write or full.
	TokenScope    string   `json:"-"`
	TokenProjects []string `json:"-"`
}

var ErrAuth = errors.New("invalid user name or password")

func hashPassword(pw string) string {
	salt := make([]byte, 16)
	rand.Read(salt)
	h := argon2.IDKey([]byte(pw), salt, 2, 32*1024, 2, 32)
	return "argon2id$" + base64.RawStdEncoding.EncodeToString(salt) + "$" + base64.RawStdEncoding.EncodeToString(h)
}

func checkPassword(stored, pw string) bool {
	p := strings.Split(stored, "$")
	if len(p) != 3 || p[0] != "argon2id" {
		return false
	}
	salt, e1 := base64.RawStdEncoding.DecodeString(p[1])
	want, e2 := base64.RawStdEncoding.DecodeString(p[2])
	if e1 != nil || e2 != nil {
		return false
	}
	h := argon2.IDKey([]byte(pw), salt, 2, 32*1024, 2, 32)
	return subtle.ConstantTimeCompare(h, want) == 1
}

// CheckPasswordPolicy enforces length and mixed character classes.
func (a *App) CheckPasswordPolicy(pw string) error {
	min := a.DB.SettingInt("password_min_length")
	if min < 8 {
		min = 8
	}
	if len([]rune(pw)) < min {
		return fmt.Errorf("password must be at least %d characters", min)
	}
	var up, lo, di, sy bool
	for _, r := range pw {
		switch {
		case unicode.IsUpper(r):
			up = true
		case unicode.IsLower(r):
			lo = true
		case unicode.IsDigit(r):
			di = true
		default:
			sy = true
		}
	}
	n := 0
	for _, b := range []bool{up, lo, di, sy} {
		if b {
			n++
		}
	}
	if n < 3 {
		return errors.New("password needs at least three of: upper case, lower case, digit, symbol")
	}
	return nil
}

func (a *App) validRole(r string) bool { _, err := a.GetRole(r); return err == nil }

func (a *App) CreateUser(name, full, pw, role, email string, mustChange bool) (*User, error) {
	name = strings.TrimSpace(name)
	if name == "" || strings.ContainsAny(name, " /\\:") {
		return nil, errors.New("invalid user name")
	}
	if !a.validRole(role) {
		return nil, errors.New("unknown role")
	}
	if err := a.CheckPasswordPolicy(pw); err != nil {
		return nil, err
	}
	res, err := a.DB.Exec(`INSERT INTO users(name,full_name,pass_hash,role,must_change,created,email) VALUES(?,?,?,?,?,?,?)`, name, full, hashPassword(pw), role, b2i(mustChange), now(), email)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return nil, errors.New("user already exists")
		}
		return nil, err
	}
	id, _ := res.LastInsertId()
	return a.GetUser(id)
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

const userCols = `id,name,full_name,role,must_change,disabled,created,last_login,locked_until,email`

func scanUser(sc interface{ Scan(...any) error }) (*User, error) {
	var u User
	var mc, dis int
	err := sc.Scan(&u.ID, &u.Name, &u.FullName, &u.Role, &mc, &dis, &u.Created, &u.LastLogin, &u.LockedUntil, &u.Email)
	u.MustChange, u.Disabled = mc == 1, dis == 1
	return &u, err
}

func (a *App) GetUser(id int64) (*User, error) {
	return scanUser(a.DB.QueryRow(`SELECT `+userCols+` FROM users WHERE id=?`, id))
}
func (a *App) GetUserByName(n string) (*User, error) {
	return scanUser(a.DB.QueryRow(`SELECT `+userCols+` FROM users WHERE name=?`, n))
}
func (a *App) ListUsers() []*User {
	rows, err := a.DB.Query(`SELECT ` + userCols + ` FROM users ORDER BY name`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []*User
	for rows.Next() {
		if u, err := scanUser(rows); err == nil {
			out = append(out, u)
		}
	}
	return out
}
func (a *App) UserCount() int {
	var n int
	a.DB.QueryRow(`SELECT count(*) FROM users`).Scan(&n)
	return n
}

// Login verifies credentials with lockout and returns a session token.
func (a *App) Login(name, pw, ip string) (string, *User, error) {
	var id int64
	var hash string
	var failed int
	var locked int64
	var dis int
	err := a.DB.QueryRow(`SELECT id,pass_hash,failed,locked_until,disabled FROM users WHERE name=?`, name).Scan(&id, &hash, &failed, &locked, &dis)
	if err != nil {
		// burn comparable time to avoid user enumeration
		checkPassword("argon2id$AAAAAAAAAAAAAAAAAAAAAA$AAAA", pw)
		a.Audit(name, ip, "auth.login", name, "fail", "unknown user")
		return "", nil, ErrAuth
	}
	if dis == 1 {
		a.Audit(name, ip, "auth.login", name, "fail", "disabled")
		return "", nil, errors.New("account disabled")
	}
	if locked > now() {
		a.Audit(name, ip, "auth.login", name, "fail", "locked")
		return "", nil, fmt.Errorf("account locked, try again in %d minutes", (locked-now())/60+1)
	}
	if !checkPassword(hash, pw) {
		failed++
		lock := int64(0)
		if failed >= a.DB.SettingInt("lockout_failures") {
			lock = now() + int64(a.DB.SettingInt("lockout_minutes"))*60
			failed = 0
			a.Alert("INFO", "user.locked", name, fmt.Sprintf("User %s was locked after repeated failed logins from %s.", name, ip), "", "")
		}
		a.DB.Exec(`UPDATE users SET failed=?, locked_until=? WHERE id=?`, failed, lock, id)
		a.Audit(name, ip, "auth.login", name, "fail", "bad password")
		return "", nil, ErrAuth
	}
	a.DB.Exec(`UPDATE users SET failed=0, locked_until=0, last_login=? WHERE id=?`, now(), id)
	tok := randToken()
	exp := now() + int64(a.DB.SettingInt("session_timeout_min"))*60
	if _, err := a.DB.Exec(`INSERT INTO sessions(token,user_id,expires,ip,created,last_seen) VALUES(?,?,?,?,?,?)`, hashToken(tok), id, exp, ip, now(), now()); err != nil && (a.DB.Replica || a.ReprobeReplica()) {
		// The local catalog became a replica under this running app (pg_rewind
		// rejoin) without a restart: keep the sign-in usable with a memory session.
		a.memSessions.Store(hashToken(tok), [2]int64{id, exp})
	}
	a.Audit(name, ip, "auth.login", name, "ok", "")
	u, _ := a.GetUser(id)
	return tok, u, nil
}

func randToken() string {
	b := make([]byte, 32)
	rand.Read(b)
	return hex.EncodeToString(b)
}
func hashToken(t string) string { s := sha256.Sum256([]byte(t)); return hex.EncodeToString(s[:]) }

func (a *App) Logout(tok, ip string) {
	if u, err := a.SessionUser(tok); err == nil {
		a.Audit(u.Name, ip, "auth.logout", u.Name, "ok", "")
	}
	a.DB.Exec(`DELETE FROM sessions WHERE token=?`, hashToken(tok))
	a.memSessions.Delete(hashToken(tok))
}

// SessionUser resolves a session token (sliding expiry) or an API token (prefix "hxa_").
func (a *App) SessionUser(tok string) (*User, error) {
	if tok == "" {
		return nil, ErrAuth
	}
	if strings.HasPrefix(tok, "hxa_") {
		var uid int64
		var tid int64
		if err := a.DB.QueryRow(`SELECT id,user_id FROM api_tokens WHERE token_hash=?`, hashToken(tok)).Scan(&tid, &uid); err != nil {
			return nil, ErrAuth
		}
		scope, exp, projs := "full", int64(0), ""
		a.DB.QueryRow(`SELECT scope,expires,projects FROM token_scopes WHERE token_id=?`, tid).Scan(&scope, &exp, &projs)
		if exp > 0 && exp < now() {
			return nil, errors.New("api key expired")
		}
		a.DB.Exec(`UPDATE api_tokens SET last_used=? WHERE token_hash=?`, now(), hashToken(tok))
		u, err := a.GetUser(uid)
		if err != nil || u.Disabled {
			return nil, ErrAuth
		}
		u.TokenScope = scope
		u.TokenProjects = splitList(projs)
		return u, nil
	}
	var uid, exp int64
	inMem := false
	if err := a.DB.QueryRow(`SELECT user_id,expires FROM sessions WHERE token=?`, hashToken(tok)).Scan(&uid, &exp); err != nil {
		// Fall back to in-memory sessions: used while the catalog is a read-only
		// replica, and still valid after this node is promoted (takeover keeps
		// standby sign-ins alive).
		if v, ok := a.memSessions.Load(hashToken(tok)); ok {
			uid, exp = v.([2]int64)[0], v.([2]int64)[1]
			inMem = true
		} else {
			return nil, ErrAuth
		}
	}
	if exp < now() {
		a.DB.Exec(`DELETE FROM sessions WHERE token=?`, hashToken(tok))
		a.memSessions.Delete(hashToken(tok))
		return nil, errors.New("session expired")
	}
	u, err := a.GetUser(uid)
	if err != nil || u.Disabled {
		return nil, ErrAuth
	}
	if inMem {
		a.memSessions.Store(hashToken(tok), [2]int64{uid, now() + int64(a.DB.SettingInt("session_timeout_min"))*60})
	} else {
		a.DB.Exec(`UPDATE sessions SET expires=?, last_seen=? WHERE token=?`, now()+int64(a.DB.SettingInt("session_timeout_min"))*60, now(), hashToken(tok))
	}
	return u, nil
}

func (a *App) ChangePassword(uid int64, old, nw string, requireOld bool) error {
	var hash string
	if err := a.DB.QueryRow(`SELECT pass_hash FROM users WHERE id=?`, uid).Scan(&hash); err != nil {
		return err
	}
	if requireOld && !checkPassword(hash, old) {
		return errors.New("current password is wrong")
	}
	if err := a.CheckPasswordPolicy(nw); err != nil {
		return err
	}
	_, err := a.DB.Exec(`UPDATE users SET pass_hash=?, must_change=?, failed=0, locked_until=0 WHERE id=?`, hashPassword(nw), b2i(!requireOld), uid)
	a.DB.Exec(`DELETE FROM sessions WHERE user_id=?`, uid)
	return err
}

func (a *App) UpdateUser(id int64, role, full, email string, disabled *bool) error {
	if role != "" {
		if !a.validRole(role) {
			return errors.New("bad role")
		}
		u, _ := a.GetUser(id)
		if u != nil && u.Role == "admin" && role != "admin" && a.adminCount() <= 1 {
			return errors.New("cannot demote the last admin")
		}
		a.DB.Exec(`UPDATE users SET role=? WHERE id=?`, role, id)
	}
	if full != "" {
		a.DB.Exec(`UPDATE users SET full_name=? WHERE id=?`, full, id)
	}
	if email != "" {
		a.DB.Exec(`UPDATE users SET email=? WHERE id=?`, email, id)
	}
	if disabled != nil {
		u, _ := a.GetUser(id)
		if *disabled && u != nil && u.Role == "admin" && a.adminCount() <= 1 {
			return errors.New("cannot disable the last admin")
		}
		a.DB.Exec(`UPDATE users SET disabled=? WHERE id=?`, b2i(*disabled), id)
		if *disabled {
			a.DB.Exec(`DELETE FROM sessions WHERE user_id=?`, id)
		}
	}
	return nil
}

func (a *App) adminCount() int {
	var n int
	a.DB.QueryRow(`SELECT count(*) FROM users WHERE role='admin' AND disabled=0`).Scan(&n)
	return n
}

func (a *App) DeleteUser(id int64) error {
	u, err := a.GetUser(id)
	if err != nil {
		return err
	}
	if u.Role == "admin" && a.adminCount() <= 1 {
		return errors.New("cannot delete the last admin")
	}
	a.DB.Exec(`DELETE FROM users WHERE id=?`, id)
	a.DB.Exec(`DELETE FROM sessions WHERE user_id=?`, id)
	a.DB.Exec(`DELETE FROM grants WHERE user_id=?`, id)
	a.DB.Exec(`DELETE FROM api_tokens WHERE user_id=?`, id)
	return nil
}

func (a *App) CreateAPIToken(uid int64, name string) (string, error) {
	return a.CreateScopedToken(uid, name, "full", 0, "")
}

// CreateScopedToken makes an API key limited to a scope (read: GET only; write: files and jobs but
// no administration; full: whatever the owner can do), an optional expiry in days and an optional
// comma-separated project list.
func (a *App) CreateScopedToken(uid int64, name, scope string, days int, projects string) (string, error) {
	if scope == "" {
		scope = "full"
	}
	if scope != "read" && scope != "write" && scope != "full" {
		return "", errors.New("scope must be read, write or full")
	}
	if strings.TrimSpace(name) == "" {
		return "", errors.New("a name is required")
	}
	tok := "hxa_" + randToken()
	res, err := a.DB.Exec(`INSERT INTO api_tokens(user_id,name,token_hash,created) VALUES(?,?,?,?)`, uid, name, hashToken(tok), now())
	if err != nil {
		return "", err
	}
	id, _ := res.LastInsertId()
	var exp int64
	if days > 0 {
		exp = now() + int64(days)*86400
	}
	a.DB.Exec(`INSERT INTO token_scopes(token_id,scope,expires,projects) VALUES(?,?,?,?)`, id, scope, exp, strings.Join(splitList(projects), ","))
	return tok, nil
}

type APIToken struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Created  int64  `json:"created"`
	LastUsed int64  `json:"last_used"`
	Scope    string `json:"scope"`
	Expires  int64  `json:"expires"`
	Projects string `json:"projects"`
}

func (a *App) ListAPITokens(uid int64) []APIToken {
	rows, err := a.DB.Query(`SELECT id,name,created,last_used FROM api_tokens WHERE user_id=?`, uid)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []APIToken
	for rows.Next() {
		var t APIToken
		rows.Scan(&t.ID, &t.Name, &t.Created, &t.LastUsed)
		t.Scope = "full"
		a.DB.QueryRow(`SELECT scope,expires,projects FROM token_scopes WHERE token_id=?`, t.ID).Scan(&t.Scope, &t.Expires, &t.Projects)
		out = append(out, t)
	}
	return out
}

func (a *App) DeleteAPIToken(uid, id int64) {
	a.DB.Exec(`DELETE FROM token_scopes WHERE token_id IN (SELECT id FROM api_tokens WHERE id=? AND user_id=?)`, id, uid)
	a.DB.Exec(`DELETE FROM api_tokens WHERE id=? AND user_id=?`, id, uid)
}

// CanRead reports whether the user may see files of the project.
func (a *App) CanRead(u *User, project string) bool {
	if !tokenProjectOK(u, project) {
		return false
	}
	if a.Has(u, "files.read_all") || a.Has(u, "files.write_all") {
		return true
	}
	if !a.Has(u, "files.read") {
		return false
	}
	var lvl string
	if err := a.DB.QueryRow(`SELECT level FROM grants WHERE user_id=? AND project=?`, u.ID, project).Scan(&lvl); err == nil {
		return true
	}
	return project == u.Name
}

func (a *App) CanWrite(u *User, project string) bool {
	if !tokenProjectOK(u, project) {
		return false
	}
	if a.Has(u, "files.write_all") {
		return true
	}
	if !a.Has(u, "files.write") {
		return false
	}
	var lvl string
	if err := a.DB.QueryRow(`SELECT level FROM grants WHERE user_id=? AND project=?`, u.ID, project).Scan(&lvl); err == nil {
		return lvl == "write"
	}
	return project == u.Name
}

func (a *App) SetGrant(uid int64, project, level string) error {
	if level == "" || level == "none" {
		a.DB.Exec(`DELETE FROM grants WHERE user_id=? AND project=?`, uid, project)
		return nil
	}
	if level != "read" && level != "write" {
		return errors.New("level must be read, write or none")
	}
	_, err := a.DB.Exec(`INSERT INTO grants(user_id,project,level) VALUES(?,?,?) ON CONFLICT(user_id,project) DO UPDATE SET level=excluded.level`, uid, project, level)
	return err
}

type Grant struct {
	Project string `json:"project"`
	Level   string `json:"level"`
}

func (a *App) Grants(uid int64) []Grant {
	rows, err := a.DB.Query(`SELECT project,level FROM grants WHERE user_id=? ORDER BY project`, uid)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []Grant
	for rows.Next() {
		var g Grant
		rows.Scan(&g.Project, &g.Level)
		out = append(out, g)
	}
	return out
}

// PurgeSessions removes expired sessions.
func (a *App) PurgeSessions() {
	a.DB.Exec(`DELETE FROM sessions WHERE expires<?`, now())
	_ = time.Now
}

// tokenProjectOK enforces the project list of a scoped API key.
func tokenProjectOK(u *User, project string) bool {
	if len(u.TokenProjects) == 0 {
		return true
	}
	for _, p := range u.TokenProjects {
		if strings.EqualFold(p, project) {
			return true
		}
	}
	return false
}
