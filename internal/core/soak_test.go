package core

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestSoak runs concurrent writers and readers for HEXARCH_SOAK_SECONDS (default 4) and
// verifies every byte read back. Run longer: HEXARCH_SOAK_SECONDS=600 go test -run Soak ./internal/core
func TestSoak(t *testing.T) {
	secs, _ := strconv.Atoi(os.Getenv("HEXARCH_SOAK_SECONDS"))
	if secs == 0 {
		secs = 4
	}
	a := newTestApp(t, 3)
	d := a.ListDisks(false)
	a.DB.SetSetting("default_profile", "P2")
	if _, err := a.CreateSet("P2", []string{d[0].DiskID, d[1].DiskID, d[2].DiskID}, "", "soak"); err != nil {
		t.Fatal(err)
	}
	type rec struct {
		id  string
		sum [32]byte
	}
	var mu sync.Mutex
	var recs []rec
	var writes, reads, bad, errs atomic.Int64
	stop := time.Now().Add(time.Duration(secs) * time.Second)
	var wg sync.WaitGroup
	for w := 0; w < 4; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; time.Now().Before(stop); i++ {
				b := make([]byte, 1000+i*37%200000)
				rand.Read(b)
				f, err := a.Put(PutReq{Project: "Soak", Name: fmt.Sprintf("w%d-%d.bin", w, i), Body: bytes.NewReader(b), User: "soak", Size: int64(len(b))})
				if err != nil {
					errs.Add(1)
					t.Logf("write: %v", err)
					continue
				}
				writes.Add(1)
				mu.Lock()
				recs = append(recs, rec{f.ID, sha256.Sum256(b)})
				mu.Unlock()
			}
		}(w)
	}
	for r := 0; r < 4; r++ {
		wg.Add(1)
		go func(r int) {
			defer wg.Done()
			for i := 0; time.Now().Before(stop); i++ {
				mu.Lock()
				if len(recs) == 0 {
					mu.Unlock()
					time.Sleep(5 * time.Millisecond)
					continue
				}
				x := recs[(i*7+r)%len(recs)]
				mu.Unlock()
				h, err := a.OpenFile(x.id)
				if err != nil {
					errs.Add(1)
					continue
				}
				hh := sha256.New()
				io.Copy(hh, h)
				h.Close()
				var got [32]byte
				copy(got[:], hh.Sum(nil))
				reads.Add(1)
				if got != x.sum {
					bad.Add(1)
				}
			}
		}(r)
	}
	wg.Wait()
	t.Logf("soak %ds: %d writes, %d verified reads, %d corrupt, %d errors", secs, writes.Load(), reads.Load(), bad.Load(), errs.Load())
	if bad.Load() > 0 || errs.Load() > 0 || writes.Load() == 0 {
		t.Fatal("soak failed")
	}
}

// TestBackupRestoreMatrix: for each profile, write files, snapshot, destroy the catalog rows, rebuild, verify bytes.
func TestBackupRestoreMatrix(t *testing.T) {
	for _, prof := range []struct {
		name  string
		disks int
	}{{"P1", 2}, {"P2", 3}} {
		t.Run(prof.name, func(t *testing.T) {
			a := newTestApp(t, 3)
			d := a.ListDisks(false)
			var ids []string
			for i := 0; i < prof.disks; i++ {
				ids = append(ids, d[i].DiskID)
			}
			a.DB.SetSetting("default_profile", prof.name)
			if _, err := a.CreateSet(prof.name, ids, "", "t"); err != nil {
				t.Fatal(err)
			}
			want := map[string][32]byte{}
			for i := 0; i < 12; i++ {
				b := make([]byte, 5000+i*1111)
				rand.Read(b)
				f, err := a.Put(PutReq{Project: "BR", Name: fmt.Sprintf("f%d.bin", i), Body: bytes.NewReader(b), User: "t", Size: int64(len(b))})
				if err != nil {
					t.Fatal(err)
				}
				want[f.ID] = sha256.Sum256(b)
			}
			if _, err := a.BackupCatalog("t"); err != nil {
				t.Fatal(err)
			}
			rep, err := a.RebuildCatalog("t")
			if err != nil || rep.Files != len(want) {
				t.Fatalf("rebuild: %v files=%v want %d", err, rep, len(want))
			}
			for id, sum := range want {
				h, err := a.OpenFile(id)
				if err != nil {
					t.Fatalf("open %s after rebuild: %v", id, err)
				}
				hh := sha256.New()
				io.Copy(hh, h)
				h.Close()
				var got [32]byte
				copy(got[:], hh.Sum(nil))
				if got != sum {
					t.Fatalf("content differs after rebuild: %s", id)
				}
			}
		})
	}
}
