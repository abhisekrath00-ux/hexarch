package api

import (
	"crypto/ed25519"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	"github.com/hexmon/hexarch/internal/crypto"
)

func TestReleaseKeyAPI(t *testing.T) {
	c, a := setup(t)

	// no key yet: GET is admin-only and reports absent
	c.must(401, "GET", "/api/v1/system/release-key", nil)
	m := c.must(200, "POST", "/api/v1/setup", map[string]any{"name": "admin", "password": "Adm1n-Passw0rd!"})
	tok := m["token"] // setup returns the user, not a token; sign in below
	_ = tok
	lm := c.must(200, "POST", "/api/v1/auth/login", map[string]any{"name": "admin", "password": "Adm1n-Passw0rd!"})
	c.tok = lm["token"].(string)

	st := c.must(200, "GET", "/api/v1/system/release-key", nil)
	if st["present"] != false {
		t.Fatalf("expected no key yet: %v", st)
	}

	// short passphrase rejected
	c.must(409, "POST", "/api/v1/system/release-key", map[string]any{"passphrase": "short"})

	// generate on-device
	g := c.must(200, "POST", "/api/v1/system/release-key", map[string]any{"passphrase": "device passphrase 123"})
	if g["present"] != true || len(g["fingerprint"].(string)) != 64 {
		t.Fatalf("bad generate response: %v", g)
	}

	// refuses to overwrite
	c.must(409, "POST", "/api/v1/system/release-key", map[string]any{"passphrase": "another passphrase 1"})

	st = c.must(200, "GET", "/api/v1/system/release-key", nil)
	if st["fingerprint"] != g["fingerprint"] {
		t.Fatal("fingerprint changed after refused overwrite")
	}

	// the on-device key signs and verifies exactly like a hexsign key
	keyPath := filepath.Join(a.Cfg.DataDir, "release.key")
	sealed, err := os.ReadFile(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	priv, err := crypto.OpenReleaseKey(string(sealed), "device passphrase 123")
	if err != nil {
		t.Fatal(err)
	}
	pub, _ := hex.DecodeString(g["public_key"].(string))
	msg := []byte("SHA256SUMS")
	if !ed25519.Verify(ed25519.PublicKey(pub), msg, ed25519.Sign(priv, msg)) {
		t.Fatal("on-device key does not sign for its public key")
	}
	if crypto.ReleaseFingerprint(ed25519.PublicKey(pub)) != g["fingerprint"] {
		t.Fatal("fingerprint mismatch")
	}
}

func TestReleaseKeyDuringSetup(t *testing.T) {
	c, a := setup(t)
	m := c.must(200, "POST", "/api/v1/setup", map[string]any{
		"name": "admin", "password": "Adm1n-Passw0rd!", "release_passphrase": "first run passphrase",
	})
	rk, ok := m["release_key"].(map[string]any)
	if !ok || rk["present"] != true {
		t.Fatalf("setup did not generate the key: %v", m)
	}
	if _, err := os.Stat(filepath.Join(a.Cfg.DataDir, "release.key")); err != nil {
		t.Fatal("release.key not written")
	}
}
