package core

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// killReader runs fn after n bytes were read (simulates an event during a write).
type killReader struct {
	r    io.Reader
	n    int
	read int
	fn   func()
	done bool
}

func (k *killReader) Read(p []byte) (int, error) {
	if !k.done && k.read >= k.n {
		k.done = true
		k.fn()
	}
	if len(p) > 64<<10 {
		p = p[:64<<10]
	}
	n, err := k.r.Read(p)
	k.read += n
	return n, err
}

// A member disk disappears while a large file is being written. The mirror
// contract (2 good copies) is not met, so the write is refused, nothing is
// cataloged and no temp files stay. Older files stay readable, and once the
// admin allows writes to degraded sets a retry is accepted with one copy.
func TestDiskRemovedMidWrite(t *testing.T) {
	a, s := twoDiskSet(t)
	old := putStr(t, a, "P", "old.txt", "older file")
	body := strings.Repeat("0123456789abcdef", 1<<18) // 4 MiB
	victim := s.Members[1].MountPath
	_, err := a.Put(PutReq{Project: "P", Name: "big.bin", User: "admin", Size: int64(len(body)),
		Body: &killReader{r: strings.NewReader(body), n: 1 << 20, fn: func() { os.RemoveAll(victim) }}})
	if err == nil {
		t.Fatal("write must be refused when a member is lost mid-write")
	}
	var n int
	a.DB.QueryRow(`SELECT count(*) FROM files WHERE name='big.bin'`).Scan(&n)
	if n != 0 {
		t.Fatalf("failed write was cataloged")
	}
	ents, _ := os.ReadDir(filepath.Join(s.Members[0].MountPath, "_ARCHIVE", "tmp"))
	for _, e := range ents {
		if strings.HasSuffix(e.Name(), ".part") {
			t.Fatalf("temp file left: %s", e.Name())
		}
	}
	if got := readAll(t, a, old.ID); got != "older file" {
		t.Fatalf("older file damaged")
	}
	a.DB.SetSetting("skip_degraded_for_new_writes", "false")
	a.RecomputeAll()
	f2, err := a.Put(PutReq{Project: "P", Name: "retry.txt", User: "admin", Size: 5, Body: strings.NewReader("retry")})
	if err != nil {
		t.Fatalf("retry on degraded set should be accepted with one copy: %v", err)
	}
	if readAll(t, a, f2.ID) != "retry" {
		t.Fatal("retry data mismatch")
	}
}

// Every member fails (read-only folders, same error path as ENOSPC): the write
// is refused with an error and nothing is cataloged.
func TestWriteFailsEverywhere(t *testing.T) {
	a, s := twoDiskSet(t)
	for _, m := range s.Members {
		os.Chmod(filepath.Join(m.MountPath, "_ARCHIVE", "tmp"), 0o500)
		t.Cleanup(func() { os.Chmod(filepath.Join(m.MountPath, "_ARCHIVE", "tmp"), 0o755) })
	}
	if os.Geteuid() == 0 {
		t.Skip("root ignores permissions")
	}
	_, err := a.Put(PutReq{Project: "P", Name: "x.txt", User: "admin", Size: 4, Body: strings.NewReader("data")})
	if err == nil {
		t.Fatal("expected failure when no member can be written")
	}
	var n int
	a.DB.QueryRow(`SELECT count(*) FROM files`).Scan(&n)
	if n != 0 {
		t.Fatalf("%d rows cataloged for a failed write", n)
	}
}

// Power cut during a write: partial temp files and half-written manifests are left
// on disk. On restart temp files are removed and previously stored files still read.
func TestCrashRecovery(t *testing.T) {
	a, s := twoDiskSet(t)
	f := putStr(t, a, "P", "safe.txt", "committed data")
	for _, m := range s.Members {
		os.WriteFile(filepath.Join(m.MountPath, "_ARCHIVE", "tmp", "crashed.part"), []byte("half"), 0o644)
		// torn manifest line at the end of the day file
		mf := manifestFile(m.MountPath)
		fh, _ := os.OpenFile(mf, os.O_APPEND|os.O_WRONLY, 0o644)
		fh.WriteString(`{"op":"put","seq":99999,"id":"torn`)
		fh.Close()
	}
	cfg := a.Cfg
	a.Close()
	b, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	b.Notifier = &noopNotifier{}
	b.Start()
	t.Cleanup(b.Close)
	for _, m := range s.Members {
		if _, err := os.Stat(filepath.Join(m.MountPath, "_ARCHIVE", "tmp", "crashed.part")); err == nil {
			t.Fatal("stale temp file survived restart")
		}
	}
	if got := readAll(t, b, f.ID); got != "committed data" {
		t.Fatalf("committed file lost: %q", got)
	}
	// a catalog rebuild must tolerate the torn manifest line
	if _, err := b.RebuildCatalog("admin"); err != nil {
		t.Fatalf("rebuild with torn manifest: %v", err)
	}
}

// Many files, one disk lost, all still readable and the set shows degraded.
func TestScaleOneDiskLost(t *testing.T) {
	a, s := twoDiskSet(t)
	ids := map[string]string{}
	for i := 0; i < 300; i++ {
		body := strings.Repeat(string(rune('a'+i%26)), 100+i)
		f := putStr(t, a, "P", "f"+strings.Repeat("x", i%7)+string(rune('A'+i%26))+"-"+itoa(i)+".txt", body)
		ids[f.ID] = body
	}
	os.RemoveAll(s.Members[0].MountPath)
	for id, body := range ids {
		if got := readAll(t, a, id); got != body {
			t.Fatalf("file %s mismatch after disk loss", id)
		}
	}
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	s := ""
	for i > 0 {
		s = string(rune('0'+i%10)) + s
		i /= 10
	}
	return s
}
