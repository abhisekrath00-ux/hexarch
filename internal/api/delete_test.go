package api

import (
	"fmt"
	"strings"
	"testing"

	"github.com/hexmon/hexarch/internal/core"
)

func TestDeleteWorkflow(t *testing.T) {
	c, a := setup(t)
	c.must(200, "POST", "/api/v1/setup", map[string]any{"name": "admin", "password": "Adm1n-Passw0rd!"})
	login := func(n, p string) *cl {
		m := c.must(200, "POST", "/api/v1/auth/login", map[string]any{"name": n, "password": p})
		return &cl{t: t, url: c.url, tok: m["token"].(string)}
	}
	admin := login("admin", "Adm1n-Passw0rd!")
	d := a.ListDisks(false)
	for _, x := range a.ScanCandidates() {
		a.InitializeDisk(core.InitDiskReq{Path: x.Path}, "admin")
	}
	d = a.ListDisks(false)
	if _, err := a.CreateSet("P1", []string{d[0].DiskID, d[1].DiskID}, "", "admin"); err != nil {
		t.Fatal(err)
	}
	a.CreateUser("bob", "Bob", "Bob-Passw0rd!1", "standard", "", false)
	a.CreateUser("carl", "Carl", "Carl-Passw0rd!1", "standard", "", false)
	bob := login("bob", "Bob-Passw0rd!1")
	carl := login("carl", "Carl-Passw0rd!1")
	f, err := a.Put(core.PutReq{Project: "Proj", Name: "secret.docx", Body: strings.NewReader("data"), User: "admin", Size: -1})
	if err != nil {
		t.Fatal(err)
	}
	uid := 0.0
	for _, u := range a.ListUsers() {
		if u.Name == "bob" {
			uid = float64(u.ID)
		}
	}
	admin.must(200, "PUT", fmt.Sprintf("/api/v1/users/%.0f/grants", uid), map[string]any{"project": "Proj", "level": "write"})
	base := "/api/v1/files/" + f.ID
	// the old direct delete is closed for everyone, including super admin
	admin.must(409, "DELETE", base, nil)
	// step 1
	carl.must(403, "POST", base+"/delete-request", map[string]any{"reason": "no access at all to this"})
	bob.must(400, "POST", base+"/delete-request", map[string]any{"reason": "short"})
	r := bob.must(200, "POST", base+"/delete-request", map[string]any{"reason": "duplicate of an earlier upload"})
	rid := fmt.Sprintf("%.0f", r["id"].(float64))
	bob.must(400, "POST", base+"/delete-request", map[string]any{"reason": "asking again for the same file"}) // already open
	// a normal user cannot approve or execute
	bob.must(403, "POST", "/api/v1/delete-requests/"+rid+"/approve", map[string]any{"password": "Bob-Passw0rd!1", "note": "me"})
	bob.must(403, "POST", "/api/v1/delete-requests/"+rid+"/execute", map[string]any{"password": "x", "confirm": "x"})
	// cannot execute before approval
	admin.must(400, "POST", "/api/v1/delete-requests/"+rid+"/execute", map[string]any{"password": "Adm1n-Passw0rd!", "confirm": "DELETE secret.docx"})
	// step 2: needs a note and the right password
	admin.must(400, "POST", "/api/v1/delete-requests/"+rid+"/approve", map[string]any{"password": "Adm1n-Passw0rd!", "note": ""})
	admin.must(400, "POST", "/api/v1/delete-requests/"+rid+"/approve", map[string]any{"password": "wrong", "note": "ok"})
	if m := admin.must(200, "POST", "/api/v1/delete-requests/"+rid+"/approve", map[string]any{"password": "Adm1n-Passw0rd!", "note": "checked with the owner"}); m["state"] != "approved" {
		t.Fatalf("state %v", m["state"])
	}
	// step 3: wrong phrase, wrong password, then right
	admin.must(400, "POST", "/api/v1/delete-requests/"+rid+"/execute", map[string]any{"password": "Adm1n-Passw0rd!", "confirm": "delete it"})
	admin.must(400, "POST", "/api/v1/delete-requests/"+rid+"/execute", map[string]any{"password": "nope", "confirm": "DELETE secret.docx"})
	if g, _ := a.GetFile(f.ID); g.Deleted {
		t.Fatal("deleted before the last step")
	}
	if m := admin.must(200, "POST", "/api/v1/delete-requests/"+rid+"/execute", map[string]any{"password": "Adm1n-Passw0rd!", "confirm": "DELETE secret.docx"}); m["state"] != "executed" {
		t.Fatalf("state %v", m["state"])
	}
	if g, _ := a.GetFile(f.ID); !g.Deleted {
		t.Fatal("file should be in the recycle bin")
	}
	// restore still works from the bin; then purge is gated
	admin.must(200, "POST", base+"/restore", nil)
	// two-person rule: with a second super admin the requester cannot approve their own request
	a.CreateUser("boss2", "Boss Two", "Boss-Passw0rd!2", "admin", "", false)
	boss2 := login("boss2", "Boss-Passw0rd!2")
	r2 := admin.must(200, "POST", base+"/delete-request", map[string]any{"reason": "second request, by an admin"})
	rid2 := fmt.Sprintf("%.0f", r2["id"].(float64))
	admin.must(403, "POST", "/api/v1/delete-requests/"+rid2+"/approve", map[string]any{"password": "Adm1n-Passw0rd!", "note": "self"})
	boss2.must(200, "POST", "/api/v1/delete-requests/"+rid2+"/approve", map[string]any{"password": "Boss-Passw0rd!2", "note": "second pair of eyes"})
	// the requester can cancel only their own; here a super admin rejects
	boss2.must(200, "POST", "/api/v1/delete-requests/"+rid2+"/close", map[string]any{"note": "not needed after all"})
	if g, _ := a.GetFile(f.ID); g.Deleted {
		t.Fatal("rejected request must not delete")
	}
	// purge: nothing in the bin, but the gate still applies
	admin.must(400, "POST", "/api/v1/trash/purge", map[string]any{"password": "Adm1n-Passw0rd!", "confirm": "yes"})
	bob.must(403, "POST", "/api/v1/trash/purge", map[string]any{"password": "Bob-Passw0rd!1", "confirm": "PURGE 0 FILES"})
	// visibility: bob sees only his requests, super admin sees all
	_, b := bob.do("GET", "/api/v1/delete-requests", nil, nil)
	if strings.Contains(string(b), "second request") {
		t.Fatal("bob sees someone else's request")
	}
	// everything is in the audit log
	for _, act := range []string{"delete.request", "delete.approve", "delete.execute", "delete.reauth", "delete.reject"} {
		var n int
		a.DB.QueryRow(`SELECT count(*) FROM audit WHERE action=?`, act).Scan(&n)
		if n == 0 {
			t.Errorf("no audit entry for %s", act)
		}
	}
	if _, _, err := a.VerifyAudit(); err != nil {
		t.Errorf("audit chain: %v", err)
	}
}
