package core

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/hexmon/hexarch/internal/crypto"
)

func (a *App) loadKeyring() {
	raw := a.DB.GetMeta("keyring")
	if raw == "" {
		return
	}
	if kr, err := crypto.ParseKeyring([]byte(raw)); err == nil {
		a.keyring = kr
	}
}

type KeyStatus struct {
	Initialized bool   `json:"initialized"`
	Mode        string `json:"mode"`
	Unlocked    bool   `json:"unlocked"`
	K           int    `json:"k,omitempty"`
	Shares      int    `json:"shares,omitempty"`
	KeyID       string `json:"key_id"`
	Created     string `json:"created"`
}

func (a *App) KeyStatus() KeyStatus {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.keyring == nil {
		return KeyStatus{}
	}
	return KeyStatus{Initialized: true, Mode: a.keyring.Mode, Unlocked: a.dk != nil, K: a.keyring.K, Shares: a.keyring.Shares, KeyID: a.keyring.KeyID, Created: a.keyring.Created}
}

// InitKeyring creates the key ring. mode is "passphrase" (secret = passphrase) or
// "shamir" (k of n custodians). The returned shares are shown once and never stored.
func (a *App) InitKeyring(mode, passphrase string, k, n int, user string) ([]string, error) {
	if a.IsStandby() {
		return nil, ErrStandby
	}
	a.mu.Lock()
	if a.keyring != nil {
		a.mu.Unlock()
		return nil, errors.New("key ring already exists; rotating the data key is not supported, it would require re-encrypting all data")
	}
	a.mu.Unlock()
	var kr *crypto.Keyring
	var dk []byte
	var shares []string
	var err error
	switch mode {
	case "passphrase":
		kr, dk, err = crypto.NewPassphraseKeyring(passphrase)
	case "shamir":
		kr, dk, shares, err = crypto.NewShamirKeyring(k, n)
	default:
		err = errors.New("mode must be passphrase or shamir")
	}
	if err != nil {
		return nil, err
	}
	a.DB.SetMeta("keyring", string(kr.JSON()))
	a.mu.Lock()
	a.keyring, a.dk = kr, dk
	a.mu.Unlock()
	a.writeKeyringToDisks()
	a.Audit(user, "", "keys.init", kr.KeyID, "ok", "mode="+mode)
	return shares, nil
}

func (a *App) writeKeyringToDisks() {
	kr := a.keyringJSON()
	if kr == nil {
		return
	}
	for _, d := range a.ListDisks(false) {
		if d.State == "ONLINE" || d.State == "REBUILDING" {
			WriteFileAtomic(filepath.Join(d.MountPath, "_ARCHIVE", "keyring.json"), kr, 0o644)
			a.copyDecryptTool(d.MountPath)
		}
	}
}

func (a *App) UnlockKeys(secret []string, user string) error {
	a.mu.RLock()
	kr := a.keyring
	a.mu.RUnlock()
	if kr == nil {
		return errors.New("no key ring: initialize encryption first")
	}
	dk, err := kr.Unlock(secret)
	if err != nil {
		a.Audit(user, "", "keys.unlock", kr.KeyID, "fail", "")
		return err
	}
	a.mu.Lock()
	a.dk = dk
	a.mu.Unlock()
	a.ClearAlert("keys.locked")
	a.Audit(user, "", "keys.unlock", kr.KeyID, "ok", "")
	return nil
}

// ChangePassphrase sets a new passphrase. The old one is checked first. Files are not re-encrypted.
// Disks that are offline keep the old key ring file until they are back and rewritten.
func (a *App) ChangePassphrase(current, next, user string) error {
	a.mu.RLock()
	kr := a.keyring
	a.mu.RUnlock()
	if kr == nil {
		return errors.New("no key ring: set up encryption first")
	}
	dk, err := kr.Unlock([]string{current})
	if err != nil {
		a.Audit(user, "", "keys.passphrase", kr.KeyID, "fail", "wrong current passphrase")
		return errors.New("the current passphrase is wrong")
	}
	nk, err := kr.RewrapPassphrase(dk, next)
	if err != nil {
		return err
	}
	a.DB.SetMeta("keyring", string(nk.JSON()))
	a.mu.Lock()
	a.keyring, a.dk = nk, dk
	a.mu.Unlock()
	a.writeKeyringToDisks()
	a.Audit(user, "", "keys.passphrase", nk.KeyID, "ok", "passphrase changed")
	return nil
}

// KeyringBackup returns the key ring file. It holds only the wrapped data key: useless without the passphrase or shares.
func (a *App) KeyringBackup(user string) ([]byte, error) {
	kr := a.keyringJSON()
	if kr == nil {
		return nil, errors.New("no key ring yet")
	}
	a.Audit(user, "", "keys.backup", "", "ok", "key ring file downloaded")
	return kr, nil
}

// EncryptionDefault says whether every new file is encrypted (setting encryption_mode).
func (a *App) EncryptionDefault() bool {
	m := a.DB.Setting("encryption_mode")
	return m == "M2" || m == "M1+M2"
}

// SetEncryptionDefault turns encryption of all new files on or off. Turning it on needs an unlocked key ring.
// Existing files keep the form they were stored in.
func (a *App) SetEncryptionDefault(on bool, user string) error {
	if on {
		if _, _, err := a.dataKey(); err != nil {
			return errors.New("set up the key ring and unlock it first")
		}
		a.DB.SetSetting("encryption_mode", "M2")
	} else {
		a.DB.SetSetting("encryption_mode", "M0")
	}
	a.Audit(user, "", "keys.default", "", "ok", fmt.Sprintf("encrypt all new files = %v", on))
	return nil
}

