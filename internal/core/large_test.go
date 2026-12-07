package core

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// genReader yields deterministic bytes from the position alone, so any range can be regenerated.
type genReader struct{ pos, size int64 }

func genByte(p int64) byte { return byte((uint64(p)*0x9E3779B97F4A7C15)>>56) ^ byte(p>>20) }

func (g *genReader) Read(b []byte) (int, error) {
	if g.pos >= g.size {
		return 0, io.EOF
	}
	n := int64(len(b))
	if g.size-g.pos < n {
		n = g.size - g.pos
	}
	for i := int64(0); i < n; i++ {
		b[i] = genByte(g.pos + i)
	}
	g.pos += n
	return int(n), nil
}

// TestBigFileStreamed stores a very large file (HEXARCH_BIG_TEST=<GB>) with 2 copies
// and checks size, SHA-256 and a range read above 4 GiB. Skipped unless the variable is set.
func TestBigFileStreamed(t *testing.T) {
	gb, _ := strconv.Atoi(os.Getenv("HEXARCH_BIG_TEST"))
	if gb <= 0 {
		t.Skip("set HEXARCH_BIG_TEST=<GB> to run")
	}
	a := newTestApp(t, 3)
	d := a.ListDisks(false)
	if _, err := a.CreateSet("P1", []string{d[0].DiskID, d[1].DiskID}, "", "admin"); err != nil {
		t.Fatal(err)
	}
	size := int64(gb)<<30 + 12345
	want := sha256.New()
	io.Copy(want, &genReader{size: size})
	f, err := a.Put(PutReq{Project: "Big", Name: "huge.bin", Body: &genReader{size: size}, User: "admin", Size: size})
	if err != nil {
		t.Fatal(err)
	}
	if f.Size != size || f.SHA256 != hex.EncodeToString(want.Sum(nil)) {
		t.Fatalf("size/sha mismatch: %d %s", f.Size, f.SHA256)
	}
	h, err := a.OpenFile(f.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	off := int64(4<<30) + 777
	if off+4096 > size {
		off = size - 4096
	}
	h.Seek(off, io.SeekStart)
	buf := make([]byte, 4096)
	io.ReadFull(h, buf)
	for i := range buf {
		if buf[i] != genByte(off+int64(i)) {
			t.Fatalf("range byte %d differs", i)
		}
	}
	_ = binary.LittleEndian
	t.Logf("stored and verified %d bytes on 2 copies", size)
}

func TestHugeDeclaredSizeRefusedCleanly(t *testing.T) {
	a := newTestApp(t, 3)
	d := a.ListDisks(false)
	a.CreateSet("P1", []string{d[0].DiskID, d[1].DiskID}, "", "admin")
	err := a.CanFit("P", "x.bin", 1<<40)
	if err == nil || !strings.Contains(err.Error(), "not enough space") {
		t.Fatalf("want not enough space, got %v", err)
	}
	if _, err := a.Put(PutReq{Project: "P", Name: "x.bin", Body: strings.NewReader("x"), User: "admin", Size: 1 << 40}); err == nil {
		t.Fatal("1 TB declared must be refused")
	}
	if _, err := a.Put(PutReq{Project: "P", Name: "ok.bin", Body: strings.NewReader("hello"), User: "admin", Size: 5}); err != nil {
		t.Fatalf("small file after refusal: %v", err)
	}
	// a configured cap still works when an admin sets one; 0 means unlimited
	a.DB.SetSetting("max_upload_gb", "1")
	if err := a.CanFit("P", "y.bin", 2<<30); err == nil || !strings.Contains(err.Error(), "limit") {
		t.Fatalf("cap: %v", err)
	}
}

func TestSizeBeyondFourGiBInCatalog(t *testing.T) {
	a := newTestApp(t, 3)
	d := a.ListDisks(false)
	a.CreateSet("P1", []string{d[0].DiskID, d[1].DiskID}, "", "admin")
	f, err := a.Put(PutReq{Project: "P", Name: "a.bin", Body: strings.NewReader("abc"), User: "admin", Size: 3})
	if err != nil {
		t.Fatal(err)
	}
	// the catalog column must hold a 1 TB size (BIGINT on PostgreSQL, 64-bit on SQLite)
	if _, err := a.DB.Exec(`UPDATE files SET size=? WHERE id=?`, int64(1)<<40, f.ID); err != nil {
		t.Fatal(err)
	}
	g, err := a.GetFile(f.ID)
	if err != nil || g.Size != int64(1)<<40 {
		t.Fatalf("size round-trip: %v %v", g, err)
	}
}

func TestProxySkippedAboveLimit(t *testing.T) {
	a := newTestApp(t, 3)
	d := a.ListDisks(false)
	a.CreateSet("P1", []string{d[0].DiskID, d[1].DiskID}, "", "admin")
	f, _ := a.Put(PutReq{Project: "P", Name: "v.mp4", Body: strings.NewReader("not really a video"), User: "admin", Size: -1})
	a.DB.SetSetting("proxy_max_gb", "1")
	f.Size = 3 << 30
	pi := a.ProxyInfoFor(f)
	if pi.Ready || !strings.Contains(pi.Reason, "larger than the preview limit") {
		t.Fatalf("%+v", pi)
	}
}

func twoSets(t *testing.T) (*App, *SetRec, *SetRec) {
	a := newTestApp(t, 4)
	d := a.ListDisks(false)
	s1, err := a.CreateSet("P1", []string{d[0].DiskID, d[1].DiskID}, "A", "admin")
	if err != nil {
		t.Fatal(err)
	}
	s2, err := a.CreateSet("P1", []string{d[2].DiskID, d[3].DiskID}, "B", "admin")
	if err != nil {
		t.Fatal(err)
	}
	return a, s1, s2
}

func hasAudit(a *App, action string) bool {
	var n int
	a.DB.QueryRow(`SELECT count(*) FROM audit WHERE action=?`, action).Scan(&n)
	return n > 0
}

// A set that cannot take the file is skipped; the file goes to the next set with a notice.
func TestMoveToNextSetBeforeWrite(t *testing.T) {
	a, s1, s2 := twoSets(t)
	for _, m := range s1.Members {
		a.DB.Exec(`UPDATE disks SET free_bytes=?, size_bytes=? WHERE disk_id=?`, int64(5<<20), int64(100<<20), m.DiskID)
	}
	for _, m := range s2.Members {
		a.DB.Exec(`UPDATE disks SET free_bytes=?, size_bytes=? WHERE disk_id=?`, int64(50<<20), int64(100<<20), m.DiskID)
	}
	data := strings.Repeat("x", 20<<20)
	f, err := a.Put(PutReq{Project: "P", Name: "a.bin", Body: strings.NewReader(data), User: "admin", Size: int64(len(data))})
	if err != nil {
		t.Fatal(err)
	}
	if f.SetID != s2.SetID || len(f.Notices) == 0 || !strings.Contains(f.Notices[0], "Not enough space") {
		t.Fatalf("set %s notices %v", f.SetID, f.Notices)
	}
	if !hasAudit(a, "upload.set_full") {
		t.Fatal("no audit entry")
	}
	// nothing fits anywhere: clear refusal
	_, err = a.Put(PutReq{Project: "P", Name: "b.bin", Body: strings.NewReader("x"), User: "admin", Size: 200 << 20})
	if err == nil || !strings.Contains(err.Error(), "not enough space on any set") || !strings.Contains(err.Error(), "not split") {
		t.Fatalf("want clear refusal, got %v", err)
	}
	if !hasAudit(a, "upload.refused") {
		t.Fatal("no refusal audit")
	}
}

// A set that fills up during the write: the file restarts on the next set (seekable body).
func TestMoveToNextSetDuringWrite(t *testing.T) {
	a, s1, s2 := twoSets(t)
	for _, m := range s1.Members {
		a.DB.Exec(`UPDATE disks SET free_bytes=?, size_bytes=? WHERE disk_id=?`, int64(900<<20), int64(1800<<20), m.DiskID)
	}
	for _, m := range s2.Members {
		a.DB.Exec(`UPDATE disks SET free_bytes=?, size_bytes=? WHERE disk_id=?`, int64(100<<20), int64(200<<20), m.DiskID)
	}
	full := map[string]bool{}
	for _, m := range s1.Members {
		full[m.DiskID] = true
	}
	var wrote int64
	writeFault = func(id string, n int64) error {
		if full[id] {
			wrote += n
			if wrote > 1<<20 {
				return syscall.ENOSPC
			}
		}
		return nil
	}
	defer func() { writeFault = nil }()
	p := filepath.Join(t.TempDir(), "src.bin")
	data := []byte(strings.Repeat("y", 4<<20))
	os.WriteFile(p, data, 0o600)
	fh, _ := os.Open(p)
	defer fh.Close()
	f, err := a.Put(PutReq{Project: "P", Name: "c.bin", Body: fh, User: "admin", Size: int64(len(data))})
	if err != nil {
		t.Fatal(err)
	}
	if f.SetID != s2.SetID || len(f.Notices) == 0 {
		t.Fatalf("set %s notices %v", f.SetID, f.Notices)
	}
	if got := readAll(t, a, f.ID); got != string(data) {
		t.Fatal("content differs after moving sets")
	}
	// the full disks were not marked failed
	for _, m := range s1.Members {
		if dd, _ := a.GetDisk(m.DiskID); dd.State == "FAILED" || dd.State == "SUSPECT" {
			t.Fatalf("a full disk must not be marked %s", dd.State)
		}
	}
	// a pure stream cannot be restarted: clear error
	wrote = 0
	for _, m := range s1.Members {
		a.DB.Exec(`UPDATE disks SET free_bytes=?, size_bytes=? WHERE disk_id=?`, int64(900<<20), int64(1800<<20), m.DiskID)
	}
	_, err = a.Put(PutReq{Project: "P", Name: "d.bin", Body: io.MultiReader(strings.NewReader(string(data))), User: "admin", Size: -1})
	if err == nil || !strings.Contains(err.Error(), "not enough space") {
		t.Fatalf("stream: %v", err)
	}
}
