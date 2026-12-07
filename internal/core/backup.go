package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Data backup to an external drive. The archive disks hold the copies; this is the extra, separate,
// offline-able copy for disaster recovery. The target is a folder (an NTFS or ext4 drive mounted
// on the server). Files are copied as stored (encrypted files stay encrypted), incrementally,
// verified by SHA-256, with the catalog snapshot beside them. Layout:
//
//	<target>/HEXARCH-BACKUP.json   marker and last run summary
//	<target>/Data/<same relative path as on the archive disks>
//	<target>/catalog/catalog-<time>.db.gz
type BackupStatus struct {
	Running   bool   `json:"running"`
	Started   int64  `json:"started"`
	Finished  int64  `json:"finished"`
	Target    string `json:"target"`
	Copied    int    `json:"copied"`
	Skipped   int    `json:"skipped"`
	Failed    int    `json:"failed"`
	Bytes     int64  `json:"bytes"`
	Total     int    `json:"total"`
	LastError string `json:"last_error"`
	Last      string `json:"last_result"` // ok, partial, failed
}

var backupMu sync.Mutex
var backupSt BackupStatus

func (a *App) BackupStatus() BackupStatus {
	backupMu.Lock()
	defer backupMu.Unlock()
	st := backupSt
	if st.Finished == 0 && !st.Running {
		json.Unmarshal([]byte(a.DB.GetMeta("backup_last")), &st)
	}
	st.Target = a.DB.Setting("backup_target")
	return st
}

func (a *App) backupTargetOK(target string) error {
	if target == "" {
		return errors.New("no backup target is set (setting backup_target)")
	}
	abs, err := filepath.Abs(target)
	if err != nil {
		return err
	}
	st, err := os.Stat(abs)
	if err != nil || !st.IsDir() {
		return fmt.Errorf("backup target %s is not an available folder (is the external drive mounted?)", abs)
	}
	for _, d := range a.ListDisks(false) {
		if d.MountPath != "" && (abs == d.MountPath || strings.HasPrefix(abs, d.MountPath+string(os.PathSeparator))) {
			return errors.New("the backup target is on an archive disk; use a separate drive")
		}
	}
	probe := filepath.Join(abs, ".hexarch-write-test")
	if err := os.WriteFile(probe, []byte("x"), 0o644); err != nil {
		return fmt.Errorf("backup target is not writable: %w", err)
	}
	os.Remove(probe)
	return nil
}

// RunBackup starts a backup in the background. Only one runs at a time.
func (a *App) RunBackup(user string) error {
	target := a.DB.Setting("backup_target")
	if err := a.backupTargetOK(target); err != nil {
		return err
	}
	backupMu.Lock()
	if backupSt.Running {
		backupMu.Unlock()
		return errors.New("a backup is already running")
	}
	backupSt = BackupStatus{Running: true, Started: now(), Target: target}
	backupMu.Unlock()
	a.Audit(user, "", "backup.start", target, "ok", "")
	a.Go(func(ctx_ context.Context) { a.doBackup(target, user) })
	return nil
}

func (a *App) doBackup(target, user string) {
	upd := func(f func(s *BackupStatus)) { backupMu.Lock(); f(&backupSt); backupMu.Unlock() }
	finish := func(res, errMsg string) {
		upd(func(s *BackupStatus) { s.Running, s.Finished, s.Last, s.LastError = false, now(), res, errMsg })
		backupMu.Lock()
		b, _ := json.Marshal(backupSt)
		st := backupSt
		backupMu.Unlock()
		a.DB.SetMeta("backup_last", string(b))
		os.WriteFile(filepath.Join(target, "HEXARCH-BACKUP.json"), b, 0o644)
		a.Audit(user, "", "backup.finish", target, res, fmt.Sprintf("copied %d skipped %d failed %d", st.Copied, st.Skipped, st.Failed))
		if res == "ok" {
			a.ClearAlert("backup.failed")
		} else {
			a.Alert("WARNING", "backup.failed", "Backup", fmt.Sprintf("The data backup to %s finished with problems: %s (failed files: %d).", target, errMsg, st.Failed), "Check the backup drive is mounted and has space, then run the backup again; it continues where it stopped.", "backup.failed")
		}
	}
	rows, err := a.DB.Query(`SELECT ` + fileCols + ` FROM files WHERE deleted=0 ORDER BY upload_ts`)
	if err != nil {
		finish("failed", err.Error())
		return
	}
	var files []*FileRec
	for rows.Next() {
		if f, err := scanFile(rows); err == nil {
			files = append(files, f)
		}
	}
	rows.Close()
	upd(func(s *BackupStatus) { s.Total = len(files) })
	var firstErr string
	for _, f := range files {
		if a.ctx.Err() != nil {
			finish("partial", "stopped: HexArch is shutting down")
			return
		}
		dst := filepath.Join(target, "Data", filepath.FromSlash(f.RelPath))
		if st, err := os.Stat(dst); err == nil && st.Size() == f.Size {
			upd(func(s *BackupStatus) { s.Skipped++ })
			continue
		}
		n, err := a.backupOne(f, dst)
		if err != nil {
			if firstErr == "" {
				firstErr = fmt.Sprintf("%s: %v", f.RelPath, err)
			}
			upd(func(s *BackupStatus) { s.Failed++ })
			continue
		}
		upd(func(s *BackupStatus) { s.Copied++; s.Bytes += n })
	}
	// catalog snapshot beside the data
	if err := a.catalogSnapshotTo(filepath.Join(target, "catalog")); err != nil && firstErr == "" {
		firstErr = "catalog snapshot: " + err.Error()
		upd(func(s *BackupStatus) { s.Failed++ })
	}
	if firstErr != "" {
		finish("partial", firstErr)
		return
	}
	finish("ok", "")
}

