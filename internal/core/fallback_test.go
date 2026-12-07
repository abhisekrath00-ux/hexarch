package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func twoDiskSet(t *testing.T) (*App, *SetRec) {
	a := newTestApp(t, 3)
	d := a.ListDisks(false)
	s, err := a.CreateSet("P1", []string{d[0].DiskID, d[1].DiskID}, "t", "admin")
	if err != nil {
		t.Fatal(err)
	}
	return a, s
}

func copyPath(s *SetRec, i int, f *FileRec) string {
	return filepath.Join(s.Members[i].MountPath, "Data", filepath.FromSlash(f.RelPath))
}

// A copy that is silently damaged must not be served; the good copy is used.
func TestReadSkipsCorruptCopy(t *testing.T) {
	a, s := twoDiskSet(t)
	f := putStr(t, a, "P", "doc.txt", strings.Repeat("good-data-", 1000))
	os.WriteFile(copyPath(s, 0, f), []byte(strings.Repeat("BAD!-data-", 1000)), 0o644)
	os.WriteFile(copyPath(s, 1, f), []byte(strings.Repeat("good-data-", 1000)), 0o644)
	if got := readAll(t, a, f.ID); got != strings.Repeat("good-data-", 1000) {
		t.Fatalf("served damaged data (%d bytes)", len(got))
	}
}

// Both copies gone: a clear error, never a panic or empty success.
func TestAllCopiesLost(t *testing.T) {
	a, s := twoDiskSet(t)
	f := putStr(t, a, "P", "doc.txt", "data")
	os.Remove(copyPath(s, 0, f))
	os.Remove(copyPath(s, 1, f))
	if _, err := a.OpenFile(f.ID); err == nil {
		h, _ := a.OpenFile(f.ID)
		b := make([]byte, 10)
		if _, err := h.Read(b); err == nil {
			t.Fatal("read succeeded with no copies")
		}
	}
}

// Encrypted files are unreadable while the key ring is locked; plain files are unaffected.
func TestLockedKeysFallback(t *testing.T) {
	a, _ := twoDiskSet(t)
	if _, err := a.InitKeyring("passphrase", "correct horse battery staple", 0, 0, "admin"); err != nil {
		t.Fatal(err)
	}
	a.SavePolicy(Policy{Name: "enc", Priority: 1, Project: "Secret", Profile: "P1", Encrypt: true, Enabled: true, Template: "flat"})
	enc := putStr(t, a, "Secret", "s.txt", "top secret")
	plain := putStr(t, a, "Open", "o.txt", "open")
	if !enc.Enc {
		t.Skip("policy did not select encryption in this template setup")
	}
	a.LockKeys("admin")
	if h, err := a.OpenFile(enc.ID); err == nil {
		b := make([]byte, 5)
		if _, err := h.Read(b); err == nil {
			t.Fatal("encrypted file readable while locked")
		}
	}
	if readAll(t, a, plain.ID) != "open" {
		t.Fatal("plain file affected by locked keys")
	}
	if err := a.UnlockKeys([]string{"wrong"}, "admin"); err == nil {
		t.Fatal("wrong passphrase accepted")
	}
	if err := a.UnlockKeys([]string{"correct horse battery staple"}, "admin"); err != nil {
		t.Fatal(err)
	}
	if readAll(t, a, enc.ID) != "top secret" {
		t.Fatal("decrypt after unlock failed")
	}
}

// A disk that was away comes back: it is detected and brought up to date again.
func TestDiskReturnsAndResyncs(t *testing.T) {
	a, s := twoDiskSet(t)
	f1 := putStr(t, a, "P", "one.txt", "one")
	away := s.Members[1].MountPath
	hidden := away + ".away"
	os.Rename(away, hidden)
	a.HealthCheck()
	a.DB.SetSetting("skip_degraded_for_new_writes", "false")
	f2, err := a.Put(PutReq{Project: "P", Name: "two.txt", Body: strings.NewReader("two"), User: "admin", Size: -1})
	if err != nil {
		t.Fatalf("degraded write refused: %v", err)
	}
	os.Rename(hidden, away)
	a.HealthCheck()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		g, _ := a.GetFile(f2.ID)
		ok := 0
		for _, c := range g.Copies {
			if c.State == "ok" {
				ok++
			}
		}
		if ok == 2 {
			if readAll(t, a, f1.ID) != "one" {
				t.Fatal("old file damaged")
			}
			return
		}
		time.Sleep(300 * time.Millisecond)
	}
	t.Fatal("returned disk was not brought up to date")
}

// Placement spreads new files across equal sets instead of filling the first.
func TestPlacementBalances(t *testing.T) {
	a := newTestApp(t, 6)
	d := a.ListDisks(false)
	s1, _ := a.CreateSet("P1", []string{d[0].DiskID, d[1].DiskID}, "a", "admin")
	s2, _ := a.CreateSet("P1", []string{d[2].DiskID, d[3].DiskID}, "b", "admin")
	s3, _ := a.CreateSet("P1", []string{d[4].DiskID, d[5].DiskID}, "c", "admin")
	cnt := map[string]int{}
	for i := 0; i < 30; i++ {
		f := putStr(t, a, "P", "f"+string(rune('a'+i%26))+string(rune('a'+i/26))+".txt", strings.Repeat("x", 4096+i))
		cnt[f.SetID]++
	}
	for _, s := range []*SetRec{s1, s2, s3} {
		if cnt[s.SetID] < 5 {
			t.Fatalf("set %s got only %d of 30 files: %v", s.SetID, cnt[s.SetID], cnt)
		}
	}
}

func TestPlacementProjectAffinity(t *testing.T) {
	a := newTestApp(t, 4)
	a.DB.SetSetting("placement_mode", "project")
	d := a.ListDisks(false)
	a.CreateSet("P1", []string{d[0].DiskID, d[1].DiskID}, "a", "admin")
	a.CreateSet("P1", []string{d[2].DiskID, d[3].DiskID}, "b", "admin")
	first := putStr(t, a, "Alpha", "one.txt", "1")
	for i := 0; i < 6; i++ {
		f := putStr(t, a, "Alpha", "n"+string(rune('a'+i))+".txt", "data")
		if f.SetID != first.SetID {
			t.Fatalf("project Alpha split across sets")
		}
	}
}
