package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func login(t *testing.T, c *cl, name, pw string) *cl {
	t.Helper()
	m := c.must(200, "POST", "/api/v1/auth/login", map[string]any{"name": name, "password": pw})
	return &cl{t: t, url: c.url, tok: m["token"].(string)}
}

func TestRBACAndUsers(t *testing.T) {
	c, _ := setup(t)
	const pw = "Adm1n-Passw0rd!"
	c.must(200, "POST", "/api/v1/setup", map[string]any{"name": "admin", "password": pw})
	adm := login(t, c, "admin", pw)

	// one admin plus eleven more users: the RFP asks for 10 or more
	for i := 1; i <= 11; i++ {
		adm.must(200, "POST", "/api/v1/users", map[string]any{"name": fmt.Sprintf("user%02d", i), "password": "Temp-Passw0rd!1", "role": "standard"})
	}
	_, b := adm.do("GET", "/api/v1/users", nil, nil)
	var us []map[string]any
	json.Unmarshal(b, &us)
	if len(us) != 12 {
		t.Fatalf("want 12 users, got %d", len(us))
	}

	// custom role
	adm.must(400, "POST", "/api/v1/roles", map[string]any{"name": "Bad Name", "permissions": []string{"files.read"}})
	adm.must(400, "POST", "/api/v1/roles", map[string]any{"name": "ops", "permissions": []string{"nonsense"}})
	adm.must(400, "POST", "/api/v1/roles", map[string]any{"name": "admin", "permissions": []string{"files.read"}})
	adm.must(200, "POST", "/api/v1/roles", map[string]any{"name": "ops", "description": "storage operator", "permissions": []string{"files.read_all", "storage.manage", "audit.read"}})
	adm.must(200, "POST", "/api/v1/users", map[string]any{"name": "opsuser", "password": "Temp-Passw0rd!1", "role": "ops"})
	adm.must(400, "POST", "/api/v1/users", map[string]any{"name": "ghost", "password": "Temp-Passw0rd!1", "role": "nope"})
	adm.must(400, "DELETE", "/api/v1/roles/ops", nil) // in use
	adm.must(400, "DELETE", "/api/v1/roles/standard", nil)

	// users must change their temporary password first
	std := login(t, c, "user01", "Temp-Passw0rd!1")
	std.must(403, "GET", "/api/v1/disks", nil)
	std.must(200, "POST", "/api/v1/me/password", map[string]any{"old": "Temp-Passw0rd!1", "new": "User-Passw0rd!2"})
	ops := login(t, c, "opsuser", "Temp-Passw0rd!1")
	ops.must(200, "POST", "/api/v1/me/password", map[string]any{"old": "Temp-Passw0rd!1", "new": "Ops-Passw0rd!2"})

	std = login(t, c, "user01", "User-Passw0rd!2")
	ops = login(t, c, "opsuser", "Ops-Passw0rd!2")
	// enforcement
	std.must(200, "GET", "/api/v1/me", nil)
	std.must(403, "GET", "/api/v1/users", nil)
	std.must(403, "GET", "/api/v1/audit", nil)
	std.must(403, "POST", "/api/v1/roles", map[string]any{"name": "x1", "permissions": []string{}})
	ops.must(200, "GET", "/api/v1/audit", nil)
	if code, b := ops.do("POST", "/api/v1/disks/init", map[string]any{"path": "/nonexistent"}, nil); code == 403 && strings.Contains(string(b), "permission required") {
		t.Fatal("storage.manage should reach disks/init")
	}
	ops.must(403, "GET", "/api/v1/users", nil)
	ops.must(403, "POST", "/api/v1/roles", map[string]any{"name": "x2", "permissions": []string{}})
	ops.must(403, "POST", "/api/v1/ha/backup", nil)
	if code, _ := ops.do("POST", "/api/v1/files?project=P&name=a.txt", []byte("x"), nil); code != 403 {
		t.Fatalf("ops has no files.write, got %d", code)
	}
	m := ops.must(200, "GET", "/api/v1/me", nil)
	perms, _ := m["permissions"].([]any)
	if len(perms) != 3 {
		t.Fatalf("perms %v", perms)
	}

	// role edit takes effect without a new login
	adm.must(200, "POST", "/api/v1/roles", map[string]any{"name": "ops", "permissions": []string{"audit.read"}})
	ops.must(403, "POST", "/api/v1/disks/init", map[string]any{"path": "/nonexistent"})
	ops.must(200, "GET", "/api/v1/audit", nil)

	// force logout, lockout, unlock, login history
	_, b = adm.do("GET", "/api/v1/users", nil, nil)
	json.Unmarshal(b, &us)
	var uid string
	for _, u := range us {
		if u["name"] == "user02" {
			uid = fmt.Sprint(int(u["id"].(float64)))
		}
	}
	u2 := login(t, c, "user02", "Temp-Passw0rd!1")
	if _, b := adm.do("GET", "/api/v1/users/"+uid+"/sessions", nil, nil); !strings.Contains(string(b), "created") {
		t.Fatalf("sessions: %s", b)
	}
	adm.must(200, "DELETE", "/api/v1/users/"+uid+"/sessions", nil)
	u2.must(401, "GET", "/api/v1/me", nil)
	for i := 0; i < 12; i++ {
		c.do("POST", "/api/v1/auth/login", map[string]any{"name": "user02", "password": "wrong"}, nil)
	}
	c.must(401, "POST", "/api/v1/auth/login", map[string]any{"name": "user02", "password": "Temp-Passw0rd!1"}) // locked, generic or locked message
	adm.must(200, "POST", "/api/v1/users/"+uid+"/unlock", nil)
	login(t, c, "user02", "Temp-Passw0rd!1")
	if code, b := adm.do("GET", "/api/v1/users/"+uid+"/logins", nil, nil); code != 200 || !strings.Contains(string(b), "bad password") || !strings.Contains(string(b), `"ok"`) {
		t.Fatalf("logins %d %s", code, b)
	}

	// last admin is protected, disabled user cannot sign in
	adm.must(400, "PUT", "/api/v1/users/1", map[string]any{"role": "standard"})
	adm.must(200, "PUT", "/api/v1/users/"+uid, map[string]any{"disabled": true})
	if code, _ := c.do("POST", "/api/v1/auth/login", map[string]any{"name": "user02", "password": "Temp-Passw0rd!1"}, nil); code == 200 {
		t.Fatal("disabled user signed in")
	}
	_ = http.StatusOK
}
