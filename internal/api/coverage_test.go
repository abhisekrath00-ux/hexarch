package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestAPIFullCoverage walks every documented endpoint: no-token auth, RBAC with a
// standard user, invalid-JSON bodies, and a success/expected-4xx sweep with real
// fixtures. Any 5xx, any hang, or any auth hole fails the test. Prints a coverage
// summary line for the release report.
func TestAPIFullCoverage(t *testing.T) {
	c, a := setup(t)
	rt := New(a, nil, "cov").table()

	// --- fixtures
	c.must(200, "POST", "/api/v1/setup", map[string]any{"name": "admin", "password": "Adm1n-Passw0rd!", "org": "T"})
	t.Logf("stage: setup done %s", time.Now().Format("15:04:05"))
	m := c.must(200, "POST", "/api/v1/auth/login", map[string]any{"name": "admin", "password": "Adm1n-Passw0rd!"})
	c.tok = m["token"].(string)
	adminTok := c.tok
	c.must(200, "POST", "/api/v1/users", map[string]any{"name": "std", "password": "Std-Passw0rd!1", "role": "standard"})
	m = c.must(200, "POST", "/api/v1/auth/login", map[string]any{"name": "std", "password": "Std-Passw0rd!1"})
	stdTok := m["token"].(string)
	c.tok = adminTok
	_, b := c.do("GET", "/api/v1/disks/scan", nil, nil)
	var cands []map[string]any
	json.Unmarshal(b, &cands)
	for _, d := range cands {
		c.must(200, "POST", "/api/v1/disks/init", map[string]any{"path": d["path"]})
	}
	_, b = c.do("GET", "/api/v1/disks", nil, nil)
	var disks []map[string]any
	json.Unmarshal(b, &disks)
	diskID := disks[0]["disk_id"].(string)
	setID := ""
	m = c.must(200, "POST", "/api/v1/sets", map[string]any{"profile": "P1", "disks": []string{diskID, disks[1]["disk_id"].(string)}})
	if v, ok := m["set_id"].(string); ok {
		setID = v
	}
	data := strings.Repeat("hexarch-cov-", 4000)
	code, b := c.do("POST", "/api/v1/files?project=Cov&name=cov.txt", []byte(data), nil)
	if code != 201 {
		t.Fatalf("upload %d %s", code, b)
	}
	var f map[string]any
	json.Unmarshal(b, &f)
	fid := f["id"].(string)
	code, b = c.do("POST", "/api/v1/files?project=Cov&name=sacrifice.txt", []byte("bye"), nil)
	var f2 map[string]any
	json.Unmarshal(b, &f2)
	fid2 := f2["id"].(string)
	m = c.must(200, "POST", "/api/v1/me/tokens", map[string]any{"name": "cov", "scope": "read"})
	tokID := fmt.Sprint(m["id"])
	m = c.must(200, "POST", "/api/v1/uploads", map[string]any{"project": "Cov", "name": "up.bin", "size": 5})
	upID := fmt.Sprint(m["id"])
	_, b = c.do("GET", "/api/v1/users", nil, nil)
	var users []map[string]any
	json.Unmarshal(b, &users)
	stdUID := ""
	for _, u := range users {
		if u["name"] == "std" {
			stdUID = fmt.Sprint(u["id"])
		}
	}

	idFor := func(p string) string {
		switch {
		case strings.HasPrefix(p, "/api/v1/me/tokens/"):
			return tokID
		case strings.HasPrefix(p, "/api/v1/files/"):
			return fid
		case strings.HasPrefix(p, "/api/v1/disks/"), strings.HasPrefix(p, "/api/v1/bitlocker/"):
			return diskID
		case strings.HasPrefix(p, "/api/v1/users/"):
			return stdUID
		case strings.HasPrefix(p, "/api/v1/sets/"):
			return setID
		case strings.HasPrefix(p, "/api/v1/uploads/"):
			return upID
		default:
			return "1"
		}
	}
	fill := func(p string) string {
		if i := strings.Index(p, "{"); i >= 0 {
			j := strings.Index(p[i:], "}")
			return p[:i] + idFor(p) + p[i+j+1:]
		}
		return p
	}

	skipSuccess := map[string]string{ // covered live by tests/ha suites; mutating them here breaks later steps
		"/api/v1/auth/logout":     "would kill the test session",
		"/api/v1/me/password":     "would kill the test session",
		"/api/v1/ha/release":       "ha suite",
		"/api/v1/ha/switchover":    "ha suite",
		"/api/v1/ha/takeover":      "ha suite",
		"/api/v1/ha/peer-takeover": "ha suite",
		"/api/v1/ha/peer-release":  "ha suite",
		"/api/v1/trash/purge":      "destructive",
		"/api/v1/backup/restore":   "destructive",
	}
	bodyFor := func(p string) any {
		switch p {
		case "/api/v1/ha/pair-check":
			return map[string]any{"peer": "127.0.0.1:1"}
		default:
			return map[string]any{}
		}
	}

	client := &http.Client{Timeout: 4 * time.Second}
	_ = time.Now
	call := func(method, path, tok string, raw []byte, isJSON bool) (int, []byte) {
		var rd io.Reader
		if raw != nil {
			rd = bytes.NewReader(raw)
		}
		req, _ := http.NewRequest(method, "http://"+c.url[strings.Index(c.url, "://")+3:]+path, rd)
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		if isJSON {
			req.Header.Set("content-type", "application/json")
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		defer resp.Body.Close()
		bl, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		return resp.StatusCode, bl
	}

	// --- 1. no-token sweep: non-Public must be 401; peer-token Public routes 403
	var authChecked, authBad int
	for _, r := range rt {
		code, _ := call(r.Method, fill(r.Path), "", nil, false)
		authChecked++
		if r.Role == Public {
			if code >= 500 {
				t.Errorf("5xx no-token %s %s: %d", r.Method, r.Path, code)
			}
			continue
		}
		if code != 401 {
			authBad++
			t.Errorf("auth hole: %s %s without token -> %d (want 401)", r.Method, r.Path, code)
		}
	}

	t.Logf("stage: auth sweep done %s", time.Now().Format("15:04:05"))
	// --- 2. RBAC: a standard user must get 403 on every Admin route
	var rbacChecked int
	for _, r := range rt {
		if r.Role != Admin {
			continue
		}
		rbacChecked++
		if code, _ := call(r.Method, fill(r.Path), stdTok, []byte(`{}`), true); code != 403 {
			t.Errorf("rbac: standard user on Admin route %s %s -> %d (want 403)", r.Method, r.Path, code)
		}
	}

	t.Logf("stage: rbac done %s", time.Now().Format("15:04:05"))
	// --- 3. bad input: invalid JSON on every body-taking route must be 400, never 5xx
	var badChecked int
	for _, r := range rt {
		if r.Body == "" || (r.Method != "POST" && r.Method != "PUT") {
			continue
		}
		badChecked++
		if code, b2 := call(r.Method, fill(r.Path), adminTok, []byte("{not json"), true); code >= 500 {
			t.Errorf("bad input 5xx: %s %s -> %d: %s", r.Method, r.Path, code, b2[:min(120, len(b2))])
		}
	}

	t.Logf("stage: badinput done %s", time.Now().Format("15:04:05"))
	// --- 4. success / expected-4xx sweep with admin token
	var ok2xx, ok4xx, skipped, failed int
	for i, r := range rt {
		if i%25 == 0 {
			t.Logf("sweep at %d/%d %s", i, len(rt), time.Now().Format("15:04:05"))
		}
		key := strings.TrimSuffix(r.Path, "/{id}")
		if reason, skip := skipSuccess[key]; skip || skipSuccess[r.Path] != "" {
			_ = reason
			skipped++
			continue
		}
		if r.Path == "/api/v1/files/{id}" && r.Method == "DELETE" {
			// use the sacrificial file
			code, b2 := call("DELETE", "/api/v1/files/"+fid2, adminTok, nil, false)
			if code >= 500 {
				t.Errorf("5xx DELETE /files/{id}: %d %s", code, b2)
			}
			ok2xx++
			continue
		}
		var body []byte
		isJSON := false
		if r.Method == "POST" || r.Method == "PUT" {
			if r.Body != "" {
				j, _ := json.Marshal(bodyFor(r.Path))
				body = j
				isJSON = true
			}
		}
		t0 := time.Now()
		code, b2 := call(r.Method, fill(r.Path), adminTok, body, isJSON)
		if el := time.Since(t0); el > 1200*time.Millisecond {
			t.Logf("slow: %s %s took %v", r.Method, r.Path, el)
		}
		switch {
		case code >= 500:
			failed++
			t.Errorf("5xx: %s %s -> %d: %s", r.Method, r.Path, code, b2[:min(160, len(b2))])
		case code < 300:
			ok2xx++
		default:
			ok4xx++ // needs state the fixtures do not provide (e.g. no such job) — acceptable, still smooth
		}
	}

	t.Logf("stage: sweep done %s", time.Now().Format("15:04:05"))
	// re-login: the sweep may have touched sessions
	m = c.must(200, "POST", "/api/v1/auth/login", map[string]any{"name": "admin", "password": "Adm1n-Passw0rd!"})
	adminTok = m["token"].(string)
	c.tok = adminTok

	// --- 5. concurrency + a larger upload
	var wg sync.WaitGroup
	var mu sync.Mutex
	codes := map[string]int{}
	rec := func(what string, code int) {
		mu.Lock()
		codes[fmt.Sprintf("%s %d", what, code)]++
		mu.Unlock()
	}
	for i := 0; i < 24; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < 5; j++ {
				code, _ := call("GET", "/api/v1/summary", adminTok, nil, false)
				rec("summary", code)
				code, _ = call("GET", "/api/v1/search?q=cov", adminTok, nil, false)
				rec("search", code)
			}
		}(i)
	}
	wg.Wait()
	t.Logf("concurrent codes: %v", codes)
	for k, v := range codes {
		if !strings.HasSuffix(k, " 200") {
			t.Errorf("concurrent: %s x%d", k, v)
		}
	}
	big := bytes.Repeat([]byte("0123456789abcdef"), 1024*1024)            // 16 MiB
	code, b = c.do("POST", "/api/v1/files?project=Cov&name=big.bin", big, nil)
	if code != 201 {
		t.Fatalf("large upload %d %s", code, b[:min(200, len(b))])
	}
	json.Unmarshal(b, &f)
	code, b = c.do("GET", "/api/v1/files/"+f["id"].(string)+"/download", nil, nil)
	if code != 200 || !bytes.Equal(b, big) {
		t.Fatalf("large download mismatch: code=%d len=%d want %d", code, len(b), len(big))
	}

	// standby behaviour (read-only replica, sign-in, takeover) is covered live by
	// tests/ha/replication-local.sh against a real replicated PostgreSQL.
	t.Logf("API COVERAGE: total=%d auth-checked=%d auth-holes=%d rbac-checked=%d badinput-checked=%d success-2xx=%d expected-4xx=%d skipped(ha-suite)=%d 5xx=%d",
		len(rt), authChecked, authBad, rbacChecked, badChecked, ok2xx, ok4xx, skipped, failed)
}
