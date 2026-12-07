package upgrade

import (
	"archive/tar"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func mkPkg(t *testing.T, dir, content string) (pkg, sums, sig string, pub ed25519.PublicKey) {
	pkg = filepath.Join(dir, "hexarch-9.9.9-linux-amd64.tar.gz")
	f, _ := os.Create(pkg)
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	tw.WriteHeader(&tar.Header{Name: "hexarch-9.9.9-linux-amd64/hexarch", Mode: 0o755, Size: int64(len(content)), Typeflag: tar.TypeReg})
	tw.Write([]byte(content))
	tw.Close()
	gz.Close()
	f.Close()
	b, _ := os.ReadFile(pkg)
	h := sha256.Sum256(b)
	sums = filepath.Join(dir, "SHA256SUMS")
	body := []byte(hex.EncodeToString(h[:]) + "  " + filepath.Base(pkg) + "\n")
	os.WriteFile(sums, body, 0o644)
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	sig = sums + ".sig"
	os.WriteFile(sig, []byte(hex.EncodeToString(ed25519.Sign(priv, body))), 0o644)
	return
}

func TestVerifyAndExtract(t *testing.T) {
	d := t.TempDir()
	pkg, sums, sig, pub := mkPkg(t, d, "NEWBIN")
	if err := Verify(pkg, sums, sig, pub); err != nil {
		t.Fatal(err)
	}
	bin, err := ExtractBinary(pkg, d)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(bin); string(b) != "NEWBIN" {
		t.Fatal("wrong content")
	}
	// wrong key
	other, _, _ := ed25519.GenerateKey(rand.Reader)
	if Verify(pkg, sums, sig, other) == nil {
		t.Fatal("accepted a signature from another key")
	}
	// tampered package
	b, _ := os.ReadFile(pkg)
	b[len(b)/2] ^= 0xff
	os.WriteFile(pkg, b, 0o644)
	if Verify(pkg, sums, sig, pub) == nil {
		t.Fatal("accepted a tampered package")
	}
	// tampered checksum list
	os.WriteFile(sums, []byte("00  "+filepath.Base(pkg)+"\n"), 0o644)
	if Verify(pkg, sums, sig, pub) == nil {
		t.Fatal("accepted a tampered checksum list")
	}
	if len(EmbeddedPublicKey()) != ed25519.PublicKeySize {
		t.Fatal("embedded key invalid")
	}
}

func setup(t *testing.T) (target, newbin string) {
	d := t.TempDir()
	target = filepath.Join(d, "hexarch")
	newbin = filepath.Join(d, "new")
	os.WriteFile(target, []byte("OLD"), 0o755)
	os.WriteFile(newbin, []byte("NEW"), 0o755)
	return
}

func read(p string) string { b, _ := os.ReadFile(p); return string(b) }

func TestApplySuccess(t *testing.T) {
	target, nb := setup(t)
	restarts := 0
	r, err := Apply(Options{Target: target, NewBin: nb, Restart: func() error { restarts++; return nil }, Health: func() error { return nil }})
	if err != nil || r.RolledBack || read(target) != "NEW" || read(target+".rollback") != "OLD" || restarts != 1 {
		t.Fatalf("%v %+v %s", err, r, read(target))
	}
}

func TestApplyRollsBackWhenUnhealthy(t *testing.T) {
	target, nb := setup(t)
	restarts := 0
	r, err := Apply(Options{Target: target, NewBin: nb, Wait: 50 * time.Millisecond, Sleep: func(time.Duration) { time.Sleep(20 * time.Millisecond) },
		Restart: func() error { restarts++; return nil }, Health: func() error { return errors.New("503") }})
	if err == nil || !r.RolledBack || read(target) != "OLD" || restarts != 2 {
		t.Fatalf("expected rollback: %v %+v bin=%s restarts=%d", err, r, read(target), restarts)
	}
}

func TestApplyRollsBackWhenRestartFails(t *testing.T) {
	target, nb := setup(t)
	n := 0
	r, err := Apply(Options{Target: target, NewBin: nb, Restart: func() error {
		n++
		if n == 1 {
			return errors.New("systemctl failed")
		}
		return nil
	}})
	if err == nil || !r.RolledBack || read(target) != "OLD" {
		t.Fatalf("%v %+v", err, r)
	}
}

func TestApplyBackupFailureStopsBeforeChange(t *testing.T) {
	target, nb := setup(t)
	_, err := Apply(Options{Target: target, NewBin: nb, Backup: func() error { return errors.New("disk full") }})
	if err == nil || read(target) != "OLD" {
		t.Fatal("upgrade started despite failed backup")
	}
}
