package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ed25519"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
)

// Release signing keys (ed25519), shared by cmd/hexsign, the release-keygen CLI
// and the on-device API. Format "HXKEY1:saltHex:nonceHex:ctHex" (PBKDF2-SHA256,
// 600k iterations, AES-256-GCM). Plain hex key files from older releases still
// load for sign/verify via hexsign.
const (
	ReleaseKeyMagic      = "HXKEY1"
	releaseKeyIterations = 600000
	ReleaseKeyMinPass    = 12
)

// GenerateReleaseKeyPair returns (public, private).
func GenerateReleaseKeyPair() (ed25519.PublicKey, ed25519.PrivateKey, error) {
	return ed25519.GenerateKey(rand.Reader)
}

// SealReleaseKey encrypts a private key with a passphrase.
func SealReleaseKey(priv ed25519.PrivateKey, pass string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	k, err := pbkdf2.Key(sha256.New, pass, salt, releaseKeyIterations, 32)
	if err != nil {
		return "", err
	}
	blk, err := aes.NewCipher(k)
	if err != nil {
		return "", err
	}
	g, err := cipher.NewGCM(blk)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, g.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	ct := g.Seal(nil, nonce, priv, []byte(ReleaseKeyMagic))
	return ReleaseKeyMagic + ":" + hex.EncodeToString(salt) + ":" + hex.EncodeToString(nonce) + ":" + hex.EncodeToString(ct) + "\n", nil
}

// IsSealedReleaseKey reports whether the file content is an encrypted key.
func IsSealedReleaseKey(txt string) bool { return strings.HasPrefix(txt, ReleaseKeyMagic+":") }

// OpenReleaseKey decrypts a sealed private key.
func OpenReleaseKey(txt, pass string) (ed25519.PrivateKey, error) {
	p := strings.Split(strings.TrimSpace(txt), ":")
	if len(p) != 4 || p[0] != ReleaseKeyMagic {
		return nil, fmt.Errorf("not an encrypted HexArch key file")
	}
	salt, e1 := hex.DecodeString(p[1])
	nonce, e2 := hex.DecodeString(p[2])
	ct, e3 := hex.DecodeString(p[3])
	if e1 != nil || e2 != nil || e3 != nil {
		return nil, fmt.Errorf("key file is damaged")
	}
	k, err := pbkdf2.Key(sha256.New, pass, salt, releaseKeyIterations, 32)
	if err != nil {
		return nil, err
	}
	blk, err := aes.NewCipher(k)
	if err != nil {
		return nil, err
	}
	g, err := cipher.NewGCM(blk)
	if err != nil {
		return nil, err
	}
	if len(nonce) != g.NonceSize() || len(salt) < 8 {
		return nil, fmt.Errorf("key file is damaged")
	}
	pt, err := g.Open(nil, nonce, ct, []byte(ReleaseKeyMagic))
	if err != nil {
		return nil, fmt.Errorf("wrong passphrase or damaged key file")
	}
	return ed25519.PrivateKey(pt), nil
}

// ReleaseFingerprint is the SHA-256 of the public key, hex.
func ReleaseFingerprint(pub ed25519.PublicKey) string {
	fp := sha256.Sum256(pub)
	return hex.EncodeToString(fp[:])
}
