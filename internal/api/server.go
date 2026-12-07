// Package api is the HTTP layer: REST API, OpenAPI document, embedded web UI.
// Every route is declared once in table() with its role and summary; the
// router and the OpenAPI document are both generated from that table so the
// documentation cannot drift from the code.
package api

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"

	"github.com/hexmon/hexarch/internal/core"
)

// Role levels for routes.
const (
	Public  = "public"  // no login
	Any     = "any"     // any logged-in user (admin, standard, auditor)
	Write   = "write"   // admin or standard
	Admin   = "admin"   // admin only
	Auditor = "auditor" // admin or auditor
)

type Route struct {
	Method, Path, Role, Tag, Summary string
	Params                           []string // documented query params
	Body                             string   // documented request body
	H                                func(*Ctx)
}

type Server struct {
	App     *core.App
	Static  fs.FS
	Version string
	routes  []Route
	mux     *http.ServeMux
	uploads sync.Map
}

type Ctx struct {
	S    *Server
	W    http.ResponseWriter
	R    *http.Request
	User *core.User
}

func New(app *core.App, static fs.FS, version string) *Server {
	s := &Server{App: app, Static: static, Version: version}
	s.routes = s.table()
	s.mux = http.NewServeMux()
	for _, rt := range s.routes {
		rt := rt
		s.mux.HandleFunc(rt.Method+" "+rt.Path, func(w http.ResponseWriter, r *http.Request) { s.serve(rt, w, r) })
	}
	s.mux.HandleFunc("GET /api/openapi.json", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, s.OpenAPI()) })
	s.mux.HandleFunc("GET /api/docs", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		io.WriteString(w, docsHTML)
	})
	s.mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) { jerr(w, 404, "no such API route") })
	if static != nil {
		fsrv := http.FileServer(http.FS(static))
		s.mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			p := strings.TrimPrefix(r.URL.Path, "/")
			if p != "" {
				if _, err := fs.Stat(static, p); err != nil {
					r.URL.Path = "/" // SPA fallback
				}
			}
			w.Header().Set("Cache-Control", "no-cache")
			fsrv.ServeHTTP(w, r)
		})
	}
	return s
}

func (s *Server) Handler() http.Handler { return secure(s.mux) }

func secure(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data: blob:; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'")
		if r.TLS != nil {
			w.Header().Set("Strict-Transport-Security", "max-age=31536000")
		}
		h.ServeHTTP(w, r)
	})
}

func (s *Server) serve(rt Route, w http.ResponseWriter, r *http.Request) {
	c := &Ctx{S: s, W: w, R: r}
	defer func() {
		if e := recover(); e != nil {
			s.App.Log.Printf("panic in %s %s: %v", r.Method, r.URL.Path, e)
			jerr(w, 500, "internal error")
		}
	}()
	if strings.HasSuffix(rt.Path, "/metrics") {
		// Prometheus scrape token from the environment: read-only access to this one route
		if t := os.Getenv("HEXARCH_METRICS_TOKEN"); len(t) >= 16 && subtle.ConstantTimeCompare([]byte(bearer(r)), []byte(t)) == 1 {
			rt.H(c)
			return
		}
	}
	if rt.Role != Public {
		tok := bearer(r)
		cookie := false
		if tok == "" {
			if ck, err := r.Cookie("hx_session"); err == nil {
				tok, cookie = ck.Value, true
			}
		}
		u, err := s.App.SessionUser(tok)
		if err != nil {
			jerr(w, 401, "not signed in")
			return
		}
		// CSRF: cookie-authenticated mutations must carry the custom header.
		if cookie && r.Method != "GET" && r.Method != "HEAD" && r.Header.Get("X-HexArch") == "" {
			jerr(w, 403, "missing X-HexArch header")
			return
		}
		c.User = u
		p := r.URL.Path
		if u.MustChange && !strings.HasSuffix(p, "/me/password") && !strings.HasSuffix(p, "/auth/logout") && !strings.HasSuffix(p, "/me") {
			jerr(w, 403, "password change required")
			return
		}
		if u.TokenScope == "read" && r.Method != "GET" && r.Method != "HEAD" {
			jerr(w, 403, "this API key is read-only")
			return
		}
		if (u.TokenScope == "read" || u.TokenScope == "write") && rt.Role == Admin {
			jerr(w, 403, "this API key cannot use administration routes")
			return
		}
		if need := permFor(rt); need != "" && !s.App.Has(u, need) {
			jerr(w, 403, "permission required: "+need)
			return
		}
	}
	rt.H(c)
}

