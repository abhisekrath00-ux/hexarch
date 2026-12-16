package core

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/hexmon/hexarch/internal/crypto"
)

var (
	ErrNoSet    = errors.New("no healthy set with the required protection profile and free space is available")
	ErrNotFound = errors.New("file not found")
	ErrNoCopy   = errors.New("no readable copy: all disks holding this file are offline")
	ErrReadOnly = errors.New("archive is read-only right now")
)

type FileRec struct {
	ID          string            `json:"id"`
	Logical     string            `json:"logical"`
	SetID       string            `json:"set_id"`
	RelPath     string            `json:"path"`
	Name        string            `json:"name"`
	OrigName    string            `json:"orig_name"`
	Project     string            `json:"project"`
	DocType     string            `json:"doctype"`
	Ext         string            `json:"ext"`
	Size        int64             `json:"size"`
	PlainSize   int64             `json:"plain_size"`
	SHA256      string            `json:"sha256"`
	PlainSHA    string            `json:"plain_sha256"`
	Mime        string            `json:"mime"`
	AcqDate     string            `json:"acq_date"`
	UploadTS    int64             `json:"upload_ts"`
	UploadedBy  string            `json:"uploaded_by"`
	Device      string            `json:"device"`
	Point       string            `json:"point"`
	EventNo     string            `json:"event_no"`
	Description string            `json:"description"`
	Tags        []string          `json:"tags"`
	Enc         bool              `json:"encrypted"`
	Version     int               `json:"version"`
	Current     bool              `json:"is_current"`
	DupOf       string            `json:"duplicate_of"`
	Deleted     bool              `json:"deleted"`
	DeletedAt   int64             `json:"deleted_at"`
	Meta        map[string]string `json:"meta"`
	Source      string            `json:"source"`
	State       string            `json:"state"`
	Unchanged   bool              `json:"unchanged,omitempty"`
	Notices     []string          `json:"notices,omitempty"`
	Copies      []CopyRec         `json:"copies,omitempty"`
}

type CopyRec struct {
	DiskID string `json:"disk_id"`
	Role   string `json:"role"`
	State  string `json:"state"`
	Bay    int    `json:"bay"`
	Label  string `json:"label"`
}

const fileCols = `id,logical,set_id,relpath,name,orig_name,project,doctype,ext,size,plain_size,sha256,plain_sha256,mime,acq_date,upload_ts,uploaded_by,device,point,event_no,description,tags,enc,version,is_current,dup_of,deleted,deleted_at,meta,state,source`

func scanFile(sc interface{ Scan(...any) error }) (*FileRec, error) {
	var f FileRec
	var tags, meta string
	var enc, cur, del int
	err := sc.Scan(&f.ID, &f.Logical, &f.SetID, &f.RelPath, &f.Name, &f.OrigName, &f.Project, &f.DocType, &f.Ext, &f.Size, &f.PlainSize, &f.SHA256, &f.PlainSHA, &f.Mime, &f.AcqDate, &f.UploadTS, &f.UploadedBy, &f.Device, &f.Point, &f.EventNo, &f.Description, &tags, &enc, &f.Version, &cur, &f.DupOf, &del, &f.DeletedAt, &meta, &f.State, &f.Source)
	if err != nil {
		return nil, err
	}
	f.Enc, f.Current, f.Deleted = enc == 1, cur == 1, del == 1
	f.Tags = splitTags(tags)
	f.Meta = map[string]string{}
	jsonUnmarshalSafe(meta, &f.Meta)
	return &f, nil
}