func (a *App) catalogSnapshotTo(dir string) error {
	os.MkdirAll(dir, 0o755)
	tmp := filepath.Join(dir, fmt.Sprintf(".snap-%d.db", time.Now().UnixNano()))
	if err := a.DB.snapshotTo(tmp); err != nil {
		return err
	}
	defer os.Remove(tmp)
	name := fmt.Sprintf("catalog-%s-seq%d.db.gz", time.Now().UTC().Format("20060102T150405Z"), a.DB.MetaInt("seq"))
	return gzipFile(tmp, filepath.Join(dir, name))
}

// backupOne copies the stored bytes of a file from a healthy copy and verifies the hash.
func (a *App) backupOne(f *FileRec, dst string) (int64, error) {
	var lastErr error = ErrNoCopy
	for _, d := range a.fileCopyDisks(f.ID) {
		src := filepath.Join(d.MountPath, "Data", filepath.FromSlash(f.RelPath))
		n, err := copyVerified(src, dst, f.SHA256)
		if err == nil {
			return n, nil
		}
		lastErr = err
	}
	return 0, lastErr
}

func copyVerified(src, dst, want string) (int64, error) {
	in, err := os.Open(src)
	if err != nil {
		return 0, err
	}
	defer in.Close()
	os.MkdirAll(filepath.Dir(dst), 0o755)
	tmp := dst + ".part"
	out, err := os.Create(tmp)
	if err != nil {
		return 0, err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(out, h), in)
	if err == nil {
		err = out.Sync()
	}
	out.Close()
	if err == nil && want != "" && hex.EncodeToString(h.Sum(nil)) != want {
		err = errors.New("checksum mismatch: the source copy is damaged")
	}
	if err != nil {
		os.Remove(tmp)
		return 0, err
	}
	return n, os.Rename(tmp, dst)
}

// BackupVerify re-reads the backup drive and checks every file against the catalog.
func (a *App) BackupVerify() (checked, bad int, firstBad string, err error) {
	target := a.DB.Setting("backup_target")
	if err = a.backupTargetOK(target); err != nil {
		return
	}
	rows, e := a.DB.Query(`SELECT ` + fileCols + ` FROM files WHERE deleted=0`)
	if e != nil {
		return 0, 0, "", e
	}
	var files []*FileRec
	for rows.Next() {
		if f, e := scanFile(rows); e == nil {
			files = append(files, f)
		}
	}
	rows.Close()
	for _, f := range files {
		p := filepath.Join(target, "Data", filepath.FromSlash(f.RelPath))
		in, e := os.Open(p)
		if e != nil {
			bad++
			if firstBad == "" {
				firstBad = f.RelPath + " (missing)"
			}
			continue
		}
		h := sha256.New()
		_, e = io.Copy(h, in)
		in.Close()
		checked++
		if e != nil || hex.EncodeToString(h.Sum(nil)) != f.SHA256 {
			bad++
			if firstBad == "" {
				firstBad = f.RelPath + " (checksum)"
			}
		}
	}
	return
}

// RestoreFromBackup copies one file back onto every healthy disk of its set when no good copy is
// left on the archive. Only used for files whose archive copies are all lost or damaged.
func (a *App) RestoreFromBackup(fileID, user string) error {
	f, err := a.GetFile(fileID)
	if err != nil {
		return err
	}
	if len(a.fileCopyDisks(fileID)) > 0 {
		return errors.New("a good copy still exists on the archive disks; nothing to restore")
	}
	target := a.DB.Setting("backup_target")
	if err := a.backupTargetOK(target); err != nil {
		return err
	}
	src := filepath.Join(target, "Data", filepath.FromSlash(f.RelPath))
	restored := 0
	for _, d := range a.ListDisks(false) {
		if d.SetID != f.SetID || !diskReadable(d) {
			continue
		}
		if _, err := copyVerified(src, filepath.Join(d.MountPath, "Data", filepath.FromSlash(f.RelPath)), f.SHA256); err != nil {
			return fmt.Errorf("restore to %s: %w", d.DiskID, err)
		}
		a.DB.Exec(`DELETE FROM file_copies WHERE file_id=? AND disk_id=?`, fileID, d.DiskID)
		a.DB.Exec(`INSERT INTO file_copies(file_id,disk_id,role,state,verified_at) VALUES(?,?,?, 'ok', ?)`, fileID, d.DiskID, d.Role, now())
		restored++
	}
	if restored == 0 {
		return errors.New("no healthy disk of the file's set is online to restore onto")
	}
	a.Audit(user, "", "backup.restore", fileID, "ok", fmt.Sprintf("%d copies", restored))
	return nil
}

func (a *App) backupLoop() {
	a.Go(func(ctx context.Context) {
		t := time.NewTicker(10 * time.Minute)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
			if !a.DB.SettingBool("backup_enabled") || a.IsStandby() {
				continue
			}
			hrs := a.DB.SettingInt("backup_interval_hours")
			if hrs < 1 {
				hrs = 24
			}
			if last := a.DB.MetaInt("backup_last_start"); now()-last < int64(hrs)*3600 {
				continue
			}
			a.DB.SetMeta("backup_last_start", fmt.Sprint(now()))
			if err := a.RunBackup("scheduler"); err != nil {
				a.Alert("WARNING", "backup.failed", "Backup", "Scheduled data backup could not start: "+err.Error(), "Mount the backup drive or fix the backup_target setting.", "backup.failed")
			}
		}
	})
}
