package core

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type noopNotifier struct{ got []AlertRec }

func (n *noopNotifier) Notify(a AlertRec, r bool) { n.got = append(n.got, a) }

func newTestApp(t *testing.T, ndisks int) *App {
	t.Helper()
	root := t.TempDir()
	cfg := &Config{NodeID: "test1", DataDir: filepath.Join(root, "data"), DiskGlobs: []string{filepath.Join(root, "disks", "bay*")}, AllowNonMountpoint: true}
	for i := 1; i <= ndisks; i++ {
		os.MkdirAll(filepath.Join(root, "disks", fmt.Sprintf("bay%02d", i)), 0o755)
	}
	a, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	a.Notifier = &noopNotifier{}
	a.DB.SetSetting("rebuild_rate_off_pct", "100")
	a.DB.SetSetting("rebuild_rate_business_pct", "100")
	a.Start()
	t.Cleanup(a.Close)
	for _, c := range a.ScanCandidates() {
		if _, err := a.InitializeDisk(InitDiskReq{Path: c.Path}, "admin"); err != nil {
			t.Fatal(err)
		}
	}
	return a
}

func putStr(t *testing.T, a *App, proj, name, body string) *FileRec {
	t.Helper()
	f, err := a.Put(PutReq{Project: proj, Name: name, Body: strings.NewReader(body), User: "admin", Size: -1})
	if err != nil {
		t.Fatalf("put %s: %v", name, err)
	}
	return f
}

func readAll(t *testing.T, a *App, id string) string {
	t.Helper()
	h, err := a.OpenFile(id)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer h.Close()
	b, err := io.ReadAll(h)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	return string(b)
}

func diskPath(a *App, id string) string { d, _ := a.GetDisk(id); return d.MountPath }

