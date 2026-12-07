// Package upgrade installs a signed offline release package with automatic rollback.
package upgrade

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

//go:embed release.pub
var embeddedPub string

// EmbeddedPublicKey is the release public key compiled into this binary.
func EmbeddedPublicKey() ed25519.PublicKey {
	b, _ := hex.DecodeString(strings.TrimSpace(embeddedPub))
	return ed25519.PublicKey(b)
}

// Verify checks the ed25519 signature on the sums file and the package's sha256 against it.
func Verify(pkg, sums, sig string, pub ed25519.PublicKey) error {
	sd, err := os.ReadFile(sums)
	if err != nil {
		return fmt.Errorf("checksum file: %w", err)
	}
	sb, err := os.ReadFile(sig)
	if err != nil {
		return fmt.Errorf("signature file: %w", err)
	}
	raw, err := hex.DecodeString(strings.TrimSpace(string(sb)))
	if err != nil || len(pub) != ed25519.PublicKeySize || !ed25519.Verify(pub, sd, raw) {
		return errors.New("signature check FAILED: the checksum list was not signed by the HexArch release key")
	}
	want := ""
	sc := bufio.NewScanner(strings.NewReader(string(sd)))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 2 && strings.TrimPrefix(f[1], "*") == filepath.Base(pkg) {
			want = f[0]
		}
	}
	if want == "" {
		return fmt.Errorf("%s is not listed in the signed checksum file", filepath.Base(pkg))
	}
	got, err := fileSHA(pkg)
	if err != nil {
		return err
	}
	if !strings.EqualFold(got, want) {
		return errors.New("checksum FAILED: the package differs from the signed release")
	}
	return nil
}

func fileSHA(p string) (string, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// ExtractBinary pulls the hexarch executable out of a .tar.gz or .zip release into dstDir.
func ExtractBinary(pkg, dstDir string) (string, error) {
	out := filepath.Join(dstDir, "hexarch.new")
	isExe := func(n string) bool {
		b := filepath.Base(n)
		return b == "hexarch" || b == "hexarch.exe"
	}
	write := func(r io.Reader) error {
		f, err := os.OpenFile(out, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
		if err != nil {
			return err
		}
		if _, err := io.Copy(f, r); err != nil {
			f.Close()
			return err
		}
		return f.Close()
	}
	if strings.HasSuffix(pkg, ".zip") {
		z, err := zip.OpenReader(pkg)
		if err != nil {
			return "", err
		}
		defer z.Close()
		for _, f := range z.File {
			if isExe(f.Name) && !f.FileInfo().IsDir() {
				rc, err := f.Open()
				if err != nil {
					return "", err
				}
				defer rc.Close()
				return out, write(rc)
			}
		}
		return "", errors.New("no hexarch executable in the package")
	}
	f, err := os.Open(pkg)
	if err != nil {
		return "", err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return "", err
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return "", errors.New("no hexarch executable in the package")
		}
		if err != nil {
			return "", err
		}
		if h.Typeflag == tar.TypeReg && isExe(h.Name) {
			return out, write(tr)
		}
	}
}

// Options controls Apply. Hooks make it testable.
type Options struct {
	Target  string        // installed binary to replace
	NewBin  string        // verified new binary
	Backup  func() error  // catalog backup (optional)
	Restart func() error  // restart the service (optional)
	Health  func() error  // must return nil when the new version is healthy
	Wait    time.Duration // how long to wait for Health
	Log     func(string, ...any)
	Sleep   func(time.Duration)
}

// Result of Apply.
type Result struct {
	RolledBack bool
	BackupPath string
}

func copyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, dst)
}

// Apply backs up, swaps the binary, restarts and checks health. On any failure it restores the old binary.
func Apply(o Options) (*Result, error) {
	if o.Log == nil {
		o.Log = func(string, ...any) {}
	}
	if o.Sleep == nil {
		o.Sleep = time.Sleep
	}
	if o.Wait == 0 {
		o.Wait = 60 * time.Second
	}
	st, err := os.Stat(o.Target)
	if err != nil {
		return nil, fmt.Errorf("installed binary: %w", err)
	}
	res := &Result{BackupPath: o.Target + ".rollback"}
	if o.Backup != nil {
		o.Log("backing up the catalog")
		if err := o.Backup(); err != nil {
			return nil, fmt.Errorf("catalog backup failed, upgrade not started: %w", err)
		}
	}
	o.Log("keeping the current binary at %s", res.BackupPath)
	if err := copyFile(o.Target, res.BackupPath, st.Mode()); err != nil {
		return nil, err
	}
	o.Log("installing the new binary")
	if err := copyFile(o.NewBin, o.Target, 0o755); err != nil {
		copyFile(res.BackupPath, o.Target, st.Mode())
		return nil, err
	}
	rollback := func(why error) (*Result, error) {
		o.Log("FAILED (%v): restoring the previous version", why)
		if err := copyFile(res.BackupPath, o.Target, st.Mode()); err != nil {
			return res, fmt.Errorf("upgrade failed (%v) AND rollback failed: %w. Restore %s by hand", why, err, res.BackupPath)
		}
		if o.Restart != nil {
			o.Restart()
		}
		res.RolledBack = true
		return res, fmt.Errorf("upgrade failed and was rolled back: %w", why)
	}
	if o.Restart != nil {
		o.Log("restarting the service")
		if err := o.Restart(); err != nil {
			return rollback(err)
		}
	}
	if o.Health != nil {
		deadline := time.Now().Add(o.Wait)
		var last error
		for {
			if last = o.Health(); last == nil {
				break
			}
			if time.Now().After(deadline) {
				return rollback(fmt.Errorf("new version not healthy: %w", last))
			}
			o.Sleep(2 * time.Second)
		}
	}
	o.Log("upgrade complete")
	return res, nil
}
