package core

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"io"
	"os"
	"strconv"
	"strings"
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
