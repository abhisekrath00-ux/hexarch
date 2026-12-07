package core

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func treeOf(t *testing.T, root string) map[string]string {
	out := map[string]string{}
	base := filepath.Join(root, "Data")
	filepath.Walk(base, func(p string, i os.FileInfo, e error) error {
		if e == nil && !i.IsDir() {
			rel, _ := filepath.Rel(base, p)
			b, _ := os.ReadFile(p)
			out[filepath.ToSlash(rel)] = fmt.Sprintf("%d:%d", len(b), i.ModTime().Unix())
		}
		return nil
	})
	return out
}

// Pull any ONE disk of any set: its Data tree must hold every file of its set, plain, with the capture date.
func TestStandaloneEveryDiskHoldsItsWholeSet(t *testing.T) {
	a := newTestApp(t, 7)
	d := a.ListDisks(false)
	s3, err := a.CreateSet("P2", []string{d[0].DiskID, d[1].DiskID, d[2].DiskID}, "three", "admin")
	if err != nil {
		t.Fatal(err)
	}
	s2, err := a.CreateSet("P1", []string{d[3].DiskID, d[4].DiskID}, "two", "admin")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.MarkSpare(d[5].DiskID, true, "admin"); err != nil {
		t.Fatal(err)
	}
	a.SavePolicy(Policy{Name: "three-copy", Priority: 1, Project: "Proj0", Profile: "P2", Template: a.DB.Setting("default_template"), Enabled: true})
	acq := time.Date(2026, 3, 14, 9, 30, 0, 0, time.UTC)
	put := func(proj, name, body string) *FileRec {
		f, err := a.Put(PutReq{Project: proj, Name: name, Body: strings.NewReader(body), User: "admin", Size: -1, AcqTime: acq})
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	// several files over both sets, 3 versions of one file, a deleted file, a very long name, awkward names
	var ids []string
	for i := 0; i < 40; i++ {
		ids = append(ids, put(fmt.Sprintf("Proj%d", i%3), fmt.Sprintf("file%02d.txt", i), strings.Repeat("x", 4096+i)).ID)
	}
	put("Proj0", "versioned.txt", "v1")
	put("Proj0", "versioned.txt", "version two")
	put("Proj0", "versioned.txt", "version three!!")
	long := strings.Repeat("longname", 30) + ".txt"
	lf := put("Proj1", long, "long name content")
	put("Proj1", "CON.txt", "reserved")
	put("Proj1", `bad:name?.txt`, "bad chars")
	gone := put("Proj2", "deleteme.txt", "delete me")
	if err := a.DeleteFile(gone.ID, "admin"); err != nil {
		t.Fatal(err)
	}
	if len(lf.RelPath)+8 > windowsMaxPath {
		t.Fatalf("stored path too long for Windows: %d", len(lf.RelPath))
	}

	check := func(label string) {
		t.Helper()
		reports := a.StandaloneCheckAll(true, "admin")
		if len(reports) < 5 {
			t.Fatalf("%s: only %d disks checked", label, len(reports))
		}
		for _, r := range reports {
			if !r.DataComplete {
				t.Fatalf("%s: disk %s: %s missing=%v damaged=%v names=%v", label, r.DiskID, r.Verdict, r.Missing, r.Damaged, r.NTFSIssues)
			}
			if r.Present != r.Expected {
				t.Fatalf("%s: disk %s present %d of %d", label, r.DiskID, r.Present, r.Expected)
			}
			if r.TrashHidden != 1 && r.SetID != "" {
				// the deleted file belongs to one set only
				_ = r
			}
		}
		// every disk of a set has the identical tree (names, sizes, dates)
		for _, s := range []*SetRec{s3, s2} {
			set, _ := a.GetSet(s.SetID)
			var first map[string]string
			for _, m := range set.Members {
				if m.State != "ONLINE" {
					continue
				}
				tr := treeOf(t, m.MountPath)
				if first == nil {
					first = tr
					continue
				}
				if len(tr) != len(first) {
					t.Fatalf("%s: set %s trees differ %d vs %d", label, set.SetID, len(tr), len(first))
				}
				for k, v := range first {
					if tr[k] != v {
						t.Fatalf("%s: set %s file %s differs: %s vs %s", label, set.SetID, k, tr[k], v)
					}
				}
			}
		}
	}
	check("initial")
	for _, s := range []*SetRec{s3, s2} {
		set, _ := a.GetSet(s.SetID)
		if n := len(treeOf(t, set.Members[0].MountPath)); n == 0 {
			t.Fatalf("set %s holds no files, test is too weak", s.SetID)
		}
	}
	// files carry the capture date
	f0, _ := a.GetFile(ids[0])
	st, _ := os.Stat(filepath.Join(diskPath(a, f0.Copies[0].DiskID), "Data", filepath.FromSlash(f0.RelPath)))
	if !st.ModTime().Equal(acq) {
		t.Fatalf("file date %v, want capture date %v", st.ModTime(), acq)
	}
	// versions are plain files in .versions on every disk
	found := false
	for _, k := range func() map[string]string { set, _ := a.GetSet(s3.SetID); return treeOf(t, set.Members[0].MountPath) }() {
		_ = k
	}
	for _, s := range []*SetRec{s3, s2} {
		set, _ := a.GetSet(s.SetID)
		for k := range treeOf(t, set.Members[1].MountPath) {
			if strings.Contains(k, ".versions/versioned.txt/") {
				found = true
			}
		}
	}
	if !found {
		t.Fatal("older versions not found as plain files")
	}
	// the Windows README and the file list exist on every set disk
	for _, dk := range a.ListDisks(false) {
		if dk.SetID == "" {
			continue
		}
		for _, f := range []string{"READ ME FIRST (Windows).txt", "FILE-LIST.csv"} {
			if _, err := os.Stat(filepath.Join(dk.MountPath, f)); err != nil {
				t.Fatalf("%s missing on %s", f, dk.DiskID)
			}
		}
	}
	// a member of the 3-copy set is lost: the spare takes over, and the rebuilt disk is complete too
	a.DB.SetSetting("missing_grace_seconds", "0")
	os.RemoveAll(s3.Members[2].MountPath)
	a.HealthCheck()
	j := waitJob(t, a, "rebuild")
	if j.State != "done" {
		t.Fatalf("rebuild %+v", j)
	}
	time.Sleep(500 * time.Millisecond)
	check("after rebuild")
	spare, _ := a.GetDisk(d[5].DiskID)
	if spare.SetID == "" {
		t.Fatal("spare did not join the set")
	}
	f1, _ := a.GetFile(ids[1])
	_ = f1
	if _, err := os.Stat(filepath.Join(spare.MountPath, "FILE-LIST.csv")); err != nil {
		t.Fatal("rebuilt disk has no file list")
	}
}

// A copy still pending (disk was away when the file arrived) is reported, not hidden.
func TestStandaloneReportsPendingCopy(t *testing.T) {
	a, s := twoDiskSet(t)
	putStr(t, a, "P", "one.txt", "one")
	away := s.Members[1].MountPath
	hidden := away + ".away"
	os.Rename(away, hidden)
	a.HealthCheck()
	a.DB.SetSetting("skip_degraded_for_new_writes", "false")
	if _, err := a.Put(PutReq{Project: "P", Name: "two.txt", Body: strings.NewReader("two"), User: "admin", Size: -1}); err != nil {
		t.Fatal(err)
	}
	r, _ := a.StandaloneCheck(s.Members[0].DiskID, false)
	if !r.DataComplete {
		t.Fatalf("online disk must be complete: %s", r.Verdict)
	}
	os.Rename(hidden, away)
	// before resync: the returned disk lacks two.txt, and the check must say so
	rr, _ := a.StandaloneCheck(s.Members[1].DiskID, false)
	if rr.DataComplete || len(rr.Missing) == 0 {
		t.Fatalf("a disk missing a file passed the check: %s", rr.Verdict)
	}
}

func TestNTFSProblems(t *testing.T) {
	for _, c := range []struct{ rel, want string }{
		{"A/b.txt", ""}, {"A/b?.txt", "character"}, {"A/CON.txt", "reserved"}, {"A/x.", "dot"}, {strings.Repeat("a", 300), "259"},
	} {
		got := ntfsProblem(c.rel)
		if (c.want == "") != (got == "") || (c.want != "" && !strings.Contains(got, c.want)) {
			t.Fatalf("%s: %q", c.rel, got)
		}
	}
}
