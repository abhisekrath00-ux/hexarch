package core

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Large files (up to the size of one disk, 1 TB and beyond) never go through memory
// and never need space on the system disk. Anything that must be spooled before it is
// archived (resumable HTTP uploads, SFTP uploads, big previews) is staged on the
// archive disk with the most free space, in _ARCHIVE/staging. Setting staging_dir
// overrides this with a fixed folder.

// StagingDir returns the folder for temporary large files, creating it.
func (a *App) StagingDir() string {
	if d := strings.TrimSpace(a.DB.Setting("staging_dir")); d != "" {
		if os.MkdirAll(d, 0o700) == nil {
			return d
		}
	}
	var best string
	var bestFree uint64
	for _, d := range a.ListDisks(false) {
		if !diskHealthy(d) {
			continue
		}
		_, free, err := diskUsage(d.MountPath)
		if err != nil || free <= bestFree {
			continue
		}
		p := filepath.Join(d.MountPath, "_ARCHIVE", "staging")
		if os.MkdirAll(p, 0o700) == nil {
			best, bestFree = p, free
		}
	}
	if best == "" {
		best = filepath.Join(a.Cfg.DataDir, "staging")
		os.MkdirAll(best, 0o700)
	}
	return best
}

// StagingDirs lists every place a staged file may be, for resume and cleanup.
func (a *App) StagingDirs() []string {
	var out []string
	if d := strings.TrimSpace(a.DB.Setting("staging_dir")); d != "" {
		out = append(out, d)
	}
	for _, d := range a.ListDisks(false) {
		out = append(out, filepath.Join(d.MountPath, "_ARCHIVE", "staging"))
	}
	out = append(out, filepath.Join(a.Cfg.DataDir, "staging"), filepath.Join(a.Cfg.DataDir, "uploads"))
	return out
}

// FreeIn returns the free bytes of the filesystem holding dir.
func FreeIn(dir string) int64 {
	_, free, err := diskUsage(dir)
	if err != nil {
		return 0
	}
	return int64(free)
}

// StagingReserve is kept free on the staging disk (bytes).
const StagingReserve = 1 << 30

// CheckStaging fails early, with a clear message, when a staged upload of size bytes cannot fit.
func (a *App) CheckStaging(size int64) error {
	if size <= 0 {
		return nil
	}
	d := a.StagingDir()
	if free := FreeIn(d); free < size+StagingReserve {
		return fmt.Errorf("not enough space on the staging disk: the upload needs %s and %s is free. Free up space, add a disk, or use direct upload (it needs no staging)", HumanBytes(size), HumanBytes(free))
	}
	return nil
}

// CanFit says whether a file of size bytes can be archived now, before any data is sent.
func (a *App) CanFit(project, name string, size int64) error {
	if size <= 0 {
		return nil
	}
	if cap := int64(a.DB.SettingInt("max_upload_gb")); cap > 0 && size > cap<<30 {
		return fmt.Errorf("file is larger than the configured limit of %d GB (setting max_upload_gb; 0 means no limit)", cap)
	}
	ext, dt := a.DocType(SafeName(name))
	profile, _, _, _ := a.Resolve(SafeName(project), dt, ext, "", nil)
	if _, err := a.pickSet(profile, size, "", project); err != nil {
		var best int64
		for _, s := range a.ListSets() {
			if s.Profile == profile && s.FreeBytes > best {
				best = s.FreeBytes
			}
		}
		return fmt.Errorf("not enough space: the file needs %s on each disk of one set and the set with most room has %s free. A file is stored whole on one set, so it must fit on a single disk of that set", HumanBytes(size), HumanBytes(best))
	}
	return nil
}

// HumanBytes formats a size for messages.
func HumanBytes(n int64) string {
	const u = 1000
	if n < u {
		return fmt.Sprintf("%d B", n)
	}
	d, e := int64(u), 0
	for m := n / u; m >= u; m /= u {
		d *= u
		e++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(d), "kMGTPE"[e])
}

// CleanStaging removes abandoned spool files. Resumable uploads (up-*) live for
// upload_expire_hours (default 72); SFTP spool files (sftp-*) for 24 hours.
func (a *App) CleanStaging() int {
	n := 0
	hours := a.DB.SettingInt("upload_expire_hours")
	if hours <= 0 {
		hours = 72
	}
	for _, d := range a.StagingDirs() {
		ents, err := os.ReadDir(d)
		if err != nil {
			continue
		}
		for _, e := range ents {
			info, err := e.Info()
			if err != nil {
				continue
			}
			if e.IsDir() { // preview work folders left by a crash
				if strings.HasPrefix(e.Name(), "work-") && time.Since(info.ModTime()) > 24*time.Hour && os.RemoveAll(filepath.Join(d, e.Name())) == nil {
					n++
				}
				continue
			}
			age := time.Since(info.ModTime())
			name := e.Name()
			if (strings.HasPrefix(name, "up-") && age > time.Duration(hours)*time.Hour) || ((strings.HasPrefix(name, "sftp-") || strings.HasPrefix(name, "ftps-")) && age > 24*time.Hour) {
				if os.Remove(filepath.Join(d, name)) == nil {
					n++
				}
			}
		}
	}
	return n
}