func bearer(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if strings.HasPrefix(h, "Bearer ") {
		return strings.TrimPrefix(h, "Bearer ")
	}
	return ""
}

func (c *Ctx) ip() string {
	h, _, err := net.SplitHostPort(c.R.RemoteAddr)
	if err != nil {
		return c.R.RemoteAddr
	}
	return h
}
func (c *Ctx) uname() string {
	if c.User == nil {
		return ""
	}
	return c.User.Name
}
func (c *Ctx) q(k string) string { return c.R.URL.Query().Get(k) }
func (c *Ctx) qi(k string, def int) int {
	if n, err := strconv.Atoi(c.q(k)); err == nil {
		return n
	}
	return def
}
func (c *Ctx) in(v any) bool {
	dec := json.NewDecoder(io.LimitReader(c.R.Body, 8<<20))
	if err := dec.Decode(v); err != nil && !errors.Is(err, io.EOF) {
		jerr(c.W, 400, "invalid JSON body: "+err.Error())
		return false
	}
	return true
}
func (c *Ctx) ok(v any)                 { writeJSON(c.W, 200, v) }
func (c *Ctx) fail(code int, err error) { jerr(c.W, code, err.Error()) }
func (c *Ctx) bad(err error)            { jerr(c.W, statusFor(err), err.Error()) }
func (c *Ctx) done()                    { writeJSON(c.W, 200, map[string]any{"ok": true}) }
func (c *Ctx) id() string               { return c.R.PathValue("id") }
func (c *Ctx) num() int64 {
	n, _ := strconv.ParseInt(c.id(), 10, 64)
	return n
}

func statusFor(err error) int {
	m := strings.ToLower(err.Error())
	switch {
	case strings.Contains(m, "not found"):
		return 404
	case strings.Contains(m, "no space left"), strings.Contains(m, "not enough space"), strings.Contains(m, "no healthy set"):
		return 507
	case strings.Contains(m, "standby"), strings.Contains(m, "frozen"), strings.Contains(m, "locked"), strings.Contains(m, "no space"), strings.Contains(m, "not enough"):
		return 409
	case strings.Contains(m, "permission"), strings.Contains(m, "not allowed"), strings.Contains(m, "access"):
		return 403
	}
	return 400
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	if v == nil {
		v = map[string]any{}
	}
	json.NewEncoder(w).Encode(v)
}

func jerr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]any{"error": msg, "status": code})
}

// permFor maps a route to the permission it needs. Any-level routes need none.
func permFor(rt Route) string {
	switch rt.Role {
	case Write:
		return "files.write"
	case Auditor:
		if strings.HasPrefix(strings.TrimPrefix(rt.Path, "/api/v1"), "/reports") {
			return "reports.export"
		}
		return "audit.read"
	case Admin:
		p := strings.TrimPrefix(rt.Path, "/api/v1")
		switch {
		case strings.HasPrefix(p, "/users"):
			return "users.manage"
		case strings.HasPrefix(p, "/roles"), strings.HasPrefix(p, "/permissions"):
			return "roles.manage"
		case strings.HasPrefix(p, "/disks"), strings.HasPrefix(p, "/sets"), strings.HasPrefix(p, "/enclosure"), strings.HasPrefix(p, "/jobs"), strings.HasPrefix(p, "/array"), strings.HasPrefix(p, "/scrub"), strings.HasPrefix(p, "/storage"):
			return "storage.manage"
		case strings.HasPrefix(p, "/ha"):
			return "ha.manage"
		case strings.HasPrefix(p, "/keys"), strings.HasPrefix(p, "/bitlocker"):
			return "keys.manage"
		case strings.HasPrefix(p, "/files"), strings.HasPrefix(p, "/trash"), strings.HasPrefix(p, "/delete-requests"):
			return "files.delete"
		}
		return "config.manage"
	}
	return ""
}
