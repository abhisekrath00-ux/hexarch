package core

import (
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type haState struct {
	Mode    string // active | standby | takeover-required
	Message string
}

func (a *App) initHA() {
	a.ha.Mode = "active"
	if a.Cfg.Role == "standby" {
		a.ha.Mode = "standby"
		a.ha.Message = "This node is configured as warm standby. Disks stay offline until takeover."
	}
}

// checkForeign stops a node from mounting disks that belong to another server
// (or a fresh server holding plugged-over disks) until an admin takes over.
func (a *App) checkForeign() {
	if a.ha.Mode != "active" {
		return
	}
	var foreign []string
	fresh := a.UserCount() == 0 && a.DB.MetaInt("disk_counter") == 0
	for _, c := range a.ScanCandidates() {
		if c.Meta == nil {
			continue
		}
		m := c.Meta
		if m.OwnerNode != a.Cfg.NodeID || (m.Epoch > a.Epoch() && !c.Known) {
			if !c.Known || m.OwnerNode != a.Cfg.NodeID {
				foreign = append(foreign, m.DiskID)
			}
		} else if !c.Known && fresh {
			foreign = append(foreign, m.DiskID)
		}
	}
	if len(foreign) > 0 {
		a.mu.Lock()
		a.ha.Mode = "takeover-required"
		a.ha.Message = fmt.Sprintf("Found %d disk(s) that belong to another server or are not in this catalog (%s). Nothing is mounted for writing. Take over to continue (Admin > High availability).", len(foreign), strings.Join(foreign[:minInt(len(foreign), 4)], ", "))
		a.mu.Unlock()
		a.Alert("WARNING", "ha.takeover_required", a.Cfg.NodeID, a.ha.Message, "Make sure the other server is powered off, then confirm the takeover.", "ha.takeover_required")
	}
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

type HAStatus struct {
	Mode       string        `json:"mode"`
	Message    string        `json:"message"`
	Node       string        `json:"node"`
	Epoch      int64         `json:"epoch"`
	Frozen     string        `json:"writes_frozen"`
	LastBackup int64         `json:"last_catalog_backup"`
	Role       string        `json:"configured_role"`
	FenceCmd   bool          `json:"fence_command_set"`
	Foreign    []ForeignDisk `json:"foreign_disks"`
}

type ForeignDisk struct {
	DiskID string `json:"disk_id"`
	Path   string `json:"path"`
	Owner  string `json:"owner_node"`
	Epoch  int64  `json:"epoch"`
	Set    string `json:"set"`
	Role   string `json:"role"`
}

func (a *App) HAStatus() HAStatus {
	a.mu.RLock()
	st := HAStatus{Mode: a.ha.Mode, Message: a.ha.Message, Frozen: a.writesFrozen}
	a.mu.RUnlock()
	st.Node, st.Epoch, st.Role = a.Cfg.NodeID, a.Epoch(), a.Cfg.Role
	st.LastBackup = a.DB.MetaInt("last_catalog_backup")
	st.FenceCmd = a.DB.Setting("ha_fence_command") != ""
	for _, c := range a.ScanCandidates() {
		if c.Meta != nil && (c.Meta.OwnerNode != a.Cfg.NodeID || !c.Known) {
			st.Foreign = append(st.Foreign, ForeignDisk{c.Meta.DiskID, c.Path, c.Meta.OwnerNode, c.Meta.Epoch, c.Meta.SetID, c.Meta.Role})
		}
	}
	return st
}

// BackupCatalog writes a consistent catalog snapshot to the data dir and to disks.
func (a *App) BackupCatalog(user string) (string, error) {
	dir := filepath.Join(a.Cfg.DataDir, "backups")
	os.MkdirAll(dir, 0o750)
	tmp := filepath.Join(dir, fmt.Sprintf(".snap-%d.db", time.Now().UnixNano()))
	if err := a.DB.snapshotTo(tmp); err != nil {
		return "", err
	}
	defer os.Remove(tmp)
	seq := a.DB.MetaInt("seq")
	name := fmt.Sprintf("catalog-%s-seq%d.db.gz", time.Now().UTC().Format("20060102T150405Z"), seq)
	out := filepath.Join(dir, name)
	if err := gzipFile(tmp, out); err != nil {
		return "", err
	}
	copies := a.DB.SettingInt("catalog_backup_copies")
	n := 0
	for _, d := range a.ListDisks(false) {
		if n >= copies {
			break
		}
		if d.State != "ONLINE" || d.Role == "spare" {
			continue
		}
		bd := filepath.Join(d.MountPath, "_ARCHIVE", "catalog-backup")
		os.MkdirAll(bd, 0o755)
		if gzipFile(tmp, filepath.Join(bd, name)) == nil {
			n++
			pruneBackups(bd, a.DB.SettingInt("catalog_backup_keep"))
		}
	}
	pruneBackups(dir, a.DB.SettingInt("catalog_backup_keep"))
	a.DB.SetMeta("last_catalog_backup", fmt.Sprint(now()))
	a.Audit(user, "", "backup.catalog", name, "ok", fmt.Sprintf("%d disk copies", n))
	return out, nil
}

func gzipFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".tmp"
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	zw := gzip.NewWriter(out)
	if _, err := io.Copy(zw, in); err != nil {
		out.Close()
		os.Remove(tmp)
		return err
	}
	zw.Close()
	out.Sync()
	out.Close()
	return os.Rename(tmp, dst)
}

func pruneBackups(dir string, keep int) {
	ents, _ := os.ReadDir(dir)
	var names []string
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), "catalog-") && strings.HasSuffix(e.Name(), ".db.gz") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	if keep > 0 && len(names) > keep {
		for _, n := range names[:len(names)-keep] {
			os.Remove(filepath.Join(dir, n))
		}
	}
}

