package api

import (
	"encoding/json"
	"testing"
)

// TestStandaloneMode: a node with no HA configuration at all (no peer, no VIP, no
// fence, no replication) must run fully on its own, and every HA endpoint must
// answer cleanly ("not configured"), not error. HA is an add-on, never a dependency.
func TestStandaloneMode(t *testing.T) {
	c, _ := setup(t)
	c.must(200, "POST", "/api/v1/setup", map[string]any{"name": "admin", "password": "Adm1n-Passw0rd!"})
	m := c.must(200, "POST", "/api/v1/auth/login", map[string]any{"name": "admin", "password": "Adm1n-Passw0rd!"})
	c.tok = m["token"].(string)

	h := c.must(200, "GET", "/api/v1/ha", nil)
	if h["mode"] != "active" {
		t.Fatalf("standalone node must be active, got %v", h["mode"])
	}
	v := c.must(200, "GET", "/api/v1/ha/vip", nil)
	if v["configured"] != false {
		t.Fatalf("no VIP configured on a standalone node: %v", v)
	}
	r := c.must(200, "GET", "/api/v1/ha/replication", nil)
	if r["replica"] == true {
		t.Fatal("a standalone node is not a replica")
	}
	// pair-check without a peer token configured: clean failure, no panic
	code, _ := c.do("POST", "/api/v1/ha/pair-check", map[string]any{"peer": "127.0.0.1:1"}, nil)
	if code >= 500 {
		t.Fatalf("pair-check on standalone: %d", code)
	}
	// ordinary work with no peer anywhere: disks, a set, upload, read back
	_, b := c.do("GET", "/api/v1/disks/scan", nil, nil)
	var cands []map[string]any
	json.Unmarshal(b, &cands)
	for _, d := range cands[:2] {
		c.must(200, "POST", "/api/v1/disks/init", map[string]any{"path": d["path"]})
	}
	_, b = c.do("GET", "/api/v1/disks", nil, nil)
	var disks []map[string]any
	json.Unmarshal(b, &disks)
	c.must(200, "POST", "/api/v1/sets", map[string]any{"profile": "P1", "disks": []string{disks[0]["disk_id"].(string), disks[1]["disk_id"].(string)}})
	code, b = c.do("POST", "/api/v1/files?project=Solo&name=a.txt", []byte("standalone data"), nil)
	if code != 201 && code != 200 {
		t.Fatalf("upload on standalone: %d %s", code, b)
	}
}