func waitJob(t *testing.T, a *App, kind string) *JobRec {
	t.Helper()
	for i := 0; i < 200; i++ {
		for _, j := range a.ListJobs(20) {
			if j.Kind == kind && (j.State == "done" || j.State == "failed") {
				return j
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("job %s did not finish: %+v", kind, a.ListJobs(5))
	return nil
}

func TestMirrorWriteReadFailover(t *testing.T) {
	a := newTestApp(t, 4)
	disks := a.ListDisks(false)
	s, err := a.CreateSet("P1", []string{disks[0].DiskID, disks[1].DiskID}, "t", "admin")
	if err != nil {
		t.Fatal(err)
	}
	f := putStr(t, a, "Imaging_Wing", "shot1.mp4", "hello video bytes")
	if f.SetID != s.SetID || len(f.Copies) != 0 && false {
		t.Fatal("wrong set")
	}
	got, _ := a.GetFile(f.ID)
	if len(got.Copies) != 2 {
		t.Fatalf("want 2 copies, got %d", len(got.Copies))
	}
	// identical relative path on both disks
	for _, d := range s.Members {
		p := filepath.Join(d.MountPath, "Data", filepath.FromSlash(f.RelPath))
		b, err := os.ReadFile(p)
		if err != nil || string(b) != "hello video bytes" {
			t.Fatalf("copy missing on %s: %v", d.DiskID, err)
		}
	}
	if !strings.Contains(f.RelPath, "Imaging_Wing/Video/") {
		t.Fatalf("layout wrong: %s", f.RelPath)
	}
	// pull disk A: read must continue
	os.RemoveAll(s.Members[0].MountPath)
	a.HealthCheck()
	if st, _ := a.GetSet(s.SetID); st.State != "DEGRADED" || st.Level != "CRITICAL" {
		t.Fatalf("state=%s level=%s", st.State, st.Level)
	}
	if readAll(t, a, f.ID) != "hello video bytes" {
		t.Fatal("failover read wrong")
	}
	// new writes go nowhere (only set degraded, skip_degraded on)
	if _, err := a.Put(PutReq{Project: "X", Name: "n.txt", Body: strings.NewReader("z"), User: "admin"}); err == nil {
		t.Fatal("write to degraded set must be refused")
	}
	// critical alert with what-to-do exists
	var found bool
	for _, al := range a.ListAlerts("active", 50) {
		if al.Level == "CRITICAL" && al.WhatToDo != "" {
			found = true
		}
	}
	if !found {
		t.Fatal("no critical alert")
	}
}

func TestSpareAutoRebuild(t *testing.T) {
	a := newTestApp(t, 4)
	d := a.ListDisks(false)
	s, _ := a.CreateSet("P1", []string{d[0].DiskID, d[1].DiskID}, "", "admin")
	if err := a.MarkSpare(d[2].DiskID, true, "admin"); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for i := 0; i < 20; i++ {
		f := putStr(t, a, "P", fmt.Sprintf("file%02d.txt", i), strings.Repeat("data", 1000+i))
		ids = append(ids, f.ID)
	}
	a.DB.SetSetting("missing_grace_seconds", "0")
	os.RemoveAll(s.Members[1].MountPath)
	a.HealthCheck()
	j := waitJob(t, a, "rebuild")
	if j.State != "done" || j.Errors != 0 {
		t.Fatalf("job %+v", j)
	}
	time.Sleep(300 * time.Millisecond)
	st, _ := a.GetSet(s.SetID)
	if st.State != "HEALTHY" {
		t.Fatalf("set %s %+v", st.State, st.Members)
	}
	for _, id := range ids {
		f, _ := a.GetFile(id)
		if len(f.Copies) != 2 {
			t.Fatalf("copies %d", len(f.Copies))
		}
		for _, c := range f.Copies {
			p := filepath.Join(diskPath(a, c.DiskID), "Data", filepath.FromSlash(f.RelPath))
			h, _, err := hashFile(p)
			if err != nil || h != f.SHA256 {
				t.Fatalf("rebuilt copy bad %s", p)
			}
		}
	}
}

func TestScrubRepairAndMajority(t *testing.T) {
	a := newTestApp(t, 3)
	d := a.ListDisks(false)
	a.DB.SetSetting("default_profile", "P2")
	s, err := a.CreateSet("P2", []string{d[0].DiskID, d[1].DiskID, d[2].DiskID}, "", "admin")
	if err != nil {
		t.Fatal(err)
	}
	f := putStr(t, a, "P", "doc.txt", "important content")
	// corrupt copy on member 0
	p0 := filepath.Join(s.Members[0].MountPath, "Data", filepath.FromSlash(f.RelPath))
	os.WriteFile(p0, []byte("tampered!!!!!!!!!"), 0o644)
	if _, err := a.QueueScrub(s.SetID, "admin"); err != nil {
		t.Fatal(err)
	}
	j := waitJob(t, a, "scrub")
	var rep ScrubReport
	jsonUnmarshalSafe(j.Report, &rep)
	if rep.Repaired != 1 || len(rep.Corrupt) != 0 {
		t.Fatalf("scrub report %+v", rep)
	}
	b, _ := os.ReadFile(p0)
	if string(b) != "important content" {
		t.Fatal("not repaired")
	}
	// corrupt all three: never overwritten, flagged CORRUPT
	for _, m := range s.Members {
		os.WriteFile(filepath.Join(m.MountPath, "Data", filepath.FromSlash(f.RelPath)), []byte("bad bad bad bad!!"), 0o644)
	}
	a.DB.Exec(`DELETE FROM jobs`)
	a.QueueScrub(s.SetID, "admin")
	j = waitJob(t, a, "scrub")
	jsonUnmarshalSafe(j.Report, &rep)
	if len(rep.Corrupt) != 1 {
		t.Fatalf("expected corrupt, %+v", rep)
	}
	b, _ = os.ReadFile(p0)
	if string(b) != "bad bad bad bad!!" {
		t.Fatal("corrupt data was overwritten")
	}
}

func TestVersioningDuplicatesAndEncryption(t *testing.T) {
	a := newTestApp(t, 2)
	d := a.ListDisks(false)
	a.CreateSet("P1", []string{d[0].DiskID, d[1].DiskID}, "", "admin")
	f1 := putStr(t, a, "P", "r.txt", "v1")
	same := putStr(t, a, "P", "r.txt", "v1")
	if !same.Unchanged || same.ID != f1.ID {
		t.Fatal("identical re-upload must be unchanged")
	}
	f2 := putStr(t, a, "P", "r.txt", "version two")
	if f2.Version != 2 {
		t.Fatalf("version %d", f2.Version)
	}
	old, _ := a.GetFile(f1.ID)
	if old.Current || !strings.Contains(old.RelPath, ".versions/r.txt/v0001_") {
		t.Fatalf("old version path %s cur=%v", old.RelPath, old.Current)
	}
	if readAll(t, a, f1.ID) != "v1" || readAll(t, a, f2.ID) != "version two" {
		t.Fatal("version content")
	}
	dup := putStr(t, a, "P", "other.txt", "version two")
	if dup.DupOf != f2.ID {
		t.Fatalf("dup not flagged: %q", dup.DupOf)
	}
	// encryption
	if _, err := a.Put(PutReq{Project: "S", Name: "x.txt", Body: strings.NewReader("a")}); err != nil {
		t.Fatal(err)
	}
	a.DB.SetSetting("encryption_mode", "M2")
	if _, err := a.Put(PutReq{Project: "S", Name: "enc.txt", Body: strings.NewReader("secret")}); err == nil {
		t.Fatal("must refuse without keyring")
	}
	if _, err := a.InitKeyring("passphrase", "a long enough passphrase", 0, 0, "admin"); err != nil {
		t.Fatal(err)
	}
	body := bytes.Repeat([]byte("secret-"), 400000)
	e, err := a.Put(PutReq{Project: "S", Name: "enc.txt", Body: bytes.NewReader(body)})
	if err != nil || !e.Enc {
		t.Fatalf("enc put %v", err)
	}
	raw, _ := os.ReadFile(filepath.Join(diskPath(a, e.Copies0(a)), "Data", filepath.FromSlash(e.RelPath)))
	if bytes.Contains(raw, []byte("secret-secret")) {
		t.Fatal("plaintext on disk")
	}
	if readAll(t, a, e.ID) != string(body) {
		t.Fatal("decrypt roundtrip")
	}
	a.LockKeys("admin")
	if _, err := a.OpenFile(e.ID); err == nil {
		t.Fatal("locked read must fail")
	}
	if err := a.UnlockKeys([]string{"a long enough passphrase"}, "admin"); err != nil {
		t.Fatal(err)
	}
	if readAll(t, a, e.ID) != string(body) {
		t.Fatal("after unlock")
	}
}

func (f *FileRec) Copies0(a *App) string { g, _ := a.GetFile(f.ID); return g.Copies[0].DiskID }

func TestAuditChainAndAuth(t *testing.T) {
	a := newTestApp(t, 1)
	for i := 0; i < 5; i++ {
		a.Audit("u", "1.1.1.1", "x", fmt.Sprint(i), "ok", "")
	}
	if id, n, _ := a.VerifyAudit(); id != 0 || n < 5 {
		t.Fatalf("chain broken %d %d", id, n)
	}
	a.DB.Exec(`UPDATE audit SET detail='forged' WHERE id=3`)
	if id, _, _ := a.VerifyAudit(); id == 0 {
		t.Fatal("tampering not detected")
	}
	if _, err := a.CreateUser("bob", "Bob", "weak", "standard", "", false); err == nil {
		t.Fatal("weak password accepted")
	}
	if _, err := a.CreateUser("bob", "Bob", "Str0ng-Passw0rd", "standard", "", false); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		a.Login("bob", "wrong", "1.2.3.4")
	}
	if _, _, err := a.Login("bob", "Str0ng-Passw0rd", "1.2.3.4"); err == nil || !strings.Contains(err.Error(), "locked") {
		t.Fatalf("lockout: %v", err)
	}
}