// restoreConfigFromSnapshot imports users, settings, keys, policies and audit from the
// newest catalog snapshot found on the disks. Files are NOT taken from the snapshot:
// the manifests on the disks are authoritative for file records.
func (a *App) restoreConfigFromSnapshot(disks []string) (string, error) {
	var best, bestName string
	for _, root := range disks {
		ents, _ := os.ReadDir(filepath.Join(root, "_ARCHIVE", "catalog-backup"))
		for _, e := range ents {
			if strings.HasPrefix(e.Name(), "catalog-") && strings.HasSuffix(e.Name(), ".db.gz") && e.Name() > bestName {
				bestName, best = e.Name(), filepath.Join(root, "_ARCHIVE", "catalog-backup", e.Name())
			}
		}
	}
	if best == "" {
		return "", errors.New("no catalog snapshot found on the disks")
	}
	tmp := filepath.Join(a.Cfg.DataDir, "restore-snapshot.db")
	in, err := os.Open(best)
	if err != nil {
		return "", err
	}
	zr, err := gzip.NewReader(in)
	if err != nil {
		in.Close()
		return "", err
	}
	out, _ := os.Create(tmp)
	io.Copy(out, zr)
	out.Close()
	in.Close()
	defer os.Remove(tmp)
	if err := a.importSnapshot(tmp); err != nil {
		return "", err
	}
	a.loadKeyring()
	return bestName, nil
}

