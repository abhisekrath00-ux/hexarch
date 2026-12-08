package core

import (
	"compress/gzip"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type haState struct {
	Mode    string // active | standby | takeover-required
	Message string
	// failbackReadySince: when the rejoin-ready check first passed (auto failback)
	failbackReadySince int64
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
		// The boot mount ran before this check: undo it, the disks are not ours.
		if uc := strings.TrimSpace(a.haSetting("ha_umount_command")); uc != "" {
			hookCommand(uc).CombinedOutput() //nolint:errcheck
		}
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
	st.FenceCmd = a.haSetting("ha_fence_command") != ""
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
	// Replicated standby: promote the local PostgreSQL out of recovery before anything writes
	// to the catalog. Without a promote command a replica cannot take over.
	if a.DB.Replica {
		pc := strings.TrimSpace(a.haSetting("ha_promote_command"))
		if pc == "" {
			return nil, errors.New("this node's catalog is a read-only replica: set ha_promote_command (for example 'pg_ctlcluster 16 main promote', or 'docker exec hexarch-db pg_ctl promote') so takeover can promote it")
		}
		if out, err := hookCommand(pc).CombinedOutput(); err != nil {
			return nil, fmt.Errorf("ha_promote_command failed: %v: %s", err, strings.TrimSpace(string(out)))
		}
		if a.DB.PG {
			var inRecovery bool
			if err := a.DB.QueryRow(`SELECT pg_is_in_recovery()`).Scan(&inRecovery); err != nil || inRecovery {
				return nil, fmt.Errorf("the promote command ran but the catalog is still read-only (in recovery); check ha_promote_command")
			}
		}
		a.DB.Replica = false
		a.Audit(user, "", "ha.promote", a.Cfg.NodeID, "ok", pc)
	}
	// Multi-VM installs: disks are NOT mounted on a standby. ha_mount_command mounts them here,
	// and only after the peer is fenced or the admin confirmed it is off or has released the disks.
	preDone := false
	if mc := a.haSetting("ha_mount_command"); strings.TrimSpace(mc) != "" {
		fenced := false
		if cmd := a.haSetting("ha_fence_command"); cmd != "" {
			out, err := hookCommand(cmd).CombinedOutput()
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
		if out, err := hookCommand(mc).CombinedOutput(); err != nil {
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
		if cmd := a.haSetting("ha_fence_command"); cmd != "" {
			out, err := hookCommand(cmd).CombinedOutput()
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
	a.writeHAMode("active")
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

// haModeFile records this node's taken-over/released role in the data dir. Config
// "role" is only the install-time default; after a takeover or release the node
// must not silently revert to it on restart.
type haModeFile struct {
	Mode  string `json:"mode"`  // "active" | "standby"
	Epoch int64  `json:"epoch"` // catalog epoch when the mode was set
}

func (a *App) haModePath() string { return filepath.Join(a.Cfg.DataDir, "ha-mode.json") }

func (a *App) writeHAMode(mode string) {
	if a.Cfg.DataDir == "" {
		return
	}
	b, _ := json.Marshal(haModeFile{Mode: mode, Epoch: a.Epoch()})
	os.WriteFile(a.haModePath(), b, 0o600) //nolint:errcheck
}

// ReprobeReplica refreshes the read-only-replica flag when the local catalog may
// have changed role after startup (pg_rewind rejoin under a running app). It only
// ever upgrades to replica; leaving replica mode happens through takeover, which
// probes promotion completion itself.
func (a *App) ReprobeReplica() bool {
	if !a.DB.PG {
		return a.DB.Replica
	}
	var inRec bool
	if err := a.DB.QueryRow(`SELECT pg_is_in_recovery()`).Scan(&inRec); err == nil && inRec {
		a.DB.Replica = true
	}
	return a.DB.Replica
}

// peerMode asks the paired peer for its current HA mode (3s timeout).
func (a *App) peerMode() (string, error) {
	base := strings.TrimRight(strings.TrimSpace(a.haSetting("ha_peer_url")), "/")
	if base == "" || a.Cfg.PeerToken == "" {
		return "", errors.New("no peer configured")
	}
	req, err := http.NewRequest("GET", base+"/api/v1/ha/peer-status", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("X-HexArch-Peer", a.Cfg.PeerToken)
	client := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}} //nolint:gosec
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var raw struct {
		PeerStatus PeerStatus `json:"peer_status"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return "", err
	}
	return raw.PeerStatus.Mode, nil
}

// resumeTakenOverRole runs at boot on a config-standby node whose state file says
// it had taken over. It resumes active only when all guards pass: the recorded
// epoch still equals the catalog epoch (no later takeover anywhere), the local
// catalog is not a replica, and the peer answers "not active". Any doubt leaves
// the node standby with an alert; the admin re-takes over with one click.
func (a *App) resumeTakenOverRole() {
	if a.Cfg.Role != "standby" || a.DB.Replica {
		return
	}
	b, err := os.ReadFile(a.haModePath())
	if err != nil {
		return
	}
	var m haModeFile
	if json.Unmarshal(b, &m) != nil || m.Mode != "active" || m.Epoch != a.Epoch() {
		return
	}
	mode, err := a.peerMode()
	if err == nil && mode == "active" {
		a.ha.Mode = "standby"
		a.ha.Message = "Restarted after taking over, but the peer is active now. Staying standby."
		return
	}
	if err != nil {
		a.Alert("WARNING", "ha.resume_blocked", a.Cfg.NodeID, "This server took over the archive before its restart, but the peer is unreachable. Staying standby.", "If the peer is really down, take over again from the High availability page.", "ha.resume_blocked")
		return
	}
	a.ha.Mode = "active"
	a.ha.Message = fmt.Sprintf("Resumed the taken-over active role after a restart (epoch %d).", m.Epoch)
	a.Audit("system", "", "ha.resume", a.Cfg.NodeID, "ok", fmt.Sprintf("epoch %d", m.Epoch))
}

// maybeMountAtBoot: a node that boots active must actually hold the disks. Host
// reboots drop the hook-made mounts, and a container restart drops them unless
// they propagated to the host. The mount hook contract is idempotence (already
// mounted is a success), so an unnecessary run is harmless. Runs after
// checkForeign so a node in takeover-required state never mounts.
func (a *App) maybeMountAtBoot() {
	if a.IsStandby() {
		return
	}
	mc := strings.TrimSpace(a.haSetting("ha_mount_command"))
	if mc == "" || len(a.ListDisks(false)) == 0 {
		return
	}
	if out, err := hookCommand(mc).CombinedOutput(); err != nil {
		a.Alert("WARNING", "ha.boot_mount", a.Cfg.NodeID, "ha_mount_command at boot failed: "+strings.TrimSpace(string(out)), "Mount the disks by hand (or re-run the mount command), then check the Disks page.", "ha.boot_mount")
		return
	}
	a.Audit("system", "", "ha.boot_mount", a.Cfg.NodeID, "ok", "")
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
	a.writeHAMode("standby")
	if uc := a.haSetting("ha_umount_command"); strings.TrimSpace(uc) != "" {
		if out, err := hookCommand(uc).CombinedOutput(); err != nil {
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
				a.maybeAutoFailback()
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

// peerHTTP is the client for node-to-node calls. The peer authenticates with the
// shared peer_token; node certificates are self-signed, so verification is skipped
// (the token, not the certificate, is the credential).
func peerHTTP() *http.Client {
	return &http.Client{Timeout: 60 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}} //nolint:gosec
}

// Switchover hands the active role to the peer node (one-click failback after the
// original server has returned and rejoined as a replica): release the disks and
// catalog locally, then ask the peer to take over. The peer authenticates with the
// shared peer_token and only accepts when this node released cleanly.
func (a *App) Switchover(user string) error {
	peer := strings.TrimRight(strings.TrimSpace(a.haSetting("ha_peer_url")), "/")
	if peer == "" {
		return errors.New("no ha_peer_url configured for this node")
	}
	if a.Cfg.PeerToken == "" {
		return errors.New("no peer_token configured: the peer cannot authenticate the takeover request")
	}
	if err := a.Release(user); err != nil {
		return err
	}
	req, err := http.NewRequest("POST", peer+"/api/v1/ha/peer-takeover", strings.NewReader(`{"confirm":"RELEASED"}`))
	if err != nil {
		return err
	}
	req.Header.Set("content-type", "application/json")
	req.Header.Set("X-HexArch-Peer", a.Cfg.PeerToken)
	resp, err := peerHTTP().Do(req)
	if err != nil {
		return fmt.Errorf("released locally, but the peer could not be asked to take over: %v. Take over on the peer by hand", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != 200 {
		return fmt.Errorf("released locally, but the peer refused takeover (%s): %s. Take over on the peer by hand", resp.Status, strings.TrimSpace(string(body)))
	}
	a.Audit(user, "", "ha.switchover", a.Cfg.NodeID, "ok", "peer accepted takeover")
	return nil
}

// PeerTakeover handles an authenticated peer request to take over after the peer
// released. Runs the same takeover path as the dashboard button.
func (a *App) PeerTakeover() (*TakeoverReport, error) {
	if a.Cfg.Role == "active" && !a.IsStandby() {
		return nil, errors.New("this node is already active")
	}
	return a.Takeover(TakeoverReq{Confirm: "RELEASED"}, "peer")
}

// maybeAutoFailback implements the optional automatic failback (off by default;
// node_settings ha_auto_failback=true on the preferred node). When this standby has
// been continuously "ready" (ha_rejoin_ready_command exits 0, e.g. checks that the
// catalog replica has caught up) for ha_auto_failback_delay_sec, it asks the current
// active to release and takes over. Requires the peer to be reachable; without a
// release there is no grab.
func (a *App) maybeAutoFailback() {
	if a.haSetting("ha_auto_failback") != "true" {
		return
	}
	ready := strings.TrimSpace(a.haSetting("ha_rejoin_ready_command"))
	peer := strings.TrimRight(strings.TrimSpace(a.haSetting("ha_peer_url")), "/")
	if ready == "" || peer == "" || a.Cfg.PeerToken == "" {
		return
	}
	delay := int64(atoiDefault(a.haSetting("ha_auto_failback_delay_sec"), 300))
	if err := hookCommand(ready).Run(); err != nil {
		a.ha.failbackReadySince = 0
		return
	}
	nowT := now()
	if a.ha.failbackReadySince == 0 {
		a.ha.failbackReadySince = nowT
		return
	}
	if nowT-a.ha.failbackReadySince < delay {
		return
	}
	a.ha.failbackReadySince = 0 // one attempt per readiness period
	req, err := http.NewRequest("POST", peer+"/api/v1/ha/peer-release", strings.NewReader(`{}`))
	if err != nil {
		return
	}
	req.Header.Set("X-HexArch-Peer", a.Cfg.PeerToken)
	resp, err := peerHTTP().Do(req)
	if err != nil {
		return
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		return
	}
	if _, err := a.Takeover(TakeoverReq{Confirm: "RELEASED"}, "auto-failback"); err != nil {
		a.Alert("WARNING", "ha.failback", a.Cfg.NodeID, "Automatic failback: takeover after peer release failed: "+err.Error(), "Take over by hand from the dashboard.", "")
	}
}

// ---- replication + peer status (dashboard "Add second node" wizard) ----

type ReplPeer struct {
	ClientAddr string `json:"client_addr"`
	State      string `json:"state"`
	SyncState  string `json:"sync_state"`
	LagBytes   int64  `json:"lag_bytes"`
}

type ReplicationStatus struct {
	PG         bool       `json:"pg"`
	Replica    bool       `json:"replica"` // this node's catalog is a hot standby
	Peers      []ReplPeer `json:"peers,omitempty"`
	ReceiverUp bool       `json:"receiver_up,omitempty"`
	SenderHost string     `json:"sender_host,omitempty"`
	ReplayLagS float64    `json:"replay_lag_seconds,omitempty"`
}

// ReplicationStatus reports catalog replication health from whichever side this node is.
func (a *App) ReplicationStatus() *ReplicationStatus {
	st := &ReplicationStatus{PG: a.DB.PG, Replica: a.DB.Replica}
	if !a.DB.PG {
		return st
	}
	if a.DB.Replica {
		var up bool
		var host string
		if err := a.DB.QueryRow(`SELECT true, sender_host FROM pg_stat_wal_receiver LIMIT 1`).Scan(&up, &host); err == nil {
			st.ReceiverUp, st.SenderHost = up, host
		}
		var lag float64
		if err := a.DB.QueryRow(`SELECT COALESCE(EXTRACT(EPOCH FROM now()-pg_last_xact_replay_timestamp()),0)`).Scan(&lag); err == nil {
			st.ReplayLagS = lag
		}
		return st
	}
	rows, err := a.DB.Query(`SELECT client_addr::text, state, sync_state, COALESCE(pg_wal_lsn_diff(sent_lsn, replay_lsn),0)::bigint FROM pg_stat_replication`)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var p ReplPeer
			if rows.Scan(&p.ClientAddr, &p.State, &p.SyncState, &p.LagBytes) == nil {
				st.Peers = append(st.Peers, p)
			}
		}
	}
	return st
}

// PeerStatus is what a node reports to its paired peer (authenticated by peer_token).
type PeerStatus struct {
	NodeID      string             `json:"node_id"`
	Role        string             `json:"role"`
	Mode        string             `json:"mode"`
	Epoch       int64              `json:"epoch"`
	Replication *ReplicationStatus `json:"replication"`
}

func (a *App) PeerStatus() *PeerStatus {
	a.mu.RLock()
	mode := a.ha.Mode
	a.mu.RUnlock()
	return &PeerStatus{NodeID: a.Cfg.NodeID, Role: a.Cfg.Role, Mode: mode, Epoch: a.Epoch(), Replication: a.ReplicationStatus()}
}

type PairCheck struct {
	Peer            string   `json:"peer"`
	Reachable       bool     `json:"reachable"`
	Version         string   `json:"peer_version,omitempty"`
	VersionMatch    bool     `json:"version_match"`
	PeerNode        string   `json:"peer_node,omitempty"`
	PeerRole        string   `json:"peer_role,omitempty"`
	PeerMode        string   `json:"peer_mode,omitempty"`
	PeerReplica     bool     `json:"peer_replica"`
	StreamingToUs   bool     `json:"streaming_to_us"`   // peer's receiver points at us
	StreamingToPeer bool     `json:"streaming_to_peer"` // our primary streams to the peer
	LagBytes        int64    `json:"lag_bytes,omitempty"`
	Problems        []string `json:"problems,omitempty"`
}

// PairCheckPeer verifies a second node for the "Add second node" wizard: reachable,
// authenticated with the shared peer_token, version match, and replication direction.
func (a *App) PairCheckPeer(peer, myVersion string) *PairCheck {
	pc := &PairCheck{Peer: peer}
	base := peer
	if !strings.Contains(peer, "://") {
		base = "https://" + peer + ":8443"
	}
	peerHost := strings.TrimPrefix(strings.TrimPrefix(peer, "https://"), "http://")
	peerHost = strings.Split(peerHost, ":")[0]
	st := a.ReplicationStatus()
	req, err := http.NewRequest("GET", base+"/api/v1/ha/peer-status", nil)
	if err != nil {
		pc.Problems = append(pc.Problems, err.Error())
		return pc
	}
	req.Header.Set("X-HexArch-Peer", a.Cfg.PeerToken)
	resp, err := peerHTTP().Do(req)
	if err != nil {
		pc.Problems = append(pc.Problems, "not reachable at "+base+": "+err.Error())
		return pc
	}
	defer resp.Body.Close()
	var raw struct {
		Version    string     `json:"version"`
		PeerStatus PeerStatus `json:"peer_status"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil || resp.StatusCode != 200 {
		pc.Problems = append(pc.Problems, "peer answered "+resp.Status+" (wrong peer token? old HexArch version?)")
		return pc
	}
	ver, ps := raw.Version, raw.PeerStatus
	pc.Reachable = true
	pc.Version = ver
	pc.VersionMatch = ver == myVersion
	pc.PeerNode, pc.PeerRole, pc.PeerMode = ps.NodeID, ps.Role, ps.Mode
	pc.PeerReplica = ps.Replication != nil && ps.Replication.Replica
	if !pc.VersionMatch {
		pc.Problems = append(pc.Problems, "version mismatch: this node "+myVersion+", peer "+ver)
	}
	if ps.Replication != nil && ps.Replication.ReceiverUp {
		pc.StreamingToUs = true
	}
	if st.Replica {
		// we are the standby: our receiver should be up
		pc.StreamingToPeer = st.ReceiverUp
	} else {
		// the peer's wal receiver connected to us is proof of streaming, even when
		// pg_stat_replication has not shown the connection yet
		if pc.StreamingToUs {
			pc.StreamingToPeer = true
		}
		for _, p := range st.Peers {
			if strings.Split(p.ClientAddr, ":")[0] == peerHost || p.ClientAddr == peerHost {
				pc.StreamingToPeer = true
				pc.LagBytes = p.LagBytes
			}
		}
	}
	if pc.PeerReplica && pc.PeerRole == "active" && a.Cfg.Role == "active" && !a.DB.Replica {
		pc.Problems = append(pc.Problems, "BOTH nodes look active: do not write until this is resolved (split-brain risk)")
	}
	if !pc.StreamingToPeer && !pc.StreamingToUs {
		pc.Problems = append(pc.Problems, "no catalog replication seen between the nodes yet")
	}
	return pc
}
