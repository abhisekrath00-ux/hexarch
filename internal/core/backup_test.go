package core

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestBackupToExternalDrive(t *testing.T) {
	a := newTestApp(t, 4)
	d := a.ListDisks(false)
	s, err := a.CreateSet("P1", []string{d[0].DiskID, d[1].DiskID}, "", "admin")
	if err != nil {
		t.Fatal(err)
	}
	_ = s
	f1 := putStr(t, a, "P", "one.txt", "first file body")
	f2 := putStr(t, a, "P", "two.txt", "second file body")
	target := t.TempDir()
	if err := a.RunBackup("t"); err == nil {
		t.Fatal("backup without a target must fail")
	}
	// a target on an archive disk is refused
	a.DB.SetSetting("backup_target", filepath.Join(d[0].MountPath, "x"))
	os.MkdirAll(filepath.Join(d[0].MountPath, "x"), 0o755)
	if err := a.RunBackup("t"); err == nil {
		t.Fatal("target on an archive disk must be refused")
	}
	a.DB.SetSetting("backup_target", target)
	if err := a.RunBackup("t"); err != nil {
		t.Fatal(err)
	}
	wait := func() BackupStatus {
		for i := 0; i < 100; i++ {
			time.Sleep(50 * time.Millisecond)
			if st := a.BackupStatus(); !st.Running {
				return st
			}
		}
		t.Fatal("backup did not finish")
		return BackupStatus{}
	}
	st := wait()
	if st.Last != "ok" || st.Copied != 2 {
		t.Fatalf("backup %+v", st)
	}
	if m, _ := filepath.Glob(filepath.Join(target, "catalog", "catalog-*.db.gz")); len(m) != 1 {
		t.Fatal("catalog snapshot missing")
	}
	if n, bad, _, err := a.BackupVerify(); err != nil || n != 2 || bad != 0 {
		t.Fatalf("verify %d %d %v", n, bad, err)
	}
	// second run copies nothing
	a.RunBackup("t")
	if st := wait(); st.Copied != 0 || st.Skipped != 2 {
		t.Fatalf("incremental %+v", st)
	}
	// damage the backup copy: verify notices
	os.WriteFile(filepath.Join(target, "Data", filepath.FromSlash(f1.RelPath)), []byte("first file BODY"), 0o644)
	if _, bad, first, _ := a.BackupVerify(); bad != 1 || first == "" {
		t.Fatalf("damage not detected: %d %s", bad, first)
	}
	// restore refused while the archive still has a good copy
	if err := a.RestoreFromBackup(f2.ID, "t"); err == nil {
		t.Fatal("restore must refuse when a good copy exists")
	}
	// lose every archive copy of f2, then restore it from the backup drive
	for _, dk := range a.ListDisks(false) {
		os.Remove(filepath.Join(dk.MountPath, "Data", filepath.FromSlash(f2.RelPath)))
	}
	a.DB.Exec(`UPDATE file_copies SET state='bad' WHERE file_id=?`, f2.ID)
	if err := a.RestoreFromBackup(f2.ID, "t"); err != nil {
		t.Fatal(err)
	}
	if got := readAll(t, a, f2.ID); got != "second file body" {
		t.Fatalf("restored content %q", got)
	}
}
