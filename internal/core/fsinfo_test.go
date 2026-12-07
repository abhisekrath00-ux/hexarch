package core

import (
	"strings"
	"testing"
)

const sampleMI = `22 1 8:1 / / rw,relatime - ext4 /dev/sda1 rw
40 22 259:1 / /mnt/bay01 rw - ntfs3 /dev/sdb1 rw,uid=1000
41 22 259:2 / /mnt/bay02 rw - fuseblk /dev/sdc1 rw,user_id=0
42 22 259:3 / /mnt/with\040space rw - exfat /dev/sdd1 rw
43 22 0:50 / /mnt/bay01/nested rw - tmpfs tmpfs rw
`

func TestFilesystemDetection(t *testing.T) {
	cases := []struct {
		path     string
		typ      string
		ntfs, ok bool
	}{
		{"/mnt/bay01", "ntfs3", true, true},
		{"/mnt/bay01/Data/x", "ntfs3", true, true},
		{"/mnt/bay02", "fuseblk", true, false},
		{"/mnt/with space", "exfat", false, false},
		{"/mnt/bay01/nested", "tmpfs", false, false},
		{"/home/user", "ext4", false, false},
		{"/mnt/bay011", "ext4", false, false}, // prefix of another name is not a child
	}
	for _, c := range cases {
		fi := classifyFS(parseMountInfo(sampleMI, c.path))
		if fi.Type != c.typ || fi.NTFS != c.ntfs || fi.Verified != (c.ntfs && c.ok) {
			t.Errorf("%s: got %+v", c.path, fi)
		}
	}
	for _, n := range []string{"ntfs", "NTFS", "ntfs3", "ntfs-3g", "fuse.ntfs-3g"} {
		if !classifyFS(n).NTFS {
			t.Errorf("%s should be NTFS", n)
		}
	}
}

func TestPolicyRefusesNonNTFS(t *testing.T) {
	a := newTestApp(t, 1)
	a.Cfg.AllowNonMountpoint = false
	a.DB.SetSetting("filesystem_policy", "ntfs")
	if _, err := a.CheckFS(t.TempDir()); err == nil {
		t.Skip("temp dir is NTFS on this host")
	}
	a.DB.SetSetting("filesystem_policy", "any")
	if _, err := a.CheckFS(t.TempDir()); err != nil {
		t.Fatal("policy any must allow")
	}
}

func TestWindowsNameSafety(t *testing.T) {
	cases := map[string]string{
		"CON":           "_CON",
		"nul.txt":       "_nul.txt",
		"report.":       "report",
		"a<b>c:d|e.txt": "a_b_c_d_e.txt",
		"q?.doc":        "q_.doc",
		"  spaced.txt ": "spaced.txt",
		"COM1.log":      "_COM1.log",
	}
	for in, want := range cases {
		if got := SafeName(in); got != want {
			t.Errorf("SafeName(%q)=%q want %q", in, got, want)
		}
	}
}

func TestWindowsPathLimitAndCaseCollision(t *testing.T) {
	a := newTestApp(t, 2)
	d := a.ListDisks(false)
	if _, err := a.CreateSet("P1", []string{d[0].DiskID, d[1].DiskID}, "", "admin"); err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("x", 150)
	_, err := a.Put(PutReq{Project: "P", Name: long + ".txt", Body: strings.NewReader("a"), User: "admin", Size: -1, Folder: "{yyyy}/" + strings.Repeat("d", 120)})
	if err == nil || !strings.Contains(err.Error(), "too long") {
		t.Fatalf("want path-too-long error, got %v", err)
	}
	// names that differ only by case are the same file on NTFS: the second becomes version 2
	f1 := putStr(t, a, "P", "Report.TXT", "one")
	f2 := putStr(t, a, "P", "report.txt", "two")
	if f1.Logical != f2.Logical || f2.Version != 2 {
		t.Fatalf("case collision not handled: %q %q v%d", f1.Logical, f2.Logical, f2.Version)
	}
}
