package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTakeoverMountHook(t *testing.T) {
	a1 := newTestApp(t, 2)
	d := a1.ListDisks(false)
	a1.CreateSet("P1", []string{d[0].DiskID, d[1].DiskID}, "", "admin")
	a1.CreateUser("admin", "Admin", "Adm1n-Passw0rd!", "admin", "", false)
	putStr(t, a1, "Proj", "a.txt", "alpha")
	a1.BackupCatalog("admin")
	um := filepath.Join(t.TempDir(), "unmounted")
	a1.DB.SetSetting("ha_umount_command", "touch "+um)
	if err := a1.Release("admin"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(um); err != nil {
		t.Fatal("ha_umount_command did not run on release")
	}
	a2, err := New(&Config{NodeID: "server2", DataDir: t.TempDir(), DiskGlobs: a1.Cfg.DiskGlobs, AllowNonMountpoint: true})
	if err != nil {
		t.Fatal(err)
	}
	a2.Notifier = &noopNotifier{}
	a2.Start()
	defer a2.Close()
	mk := filepath.Join(t.TempDir(), "mounted")
	a2.DB.SetSetting("ha_mount_command", "touch "+mk)
	if _, err := a2.Takeover(TakeoverReq{}, "admin"); err == nil {
		t.Fatal("takeover without confirmation must be refused")
	}
	if _, err := os.Stat(mk); err == nil {
		t.Fatal("disks were mounted before the peer was fenced or released")
	}
	a2.DB.SetSetting("ha_mount_command", "echo no such device; false")
	if _, err := a2.Takeover(TakeoverReq{Confirm: "RELEASED"}, "admin"); err == nil {
		t.Fatal("a failing mount command must stop the takeover")
	}
	if !a2.IsStandby() {
		t.Fatal("node must stay standby when the mount fails")
	}
	a2.DB.SetSetting("ha_mount_command", "touch "+mk)
	rep, err := a2.Takeover(TakeoverReq{Confirm: "RELEASED"}, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(mk); err != nil {
		t.Fatal("ha_mount_command did not run")
	}
	if rep.NewEpoch <= rep.OldEpoch || a2.IsStandby() {
		t.Fatalf("takeover report %+v", rep)
	}
}

func TestTakeoverPromoteReplica(t *testing.T) {
	a1 := newTestApp(t, 2)
	d := a1.ListDisks(false)
	a1.CreateSet("P1", []string{d[0].DiskID, d[1].DiskID}, "", "admin")
	a1.CreateUser("admin", "Admin", "Adm1n-Passw0rd!", "admin", "", false)
	putStr(t, a1, "Proj", "a.txt", "alpha")
	a1.BackupCatalog("admin")
	if err := a1.Release("admin"); err != nil {
		t.Fatal(err)
	}
	a2, err := New(&Config{NodeID: "server2", DataDir: t.TempDir(), DiskGlobs: a1.Cfg.DiskGlobs, AllowNonMountpoint: true})
	if err != nil {
		t.Fatal(err)
	}
	a2.Notifier = &noopNotifier{}
	a2.Start()
	defer a2.Close()
	a2.DB.Replica = true // simulated hot standby
	logf := filepath.Join(t.TempDir(), "order.log")
	a2.DB.SetSetting("ha_mount_command", "echo mount >> "+logf)
	if _, err := a2.Takeover(TakeoverReq{Confirm: "RELEASED"}, "admin"); err == nil || !strings.Contains(err.Error(), "ha_promote_command") {
		t.Fatalf("replica takeover without a promote command must be refused: %v", err)
	}
	a2.DB.SetSetting("ha_promote_command", "false")
	if _, err := a2.Takeover(TakeoverReq{Confirm: "RELEASED"}, "admin"); err == nil {
		t.Fatal("a failing promote command must stop the takeover")
	}
	a2.DB.SetSetting("ha_promote_command", "echo promote >> "+logf)
	rep, err := a2.Takeover(TakeoverReq{Confirm: "RELEASED"}, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if a2.DB.Replica {
		t.Fatal("replica flag must clear after a successful promote")
	}
	b, _ := os.ReadFile(logf)
	if strings.TrimSpace(string(b)) != "promote\nmount" {
		t.Fatalf("promote must run before the mount, got %q", b)
	}
	if rep.NewEpoch <= rep.OldEpoch {
		t.Fatalf("report %+v", rep)
	}
}
