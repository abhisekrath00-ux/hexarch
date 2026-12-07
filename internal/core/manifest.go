package core

import (
	"bufio"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Manifest lines are append-only JSON records on every disk of a set. They are
// enough to rebuild the whole catalog (RebuildCatalog) without any database.
//
//	op: put | ver | del | restore | purge | tags | meta
type ManLine struct {
	Seq     int64             `json:"seq"`
	Epoch   int64             `json:"epoch"`
	Op      string            `json:"op"`
	TS      int64             `json:"ts"`
	ID      string            `json:"id"`
	Set     string            `json:"set,omitempty"`
	Rel     string            `json:"rel,omitempty"`
	Logical string            `json:"logical,omitempty"`
	Name    string            `json:"name,omitempty"`
	Orig    string            `json:"orig,omitempty"`
	Project string            `json:"project,omitempty"`
	DocType string            `json:"doctype,omitempty"`
	Ext     string            `json:"ext,omitempty"`
	Size    int64             `json:"size,omitempty"`
	Plain   int64             `json:"plain_size,omitempty"`
	SHA     string            `json:"sha,omitempty"`
	PSHA    string            `json:"psha,omitempty"`
	Enc     bool              `json:"enc,omitempty"`
	Acq     string            `json:"acq,omitempty"`
	By      string            `json:"by,omitempty"`
	Device  string            `json:"device,omitempty"`
	Point   string            `json:"point,omitempty"`
	Event   string            `json:"event,omitempty"`
	Desc    string            `json:"desc,omitempty"`
	Tags    []string          `json:"tags,omitempty"`
	Ver     int               `json:"ver,omitempty"`
	Cur     *bool             `json:"cur,omitempty"`
	Dup     string            `json:"dup,omitempty"`
	Src     string            `json:"src,omitempty"`
	Meta    map[string]string `json:"meta,omitempty"`
}

func manifestFile(root string) string {
	return filepath.Join(root, "_ARCHIVE", "manifest", time.Now().UTC().Format("2006-01-02")+".jsonl")
}

func appendManifest(root string, l *ManLine) error {
	b, err := json.Marshal(l)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(manifestFile(root), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(b, '\n')); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// writeManifest appends to every given member root, returning the roots that failed.
func (a *App) writeManifest(roots []string, l *ManLine) (failed []string) {
	l.Epoch = a.Epoch()
	if l.TS == 0 {
		l.TS = time.Now().Unix()
	}
	for _, r := range roots {
		if err := appendManifest(r, l); err != nil {
			failed = append(failed, r)
		}
	}
	return
}

// readManifests reads all manifest lines under a disk root.
func readManifests(root string) ([]ManLine, error) {
	dir := filepath.Join(root, "_ARCHIVE", "manifest")
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range ents {
		if strings.HasSuffix(e.Name(), ".jsonl") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	var out []ManLine
	for _, n := range names {
		f, err := os.Open(filepath.Join(dir, n))
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 1<<20), 16<<20)
		for sc.Scan() {
			var l ManLine
			if json.Unmarshal(sc.Bytes(), &l) == nil && l.ID != "" {
				out = append(out, l)
			}
		}
		f.Close()
	}
	return out, nil
}

// RebuildReport describes a catalog rebuild.
type RebuildReport struct {
	Disks      int      `json:"disks"`
	Lines      int      `json:"manifest_lines"`
	Files      int      `json:"files"`
	Applied    int      `json:"applied"`
	MaxSeq     int64    `json:"max_seq"`
	Missing    int      `json:"missing_on_disk"`
	Orphans    int      `json:"orphans"`
	Errors     []string `json:"errors,omitempty"`
}

// ReplayManifests applies manifest lines newer than the catalog's own sequence
// (afterSeq) to the catalog. It is used both for full rebuild (afterSeq=0 on an
// empty catalog) and for catch-up after a takeover.
func (a *App) ReplayManifests(afterSeq int64, disks []*DiskRec) (*RebuildReport, error) {
	rep := &RebuildReport{}
	type key struct{ seq int64; id, op string }
	seen := map[key]bool{}
	var all []ManLine
	where := map[string][]string{} // file id -> disk ids that listed it
	for _, d := range disks {
		ls, err := readManifests(d.MountPath)
		if err != nil {
			rep.Errors = append(rep.Errors, d.DiskID+": "+err.Error())
			continue
		}
		rep.Disks++
		for _, l := range ls {
			rep.Lines++
			if l.Op == "put" {
				where[l.ID] = appendUniq(where[l.ID], d.DiskID)
			}
			k := key{l.Seq, l.ID, l.Op}
			if seen[k] {
				continue
			}
			seen[k] = true
			if l.Seq > afterSeq {
				all = append(all, l)
			}
			if l.Seq > rep.MaxSeq {
				rep.MaxSeq = l.Seq
			}
		}
	}
	sort.SliceStable(all, func(i, j int) bool {
		if all[i].Seq != all[j].Seq {
			return all[i].Seq < all[j].Seq
		}
		return all[i].TS < all[j].TS
	})
	tx, err := a.DB.Begin()
	if err != nil {
		return rep, err
	}
	for _, l := range all {
		if err := applyLine(tx, a, &l); err != nil {
			rep.Errors = append(rep.Errors, fmt.Sprintf("seq %d %s: %v", l.Seq, l.Op, err))
			continue
		}
		rep.Applied++
	}
	if err := tx.Commit(); err != nil {
		return rep, err
	}
	// copies: which disks hold which put
	byDisk := map[string]*DiskRec{}
	for _, d := range disks {
		byDisk[d.DiskID] = d
	}
	for id, dids := range where {
		var setID string
		if a.DB.QueryRow(`SELECT set_id FROM files WHERE id=?`, id).Scan(&setID) != nil {
			continue
		}
		for _, did := range dids {
			d := byDisk[did]
			if d == nil || d.SetID != setID {
				continue
			}
			a.DB.Exec(`INSERT OR IGNORE INTO file_copies(file_id,disk_id,role,state,verified_at) VALUES(?,?,?, 'ok', 0)`, id, did, d.Role)
		}
	}
	a.DB.QueryRow(`SELECT count(*) FROM files`).Scan(&rep.Files)
	if rep.MaxSeq > a.DB.MetaInt("seq") {
		a.DB.SetMeta("seq", fmt.Sprint(rep.MaxSeq))
	}
	// reindex search for rebuilt rows lacking fts
	a.reindexMissing()
	return rep, nil
}

func appendUniq(s []string, v string) []string {
	for _, x := range s {
		if x == v {
			return s
		}
	}
	return append(s, v)
}

// applyLine replays one manifest record into the catalog (idempotent).
func applyLine(tx *sql.Tx, a *App, l *ManLine) error {
	switch l.Op {
	case "put":
		cur := 1
		if l.Cur != nil && !*l.Cur {
			cur = 0
		}
		tags := strings.Join(l.Tags, ",")
		_, err := tx.Exec(`INSERT INTO files(id,logical,set_id,relpath,name,orig_name,project,doctype,ext,size,plain_size,sha256,plain_sha256,acq_date,upload_ts,uploaded_by,device,point,event_no,description,tags,enc,version,is_current,dup_of,meta,seq,source)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
			ON CONFLICT(id) DO UPDATE SET relpath=excluded.relpath, is_current=excluded.is_current, seq=excluded.seq`,
			l.ID, l.Logical, l.Set, l.Rel, l.Name, l.Orig, l.Project, l.DocType, l.Ext, l.Size, l.Plain, l.SHA, l.PSHA, l.Acq, l.TS, l.By, l.Device, l.Point, l.Event, l.Desc, tags, b2i(l.Enc), maxInt(l.Ver, 1), cur, l.Dup, metaJSON(l.Meta), l.Seq, l.Src)
		if err != nil {
			return err
		}
		for _, t := range l.Tags {
			tx.Exec(`INSERT OR IGNORE INTO file_tags(file_id,tag) VALUES(?,?)`, l.ID, t)
		}
	case "ver":
		cur := 0
		if l.Cur != nil && *l.Cur {
			cur = 1
		}
		tx.Exec(`UPDATE files SET relpath=?, is_current=? WHERE id=?`, l.Rel, cur, l.ID)
	case "del":
		tx.Exec(`UPDATE files SET deleted=1, deleted_at=? WHERE id=?`, l.TS, l.ID)
	case "restore":
		tx.Exec(`UPDATE files SET deleted=0, deleted_at=0 WHERE id=?`, l.ID)
	case "purge":
		tx.Exec(`DELETE FROM files WHERE id=?`, l.ID)
		tx.Exec(`DELETE FROM file_copies WHERE file_id=?`, l.ID)
		tx.Exec(`DELETE FROM file_tags WHERE file_id=?`, l.ID)
	case "tags":
		tx.Exec(`UPDATE files SET tags=? WHERE id=?`, strings.Join(l.Tags, ","), l.ID)
		tx.Exec(`DELETE FROM file_tags WHERE file_id=?`, l.ID)
		for _, t := range l.Tags {
			tx.Exec(`INSERT OR IGNORE INTO file_tags(file_id,tag) VALUES(?,?)`, l.ID, t)
		}
	case "meta":
		tx.Exec(`UPDATE files SET description=?, device=?, point=?, event_no=?, meta=? WHERE id=?`, l.Desc, l.Device, l.Point, l.Event, metaJSON(l.Meta), l.ID)
	}
	return nil
}

func metaJSON(m map[string]string) string {
	if len(m) == 0 {
		return "{}"
	}
	b, _ := json.Marshal(m)
	return string(b)
}
