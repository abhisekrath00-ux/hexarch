package core

import (
	"crypto/ed25519"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/hexmon/hexarch/internal/crypto"
)

// On-device release signing key. Generated on the server itself (install script,
// CLI or API); the private key never leaves the device. See docs/RELEASE-KEY.md.

type ReleaseKeyInfo struct {
	Present     bool   `json:"present"`
	PublicKey   string `json:"public_key,omitempty"` // hex
	Fingerprint string `json:"fingerprint,omitempty"`
	Path        string `json:"path,omitempty"` // where the sealed private key lives
}

func (a *App) releaseKeyPaths() (string, string) {
	return filepath.Join(a.Cfg.DataDir, "release.key"), filepath.Join(a.Cfg.DataDir, "release.pub")
}

// ReleaseKeyStatus reports whether this device holds a release key.
func (a *App) ReleaseKeyStatus() ReleaseKeyInfo {
	keyPath, pubPath := a.releaseKeyPaths()
	info := ReleaseKeyInfo{Path: keyPath}
	b, err := os.ReadFile(pubPath)
	if err != nil {
		return info
	}
	pub, err := hex.DecodeString(strings.TrimSpace(string(b)))
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return info
	}
	if _, err := os.Stat(keyPath); err != nil {
		return info
	}
	info.Present = true
	info.PublicKey = hex.EncodeToString(pub)
	info.Fingerprint = crypto.ReleaseFingerprint(ed25519.PublicKey(pub))
	return info
}

// GenerateReleaseKey creates and seals a release key on this device. Refuses to
// overwrite an existing key. Returns the public info; the passphrase is never stored.
func (a *App) GenerateReleaseKey(pass string) (ReleaseKeyInfo, error) {
	if len(pass) < crypto.ReleaseKeyMinPass {
		return ReleaseKeyInfo{}, fmt.Errorf("passphrase too short (need %d+ characters)", crypto.ReleaseKeyMinPass)
	}
	keyPath, pubPath := a.releaseKeyPaths()
	if _, err := os.Stat(keyPath); err == nil {
		return ReleaseKeyInfo{}, fmt.Errorf("a release key already exists on this device (%s); refusing to overwrite", keyPath)
	}
	pub, priv, err := crypto.GenerateReleaseKeyPair()
	if err != nil {
		return ReleaseKeyInfo{}, err
	}
	sealed, err := crypto.SealReleaseKey(priv, pass)
	if err != nil {
		return ReleaseKeyInfo{}, err
	}
	if err := os.MkdirAll(a.Cfg.DataDir, 0o750); err != nil {
		return ReleaseKeyInfo{}, err
	}
	if err := os.WriteFile(keyPath, []byte(sealed), 0o600); err != nil {
		return ReleaseKeyInfo{}, err
	}
	if err := os.WriteFile(pubPath, []byte(hex.EncodeToString(pub)+"\n"), 0o644); err != nil {
		return ReleaseKeyInfo{}, err
	}
	return ReleaseKeyInfo{
		Present:     true,
		PublicKey:   hex.EncodeToString(pub),
		Fingerprint: crypto.ReleaseFingerprint(pub),
		Path:        keyPath,
	}, nil
}