// EncryptionOverview is the data for the Encryption page.
func (a *App) EncryptionOverview() map[string]any {
	var enc, total int64
	a.DB.QueryRow(`SELECT count(*) FROM files WHERE deleted=0 AND is_current=1`).Scan(&total)
	a.DB.QueryRow(`SELECT count(*) FROM files WHERE deleted=0 AND is_current=1 AND enc=1`).Scan(&enc)
	pol := []string{}
	for _, p := range a.ListPolicies() {
		if p.Encrypt && p.Enabled {
			pol = append(pol, p.Name)
		}
	}
	a.mu.RLock()
	pqc := a.keyring != nil && a.keyring.PQC != nil
	a.mu.RUnlock()
	return map[string]any{"suite": a.EncryptionSuite(), "pqc_keys": pqc, "suites": crypto.Suites, "status": a.KeyStatus(), "encrypt_all_new": a.EncryptionDefault(), "policies": pol, "encrypted_files": enc, "total_files": total}
}

// EncryptionSuite is the algorithm suite used for new encrypted files.
func (a *App) EncryptionSuite() string {
	s := a.DB.Setting("encryption_suite")
	if !crypto.ValidSuite(s) {
		return crypto.SuiteAESGCM
	}
	return s
}

// pqcPublic returns the hybrid public keys and key id. It works while the key ring is locked.
func (a *App) pqcPublic() (*crypto.PQCKeys, [8]byte, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	var id [8]byte
	if a.keyring == nil || a.keyring.PQC == nil {
		return nil, id, errors.New("post-quantum keys are not set up: choose the suite on the Encryption page first")
	}
	id, _ = a.keyring.ID()
	return a.keyring.PQC, id, nil
}

// pqcPriv unseals the hybrid secret keys with the data key (key ring must be unlocked).
func (a *App) pqcPriv(dk []byte) (*crypto.HybridPriv, error) {
	a.mu.RLock()
	kr := a.keyring
	a.mu.RUnlock()
	if kr == nil || kr.PQC == nil {
		return nil, errors.New("this key ring has no post-quantum keys")
	}
	return kr.PQC.Priv(dk)
}

// SetEncryptionSuite picks the suite for new files. The key ring must be unlocked. Hybrid suites create the
// post-quantum key pair on first use. Files already stored keep their suite and stay readable.
func (a *App) SetEncryptionSuite(suite, user string) error {
	if !crypto.ValidSuite(suite) {
		return errors.New("unknown suite")
	}
	dk, _, err := a.dataKey()
	if err != nil {
		return errors.New("set up the key ring and unlock it first")
	}
	if crypto.IsHybrid(suite) {
		a.mu.Lock()
		if a.keyring.PQC == nil {
			p, err := crypto.NewPQCKeys(dk)
			if err != nil {
				a.mu.Unlock()
				return err
			}
			nk := *a.keyring
			nk.PQC = p
			a.keyring = &nk
			a.DB.SetMeta("keyring", string(nk.JSON()))
		}
		a.mu.Unlock()
		a.writeKeyringToDisks()
	}
	a.DB.SetSetting("encryption_suite", suite)
	a.Audit(user, "", "keys.suite", suite, "ok", "suite for new files")
	return nil
}

func (a *App) LockKeys(user string) {
	a.mu.Lock()
	a.dk = nil
	a.mu.Unlock()
	a.Audit(user, "", "keys.lock", "", "ok", "")
}

func (a *App) dataKey() ([]byte, [8]byte, error) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	var id [8]byte
	if a.keyring == nil {
		return nil, id, errors.New("encryption requested but no key ring exists: initialize encryption first")
	}
	if a.dk == nil {
		return nil, id, crypto.ErrLocked
	}
	id, _ = a.keyring.ID()
	return a.dk, id, nil
}

// StoreBitLockerKey keeps a disk's BitLocker recovery password sealed with the data key.
func (a *App) StoreBitLockerKey(diskID, recovery, note, user string) error {
	dk, _, err := a.dataKey()
	if err != nil {
		return err
	}
	s, err := crypto.SealSmall(dk, []byte(recovery))
	if err != nil {
		return err
	}
	_, err = a.DB.Exec(`INSERT INTO bitlocker_keys(disk_id,sealed,created,note) VALUES(?,?,?,?) ON CONFLICT(disk_id) DO UPDATE SET sealed=excluded.sealed,note=excluded.note,created=excluded.created`, diskID, s, now(), note)
	a.Audit(user, "", "keys.bitlocker.store", diskID, "ok", "")
	return err
}

func (a *App) RevealBitLockerKey(diskID, user string) (string, error) {
	dk, _, err := a.dataKey()
	if err != nil {
		return "", err
	}
	var s string
	if err := a.DB.QueryRow(`SELECT sealed FROM bitlocker_keys WHERE disk_id=?`, diskID).Scan(&s); err != nil {
		return "", errors.New("no recovery password stored for this disk")
	}
	b, err := crypto.OpenSmall(dk, s)
	a.Audit(user, "", "keys.bitlocker.reveal", diskID, "ok", "")
	return string(b), err
}

func (a *App) BitLockerStored() map[string]bool {
	out := map[string]bool{}
	rows, _ := a.DB.Query(`SELECT disk_id FROM bitlocker_keys`)
	if rows == nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		rows.Scan(&id)
		out[id] = true
	}
	return out
}

var _ = os.Remove
