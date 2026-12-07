package core

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func (a *App) markDiskFailed(id, why string) {
	d, err := a.GetDisk(id)
	if err != nil || d.State == "FAILED" {
		return
	}
	a.setDiskState(id, "FAILED")
	a.Alert("CRITICAL", "disk.failed", id, fmt.Sprintf("Disk %s (%s, bay %d) FAILED: %s.", id, d.SetRole, d.Bay, why), "Replace this disk now. Reads continue from the other copies.", "disk.failed."+id)
	a.RecomputeSet(d.SetID)
	a.Go(func(ctx context.Context) { a.maybeAutoSpare(d.SetID, id) })
}

func (a *App) healthLoop(ctx context.Context) {
	t := time.NewTicker(time.Duration(maxInt(a.DB.SettingInt("health_poll_seconds"), 1)) * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if !a.IsStandby() {
				a.HealthCheck()
			}
		}
	}
}

// HealthCheck probes every known disk once.
func (a *App) HealthCheck() {
	for _, d := range a.ListDisks(false) {
		a.checkDisk(d)
	}
	a.RecomputeAll()
}

func (a *App) checkDisk(d *DiskRec) {
	m, err := ReadDiskMeta(d.MountPath)
	_, statErr := os.Stat(d.MountPath)
	switch {
	case statErr != nil || (err != nil && os.IsNotExist(err)):
		if d.State != "MISSING" && d.State != "FAILED" {
			a.setDiskState(d.DiskID, "MISSING")
			a.diskGone(d)
		}
		return
	case err != nil:
		a.Log.Printf("disk %s identity unreadable: %v", d.DiskID, err)
		a.diskIOError(d.DiskID, err)
		return
	case m.DiskID != d.DiskID:
		if d.State != "MISSING" {
			a.setDiskState(d.DiskID, "MISSING")
			a.diskGone(d)
		}
		return
	}
	// write probe
	probe := filepath.Join(d.MountPath, "_ARCHIVE", "tmp", ".probe")
	if werr := os.WriteFile(probe, []byte("x"), 0o644); werr != nil {
		a.diskIOError(d.DiskID, werr)
		if d.State == "ONLINE" || d.State == "SUSPECT" {
			// a single probe failure is a warning, three in 10 min fail the disk (see diskIOError)
		}
		return
	}
	os.Remove(probe)
	total, free, _ := diskUsage(d.MountPath)
	if v := os.Getenv("HEXARCH_LAB_FAKE_FREE"); v != "" { // lab/demo only: "bay01=50000000,bay02=..." pretends a disk has that much free space
		for _, kv := range strings.Split(v, ",") {
			if p := strings.SplitN(kv, "=", 2); len(p) == 2 && filepath.Base(d.MountPath) == p[0] {
				if n, err := strconv.ParseUint(p[1], 10, 64); err == nil {
					free, total = n, n*2
				}
			}
		}
	}
	a.DB.Exec(`UPDATE disks SET last_seen=?, size_bytes=?, free_bytes=? WHERE disk_id=?`, now(), total, free, d.DiskID)
	if d.State == "MISSING" {
		a.diskBack(d)
	}
	a.ClearAlert("disk.missing." + d.DiskID)
	if fi := FileSystemOf(d.MountPath); !fi.NTFS && a.DB.Setting("filesystem_policy") == FSPolicyNTFS && !a.Cfg.AllowNonMountpoint {
		a.Alert("WARNING", "disk.not_ntfs", d.DiskID, fmt.Sprintf("Disk %s is formatted as %s, not NTFS. It will not be readable on a Windows PC without extra drivers.", d.DiskID, fi.Type), "Copy the data to an NTFS disk, or set filesystem_policy to any.", "fs."+d.DiskID)
	} else {
		a.ClearAlert("fs." + d.DiskID)
	}
	if total > 0 {
		pct := 100 * float64(free) / float64(total)
		if pct < float64(a.DB.SettingInt("free_warn_pct")) && d.SetID != "" {
			a.Alert("WARNING", "capacity.low", d.DiskID, fmt.Sprintf("Disk %s has only %.0f%% free.", d.DiskID, pct), "Add another set or free space.", "capacity."+d.DiskID)
		} else {
			a.ClearAlert("capacity." + d.DiskID)
		}
	}
}

func (a *App) diskGone(d *DiskRec) {
	a.Log.Printf("disk %s is missing", d.DiskID)
	if d.SetID != "" {
		healthy := 0
		for _, m := range a.setMembers(d.SetID) {
			if m.DiskID != d.DiskID && diskHealthy(m) {
				healthy++
			}
		}
		msg := fmt.Sprintf("Disk %s (%s, bay %d) is MISSING.", d.DiskID, d.SetRole, d.Bay)
		if healthy <= 1 {
			msg = fmt.Sprintf("PULL GUARD: disk %s (%s, bay %d) was removed or disappeared and the set now has %d good copy. Reinsert it NOW if it was pulled by mistake. It rejoins without a rebuild if put back within %d minutes.", d.DiskID, d.SetRole, d.Bay, healthy, a.DB.SettingInt("pull_guard_rejoin_minutes"))
		}
		a.Alert("CRITICAL", "disk.missing", d.DiskID, msg, "Check the bay shown in the Enclosure view. If the disk is dead, replace it; a spare takes over after the grace period.", "disk.missing."+d.DiskID)
	}
	a.RecomputeSet(d.SetID)
	grace := a.DB.SettingInt("missing_grace_seconds")
	setID, id := d.SetID, d.DiskID
	a.Go(func(ctx context.Context) {
		select {
		case <-ctx.Done():
		case <-time.After(time.Duration(grace) * time.Second):
			if cur, err := a.GetDisk(id); err == nil && cur.State == "MISSING" {
				a.maybeAutoSpare(setID, id)
			}
		}
	})
}

func (a *App) diskBack(d *DiskRec) {
	a.setDiskState(d.DiskID, "ONLINE")
	a.Audit("system", "", "disk.back", d.DiskID, "ok", "")
	a.Alert("INFO", "disk.back", d.DiskID, fmt.Sprintf("Disk %s is back online.", d.DiskID), "", "")
	a.ClearAlert("disk.missing." + d.DiskID)
	if d.SetID != "" {
		// copies written while it was away are pending: queue a resync job
		a.queueResync(d.SetID, d.DiskID)
	}
	a.RecomputeSet(d.SetID)
}

func (a *App) maintenanceLoop(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			a.PurgeSessions()
		}
	}
}