// registerDiskFromMeta adds a disk found on this server to the catalog.
func (a *App) registerDiskFromMeta(c Candidate) {
	m := c.Meta
	role := m.Role
	if role == "" {
		role = "free"
	}
	a.DB.Exec(`INSERT OR IGNORE INTO disks(disk_id,serial,model,size_bytes,free_bytes,mount_path,bay,role,set_id,state,state_since,first_seen,last_seen,label) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		m.DiskID, m.Serial, m.Model, c.Total, c.Free, c.Path, c.Bay, role, m.SetID, "ONLINE", now(), now(), now(), m.Label)
	a.DB.Exec(`UPDATE disks SET mount_path=?, bay=?, retired=0, state='ONLINE', state_since=?, last_seen=? WHERE disk_id=?`, c.Path, c.Bay, now(), now(), m.DiskID)
	if m.SetID != "" {
		a.DB.Exec(`INSERT OR IGNORE INTO sets(set_id,profile,state,created,label) VALUES(?,?,?,?,?)`, m.SetID, m.Profile, "HEALTHY", now(), "")
	}
}

type TakeoverReq struct {
	Confirm string `json:"confirm"` // SERVER-OFF (or RELEASED when ha_mount_command is set) unless a fence command succeeds or disks were released
}

type TakeoverReport struct {
	OldEpoch int64          `json:"old_epoch"`
	NewEpoch int64          `json:"new_epoch"`
	Disks    int            `json:"disks_adopted"`
	Fence    string         `json:"fence"`
	Snapshot string         `json:"snapshot_restored"`
	Rebuild  *RebuildReport `json:"catalog_catch_up"`
	Warnings []string       `json:"warnings"`
}

// Takeover makes this node the owner of the disks: fence, bump epoch, adopt disks,
// restore settings, catch the catalog up from manifests, and start serving.
func (a *App) Takeover(req TakeoverReq, user string) (*TakeoverReport, error) {
	rep := &TakeoverReport{OldEpoch: a.Epoch()}
	// Multi-VM installs: disks are NOT mounted on a standby. ha_mount_command mounts them here,
	// and only after the peer is fenced or the admin confirmed it is off or has released the disks.
	preDone := false
	if mc := a.DB.Setting("ha_mount_command"); strings.TrimSpace(mc) != "" {
		fenced := false
		if cmd := a.DB.Setting("ha_fence_command"); cmd != "" {
			out, err := exec.Command("sh", "-c", cmd).CombinedOutput()
			if err != nil {
				rep.Fence = "fence command FAILED: " + strings.TrimSpace(string(out))
			} else {
				rep.Fence = "fence command ok"
				fenced = true
			}
		}
		if !fenced {
			if req.Confirm != "SERVER-OFF" && req.Confirm != "RELEASED" {
				return nil, errors.New("fencing required before the disks are mounted here: power the other server off and type SERVER-OFF, or type RELEASED after a planned release on the other node (or configure ha_fence_command). " + rep.Fence)
			}
			rep.Fence = "admin confirmed: " + req.Confirm
		}
		if out, err := exec.Command("sh", "-c", mc).CombinedOutput(); err != nil {
			return nil, fmt.Errorf("ha_mount_command failed: %v: %s", err, strings.TrimSpace(string(out)))
		}
		preDone = true
	}
	cands := a.ScanCandidates()
	var metas []Candidate
	var maxEpoch int64
	anyOwned := false
	released := true
	for _, c := range cands {
		if c.Meta == nil {
			continue
		}
		metas = append(metas, c)
		if c.Meta.Epoch > maxEpoch {
			maxEpoch = c.Meta.Epoch
		}
		if c.Meta.OwnerNode != "" && c.Meta.OwnerNode != a.Cfg.NodeID {
			anyOwned = true
			released = false
		}
	}
	if len(metas) == 0 {
		return nil, errors.New("no HexArch disks are visible on this server; connect the JBOD first")
	}
	if (anyOwned || !released) && !preDone {
		fenced := false
		if cmd := a.DB.Setting("ha_fence_command"); cmd != "" {
			out, err := exec.Command("sh", "-c", cmd).CombinedOutput()
			if err != nil {
				rep.Fence = "fence command FAILED: " + strings.TrimSpace(string(out))
			} else {
				rep.Fence = "fence command ok"
				fenced = true
			}
		}
		if !fenced {
			if req.Confirm != "SERVER-OFF" {
				return nil, errors.New("fencing required: the disks belong to another server. Power that server off, then type SERVER-OFF to confirm (or configure ha_fence_command). " + rep.Fence)
			}
			rep.Fence = "admin confirmed the other server is powered off"
		}
	} else if !preDone {
		rep.Fence = "disks were released cleanly, no fence needed"
	}
	newEpoch := maxEpoch
	if a.Epoch() > newEpoch {
		newEpoch = a.Epoch()
	}
	newEpoch++
	a.DB.SetMeta("epoch", fmt.Sprint(newEpoch))
	rep.NewEpoch = newEpoch
	// is this catalog stale or empty? restore settings from the newest snapshot
	var roots []string
	for _, c := range metas {
		roots = append(roots, c.Path)
	}
	var nf int
	a.DB.QueryRow(`SELECT count(*) FROM disks`).Scan(&nf)
	if a.UserCount() == 0 || nf == 0 {
		name, err := a.restoreConfigFromSnapshot(roots)
		if err != nil {
			rep.Warnings = append(rep.Warnings, "settings and users could not be restored: "+err.Error()+". Create a new admin with: hexarch user add")
		} else {
			rep.Snapshot = name
		}
		a.DB.SetMeta("epoch", fmt.Sprint(newEpoch))
	}
	for _, c := range metas {
		a.registerDiskFromMeta(c)
		m := c.Meta
		m.OwnerNode, m.Epoch = a.Cfg.NodeID, newEpoch
		m.Generation++
		if err := WriteDiskMeta(c.Path, m); err != nil {
			rep.Warnings = append(rep.Warnings, c.Path+": "+err.Error())
		}
		rep.Disks++
	}
	// catalog catch-up from manifests on the disks
	disks := a.ListDisks(false)
	var avail []*DiskRec
	for _, d := range disks {
		if _, err := os.Stat(d.MountPath); err == nil {
			avail = append(avail, d)
		}
	}
	var nfiles int
	a.DB.QueryRow(`SELECT count(*) FROM files`).Scan(&nfiles)
	after := a.DB.MetaInt("seq")
	if nfiles == 0 {
		after = 0
	}
	rb, err := a.ReplayManifests(after, avail)
	if err != nil {
		rep.Warnings = append(rep.Warnings, "catalog catch-up: "+err.Error())
	}
	rep.Rebuild = rb
	a.mu.Lock()
	a.ha.Mode, a.ha.Message = "active", ""
	a.mu.Unlock()
	a.Unfreeze()
	a.metaCache.Range(func(k, _ any) bool { a.metaCache.Delete(k); return true })
	a.ClearAlert("ha.takeover_required")
	a.ClearAlert("ha.epoch")
	a.HealthCheck()
	a.writeKeyringToDisks()
	a.Audit(user, "", "ha.takeover", a.Cfg.NodeID, "ok", fmt.Sprintf("epoch %d->%d, disks=%d, fence=%s, snapshot=%s", rep.OldEpoch, newEpoch, rep.Disks, rep.Fence, rep.Snapshot))
	a.Alert("WARNING", "ha.takeover", a.Cfg.NodeID, fmt.Sprintf("Node %s took over the archive disks (epoch %d). %s", a.Cfg.NodeID, newEpoch, rep.Fence), "Check the Alerts and Disks pages. Do not start the old server while this one is active.", "")
	return rep, nil
}

// Release performs a planned switchover step: drain writes, snapshot, mark disks unowned.
func (a *App) Release(user string) error {
	if a.IsStandby() {
		return errors.New("this node is not active")
	}
	a.Freeze("planned switchover: draining")
	deadline := time.Now().Add(30 * time.Second)
	for a.activeWrites.Load() > 0 && time.Now().Before(deadline) {
		time.Sleep(100 * time.Millisecond)
	}
	if a.activeWrites.Load() > 0 {
		a.Unfreeze()
		return errors.New("uploads did not finish within 30 seconds; try again")
	}
	if _, err := a.BackupCatalog(user); err != nil {
		a.Unfreeze()
		return err
	}
	for _, d := range a.ListDisks(false) {
		if m, err := ReadDiskMeta(d.MountPath); err == nil {
			m.OwnerNode = ""
			WriteDiskMeta(d.MountPath, m)
		}
	}
	a.mu.Lock()
	a.ha.Mode = "standby"
	a.ha.Message = "Disks released for switchover. The other server can take over now. You can power this server off."
	a.mu.Unlock()
	if uc := a.DB.Setting("ha_umount_command"); strings.TrimSpace(uc) != "" {
		if out, err := exec.Command("sh", "-c", uc).CombinedOutput(); err != nil {
			a.Audit(user, "", "ha.release", a.Cfg.NodeID, "umount failed", strings.TrimSpace(string(out)))
			return fmt.Errorf("disks are released but ha_umount_command failed: %v: %s. Unmount them by hand before the other node takes over", err, strings.TrimSpace(string(out)))
		}
	}
	a.Audit(user, "", "ha.release", a.Cfg.NodeID, "ok", "")
	return nil
}

// RebuildCatalog wipes file records and rebuilds them from the manifests on the disks.
func (a *App) RebuildCatalog(user string) (*RebuildReport, error) {
	a.writeMu.Lock()
	defer a.writeMu.Unlock()
	for _, t := range []string{"files", "file_copies", "file_tags", "files_fts", "trgm"} {
		a.DB.Exec(`DELETE FROM ` + t)
	}
	rep, err := a.ReplayManifests(0, a.ListDisks(false))
	a.Audit(user, "", "catalog.rebuild", "", "ok", fmt.Sprintf("%d files from %d manifest lines", rep.Files, rep.Lines))
	return rep, err
}

func (a *App) haLoop(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if a.IsStandby() {
				continue
			}
			every := int64(a.DB.SettingInt("catalog_backup_hours")) * 3600
			if every > 0 && now()-a.DB.MetaInt("last_catalog_backup") >= every && len(a.ListDisks(false)) > 0 {
				a.BackupCatalog("system")
			}
			if a.DB.SettingBool("trash_auto_purge") {
				a.PurgeTrash(false, "system")
			}
			a.pollSMART()
			if now()-a.DB.MetaInt("last_standalone") >= 24*3600 && len(a.ListDisks(false)) > 0 {
				a.DB.SetMeta("last_standalone", fmt.Sprint(now()))
				a.StandaloneCheckAll(false, "system")
			}
		}
	}
}
