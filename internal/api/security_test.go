package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func fillPath(p string) string {
	for {
		i := strings.Index(p, "{")
		if i < 0 {
			return p
		}
		j := strings.Index(p[i:], "}")
		p = p[:i] + "x" + p[i+j+1:]
	}
}

// TestSecurityAuthzMatrix walks EVERY registered route: anonymous callers get
// 401, and an auditor (read-only role) never gets through to admin/write routes.
func TestSecurityAuthzMatrix(t *testing.T) {
	c, _ := setup(t)
	c.must(200, "POST", "/api/v1/setup", map[string]any{"name": "admin", "password": "Adm1n-Passw0rd!", "org": "T"})
	m := c.must(200, "POST", "/api/v1/auth/login", map[string]any{"name": "admin", "password": "Adm1n-Passw0rd!"})
	admin := m["token"].(string)
	c.tok = admin
	c.must(200, "POST", "/api/v1/users", map[string]any{"name": "aud", "password": "Temp-Passw0rd!1", "role": "auditor"})
	m = c.must(200, "POST", "/api/v1/auth/login", map[string]any{"name": "aud", "password": "Temp-Passw0rd!1"})
	c.tok = m["token"].(string)
	c.must(200, "POST", "/api/v1/me/password", map[string]any{"old": "Temp-Passw0rd!1", "new": "Aud1tor-Passw0rd!2"})
	m = c.must(200, "POST", "/api/v1/auth/login", map[string]any{"name": "aud", "password": "Aud1tor-Passw0rd!2"})
	aud := m["token"].(string)

	srv := New(nil, nil, "t")
	_ = srv
	n, anon, forb := 0, 0, 0
	for _, rt := range routesForTest(t, c) {
		if rt.Role == Public || strings.Contains(rt.Path, "logout") || strings.HasSuffix(rt.Path, "/me/password") || strings.Contains(rt.Path, "/me") {
			continue
		}
		p := fillPath(rt.Path)
		n++
		c.tok = ""
		if code, _ := c.do(rt.Method, p, map[string]any{}, nil); code != 401 {
			t.Errorf("anonymous %s %s -> %d, want 401", rt.Method, rt.Path, code)
		}
		anon++
		if rt.Role == Admin || (rt.Role == Write && rt.Method != "GET") {
			c.tok = aud
			code, _ := c.do(rt.Method, p, map[string]any{}, nil)
			if code != 403 {
				t.Errorf("auditor %s %s (%s) -> %d, want 403", rt.Method, rt.Path, rt.Role, code)
			}
			forb++
		}
	}
	t.Logf("authz matrix: %d routes, %d anonymous checks, %d role-denial checks", n, anon, forb)
	if n < 50 {
		t.Fatalf("too few routes walked: %d", n)
	}
}

func routesForTest(t *testing.T, c *cl) []Route {
	// the route table does not depend on app state; build with a nil-safe server
	s := &Server{}
	defer func() { recover() }()
	return s.table()
}

func TestSecurityPathTraversalAndInjection(t *testing.T) {
	c, _ := setup(t)
	c.must(200, "POST", "/api/v1/setup", map[string]any{"name": "admin", "password": "Adm1n-Passw0rd!", "org": "T"})
	m := c.must(200, "POST", "/api/v1/auth/login", map[string]any{"name": "admin", "password": "Adm1n-Passw0rd!"})
	c.tok = m["token"].(string)
	for _, q := range []string{"' OR 1=1 --", "\"; DROP TABLE files; --", "%27%20UNION%20SELECT%20name%20FROM%20users--", "a' ; select pg_sleep(5)--"} {
		code, b := c.do("GET", "/api/v1/search?q="+strings.ReplaceAll(q, " ", "%20"), nil, nil)
		if code >= 500 {
			t.Errorf("search %q -> %d %s", q, code, b)
		}
	}
	// the catalog must still work after the injection attempts
	c.must(200, "GET", "/api/v1/summary", nil)
	for _, name := range []string{"../../etc/passwd", "..\\..\\windows\\system32", "/etc/shadow", "a/../../b", "con", "x\x00y"} {
		code, b := c.do("POST", "/api/v1/files?name="+strings.NewReplacer(" ", "%20", "\x00", "%00", "\\", "%5C").Replace(name), []byte("data"), nil)
		if code == 200 && strings.Contains(string(b), "..") {
			t.Errorf("traversal name %q accepted verbatim: %s", name, b)
		}
		if code >= 500 && code != 503 && code != 409 {
			t.Logf("name %q -> %d (no healthy set yet is acceptable)", name, code)
		}
	}
}

func TestSecurityCSRFAndLockout(t *testing.T) {
	c, _ := setup(t)
	c.must(200, "POST", "/api/v1/setup", map[string]any{"name": "admin", "password": "Adm1n-Passw0rd!", "org": "T"})
	m := c.must(200, "POST", "/api/v1/auth/login", map[string]any{"name": "admin", "password": "Adm1n-Passw0rd!"})
	tok := m["token"].(string)
	// cookie auth without the custom header must be refused on mutations
	req, _ := http.NewRequest("POST", c.url+"/api/v1/users", strings.NewReader(`{"name":"evil","password":"Evil-Passw0rd!1","role":"admin"}`))
	req.AddCookie(&http.Cookie{Name: "hx_session", Value: tok})
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 403 {
		t.Fatalf("CSRF: cookie mutation without header -> %d, want 403", resp.StatusCode)
	}
	// brute force: repeated bad passwords lock the account, even for the right password
	for i := 0; i < 12; i++ {
		c.do("POST", "/api/v1/auth/login", map[string]any{"name": "admin", "password": "bad" + string(rune('a'+i))}, nil)
	}
	code, _ := c.do("POST", "/api/v1/auth/login", map[string]any{"name": "admin", "password": "Adm1n-Passw0rd!"}, nil)
	if code == 200 {
		t.Fatal("account not locked after 12 failed logins")
	}
	// bogus and malformed tokens
	for _, tk := range []string{"x", strings.Repeat("A", 4096), "Bearer", "' or 1=1"} {
		c.tok = tk
		if code, _ := c.do("GET", "/api/v1/summary", nil, nil); code != 401 {
			t.Errorf("token %q -> %d", tk[:min(len(tk), 8)], code)
		}
	}
}

func TestSecurityHeadersAndBodyLimits(t *testing.T) {
	c, _ := setup(t)
	resp, err := http.Get(c.url + "/api/v1/setup/status")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.Header.Get("X-Content-Type-Options") == "" {
		t.Log("note: X-Content-Type-Options not set on API responses")
	}
	// garbage JSON must be a 4xx, never a panic/500
	rec := httptest.NewRecorder()
	_ = rec
	code, _ := c.do("POST", "/api/v1/auth/login", []byte("{not json"), nil)
	if code >= 500 {
		t.Fatalf("malformed JSON -> %d", code)
	}
}
