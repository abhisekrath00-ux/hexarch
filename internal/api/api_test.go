package api

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hexmon/hexarch/internal/core"
)

type nn struct{}

func (nn) Notify(a core.AlertRec, r bool) {}

type cl struct {
	t   *testing.T
	url string
	tok string
}

func (c *cl) do(method, path string, body any, hdr map[string]string) (int, []byte) {
	var rd io.Reader
	switch b := body.(type) {
	case nil:
	case []byte:
		rd = bytes.NewReader(b)
	default:
		j, _ := json.Marshal(b)
		rd = bytes.NewReader(j)
	}
	req, _ := http.NewRequest(method, c.url+path, rd)
	if c.tok != "" {
		req.Header.Set("Authorization", "Bearer "+c.tok)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}

func (c *cl) must(code int, method, path string, body any) map[string]any {
	c.t.Helper()
	got, b := c.do(method, path, body, nil)
	if got != code {
		c.t.Fatalf("%s %s: want %d got %d: %s", method, path, code, got, b)
	}
	var m map[string]any
	json.Unmarshal(b, &m)
	return m
}

func setup(t *testing.T) (*cl, *core.App) {
	root := t.TempDir()
	cfg := &core.Config{NodeID: "api1", DataDir: filepath.Join(root, "data"), DiskGlobs: []string{filepath.Join(root, "disks", "bay*")}, AllowNonMountpoint: true, HotFolder: filepath.Join(root, "hot")}
	for i := 1; i <= 3; i++ {
		os.MkdirAll(filepath.Join(root, "disks", fmt.Sprintf("bay%02d", i)), 0o755)
	}
	dbURL, dbDone := core.TestDatabase()
	cfg.DatabaseURL = dbURL
	t.Cleanup(dbDone)
	a, err := core.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	a.Notifier = nn{}
	a.Start()
	t.Cleanup(a.Close)
	srv := httptest.NewServer(New(a, nil, "test").Handler())
	t.Cleanup(srv.Close)
	return &cl{t: t, url: srv.URL}, a
}

func TestAPIEndToEnd(t *testing.T) {
	c, capp := setup(t)
	if m := c.must(200, "GET", "/api/v1/setup/status", nil); m["needs_setup"] != true {
		t.Fatal("expected needs_setup")
	}
	c.must(401, "GET", "/api/v1/summary", nil)
	c.must(400, "POST", "/api/v1/setup", map[string]any{"name": "admin", "password": "short"})
	c.must(200, "POST", "/api/v1/setup", map[string]any{"name": "admin", "password": "Adm1n-Passw0rd!", "org": "Test Org"})
	c.must(409, "POST", "/api/v1/setup", map[string]any{"name": "x", "password": "Adm1n-Passw0rd!"})
	c.must(401, "POST", "/api/v1/auth/login", map[string]any{"name": "admin", "password": "wrong"})
	m := c.must(200, "POST", "/api/v1/auth/login", map[string]any{"name": "admin", "password": "Adm1n-Passw0rd!"})
	c.tok = m["token"].(string)

	// disks and sets
	scan := c.must(200, "GET", "/api/v1/disks/scan", nil)
	_ = scan
	_, b := c.do("GET", "/api/v1/disks/scan", nil, nil)
	var cands []map[string]any
	json.Unmarshal(b, &cands)
	if len(cands) != 3 {
		t.Fatalf("scan: %s", b)
	}
	for _, d := range cands {
		c.must(200, "POST", "/api/v1/disks/init", map[string]any{"path": d["path"]})
	}
	_, b = c.do("GET", "/api/v1/disks", nil, nil)
	var disks []map[string]any
	json.Unmarshal(b, &disks)
	ids := []string{disks[0]["disk_id"].(string), disks[1]["disk_id"].(string)}
	c.must(200, "POST", "/api/v1/sets", map[string]any{"profile": "P1", "disks": ids})
	c.must(200, "POST", "/api/v1/disks/"+disks[2]["disk_id"].(string)+"/spare", map[string]any{"spare": true})

	// upload raw, download, range, search
	data := strings.Repeat("hexarch-data-", 5000)
	code, b := c.do("POST", "/api/v1/files?project=Proj&name=hello.txt&tags=a,b", []byte(data), nil)
	if code != 201 {
		t.Fatalf("upload %d %s", code, b)
	}
	var f map[string]any
	json.Unmarshal(b, &f)
	id := f["id"].(string)
	code, b = c.do("GET", "/api/v1/files/"+id+"/download", nil, nil)
	if code != 200 || string(b) != data {
		t.Fatalf("download mismatch %d", code)
	}
	code, b = c.do("GET", "/api/v1/files/"+id+"/download", nil, map[string]string{"Range": "bytes=0-12"})
	if code != 206 || string(b) != "hexarch-data-" {
		t.Fatalf("range %d %q", code, b)
	}
	code, b = c.do("GET", "/api/v1/files/"+id+"/download", nil, map[string]string{"Range": "bytes=-13"})
	if code != 206 || string(b) != "hexarch-data-" {
		t.Fatalf("suffix range %d %q", code, b)
	}
	code, b = c.do("GET", "/api/v1/files/"+id+"/download", nil, map[string]string{"Range": "bytes=100000-"})
	if code != 416 {
		t.Fatalf("range past end must be 416, got %d", code)
	}
	code, b = c.do("POST", "/api/v1/download-zip", map[string]any{"ids": []string{id}}, nil)
	zr, zerr := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if code != 200 || zerr != nil || len(zr.File) != 1 {
		t.Fatalf("zip %d %v", code, zerr)
	}
	zf, _ := zr.File[0].Open()
	zb, _ := io.ReadAll(zf)
	if string(zb) != data {
		t.Fatal("zip content mismatch")
	}
	s := c.must(200, "GET", "/api/v1/search?q=hello", nil)
	if n, _ := s["total"].(float64); n != 1 {
		t.Fatalf("search %+v", s)
	}
	// resumable upload with a resume after "interruption"
	up := c.must(200, "POST", "/api/v1/uploads", map[string]any{"project": "Proj", "name": "big.bin", "size": 10})
	uid := up["upload_id"].(string)
	c.do("PUT", "/api/v1/uploads/"+uid, []byte("01234"), map[string]string{"X-Offset": "0"})
	code, _ = c.do("PUT", "/api/v1/uploads/"+uid, []byte("zzzzz"), map[string]string{"X-Offset": "0"})
	if code != 409 {
		t.Fatalf("offset check %d", code)
	}
	st := c.must(200, "GET", "/api/v1/uploads/"+uid, nil)
	if st["received"].(float64) != 5 {
		t.Fatal("resume offset")
	}
	c.do("PUT", "/api/v1/uploads/"+uid, []byte("56789"), map[string]string{"X-Offset": "5"})
	code, b = c.do("POST", "/api/v1/uploads/"+uid+"/complete", nil, nil)
	if code != 201 {
		t.Fatalf("complete %d %s", code, b)
	}
	// v1.4: no size cap. A declared 1 TB file that cannot fit is refused up front with 507 and
	// writes nothing; chunk state survives a server restart; a chunk past the declared size is refused.
	code, b = c.do("POST", "/api/v1/uploads", map[string]any{"project": "Proj", "name": "huge.bin", "size": int64(1) << 40}, nil)
	if code != 507 || !strings.Contains(string(b), "not enough space") {
		t.Fatalf("1 TB declared on a tiny set: %d %s", code, b)
	}
	up2 := c.must(200, "POST", "/api/v1/uploads", map[string]any{"project": "Proj", "name": "r.bin", "size": 10})
	u2 := up2["upload_id"].(string)
	c.do("PUT", "/api/v1/uploads/"+u2, []byte("01234"), map[string]string{"X-Offset": "0"})
	srv2 := httptest.NewServer(New(capp, nil, "test").Handler()) // "restart": a new server, empty memory
	defer srv2.Close()
	old := c.url
	c.url = srv2.URL
	st = c.must(200, "GET", "/api/v1/uploads/"+u2, nil)
	if st["received"].(float64) != 5 {
		t.Fatalf("resume after restart: %+v", st)
	}
	code, _ = c.do("PUT", "/api/v1/uploads/"+u2, []byte("56789ABC"), map[string]string{"X-Offset": "5"})
	if code != 413 {
		t.Fatalf("chunk past declared size: %d", code)
	}
	c.do("PUT", "/api/v1/uploads/"+u2, []byte("56789"), map[string]string{"X-Offset": "5"})
	code, b = c.do("POST", "/api/v1/uploads/"+u2+"/complete", nil, nil)
	if code != 201 {
		t.Fatalf("complete after restart %d %s", code, b)
	}
	c.url = old
	c.must(404, "GET", "/api/v1/uploads/up-123456789", nil)
	c.must(404, "GET", "/api/v1/uploads/..%2f..%2fetc", nil)
	// trash and restore
	c.must(409, "DELETE", "/api/v1/files/"+id, nil) // direct delete is gone
	c.must(200, "PUT", "/api/v1/files/"+id+"/tags", map[string]any{"tags": []string{"x"}})

	// RBAC: standard user without grant can't see project; auditor can't write
	c.must(200, "POST", "/api/v1/users", map[string]any{"name": "bob", "password": "Bob-Passw0rd!1", "role": "standard"})
	c.must(200, "POST", "/api/v1/users", map[string]any{"name": "aud", "password": "Aud-Passw0rd!1", "role": "auditor"})
	admin := c.tok
	login := func(n, p string) *cl {
		m := c.must(200, "POST", "/api/v1/auth/login", map[string]any{"name": n, "password": p})
		return &cl{t: t, url: c.url, tok: m["token"].(string)}
	}
	bob := login("bob", "Bob-Passw0rd!1")
	bob.must(403, "GET", "/api/v1/summary", nil) // must change password
	bob.must(200, "POST", "/api/v1/me/password", map[string]any{"old": "Bob-Passw0rd!1", "new": "Bob-N3w-Passw0rd!"})
	bob.must(401, "GET", "/api/v1/summary", nil) // password change ends old sessions
	bob = login("bob", "Bob-N3w-Passw0rd!")
	bob.must(403, "GET", "/api/v1/files/"+id, nil)
	bob.must(403, "GET", "/api/v1/users", nil)
	bob.must(403, "PUT", "/api/v1/settings", map[string]any{})
	_ = admin
	aud := login("aud", "Aud-Passw0rd!1")
	aud.must(200, "POST", "/api/v1/me/password", map[string]any{"old": "Aud-Passw0rd!1", "new": "Aud-N3w-Passw0rd!"})
	aud = login("aud", "Aud-N3w-Passw0rd!")
	aud.must(403, "POST", "/api/v1/files?project=Proj&name=n.txt", []byte("x"))
	aud.must(200, "GET", "/api/v1/audit/verify", nil)
	// grant read to bob
	_, b = c.do("GET", "/api/v1/users", nil, nil)
	var us []map[string]any
	json.Unmarshal(b, &us)
	for _, u := range us {
		if u["name"] == "bob" {
			c.must(200, "PUT", fmt.Sprintf("/api/v1/users/%.0f/grants", u["id"]), map[string]any{"project": "Proj", "level": "read"})
		}
	}
	bob.must(200, "GET", "/api/v1/files/"+id, nil)
	bob.must(403, "POST", "/api/v1/files/"+id+"/delete-request", map[string]any{"reason": "read-only user tries"})

	// API token
	tk := c.must(200, "POST", "/api/v1/me/tokens", map[string]any{"name": "ci"})["token"].(string)
	if !strings.HasPrefix(tk, "hxa_") {
		t.Fatal("token prefix")
	}
	(&cl{t: t, url: c.url, tok: tk}).must(200, "GET", "/api/v1/summary", nil)

	// summary, openapi, docs, ha
	sum := c.must(200, "GET", "/api/v1/summary", nil)
	if sum["files"].(float64) < 2 {
		t.Fatalf("summary %v", sum["files"])
	}
	oa := c.must(200, "GET", "/api/openapi.json", nil)
	if len(oa["paths"].(map[string]any)) < 50 {
		t.Fatal("openapi too small")
	}
	code, b = c.do("GET", "/api/docs", nil, nil)
	if code != 200 || !strings.Contains(string(b), "HexArch API") {
		t.Fatal("docs")
	}
	c.must(200, "POST", "/api/v1/ha/backup", nil)
	c.must(200, "POST", "/api/v1/ha/takeover", map[string]any{}) // own disks: idempotent
}

func TestHotFolder(t *testing.T) {
	c, a := setup(t)
	c.must(200, "POST", "/api/v1/setup", map[string]any{"name": "admin", "password": "Adm1n-Passw0rd!"})
	for _, d := range a.ScanCandidates() {
		a.InitializeDisk(core.InitDiskReq{Path: d.Path}, "admin")
	}
	ds := a.ListDisks(false)
	a.CreateSet("P1", []string{ds[0].DiskID, ds[1].DiskID}, "", "admin")
	os.MkdirAll(filepath.Join(a.Cfg.HotFolder, "Survey"), 0o755)
	os.WriteFile(filepath.Join(a.Cfg.HotFolder, "Survey", "scan1.txt"), []byte("scan data"), 0o644)
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		var n int
		a.DB.QueryRow(`SELECT count(*) FROM files WHERE project='Survey'`).Scan(&n)
		if n == 1 {
			if _, err := os.Stat(filepath.Join(a.Cfg.HotFolder, "Survey", "scan1.txt")); err == nil {
				t.Fatal("source not moved to .done")
			}
			return
		}
		time.Sleep(500 * time.Millisecond)
	}
	t.Fatal("hot folder did not ingest")
}

func setupApp(t *testing.T) *core.App {
	_, a := setup(t)
	return a
}
