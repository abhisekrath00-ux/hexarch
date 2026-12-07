package core

import (
	"os"
	"testing"
)

// TestBackendMatchesEnv makes sure the PostgreSQL run really runs on PostgreSQL.
func TestBackendMatchesEnv(t *testing.T) {
	a := newTestApp(t, 3)
	want := os.Getenv("HEXARCH_TEST_PG") != ""
	if a.DB.PG != want {
		t.Fatalf("PG=%v want %v", a.DB.PG, want)
	}
	d := a.ListDisks(false)
	if _, err := a.CreateSet("P1", []string{d[0].DiskID, d[1].DiskID}, "", "admin"); err != nil {
		t.Fatal(err)
	}
	putStr(t, a, "ProjA", "report-alpha.txt", "hello pelican world")
	putStr(t, a, "ProjA", "survey-beta.txt", "other content")
	adm := &User{Name: "admin", Role: "admin"}
	for _, q := range []string{"pelican", "report", "repo", "reprot-alpa"} {
		r, err := a.Search(adm, SearchQuery{Q: q})
		if err != nil || r.Total < 1 {
			t.Fatalf("search %q: %v %+v", q, err, r)
		}
	}
	r, _ := a.Search(adm, SearchQuery{Name: "beta"})
	if r.Total != 1 {
		t.Fatalf("name search: %d", r.Total)
	}
	if _, err := a.BackupCatalog("admin"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.restoreConfigFromSnapshot([]string{d[0].MountPath}); err != nil {
		t.Fatal(err)
	}
	if a.DB.NextSeq() < 3 {
		t.Fatal("seq")
	}
	var v string
	if want {
		a.DB.QueryRow(`SELECT version()`).Scan(&v)
		t.Log(v)
	}
}
