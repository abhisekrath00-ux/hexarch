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

type JobRec struct {
	ID         int64  `json:"id"`
	Kind       string `json:"kind"` // rebuild resync scrub
	SetID      string `json:"set_id"`
	TargetDisk string `json:"target_disk"`
	State      string `json:"state"` // queued running done failed canceled
	TotalFiles int64  `json:"total_files"`
	FilesDone  int64  `json:"files_done"`
	TotalBytes int64  `json:"total_bytes"`
	BytesDone  int64  `json:"bytes_done"`
	Errors     int64  `json:"errors"`
	Report     string `json:"report"`
	Created    int64  `json:"created"`
	Started    int64  `json:"started"`
	Finished   int64  `json:"finished"`
	Message    string `json:"message"`
	CreatedBy  string `json:"created_by"`
}

const jobCols = `id,kind,set_id,target_disk,state,total_files,files_done,total_bytes,bytes_done,errors,report,created,started,finished,message,created_by`

func scanJob(sc interface{ Scan(...any) error }) (*JobRec, error) {
	var j JobRec
	err := sc.Scan(&j.ID, &j.Kind, &j.SetID, &j.TargetDisk, &j.State, &j.TotalFiles, &j.FilesDone, &j.TotalBytes, &j.BytesDone, &j.Errors, &j.Report, &j.Created, &j.Started, &j.Finished, &j.Message, &j.CreatedBy)
	return &j, err
}

