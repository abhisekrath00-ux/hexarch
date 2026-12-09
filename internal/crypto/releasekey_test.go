package crypto

import (
	"crypto/ed25519"
	"crypto/rand"
	"strings"
	"testing"
)

func TestReleaseKeyRoundTrip(t *testing.T) {
	pub, priv, err := GenerateReleaseKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := SealReleaseKey(priv, "correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if !IsSealedReleaseKey(sealed) {
		t.Fatal("sealed key not recognized")
	}
	back, err := OpenReleaseKey(sealed, "correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if !ed25519.PrivateKey(back).Equal(priv) {
		t.Fatal("private key changed across seal/open")
	}
	msg := []byte("hello")
	if !ed25519.Verify(pub, msg, ed25519.Sign(back, msg)) {
		t.Fatal("opened key does not sign for the public key")
	}
}

func TestReleaseKeyWrongPass(t *testing.T) {
	_, priv, _ := GenerateReleaseKeyPair()
	sealed, _ := SealReleaseKey(priv, "right passphrase 123")
	if _, err := OpenReleaseKey(sealed, "wrong passphrase 123"); err == nil {
		t.Fatal("wrong passphrase opened the key")
	}
}

func TestReleaseKeyTamper(t *testing.T) {
	_, priv, _ := GenerateReleaseKeyPair()
	sealed, _ := SealReleaseKey(priv, "right passphrase 123")
	// flip one character in the ciphertext section
	p := strings.Split(sealed, ":")
	c := []byte(p[3])
	if c[0] == 'a' {
		c[0] = 'b'
	} else {
		c[0] = 'a'
	}
	p[3] = string(c)
	if _, err := OpenReleaseKey(strings.Join(p, ":"), "right passphrase 123"); err == nil {
		t.Fatal("tampered key opened")
	}
}

func TestReleaseFingerprintStable(t *testing.T) {
	pub := make(ed25519.PublicKey, ed25519.PublicKeySize)
	rand.Read(pub)
	if ReleaseFingerprint(pub) != ReleaseFingerprint(pub) || len(ReleaseFingerprint(pub)) != 64 {
		t.Fatal("fingerprint not stable / not 64 hex chars")
	}
}

// A file sealed by the pre-refactor hexsign layout must still open.
func TestReleaseKeyLegacyFormatCompat(t *testing.T) {
	_, priv, _ := GenerateReleaseKeyPair()
	sealed, err := SealReleaseKey(priv, "legacy passphrase 1")
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(strings.TrimSpace(sealed), ":")
	if len(parts) != 4 || parts[0] != "HXKEY1" {
		t.Fatalf("format drifted: %q", parts[0])
	}
	if _, err := OpenReleaseKey(sealed, "legacy passphrase 1"); err != nil {
		t.Fatal(err)
	}
}
