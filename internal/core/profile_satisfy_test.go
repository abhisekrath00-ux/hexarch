package core

import (
	"errors"
	"os"
	"strings"
	"testing"
)

// threeCopySet builds a triple-copy (P2) set on three disks.
func threeCopySet(t *testing.T) (*App, *SetRec) {
	t.Helper()
	a := newTestApp(t, 3)
	d := a.ListDisks(false)
	s, err := a.CreateSet("P2", []string{d[0].DiskID, d[1].DiskID, d[2].DiskID}, "t3", "admin")
	if err != nil {
		t.Fatal(err)
	}
	return a, s
}

// A set with stronger protection satisfies a request for weaker protection: a three-copy
// set serves a two-copy upload instead of refusing it, and writes all three copies.
func TestStrongerSetServesWeakerRequest(t *testing.T) {
	a, s := threeCopySet(t)
	a.DB.SetSetting("default_profile", "P1")
	f := putStr(t, a, "P", "blob.dat", "payload")
	if f.SetID != s.SetID {
		t.Fatalf("file went to set %s, want the triple set %s", f.SetID, s.SetID)
	}
	var copies int
	a.DB.QueryRow(`SELECT count(*) FROM file_copies WHERE file_id=?`, f.ID).Scan(&copies)
	if copies != 3 {
		t.Fatalf("a triple set must write three copies, wrote %d", copies)
	}
	if got := readAll(t, a, f.ID); got != "payload" {
		t.Fatalf("read back %q", got)
	}
}

// A request that asks for more protection than any set provides is still refused, with
// the same error as before.
func TestRequestStrongerThanAnySetRefused(t *testing.T) {
	a, _ := twoDiskSet(t) // two-copy set only
	a.DB.SetSetting("default_profile", "P2")
	_, err := a.Put(PutReq{Project: "P", Name: "blob.dat", User: "admin", Size: 5, Body: strings.NewReader("hello")})
	if err == nil {
		t.Fatal("a two-copy set must not satisfy a three-copy request")
	}
	if !errors.Is(err, ErrNoSet) {
		t.Fatalf("want ErrNoSet, got %v", err)
	}
}

// When both kinds of set exist, the request goes to the closest protection that satisfies
// it, not to whichever set has more room.
func TestClosestProtectionWins(t *testing.T) {
	a := newTestApp(t, 5)
	d := a.ListDisks(false)
	p1, err := a.CreateSet("P1", []string{d[0].DiskID, d[1].DiskID}, "p1", "admin")
	if err != nil {
		t.Fatal(err)
	}
	p2, err := a.CreateSet("P2", []string{d[2].DiskID, d[3].DiskID, d[4].DiskID}, "p2", "admin")
	if err != nil {
		t.Fatal(err)
	}
	a.DB.SetSetting("default_profile", "P1")
	if f := putStr(t, a, "P", "two.dat", "x"); f.SetID != p1.SetID {
		t.Fatalf("a two-copy request went to %s, want the two-copy set %s", f.SetID, p1.SetID)
	}
	a.DB.SetSetting("default_profile", "P2")
	if f := putStr(t, a, "P", "three.dat", "y"); f.SetID != p2.SetID {
		t.Fatalf("a three-copy request went to %s, want the three-copy set %s", f.SetID, p2.SetID)
	}
}

// The degraded behaviour is unchanged: a set missing a member refuses new writes by
// default, and the documented override is the only way to write in that state.
func TestDegradedTripleSetStillRefusesByDefault(t *testing.T) {
	a, s := threeCopySet(t)
	a.DB.SetSetting("default_profile", "P2")
	putStr(t, a, "P", "before.dat", "a")
	os.RemoveAll(s.Members[0].MountPath)
	if _, err := a.DB.Exec(`UPDATE disks SET state='MISSING' WHERE disk_id=?`, s.Members[0].DiskID); err != nil {
		t.Fatal(err)
	}
	a.RecomputeAll()
	got, err := a.GetSet(s.SetID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != "DEGRADED" {
		t.Fatalf("set state is %s, want DEGRADED", got.State)
	}
	if _, err := a.Put(PutReq{Project: "P", Name: "during.dat", User: "admin", Size: 3, Body: strings.NewReader("abc")}); err == nil {
		t.Fatal("a degraded set must refuse new writes by default")
	}
	a.DB.SetSetting("skip_degraded_for_new_writes", "false")
	a.RecomputeAll()
	f, err := a.Put(PutReq{Project: "P", Name: "override.dat", User: "admin", Size: 3, Body: strings.NewReader("abc")})
	if err != nil {
		t.Fatalf("with the documented override a degraded set must accept writes: %v", err)
	}
	if got := readAll(t, a, f.ID); got != "abc" {
		t.Fatalf("read back %q", got)
	}
}

// profileSatisfies is the rule behind all of the above.
func TestProfileSatisfies(t *testing.T) {
	cases := []struct {
		have, want string
		ok         bool
	}{
		{"P1", "P1", true},
		{"P2", "P1", true},
		{"P2", "P2", true},
		{"P1", "P2", false},
		{"P0", "P1", false},
		{"P1", "P0", true},
		{"bogus", "P1", false},
		{"P1", "bogus", false},
	}
	for _, c := range cases {
		if got := profileSatisfies(c.have, c.want); got != c.ok {
			t.Errorf("profileSatisfies(%q,%q) = %v, want %v", c.have, c.want, got, c.ok)
		}
	}
}