func splitTags(s string) []string {
	out := []string{}
	for _, t := range strings.Split(s, ",") {
		if t = strings.TrimSpace(t); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func (a *App) GetFile(id string) (*FileRec, error) {
	f, err := scanFile(a.DB.QueryRow(`SELECT `+fileCols+` FROM files WHERE id=?`, id))
	if err != nil {
		return nil, ErrNotFound
	}
	rows, _ := a.DB.Query(`SELECT fc.disk_id, fc.role, fc.state, d.bay, d.label FROM file_copies fc LEFT JOIN disks d ON d.disk_id=fc.disk_id WHERE fc.file_id=? ORDER BY fc.role`, id)
	if rows != nil {
		for rows.Next() {
			var c CopyRec
			var bay *int
			var lbl *string
			rows.Scan(&c.DiskID, &c.Role, &c.State, &bay, &lbl)
			if bay != nil {
				c.Bay = *bay
			}
			if lbl != nil {
				c.Label = *lbl
			}
			f.Copies = append(f.Copies, c)
		}
		rows.Close()
	}
	return f, nil
}

// PutReq describes one file to be archived.
type PutReq struct {
	Project     string
	Name        string
	Folder      string // optional explicit sub-folder (relative, under the project); overrides the template
	Body        io.Reader
	AcqTime     time.Time
	Device      string
	Point       string
	EventNo     string
	Description string
	Tags        []string
	User        string
	Source      string
	Endpoint    string
	Meta        map[string]string
	ExpectSHA   string // optional client supplied SHA-256 of the plain bytes
	Size        int64  // -1 if unknown
}

// fanout writes identical bytes to all members in parallel at chunk granularity.
// writeFault is a test hook that can make a disk report "no space" part way through a write.
var writeFault func(diskID string, n int64) error

type fanoutMember struct {
	disk *DiskRec
	f    *os.File
	tmp  string
	err  error
}
type fanout struct {
	ms   []*fanoutMember
	h    hash.Hash
	n    int64
	need int
	app  *App
}

func (fo *fanout) alive() int {
	n := 0
	for _, m := range fo.ms {
		if m.err == nil {
			n++
		}
	}
	return n
}

func (fo *fanout) Write(p []byte) (int, error) {
	fo.h.Write(p)
	fo.n += int64(len(p))
	var wg sync.WaitGroup
	for _, m := range fo.ms {
		if m.err != nil {
			continue
		}
		wg.Add(1)
		go func(m *fanoutMember) {
			defer wg.Done()
			var werr error
			if writeFault != nil {
				werr = writeFault(m.disk.DiskID, int64(len(p)))
			}
			if werr == nil {
				_, werr = m.f.Write(p)
			}
			if err := werr; err != nil {
				m.err = err
				if !isNoSpace(err) { // a full disk is not a failing disk
					fo.app.diskIOError(m.disk.DiskID, err)
				}
			}
		}(m)
	}
	wg.Wait()
	if fo.alive() < fo.need {
		for _, m := range fo.ms {
			if isNoSpace(m.err) {
				return 0, fmt.Errorf("no space left on %s: %w", m.disk.DiskID, m.err)
			}
		}
		return 0, fmt.Errorf("only %d of the required %d copies are writable", fo.alive(), fo.need)
	}
	return len(p), nil
}

type captureWriter struct {
	buf []byte
	max int
}

func (c *captureWriter) Write(p []byte) (int, error) {
	if len(c.buf) < c.max {
		n := c.max - len(c.buf)
		if n > len(p) {
			n = len(p)
		}
		c.buf = append(c.buf, p[:n]...)
	}
	return len(p), nil
}

// profileSatisfies reports whether a set with profile have protects at least as well as a
// request that asks for want: a three-copy set (P2) serves a two-copy request (P1), the
// reverse does not. A request no set can meet still fails with ErrNoSet.
func profileSatisfies(have, want string) bool {
	hc, wc := profileCopies[have], profileCopies[want]
	return hc > 0 && wc > 0 && hc >= wc
}

// pickSet chooses the set a new file goes to: right profile, healthy, most free space.
func (a *App) pickSet(profile string, need int64, prefer, project string) (*SetRec, error) {
	return a.pickSetEx(profile, need, prefer, project, nil)
}

// pickSetEx is pickSet that also skips the sets in excl (sets that filled up during this write).
func (a *App) pickSetEx(profile string, need int64, prefer, project string, excl map[string]bool) (*SetRec, error) {
	skip := a.DB.SettingBool("skip_degraded_for_new_writes")
	fill := a.DB.SettingInt("fill_limit_pct")
	var best *SetRec

	mode := a.DB.Setting("placement_mode")
	affinity := map[string]int64{}
	if mode == "project" && project != "" {
		rows, err := a.DB.Query(`SELECT set_id, count(*) FROM files WHERE project=? AND deleted=0 GROUP BY set_id`, project)
		if err == nil {
			for rows.Next() {
				var id string
				var n int64
				rows.Scan(&id, &n)
				affinity[id] = n
			}
			rows.Close()
		}
	}
	// better: more free space wins; sets within 5% free-space of each other are
	// balanced by fewest bytes already stored in the catalog.
	better := func(x, y *SetRec) bool {
		// the closest protection that satisfies the request wins, so a two-copy set is
		// used for a two-copy request even when a three-copy set has more room
		if xc, yc := profileCopies[x.Profile], profileCopies[y.Profile]; xc != yc {
			return xc < yc
		}
		d := x.FreeBytes - y.FreeBytes
		tol := y.FreeBytes / 20
		if d > tol {
			return true
		}
		if d < -tol {
			return false
		}
		if x.Bytes != y.Bytes {
			return x.Bytes < y.Bytes
		}
		return x.FreeBytes > y.FreeBytes
	}
	consider := func(s *SetRec, allowDegraded bool) {
		if excl[s.SetID] {
			return
		}
		if s.Service && s.Healthy < s.Copies {
			return
		}
		if s.State != "HEALTHY" && s.State != "RESYNC" && !(allowDegraded && (s.State == "DEGRADED") && s.Healthy >= 1) {
			return
		}
		if s.FreeBytes < need+(1<<20) {
			return
		}
		if s.SizeBytes > 0 && fill > 0 {
			usedPct := 100 * float64(s.SizeBytes-s.FreeBytes+need) / float64(s.SizeBytes)
			if usedPct > float64(fill) {
				return
			}
		}
		if best == nil {
			best = s
			return
		}
		switch mode {
		case "fill-first":
			// keep the earliest set until it reaches the fill limit
		case "project":
			if affinity[s.SetID] > affinity[best.SetID] || (affinity[s.SetID] == affinity[best.SetID] && better(s, best)) {
				best = s
			}
		default:
			if better(s, best) {
				best = s
			}
		}
	}
	sets := a.ListSets()
	if prefer != "" {
		for _, s := range sets {
			if s.SetID == prefer && !excl[s.SetID] && (s.State == "HEALTHY" || s.State == "RESYNC") {
				if s.FreeBytes >= need+(1<<20) {
					return s, nil
				}
			}
		}
	}
	for _, s := range sets {
		if profileSatisfies(s.Profile, profile) {
			consider(s, false)
		}
	}
	if best == nil && !skip {
		for _, s := range sets {
			if profileSatisfies(s.Profile, profile) {
				consider(s, true)
			}
		}
	}
	if best == nil {
		if need > 0 {
			var most int64
			room := 0
			for _, s := range sets {
				if profileSatisfies(s.Profile, profile) && !excl[s.SetID] && (s.State == "HEALTHY" || s.State == "RESYNC") {
					room++
					if s.FreeBytes > most {
						most = s.FreeBytes
					}
				}
			}
			if room > 0 {
				return nil, fmt.Errorf("not enough space on any set: the file needs %s and the set with the most room has %s free. A file is stored whole on one set (it is not split across sets), so add a disk set with larger disks or free up space", HumanBytes(need), HumanBytes(most))
			}
		}
		return nil, ErrNoSet
	}
	return best, nil
}

// setFullError says a set ran out of space while a file was being written to it.
type setFullError struct {
	SetID string
	Err   error
}

func (e *setFullError) Error() string {
	return fmt.Sprintf("set %s ran out of space while writing: %v", e.SetID, e.Err)
}
func (e *setFullError) Unwrap() error { return e.Err }

func isNoSpace(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, syscall.ENOSPC) {
		return true
	}
	m := strings.ToLower(err.Error())
	return strings.Contains(m, "no space left") || strings.Contains(m, "not enough space on the disk") || strings.Contains(m, "disk is full") || strings.Contains(m, "no space on device")
}

// fullSets lists healthy sets of the profile that cannot take need bytes (for the user notice).
func (a *App) fullSets(profile string, need int64, chosen string) []*SetRec {
	var out []*SetRec
	if need <= 0 {
		return nil
	}
	for _, s := range a.ListSets() {
		if profileSatisfies(s.Profile, profile) && s.SetID != chosen && (s.State == "HEALTHY" || s.State == "RESYNC") && s.FreeBytes < need+(1<<20) {
			out = append(out, s)
		}
	}
	return out
}

func setName(s *SetRec) string {
	if s.Label != "" {
		return s.SetID + " (" + s.Label + ")"
	}
	return s.SetID
}

// Put stores a file. If the chosen set has not enough space (before or during the write)
// the file goes to the next set of the same profile that has room, with a notice, an
// alert and an audit entry. A body that can seek (a staged or spooled file) is restarted
// on the next set; a pure stream cannot be, so it fails clearly and a resend picks another set.
func (a *App) Put(req PutReq) (*FileRec, error) {
	excl := map[string]bool{}
	var notes []string
	for attempt := 0; ; attempt++ {
		rec, err := a.putOnce(req, excl, &notes)
		var sf *setFullError
		if err == nil {
			if rec != nil && len(notes) > 0 {
				rec.Notices = notes
			}
			return rec, err
		}
		if !errors.As(err, &sf) {
			return nil, err
		}
		excl[sf.SetID] = true
		seeker, ok := req.Body.(io.Seeker)
		if !ok || attempt >= 8 {
			a.Alert("WARNING", "upload.set_full", sf.SetID, fmt.Sprintf("Set %s ran out of space while %s was being written. The upload was stopped because it is a live stream that cannot be restarted. Send it again: it will go to a set with room.", sf.SetID, req.Name), "Add disks or free space.", "setfull."+sf.SetID)
			a.Audit(req.User, "", "upload.set_full", req.Name, "failed", "set "+sf.SetID+" full during a stream; resend needed")
			return nil, fmt.Errorf("not enough space: set %s ran out of space while the file was streaming. Send the file again, it will be placed on a set with room", sf.SetID)
		}
		if _, e := seeker.Seek(0, io.SeekStart); e != nil {
			return nil, fmt.Errorf("not enough space on set %s and the upload could not be restarted: %v", sf.SetID, e)
		}
		msg := fmt.Sprintf("Not enough space in set %s, moving to the next set.", sf.SetID)
		notes = append(notes, msg)
		a.Alert("INFO", "upload.set_full", sf.SetID, fmt.Sprintf("%s File: %s.", msg, req.Name), "", "setfull."+sf.SetID)
		a.Audit(req.User, "", "upload.set_full", req.Name, "moved", "set "+sf.SetID+" ran out of space during the write; restarted on the next set")
	}
}

// PlanPlacement says where a file of size bytes would go and what notice the user should see.
func (a *App) PlanPlacement(project, name string, size int64) (*SetRec, []string, error) {
	ext, dt := a.DocType(SafeName(name))
	profile, _, _, _ := a.Resolve(SafeName(project), dt, ext, "", nil)
	set, err := a.pickSet(profile, size, "", project)
	if err != nil {
		return nil, nil, err
	}
	return set, a.spaceNotes(profile, size, set), nil
}

func (a *App) spaceNotes(profile string, need int64, chosen *SetRec) []string {
	full := a.fullSets(profile, need, chosen.SetID)
	if len(full) == 0 {
		return nil
	}
	var names []string
	for _, s := range full {
		names = append(names, fmt.Sprintf("%s (%s free)", setName(s), HumanBytes(s.FreeBytes)))
	}
	return []string{fmt.Sprintf("Not enough space in %s for this %s file, so it is stored on set %s instead.", strings.Join(names, ", "), HumanBytes(need), setName(chosen))}
}

func (a *App) requiredAcks(profile string, healthy int) int {
	switch profile {
	case "P0":
		return 1
	case "P2":
		n := a.DB.SettingInt("ack_policy_1_2")
		if n < 2 || n > 3 {
			n = 2
		}
		if healthy < n {
			return healthy
		}
		return n
	default:
		if healthy < 2 {
			return 1
		}
		return 2
	}
}

// memberGuard checks the disk still belongs to this node and epoch before writing.
func (a *App) memberGuard(d *DiskRec) error {
	if v, ok := a.metaCache.Load(d.MountPath); ok {
		c := v.(cachedMeta)
		if time.Since(c.at) < 3*time.Second {
			return c.err
		}
	}
	var gerr error
	m, err := ReadDiskMeta(d.MountPath)
	switch {
	case err != nil:
		gerr = fmt.Errorf("disk %s: cannot read identity: %v", d.DiskID, err)
	case m.DiskID != d.DiskID:
		gerr = fmt.Errorf("disk at %s is %s, expected %s: disks were swapped", d.MountPath, m.DiskID, d.DiskID)
	case m.Epoch > a.Epoch():
		gerr = fmt.Errorf("disk %s carries epoch %d, newer than this node (%d): another server took over", d.DiskID, m.Epoch, a.Epoch())
		a.Freeze(gerr.Error())
		a.Alert("CRITICAL", "ha.epoch", d.DiskID, "STOPPED ALL WRITES: "+gerr.Error(), "Another server has taken over these disks. Do not run two servers on the same disks. Check the HA page.", "ha.epoch")
	}
	a.metaCache.Store(d.MountPath, cachedMeta{at: time.Now(), err: gerr})
	return gerr
}

type cachedMeta struct {
	at  time.Time
	err error
}

func shaOf(h hash.Hash) string { return hex.EncodeToString(h.Sum(nil)) }

// Put archives a file: classify, choose set, write all copies in parallel, verify,
// version, record in the catalog and manifests.
func (a *App) putOnce(req PutReq, excl map[string]bool, notes *[]string) (*FileRec, error) {
	if a.IsStandby() {
		return nil, ErrStandby
	}
	if r := a.Frozen(); r != "" {
		return nil, fmt.Errorf("%w: %s", ErrFrozen, r)
	}
	if req.Project == "" {
		req.Project = req.User
	}
	if req.Project == "" {
		req.Project = "Unassigned"
	}
	req.Project = SafeName(req.Project)
	orig := path.Base(strings.ReplaceAll(req.Name, "\\", "/"))
	name := SafeName(orig)
	ext, doctype := a.DocType(name)
	var sniffMime string
	if req.Body != nil {
		br := bufio.NewReaderSize(req.Body, 64*1024)
		head, _ := br.Peek(512)
		sd, sm := SniffType(head)
		sniffMime = sm
		if doctype == "Other" {
			doctype = sd
		}
		req.Body = br
	}
	if req.AcqTime.IsZero() {
		req.AcqTime = time.Now()
	}
	if req.Source == "" {
		req.Source = "web"
	}
	profile, encrypt, tmplName, _ := a.Resolve(req.Project, doctype, ext, req.Endpoint, req.Tags)
	var dk []byte
	var keyID [8]byte
	var suite string
	var pqcPub *crypto.PQCKeys
	if encrypt {
		var err error
		suite = a.EncryptionSuite()
		if crypto.IsHybrid(suite) {
			pqcPub, keyID, err = a.pqcPublic()
		} else {
			dk, keyID, err = a.dataKey()
		}
		if err != nil {
			return nil, err
		}
	}
	// folder
	vals := map[string]string{"project": req.Project, "doctype": doctype, "ext": ext, "yyyy": req.AcqTime.Format("2006"), "mm": req.AcqTime.Format("01"), "dd": req.AcqTime.Format("02"), "device": req.Device}
	var dir string
	if req.Folder != "" {
		dir = req.Project + "/" + RenderTemplate(req.Folder, vals, req.Tags, req.Meta)
	} else {
		dir = RenderTemplate(a.templatePattern(tmplName), vals, req.Tags, mergeMeta(req.Meta, map[string]string{"event": req.EventNo}))
		if !strings.HasPrefix(dir, req.Project+"/") && dir != req.Project {
			dir = req.Project + "/" + dir
		}
	}
	if lim := a.DB.SettingInt("max_path_len"); lim > 0 && len("Data/")+len(dir)+1+len(name)+len(".ver000") > lim {
		return nil, fmt.Errorf("path too long for Windows (%d characters, limit %d): use shorter folder or file names", len(dir)+1+len(name), lim)
	}
	logical := strings.ToLower(dir + "/" + name)
	var prev *FileRec
	if f, err := scanFile(a.DB.QueryRow(`SELECT `+fileCols+` FROM files WHERE logical=? AND is_current=1 AND deleted=0`, logical)); err == nil {
		prev = f
	}
	prefer := ""
	if prev != nil {
		prefer = prev.SetID
	}
	need := req.Size
	if need < 0 {
		need = 0
	}
	if cap := int64(a.DB.SettingInt("max_upload_gb")); cap > 0 && need > cap<<30 {
		return nil, fmt.Errorf("file is larger than the configured limit of %d GB (setting max_upload_gb; 0 means no limit)", cap)
	}
	set, err := a.pickSetEx(profile, need, prefer, req.Project, excl)
	if err != nil {
		if need > 0 && strings.Contains(err.Error(), "not enough space") {
			a.Alert("WARNING", "upload.no_room", req.Project, fmt.Sprintf("%s (%s) was refused: %v", req.Name, HumanBytes(need), err), "Add disks or free space, or use a larger set.", "noroom."+req.Project)
			a.Audit(req.User, "", "upload.refused", req.Name, "no_space", err.Error())
		}
		return nil, err
	}
	if len(excl) == 0 {
		if n := a.spaceNotes(profile, need, set); len(n) > 0 {
			*notes = append(*notes, n...)
			a.Alert("INFO", "upload.set_full", set.SetID, n[0]+" File: "+req.Name+".", "", "setskip."+set.SetID)
			a.Audit(req.User, "", "upload.set_full", req.Name, "moved", n[0])
		}
	}
	var members []*DiskRec
	for _, m := range set.Members {
		if diskHealthy(m) || m.State == "REBUILDING" {
			if err := a.memberGuard(m); err != nil {
				a.Log.Printf("write skip: %v", err)
				continue
			}
			members = append(members, m)
		}
	}
	need2 := a.requiredAcks(set.Profile, len(members))
	if len(members) < need2 || len(members) == 0 {
		return nil, ErrNoSet
	}
	if r := a.Frozen(); r != "" {
		return nil, fmt.Errorf("%w: %s", ErrFrozen, r)
	}
	a.activeWrites.Add(1)
	defer a.activeWrites.Add(-1)
	id := NewID()
	fo := &fanout{h: sha256.New(), need: need2, app: a}
	for _, m := range members {
		tmp := filepath.Join(m.MountPath, "_ARCHIVE", "tmp", id+".part")
		os.MkdirAll(filepath.Dir(tmp), 0o755)
		f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o644)
		fm := &fanoutMember{disk: m, f: f, tmp: tmp, err: err}
		if err != nil {
			a.diskIOError(m.DiskID, err)
		}
		fo.ms = append(fo.ms, fm)
	}
	cleanup := func() {
		for _, m := range fo.ms {
			if m.f != nil {
				m.f.Close()
			}
			os.Remove(m.tmp)
		}
	}
	if fo.alive() < need2 {
		cleanup()
		return nil, fmt.Errorf("cannot create temporary file on enough disks of set %s", set.SetID)
	}
	plainH := sha256.New()
	cap := &captureWriter{max: 256 << 10}
	var plainN int64
	bw := bufio.NewWriterSize(fo, 1<<20)
	src := io.TeeReader(io.TeeReader(req.Body, plainH), cap)
	counter := &countReader{r: src}
	if encrypt {
		if suite == crypto.SuiteAESGCM || suite == "" {
			plainN, err = crypto.Encrypt(bw, counter, keyID, dk)
		} else {
			plainN, err = crypto.EncryptSuite(bw, counter, suite, keyID, dk, pqcPub)
		}
	} else {
		plainN, err = io.Copy(bw, counter)
	}
	if err == nil {
		err = bw.Flush()
	}
	if err != nil {
		cleanup()
		if isNoSpace(err) {
			return nil, &setFullError{SetID: set.SetID, Err: err}
		}
		return nil, fmt.Errorf("write failed: %w", err)
	}
	storedSHA := shaOf(fo.h)
	plainSHA := shaOf(plainH)
	if !encrypt {
		plainSHA = storedSHA
	}
	if req.ExpectSHA != "" && !strings.EqualFold(req.ExpectSHA, plainSHA) {
		cleanup()
		return nil, fmt.Errorf("checksum mismatch: client sent %s, received %s", req.ExpectSHA, plainSHA)
	}
	for _, m := range fo.ms {
		if m.err == nil {
			if e := m.f.Sync(); e != nil {
				m.err = e
				a.diskIOError(m.disk.DiskID, e)
			}
		}
		m.f.Close()
		m.f = nil
	}
	// verify after write: re-read each copy
	if a.DB.SettingBool("verify_after_write") {
		var wg sync.WaitGroup
		for _, m := range fo.ms {
			if m.err != nil {
				continue
			}
			wg.Add(1)
			go func(m *fanoutMember) {
				defer wg.Done()
				h, _, e := hashFile(m.tmp)
				if e != nil {
					m.err = e
					a.diskIOError(m.disk.DiskID, e)
				} else if h != storedSHA {
					m.err = fmt.Errorf("verify mismatch on %s", m.disk.DiskID)
					a.diskIOError(m.disk.DiskID, m.err)
				}
			}(m)
		}
		wg.Wait()
	}
	if fo.alive() < need2 {
		cleanup()
		return nil, fmt.Errorf("verification failed: fewer than %d good copies", need2)
	}
	storedN := fo.n
	// ---- commit section (serialised so versions and name collisions are safe)
	a.writeMu.Lock()
	defer a.writeMu.Unlock()
	// re-check previous version under the lock
	prev = nil
	if f, err := scanFile(a.DB.QueryRow(`SELECT `+fileCols+` FROM files WHERE logical=? AND is_current=1 AND deleted=0`, logical)); err == nil {
		prev = f
	}
	if prev != nil && prev.PlainSHA == plainSHA && prev.SetID == set.SetID {
		cleanup()
		prev.Unchanged = true
		return prev, nil
	}
	seq := a.DB.NextSeq()
	version := 1
	var prevCopyRoots []string
	prevRel := ""
	if prev != nil {
		version = prev.Version + 1
		pdir := path.Dir(prev.RelPath)
		pext := path.Ext(prev.Name)
		verRel := fmt.Sprintf("%s/.versions/%s/v%04d_%s%s", pdir, prev.Name, prev.Version, time.Unix(prev.UploadTS, 0).UTC().Format("20060102T150405Z"), pext)
		okCopies := 0
		for _, c := range a.fileCopyDisks(prev.ID) {
			from := filepath.Join(c.MountPath, "Data", filepath.FromSlash(prev.RelPath))
			to := filepath.Join(c.MountPath, "Data", filepath.FromSlash(verRel))
			os.MkdirAll(filepath.Dir(to), 0o755)
			if err := os.Rename(from, to); err != nil {
				a.Log.Printf("version move on %s: %v", c.DiskID, err)
				continue
			}
			okCopies++
			prevCopyRoots = append(prevCopyRoots, c.MountPath)
		}
		if okCopies == 0 {
			cleanup()
			return nil, errors.New("cannot move previous version aside: its disks are not reachable. Retry when the set is healthy")
		}
		prevRel = verRel
	}
	// keep the stored path, and the path of a later ".versions" copy, inside the Windows limit of 259 characters
	if over := len(dir) + 2*len(name) + 50 + len("X:\\Data\\") - windowsMaxPath; over > 0 {
		ext := path.Ext(name)
		base := strings.TrimSuffix(name, ext)
		cut := (over + 1) / 2
		if len(base)-cut >= 8 {
			name = base[:len(base)-cut] + ext
		}
	}
	finalRel := dir + "/" + name
	// collision with an orphan or case-variant on disk
	for i := 2; ; i++ {
		clash := false
		for _, m := range fo.ms {
			if m.err == nil {
				if _, err := os.Stat(filepath.Join(m.disk.MountPath, "Data", filepath.FromSlash(finalRel))); err == nil {
					clash = true
				}
			}
		}
		if !clash {
			break
		}
		b := strings.TrimSuffix(name, path.Ext(name))
		finalRel = fmt.Sprintf("%s/%s (%d)%s", dir, b, i, path.Ext(name))
		if i > 500 {
			cleanup()
			return nil, errors.New("too many name collisions")
		}
	}
	var okRoots []string
	var okDisks, badDisks []*DiskRec
	for _, m := range fo.ms {
		if m.err == nil {
			dst := filepath.Join(m.disk.MountPath, "Data", filepath.FromSlash(finalRel))
			if err := os.MkdirAll(filepath.Dir(dst), 0o755); err == nil {
				if err := os.Rename(m.tmp, dst); err == nil {
					os.Chtimes(dst, req.AcqTime, req.AcqTime) // file date = capture date, as seen on any PC
					okRoots = append(okRoots, m.disk.MountPath)
					okDisks = append(okDisks, m.disk)
					continue
				} else {
					m.err = err
				}
			} else {
				m.err = err
			}
			a.diskIOError(m.disk.DiskID, m.err)
		}
		os.Remove(m.tmp)
	}
	for _, d := range set.Members {
		in := false
		for _, o := range okDisks {
			if o.DiskID == d.DiskID {
				in = true
			}
		}
		if !in {
			badDisks = append(badDisks, d)
		}
	}
	if len(okDisks) < need2 {
		for _, m := range okDisks {
			os.Remove(filepath.Join(m.MountPath, "Data", filepath.FromSlash(finalRel)))
		}
		// restore previous version name
		if prev != nil {
			for _, c := range a.fileCopyDisks(prev.ID) {
				os.Rename(filepath.Join(c.MountPath, "Data", filepath.FromSlash(prevRel)), filepath.Join(c.MountPath, "Data", filepath.FromSlash(prev.RelPath)))
			}
		}
		return nil, fmt.Errorf("commit failed: only %d good copies", len(okDisks))
	}
	dupOf := ""
	var dupID string
	if a.DB.QueryRow(`SELECT id FROM files WHERE plain_sha256=? AND plain_size=? AND deleted=0 AND is_current=1 AND logical!=? ORDER BY upload_ts LIMIT 1`, plainSHA, plainN, logical).Scan(&dupID) == nil {
		dupOf = dupID
	}
	mime := mimeFor(ext)
	if (mime == "application/octet-stream" || ext == "") && sniffMime != "" {
		mime = sniffMime
	}
	rec := &FileRec{ID: id, Logical: logical, SetID: set.SetID, RelPath: finalRel, Name: path.Base(finalRel), OrigName: orig, Project: req.Project, DocType: doctype, Ext: ext,
		Size: storedN, PlainSize: plainN, SHA256: storedSHA, PlainSHA: plainSHA, Mime: mime, AcqDate: req.AcqTime.Format("2006-01-02"), UploadTS: time.Now().Unix(), UploadedBy: req.User,
		Device: req.Device, Point: req.Point, EventNo: req.EventNo, Description: req.Description, Tags: dedupTags(req.Tags), Enc: encrypt, Version: version, Current: true, DupOf: dupOf, Meta: req.Meta, Source: req.Source, State: "OK"}
	if rec.Meta == nil {
		rec.Meta = map[string]string{}
	}
	tx, err := a.DB.Begin()
	if err != nil {
		return nil, err
	}
	if prev != nil {
		tx.Exec(`UPDATE files SET relpath=?, is_current=0 WHERE id=?`, prevRel, prev.ID)
	}
	res, err := tx.Exec(`INSERT INTO files(id,logical,set_id,relpath,name,orig_name,project,doctype,ext,size,plain_size,sha256,plain_sha256,mime,acq_date,upload_ts,uploaded_by,device,point,event_no,description,tags,enc,version,is_current,dup_of,meta,seq,source)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,1,?,?,?,?)`,
		rec.ID, rec.Logical, rec.SetID, rec.RelPath, rec.Name, rec.OrigName, rec.Project, rec.DocType, rec.Ext, rec.Size, rec.PlainSize, rec.SHA256, rec.PlainSHA, rec.Mime, rec.AcqDate, rec.UploadTS, rec.UploadedBy, rec.Device, rec.Point, rec.EventNo, rec.Description, strings.Join(rec.Tags, ","), b2i(rec.Enc), rec.Version, rec.DupOf, metaJSON(rec.Meta), seq, rec.Source)
	if err != nil {
		tx.Rollback()
		return nil, err
	}
	rid, _ := res.LastInsertId()
	for _, d := range okDisks {
		tx.Exec(`INSERT INTO file_copies(file_id,disk_id,role,state,verified_at) VALUES(?,?,?, 'ok', ?)`, id, d.DiskID, d.Role, now())
	}
	for _, d := range badDisks {
		tx.Exec(`INSERT INTO file_copies(file_id,disk_id,role,state) VALUES(?,?,?, 'pending')`, id, d.DiskID, d.Role)
	}
	if prev != nil {
		// previous version copies stay as they are; their path changed
	}
	for _, t := range rec.Tags {
		tx.Exec(`INSERT OR IGNORE INTO file_tags(file_id,tag) VALUES(?,?)`, id, t)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	a.indexFile(rid, rec, string(cap.buf), !encrypt)
	// manifests (all successful copies, previous version move on its roots)
	if prev != nil {
		f := false
		a.writeManifest(prevCopyRoots, &ManLine{Seq: a.DB.NextSeq(), Op: "ver", ID: prev.ID, Rel: prevRel, Cur: &f})
	}
	line := &ManLine{Seq: seq, Op: "put", ID: id, Set: rec.SetID, Rel: rec.RelPath, Logical: logical, Name: rec.Name, Orig: orig, Project: rec.Project, DocType: doctype, Ext: ext, Size: storedN, Plain: plainN, SHA: storedSHA, PSHA: plainSHA, Enc: encrypt, Acq: rec.AcqDate, By: req.User, Device: req.Device, Point: req.Point, Event: req.EventNo, Desc: req.Description, Tags: rec.Tags, Ver: version, Dup: dupOf, Src: req.Source, Meta: req.Meta, TS: rec.UploadTS}
	tr := true
	line.Cur = &tr
	if failed := a.writeManifest(okRoots, line); len(failed) > 0 {
		a.Log.Printf("manifest write failed on %v", failed)
	}
	a.BytesIn.Add(storedN)
	if len(badDisks) > 0 {
		a.Alert("WARNING", "write.pending", set.SetID, fmt.Sprintf("File %s was stored with %d of %d copies; the rest is pending and will be copied when the disk returns or is replaced.", rec.Name, len(okDisks), len(set.Members)), "", "pending."+set.SetID)
		a.RecomputeSet(set.SetID)
	}
	if rec.DupOf != "" {
		a.Audit(req.User, "", "file.duplicate", id, "flagged", "duplicate of "+dupOf)
	}
	a.asyncDerive(rec)
	a.Emit("file.stored", map[string]any{"id": rec.ID, "name": rec.Name, "project": rec.Project, "size": rec.Size, "sha256": rec.SHA256, "copies": len(okDisks)})
	return rec, nil
}

type countReader struct {
	r io.Reader
	n int64
}

func (c *countReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

func mergeMeta(a, b map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range b {
		if v != "" {
			out[k] = v
		}
	}
	for k, v := range a {
		out[k] = v
	}
	return out
}

func dedupTags(in []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, t := range in {
		t = strings.TrimSpace(strings.ReplaceAll(t, ",", " "))
		if t == "" || seen[strings.ToLower(t)] {
			continue
		}
		seen[strings.ToLower(t)] = true
		out = append(out, t)
	}
	sort.Strings(out)
	return out
}

func hashFile(p string) (string, int64, error) {
	f, err := os.Open(p)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", n, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// fileCopyDisks lists the disks holding an 'ok' copy that are reachable for read/write.
func (a *App) fileCopyDisks(fileID string) []*DiskRec {
	rows, err := a.DB.Query(`SELECT `+prefixCols("d.", diskCols)+` FROM file_copies fc JOIN disks d ON d.disk_id=fc.disk_id WHERE fc.file_id=? AND fc.state='ok' AND d.retired=0 ORDER BY d.disk_id`, fileID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []*DiskRec
	for rows.Next() {
		if d, err := scanDisk(rows); err == nil && diskReadable(d) {
			out = append(out, d)
		}
	}
	return out
}

func prefixCols(p, cols string) string {
	return regexp.MustCompile(`\b([a-z_]+)\b`).ReplaceAllStringFunc(cols, func(w string) string {
		if w == "COALESCE" || w == "COALESCE(" {
			return w
		}
		return p + w
	})
}

// diskIOError records an I/O failure; repeated failures mark the disk FAILED.
func (a *App) diskIOError(diskID string, err error) {
	a.Log.Printf("IO error on %s: %v", diskID, err)
	a.DB.Exec(`UPDATE disks SET error_count=error_count+1 WHERE disk_id=?`, diskID)
	v, _ := a.diskLocks.LoadOrStore(diskID, &diskStat{})
	st := v.(*diskStat)
	st.mu.Lock()
	if time.Since(st.lastErr) > 10*time.Minute {
		st.errors = 0
	}
	st.errors++
	st.lastErr = time.Now()
	n := st.errors
	st.mu.Unlock()
	if n >= 3 {
		a.markDiskFailed(diskID, fmt.Sprintf("repeated I/O errors (last: %v)", err))
	}
}

// ---------------------------------------------------------------- read path

// File handle that fails over to another copy on error.
type ReadHandle struct {
	app   *App
	File  *FileRec
	cands []*DiskRec
	idx   int
	f     *os.File
	rs    io.ReadSeeker
	pos   int64
	size  int64
	dk    []byte
	priv  *crypto.HybridPriv
}

func (h *ReadHandle) Size() int64 { return h.size }
func (h *ReadHandle) Close() error {
	if h.f != nil {
		return h.f.Close()
	}
	return nil
}

func (h *ReadHandle) open(from int) error {
	var lastErr error = ErrNoCopy
	for i := from; i < len(h.cands); i++ {
		d := h.cands[i]
		p := filepath.Join(d.MountPath, "Data", filepath.FromSlash(h.File.RelPath))
		f, err := os.Open(p)
		if err != nil {
			h.app.diskIOError(d.DiskID, err)
			lastErr = err
			continue
		}
		st, err := f.Stat()
		if err != nil || st.Size() != h.File.Size {
			f.Close()
			lastErr = fmt.Errorf("copy on %s has the wrong size", d.DiskID)
			h.app.markCopyBad(h.File.ID, d.DiskID)
			continue
		}
		if h.app.DB.SettingBool("verify_on_read") {
			if sum, _, e := hashFile(p); e != nil || sum != h.File.SHA256 {
				f.Close()
				lastErr = fmt.Errorf("copy on %s failed verification", d.DiskID)
				h.app.markCopyBad(h.File.ID, d.DiskID)
				continue
			}
		}
		var rs io.ReadSeeker = f
		size := st.Size()
		if h.File.Enc {
			r, err := crypto.NewReaderKeys(f, st.Size(), h.dk, h.priv)
			if err != nil {
				f.Close()
				if errors.Is(err, crypto.ErrLocked) {
					return err
				}
				lastErr = err
				continue
			}
			rs, size = r, r.Size()
		}
		if h.f != nil {
			h.f.Close()
		}
		h.f, h.rs, h.idx, h.size = f, rs, i, size
		if _, err := rs.Seek(h.pos, io.SeekStart); err != nil {
			lastErr = err
			continue
		}
		return nil
	}
	return lastErr
}

func (h *ReadHandle) Read(p []byte) (int, error) {
	n, err := h.rs.Read(p)
	h.pos += int64(n)
	h.app.BytesOut.Add(int64(n))
	if err != nil && err != io.EOF {
		h.app.diskIOError(h.cands[h.idx].DiskID, err)
		if e2 := h.open(h.idx + 1); e2 == nil {
			if n > 0 {
				return n, nil
			}
			return h.Read(p)
		}
	}
	return n, err
}

func (h *ReadHandle) Seek(off int64, whence int) (int64, error) {
	np, err := h.rs.Seek(off, whence)
	h.pos = np
	return np, err
}

// OpenFile opens the best available copy with automatic failover.
func (a *App) OpenFile(id string) (*ReadHandle, error) {
	if a.IsStandby() {
		return nil, ErrStandby
	}
	f, err := a.GetFile(id)
	if err != nil {
		return nil, err
	}
	cands := a.fileCopyDisks(id)
	if len(cands) == 0 {
		return nil, ErrNoCopy
	}
	// least busy first, rotate for balance
	sort.SliceStable(cands, func(i, j int) bool { return cands[i].DiskID < cands[j].DiskID })
	if len(cands) > 1 {
		r := int(a.rr.Add(1)) % len(cands)
		cands = append(cands[r:], cands[:r]...)
	}
	h := &ReadHandle{app: a, File: f, cands: cands}
	if f.Enc {
		dk, _, err := a.dataKey()
		if err != nil {
			return nil, err
		}
		h.dk = dk
		if p, err := a.pqcPriv(dk); err == nil {
			h.priv = p
		}
	}
	if err := h.open(0); err != nil {
		return nil, err
	}
	return h, nil
}

func (a *App) markCopyBad(fileID, diskID string) {
	a.DB.Exec(`UPDATE file_copies SET state='bad' WHERE file_id=? AND disk_id=?`, fileID, diskID)
	var set string
	a.DB.QueryRow(`SELECT set_id FROM files WHERE id=?`, fileID).Scan(&set)
	a.Alert("WARNING", "copy.bad", fileID, fmt.Sprintf("A copy of file %s on disk %s is missing or damaged. It will be repaired from another copy.", fileID, diskID), "Run a scrub of the set or wait for the automatic repair.", "copy.bad."+fileID+"."+diskID)
}