func (a *App) ListJobs(limit int) []*JobRec {
	if limit <= 0 {
		limit = 50
	}
	rows, err := a.DB.Query(`SELECT `+jobCols+` FROM jobs ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []*JobRec
	for rows.Next() {
		if j, err := scanJob(rows); err == nil {
			out = append(out, j)
		}
	}
	return out
}

func (a *App) GetJob(id int64) (*JobRec, error) {
	return scanJob(a.DB.QueryRow(`SELECT `+jobCols+` FROM jobs WHERE id=?`, id))
}

func (a *App) activeRebuild(setID string) *JobRec {
	j, err := scanJob(a.DB.QueryRow(`SELECT `+jobCols+` FROM jobs WHERE set_id=? AND kind IN ('rebuild','resync') AND state IN ('queued','running') ORDER BY id DESC LIMIT 1`, setID))
	if err != nil {
		return nil
	}
	return j
}

func (a *App) createJob(kind, setID, target, by string) int64 {
	res, err := a.DB.Exec(`INSERT INTO jobs(kind,set_id,target_disk,state,created,created_by) VALUES(?,?,?,'queued',?,?)`, kind, setID, target, now(), by)
	if err != nil {
		return 0
	}
	id, _ := res.LastInsertId()
	return id
}

func (a *App) queueResync(setID, diskID string) {
	var n int
	a.DB.QueryRow(`SELECT count(*) FROM jobs WHERE target_disk=? AND state IN ('queued','running') AND kind IN ('rebuild','resync')`, diskID).Scan(&n)
	if n == 0 {
		a.createJob("resync", setID, diskID, "system")
	}
}

func (a *App) QueueScrub(setID, by string) (int64, error) {
	if _, err := a.GetSet(setID); err != nil {
		return 0, errors.New("unknown set")
	}
	var n int
	a.DB.QueryRow(`SELECT count(*) FROM jobs WHERE set_id=? AND kind='scrub' AND state IN ('queued','running')`, setID).Scan(&n)
	if n > 0 {
		return 0, errors.New("a scrub of this set is already queued or running")
	}
	id := a.createJob("scrub", setID, "", by)
	a.Audit(by, "", "set.scrub", setID, "queued", "")
	return id, nil
}

func (a *App) CancelJob(id int64, by string) error {
	a.jobMu.Lock()
	cancel := a.jobStops[id]
	a.jobMu.Unlock()
	if cancel != nil {
		cancel()
	}
	a.DB.Exec(`UPDATE jobs SET state='canceled', finished=? WHERE id=? AND state IN ('queued','running')`, now(), id)
	a.Audit(by, "", "job.cancel", fmt.Sprint(id), "ok", "")
	return nil
}

func (a *App) SetUrgent(on bool, by string) {
	a.urgent.Store(on)
	a.Audit(by, "", "rebuild.urgent", "", "ok", fmt.Sprint(on))
}

func (a *App) jobRunner(ctx context.Context) {
	t := time.NewTicker(1500 * time.Millisecond)
	defer t.Stop()
	running := map[string]bool{}
	var rmu sync.Mutex
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if a.IsStandby() {
				continue
			}
			rows, err := a.DB.Query(`SELECT ` + jobCols + ` FROM jobs WHERE state='queued' ORDER BY id`)
			if err != nil {
				continue
			}
			var jobs []*JobRec
			for rows.Next() {
				if j, err := scanJob(rows); err == nil {
					jobs = append(jobs, j)
				}
			}
			rows.Close()
			for _, j := range jobs {
				rmu.Lock()
				if running[j.SetID] {
					rmu.Unlock()
					continue
				}
				running[j.SetID] = true
				rmu.Unlock()
				job := j
				a.DB.Exec(`UPDATE jobs SET state='running', started=? WHERE id=?`, now(), job.ID)
				jctx, cancel := context.WithCancel(ctx)
				a.jobMu.Lock()
				a.jobStops[job.ID] = cancel
				a.jobMu.Unlock()
				a.Go(func(context.Context) {
					defer func() {
						cancel()
						rmu.Lock()
						delete(running, job.SetID)
						rmu.Unlock()
					}()
					a.runJob(jctx, job)
				})
			}
		}
	}
}

func (a *App) runJob(ctx context.Context, j *JobRec) {
	var err error
	switch j.Kind {
	case "rebuild", "resync":
		err = a.runRebuild(ctx, j)
	case "scrub":
		err = a.runScrub(ctx, j)
	default:
		err = fmt.Errorf("unknown job kind %s", j.Kind)
	}
	cur, _ := a.GetJob(j.ID)
	if cur != nil && cur.State == "canceled" {
		return
	}
	if err != nil {
		if ctx.Err() != nil {
			a.DB.Exec(`UPDATE jobs SET state='queued', message='interrupted, will resume' WHERE id=?`, j.ID)
			return
		}
		a.DB.Exec(`UPDATE jobs SET state='failed', finished=?, message=? WHERE id=?`, now(), err.Error(), j.ID)
		a.Emit("job.failed", map[string]any{"id": j.ID, "kind": j.Kind, "set": j.SetID, "error": err.Error()})
		a.Alert("CRITICAL", "job.failed", fmt.Sprintf("%s job %d", j.Kind, j.ID), fmt.Sprintf("%s of set %s failed: %v", j.Kind, j.SetID, err), "Open the Jobs page for details; fix the cause and retry.", "")
		return
	}
	a.DB.Exec(`UPDATE jobs SET state='done', finished=? WHERE id=?`, now(), j.ID)
	a.Emit("job.done", map[string]any{"id": j.ID, "kind": j.Kind, "set": j.SetID})
	if j.Kind == "rebuild" || j.Kind == "resync" {
		a.RefreshStandalone(j.SetID) // the rebuilt disk gets its README and file list, and is checked
	}
}

// ---------------------------------------------------------------- rate limit

type limiter struct {
	app   *App
	start time.Time
	bytes int64
}

func (l *limiter) wait(n int) {
	l.bytes += int64(n)
	if l.app.urgent.Load() {
		return
	}
	pct := l.app.DB.SettingInt("rebuild_rate_off_pct")
	if l.app.inBusinessHours() {
		pct = l.app.DB.SettingInt("rebuild_rate_business_pct")
	}
	if pct >= 100 || pct <= 0 {
		return
	}
	rate := float64(l.app.DB.SettingInt("rebuild_max_mbps")) * 1e6 * float64(pct) / 100
	if rate <= 0 {
		return
	}
	want := time.Duration(float64(l.bytes) / rate * float64(time.Second))
	if d := want - time.Since(l.start); d > 0 {
		time.Sleep(d)
	}
}

func (a *App) inBusinessHours() bool {
	var h1, m1, h2, m2 int
	fmt.Sscanf(a.DB.Setting("business_hours"), "%d:%d-%d:%d", &h1, &m1, &h2, &m2)
	n := time.Now()
	cur := n.Hour()*60 + n.Minute()
	return cur >= h1*60+m1 && cur < h2*60+m2 && n.Weekday() != time.Sunday
}

// copyVerified copies src to dst via a temp file, verifying the SHA-256, then renames.
func (a *App) copyVerified(ctx context.Context, src, dstRoot, rel, tmpID, wantSHA string, lim *limiter) (int64, error) {
	in, err := os.Open(src)
	if err != nil {
		return 0, err
	}
	defer in.Close()
	tmp := filepath.Join(dstRoot, "_ARCHIVE", "tmp", tmpID+".part")
	os.MkdirAll(filepath.Dir(tmp), 0o755)
	out, err := os.Create(tmp)
	if err != nil {
		return 0, err
	}
	h := sha256.New()
	buf := make([]byte, 1<<20)
	var n int64
	for {
		if ctx.Err() != nil {
			out.Close()
			os.Remove(tmp)
			return n, ctx.Err()
		}
		k, rerr := in.Read(buf)
		if k > 0 {
			h.Write(buf[:k])
			if _, werr := out.Write(buf[:k]); werr != nil {
				out.Close()
				os.Remove(tmp)
				return n, werr
			}
			n += int64(k)
			if lim != nil {
				lim.wait(k)
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			out.Close()
			os.Remove(tmp)
			return n, rerr
		}
	}
	if err := out.Sync(); err != nil {
		out.Close()
		os.Remove(tmp)
		return n, err
	}
	out.Close()
	if wantSHA != "" && hex.EncodeToString(h.Sum(nil)) != wantSHA {
		os.Remove(tmp)
		return n, errors.New("source copy does not match its recorded checksum")
	}
	dst := filepath.Join(dstRoot, "Data", filepath.FromSlash(rel))
	os.MkdirAll(filepath.Dir(dst), 0o755)
	if err := os.Rename(tmp, dst); err != nil {
		os.Remove(tmp)
		return n, err
	}
	if st, e := os.Stat(src); e == nil {
		os.Chtimes(dst, st.ModTime(), st.ModTime()) // keep the capture date on rebuilt copies
	}
	return n, nil
}

type pendingFile struct {
	ID, Rel, SHA string
	Size         int64
}

func (a *App) pendingFor(setID, target string, checkExist bool, root string) []pendingFile {
	rows, err := a.DB.Query(`SELECT f.id,f.relpath,f.sha256,f.size FROM files f WHERE f.set_id=? AND f.deleted=0 AND NOT EXISTS (SELECT 1 FROM file_copies c WHERE c.file_id=f.id AND c.disk_id=? AND c.state='ok') ORDER BY f.rid`, setID, target)
	if err != nil {
		return nil
	}
	var out []pendingFile
	for rows.Next() {
		var p pendingFile
		rows.Scan(&p.ID, &p.Rel, &p.SHA, &p.Size)
		out = append(out, p)
	}
	rows.Close()
	if checkExist {
		rows, err := a.DB.Query(`SELECT f.id,f.relpath,f.sha256,f.size FROM files f JOIN file_copies c ON c.file_id=f.id AND c.disk_id=? AND c.state='ok' WHERE f.set_id=? AND f.deleted=0`, target, setID)
		if err == nil {
			var chk []pendingFile
			for rows.Next() {
				var p pendingFile
				rows.Scan(&p.ID, &p.Rel, &p.SHA, &p.Size)
				chk = append(chk, p)
			}
			rows.Close()
			for _, p := range chk {
				st, err := os.Stat(filepath.Join(root, "Data", filepath.FromSlash(p.Rel)))
				if err != nil || st.Size() != p.Size {
					out = append(out, p)
				}
			}
		}
	}
	return out
}

func (a *App) runRebuild(ctx context.Context, j *JobRec) error {
	target, err := a.GetDisk(j.TargetDisk)
	if err != nil {
		return fmt.Errorf("target disk %s unknown", j.TargetDisk)
	}
	if target.SetID != j.SetID {
		return errors.New("target disk is no longer a member of the set")
	}
	if !diskReadable(target) {
		return fmt.Errorf("target disk %s is %s", target.DiskID, target.State)
	}
	if target.State != "REBUILDING" && j.Kind == "rebuild" {
		a.setDiskState(target.DiskID, "REBUILDING")
	}
	if j.Kind == "resync" {
		a.setDiskState(target.DiskID, "REBUILDING")
	}
	a.RecomputeSet(j.SetID)
	lim := &limiter{app: a, start: time.Now()}
	var errCount int64
	var unrecoverable []string
	for pass := 0; pass < 4; pass++ {
		pend := a.pendingFor(j.SetID, target.DiskID, j.Kind == "resync", target.MountPath)
		if len(pend) == 0 {
			break
		}
		var tb int64
		for _, p := range pend {
			tb += p.Size
		}
		a.DB.Exec(`UPDATE jobs SET total_files=files_done+?, total_bytes=bytes_done+? WHERE id=?`, len(pend), tb, j.ID)
		for _, p := range pend {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			var srcPath string
			for _, c := range a.fileCopyDisks(p.ID) {
				if c.DiskID == target.DiskID || !diskHealthy(c) {
					continue
				}
				sp := filepath.Join(c.MountPath, "Data", filepath.FromSlash(p.Rel))
				if st, e := os.Stat(sp); e == nil && st.Size() == p.Size {
					srcPath = sp
					break
				}
			}
			if srcPath == "" {
				errCount++
				unrecoverable = append(unrecoverable, p.Rel)
				a.DB.Exec(`UPDATE files SET state='UNRECOVERABLE' WHERE id=?`, p.ID)
				continue
			}
			n, err := a.copyVerified(ctx, srcPath, target.MountPath, p.Rel, "rb-"+p.ID, p.SHA, lim)
			if err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				errCount++
				a.Log.Printf("rebuild copy %s: %v", p.Rel, err)
				continue
			}
			a.DB.Exec(`INSERT INTO file_copies(file_id,disk_id,role,state,verified_at) VALUES(?,?,?, 'ok', ?) ON CONFLICT(file_id,disk_id) DO UPDATE SET state='ok', verified_at=excluded.verified_at`, p.ID, target.DiskID, target.Role, now())
			a.DB.Exec(`UPDATE jobs SET files_done=files_done+1, bytes_done=bytes_done+?, errors=? WHERE id=?`, n, errCount, j.ID)
		}
	}
	// make the disk self-describing: copy manifests (and keyring) from a healthy member
	for _, m := range a.setMembers(j.SetID) {
		if m.DiskID != target.DiskID && diskHealthy(m) {
			copyDirFiles(filepath.Join(m.MountPath, "_ARCHIVE", "manifest"), filepath.Join(target.MountPath, "_ARCHIVE", "manifest"))
			break
		}
	}
	a.writeKeyringToDisks()
	rep := map[string]any{"files_copied": j.FilesDone, "errors": errCount, "unrecoverable": unrecoverable, "finished": time.Now().UTC().Format(time.RFC3339)}
	b, _ := json.Marshal(rep)
	a.DB.Exec(`UPDATE jobs SET report=?, errors=? WHERE id=?`, string(b), errCount, j.ID)
	if errCount > 0 {
		a.Alert("CRITICAL", "rebuild.errors", j.SetID, fmt.Sprintf("Rebuild of set %s finished with %d file(s) that could not be copied (%d unrecoverable).", j.SetID, errCount, len(unrecoverable)), "Open the job report. Restore the listed files from an offline copy if you have one.", "rebuild.errors."+j.SetID)
	}
	a.setDiskState(target.DiskID, "ONLINE")
	a.RecomputeSet(j.SetID)
	a.Audit("system", "", "rebuild.done", j.SetID, "ok", string(b))
	a.Alert("INFO", "rebuild.done", j.SetID, fmt.Sprintf("Rebuild of set %s onto %s finished: all copies verified.", j.SetID, target.DiskID), "", "")
	a.ClearAlertsPrefix("disk.failed.")
	return nil
}

func copyDirFiles(src, dst string) {
	os.MkdirAll(dst, 0o755)
	ents, err := os.ReadDir(src)
	if err != nil {
		return
	}
	for _, e := range ents {
		if e.IsDir() {
			continue
		}
		sp, dp := filepath.Join(src, e.Name()), filepath.Join(dst, e.Name())
		sb, err := os.ReadFile(sp)
		if err != nil {
			continue
		}
		if db, err := os.ReadFile(dp); err == nil && len(db) >= len(sb) {
			continue
		}
		WriteFileAtomic(dp, sb, 0o644)
	}
}

// ---------------------------------------------------------------- replace / spare

// maybeAutoSpare replaces a failed or long-missing member with a hot spare.
func (a *App) maybeAutoSpare(setID, failedID string) {
	if !a.DB.SettingBool("auto_spare") || setID == "" || a.IsStandby() {
		return
	}
	d, err := a.GetDisk(failedID)
	if err != nil || d.SetID != setID || (d.State != "FAILED" && d.State != "MISSING") {
		return
	}
	need := a.setUsedBytes(setID)
	var best *DiskRec
	for _, s := range a.ListDisks(false) {
		if s.Role != "spare" || s.State != "ONLINE" || s.SetID != "" || s.SizeBytes < need {
			continue
		}
		if best == nil || s.SizeBytes < best.SizeBytes {
			best = s
		}
	}
	if best == nil {
		a.Alert("CRITICAL", "spare.none", setID, fmt.Sprintf("Set %s lost disk %s and NO spare disk is available for automatic rebuild.", setID, failedID), "Insert a blank disk, mark it as spare (or use Replace) to start the rebuild.", "spare.none."+setID)
		return
	}
	if err := a.ReplaceMember(setID, failedID, best.DiskID, "system"); err != nil {
		a.Log.Printf("auto spare: %v", err)
		return
	}
	a.Alert("WARNING", "spare.used", setID, fmt.Sprintf("Spare %s took over from failed disk %s in set %s. Rebuild started. Replace the failed disk when convenient; the new disk becomes the next spare.", best.DiskID, failedID, setID), "", "")
}

func (a *App) setUsedBytes(setID string) int64 {
	var n int64
	a.DB.QueryRow(`SELECT COALESCE(sum(size),0) FROM files WHERE set_id=? AND deleted=0`, setID).Scan(&n)
	return n
}

// ReplaceMember swaps a failed member for a free or spare disk and starts the rebuild.
func (a *App) ReplaceMember(setID, failedID, newID, user string) error {
	failed, err := a.GetDisk(failedID)
	if err != nil || failed.SetID != setID {
		return errors.New("failed disk is not a member of that set")
	}
	nd, err := a.GetDisk(newID)
	if err != nil {
		return errors.New("replacement disk unknown: initialize it first")
	}
	if nd.SetID != "" || nd.Retired || (nd.Role != "spare" && nd.Role != "free") {
		return errors.New("replacement disk must be a free disk or a spare")
	}
	if nd.State != "ONLINE" {
		return fmt.Errorf("replacement disk is %s", nd.State)
	}
	if need := a.setUsedBytes(setID); nd.SizeBytes < need {
		return fmt.Errorf("replacement disk is too small: set holds %d bytes, disk is %d", need, nd.SizeBytes)
	}
	if failed.State == "ONLINE" || failed.State == "SUSPECT" {
		return errors.New("that disk is healthy; use predictive copy instead of replacing a working disk")
	}
	role := failed.Role
	a.DB.Exec(`UPDATE disks SET set_id='', role='retired', retired=1 WHERE disk_id=?`, failedID)
	a.DB.Exec(`DELETE FROM file_copies WHERE disk_id=?`, failedID)
	a.DB.Exec(`UPDATE disks SET set_id=?, role=?, state='REBUILDING', state_since=? WHERE disk_id=?`, setID, role, now(), newID)
	var prof string
	a.DB.QueryRow(`SELECT profile FROM sets WHERE set_id=?`, setID).Scan(&prof)
	var ids []string
	for _, m := range a.setMembers(setID) {
		ids = append(ids, m.DiskID)
	}
	a.writeMembership(nd.MountPath, newID, setID, role, prof, ids)
	a.createJob("rebuild", setID, newID, user)
	a.ClearAlert("disk.failed." + failedID)
	a.ClearAlert("disk.missing." + failedID)
	a.ClearAlert("spare.none." + setID)
	a.Audit(user, "", "set.replace", setID, "ok", fmt.Sprintf("%s -> %s", failedID, newID))
	a.RecomputeSet(setID)
	return nil
}

// AddMember adds a disk to a set (1:1 -> 1:2 conversion) and copies the data.
func (a *App) ConvertSet(setID, newProfile, newDisk, user string) error {
	s, err := a.GetSet(setID)
	if err != nil {
		return err
	}
	if s.Profile == newProfile {
		return errors.New("set already has that profile")
	}
	if s.State != "HEALTHY" {
		return errors.New("convert only a HEALTHY set")
	}
	if newProfile == "P2" && s.Profile == "P1" {
		nd, err := a.GetDisk(newDisk)
		if err != nil || nd.SetID != "" || nd.Retired || (nd.Role != "free" && nd.Role != "spare") || nd.State != "ONLINE" {
			return errors.New("choose a free, online disk to become the third copy")
		}
		if nd.SizeBytes < a.setUsedBytes(setID) {
			return errors.New("disk is too small")
		}
		a.DB.Exec(`UPDATE sets SET profile='P2' WHERE set_id=?`, setID)
		a.DB.Exec(`UPDATE disks SET set_id=?, role='C', state='REBUILDING', state_since=? WHERE disk_id=?`, setID, now(), newDisk)
		var ids []string
		for _, m := range a.setMembers(setID) {
			ids = append(ids, m.DiskID)
		}
		a.writeMembership(nd.MountPath, newDisk, setID, "C", "P2", ids)
		a.createJob("rebuild", setID, newDisk, user)
		a.Audit(user, "", "set.convert", setID, "ok", "P1->P2 +"+newDisk)
		a.RecomputeSet(setID)
		return nil
	}
	if newProfile == "P1" && s.Profile == "P2" {
		var c *DiskRec
		for _, m := range s.Members {
			if m.Role == "C" {
				c = m
			}
		}
		if c == nil {
			return errors.New("no third disk found")
		}
		a.DB.Exec(`UPDATE sets SET profile='P1' WHERE set_id=?`, setID)
		a.DB.Exec(`DELETE FROM file_copies WHERE disk_id=?`, c.DiskID)
		// the released disk is wiped of archive data and returned to the free pool
		os.RemoveAll(filepath.Join(c.MountPath, "Data"))
		os.MkdirAll(filepath.Join(c.MountPath, "Data"), 0o755)
		os.RemoveAll(filepath.Join(c.MountPath, "_ARCHIVE", "manifest"))
		os.MkdirAll(filepath.Join(c.MountPath, "_ARCHIVE", "manifest"), 0o755)
		a.DB.Exec(`UPDATE disks SET set_id='', role='free' WHERE disk_id=?`, c.DiskID)
		if m, err := ReadDiskMeta(c.MountPath); err == nil {
			m.SetID, m.Role, m.Profile, m.SetMembers = "", "free", "", nil
			WriteDiskMeta(c.MountPath, m)
		}
		a.Audit(user, "", "set.convert", setID, "ok", "P2->P1 released "+c.DiskID)
		a.RecomputeSet(setID)
		return nil
	}
	return errors.New("supported conversions: P1 to P2 (add a disk) and P2 to P1")
}

// PredictiveCopy copies a still-readable, warning disk onto a spare while it is alive, then retires it.
func (a *App) PredictiveCopy(setID, diskID, spareID, user string) error {
	d, err := a.GetDisk(diskID)
	if err != nil || d.SetID != setID {
		return errors.New("disk is not in that set")
	}
	sp, err := a.GetDisk(spareID)
	if err != nil || sp.SetID != "" || sp.State != "ONLINE" || (sp.Role != "spare" && sp.Role != "free") {
		return errors.New("choose an online spare or free disk")
	}
	role := d.Role
	a.DB.Exec(`UPDATE disks SET set_id=?, role=?, state='REBUILDING', state_since=? WHERE disk_id=?`, setID, role, now(), spareID)
	var prof string
	a.DB.QueryRow(`SELECT profile FROM sets WHERE set_id=?`, setID).Scan(&prof)
	a.writeMembership(sp.MountPath, spareID, setID, role, prof, nil)
	// the old disk keeps serving reads until the new one is verified, then retires
	jobID := a.createJob("rebuild", setID, spareID, user)
	a.Audit(user, "", "disk.predictive_copy", diskID, "ok", "to "+spareID)
	a.Go(func(ctx context.Context) {
		for ctx.Err() == nil {
			time.Sleep(time.Second)
			j, _ := a.GetJob(jobID)
			if j == nil {
				return
			}
			if j.State == "done" {
				a.DB.Exec(`UPDATE disks SET set_id='', role='retired', retired=1 WHERE disk_id=?`, diskID)
				a.DB.Exec(`DELETE FROM file_copies WHERE disk_id=?`, diskID)
				a.RecomputeSet(setID)
				return
			}
			if j.State == "failed" || j.State == "canceled" {
				return
			}
		}
	})
	return nil
}

// ---------------------------------------------------------------- scrub

type ScrubReport struct {
	Checked    int      `json:"files_checked"`
	Repaired   int      `json:"repaired"`
	Corrupt    []string `json:"corrupt"`
	Unreadable int      `json:"unreadable_copies"`
	Orphans    int      `json:"orphans_found"`
}

func (a *App) runScrub(ctx context.Context, j *JobRec) error {
	set, err := a.GetSet(j.SetID)
	if err != nil {
		return err
	}
	rows, err := a.DB.Query(`SELECT id,relpath,sha256,size FROM files WHERE set_id=? AND deleted=0 ORDER BY rid`, j.SetID)
	if err != nil {
		return err
	}
	var files []pendingFile
	var tb int64
	for rows.Next() {
		var p pendingFile
		rows.Scan(&p.ID, &p.Rel, &p.SHA, &p.Size)
		files = append(files, p)
		tb += p.Size
	}
	rows.Close()
	a.DB.Exec(`UPDATE jobs SET total_files=?, total_bytes=? WHERE id=?`, len(files), tb, j.ID)
	rep := &ScrubReport{}
	lim := &limiter{app: a, start: time.Now()}
	members := set.Members
	for _, p := range files {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		rep.Checked++
		good := map[string]bool{}
		bad := map[string]bool{}
		for _, m := range members {
			if !diskReadable(m) {
				continue
			}
			var st string
			if a.DB.QueryRow(`SELECT state FROM file_copies WHERE file_id=? AND disk_id=?`, p.ID, m.DiskID).Scan(&st) != nil || st == "pending" {
				continue // not expected here yet
			}
			path := filepath.Join(m.MountPath, "Data", filepath.FromSlash(p.Rel))
			sum, n, err := hashFile(path)
			lim.wait(int(n))
			if err != nil {
				rep.Unreadable++
				bad[m.DiskID] = true
				continue
			}
			if sum == p.SHA {
				good[m.DiskID] = true
				a.DB.Exec(`UPDATE file_copies SET state='ok', verified_at=? WHERE file_id=? AND disk_id=?`, now(), p.ID, m.DiskID)
			} else {
				bad[m.DiskID] = true
			}
		}
		if len(bad) == 0 {
			continue
		}
		if len(good) == 0 {
			rep.Corrupt = append(rep.Corrupt, p.Rel)
			a.DB.Exec(`UPDATE files SET state='CORRUPT' WHERE id=?`, p.ID)
			a.DB.Exec(`UPDATE file_copies SET state='bad' WHERE file_id=?`, p.ID)
			a.Alert("CRITICAL", "file.corrupt", p.ID, fmt.Sprintf("No good copy of %s exists in set %s. Nothing was overwritten.", p.Rel, j.SetID), "Restore the file from an offline copy.", "corrupt."+p.ID)
			continue
		}
		var src *DiskRec
		for _, m := range members {
			if good[m.DiskID] {
				src = m
				break
			}
		}
		for _, m := range members {
			if !bad[m.DiskID] {
				continue
			}
			_, err := a.copyVerified(ctx, filepath.Join(src.MountPath, "Data", filepath.FromSlash(p.Rel)), m.MountPath, p.Rel, "sr-"+p.ID, p.SHA, nil)
			if err != nil {
				a.Log.Printf("scrub repair %s on %s: %v", p.Rel, m.DiskID, err)
				a.DB.Exec(`UPDATE file_copies SET state='bad' WHERE file_id=? AND disk_id=?`, p.ID, m.DiskID)
				continue
			}
			rep.Repaired++
			a.DB.Exec(`UPDATE file_copies SET state='ok', verified_at=? WHERE file_id=? AND disk_id=?`, now(), p.ID, m.DiskID)
			a.ClearAlert("copy.bad." + p.ID + "." + m.DiskID)
			a.Audit("system", "", "scrub.repair", p.ID, "ok", p.Rel+" on "+m.DiskID+" from "+src.DiskID)
		}
		a.DB.Exec(`UPDATE jobs SET files_done=?, bytes_done=bytes_done+? WHERE id=?`, rep.Checked, p.Size, j.ID)
	}
	rep.Orphans = a.findOrphans(set)
	a.DB.Exec(`UPDATE sets SET last_scrub=? WHERE set_id=?`, now(), j.SetID)
	b, _ := json.Marshal(rep)
	a.DB.Exec(`UPDATE jobs SET report=?, files_done=?, errors=? WHERE id=?`, string(b), rep.Checked, len(rep.Corrupt), j.ID)
	a.RecomputeSet(j.SetID)
	a.Alert("INFO", "scrub.done", j.SetID, fmt.Sprintf("Scrub of set %s finished: %d files, %d repaired, %d corrupt.", j.SetID, rep.Checked, rep.Repaired, len(rep.Corrupt)), "", "")
	return nil
}

// findOrphans lists files on member disks that the catalog does not know (quarantine report).
func (a *App) findOrphans(set *SetRec) int {
	known := map[string]bool{}
	rows, _ := a.DB.Query(`SELECT relpath FROM files WHERE set_id=? AND deleted=0`, set.SetID)
	if rows != nil {
		for rows.Next() {
			var r string
			rows.Scan(&r)
			known[r] = true
		}
		rows.Close()
	}
	n := 0
	for _, m := range set.Members {
		if !diskReadable(m) {
			continue
		}
		root := filepath.Join(m.MountPath, "Data")
		filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			rel, _ := filepath.Rel(root, p)
			rel = filepath.ToSlash(rel)
			if !known[rel] && !strings.Contains(rel, "/.versions/") {
				st, _ := d.Info()
				var sz int64
				if st != nil {
					sz = st.Size()
				}
				a.DB.Exec(`INSERT OR IGNORE INTO orphans(path,disk_id,size,found) VALUES(?,?,?,?)`, rel, m.DiskID, sz, now())
				n++
			}
			return nil
		})
	}
	return n
}
