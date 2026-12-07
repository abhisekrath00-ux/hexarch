package core

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"
)

// DeleteFile moves a file (all of its versions) to trash on every copy. Admin only (enforced by the API).
func (a *App) DeleteFile(id, user string) error {
	if a.IsStandby() {
		return ErrStandby
	}
	f, err := a.GetFile(id)
	if err != nil {
		return err
	}
	rows, _ := a.DB.Query(`SELECT id,relpath FROM files WHERE logical=? AND deleted=0`, f.Logical)
	type r struct{ id, rel string }
	var all []r
	for rows.Next() {
		var x r
		rows.Scan(&x.id, &x.rel)
		all = append(all, x)
	}
	rows.Close()
	for _, x := range all {
		var roots []string
		for _, d := range a.fileCopyDisks(x.id) {
			from := filepath.Join(d.MountPath, "Data", filepath.FromSlash(x.rel))
			to := filepath.Join(d.MountPath, "_ARCHIVE", "trash", x.id, filepath.FromSlash(x.rel))
			os.MkdirAll(filepath.Dir(to), 0o755)
			if os.Rename(from, to) == nil {
				roots = append(roots, d.MountPath)
			}
		}
		a.DB.Exec(`UPDATE files SET deleted=1, deleted_at=? WHERE id=?`, now(), x.id)
		a.writeManifest(roots, &ManLine{Seq: a.DB.NextSeq(), Op: "del", ID: x.id})
	}
	a.Audit(user, "", "file.delete", id, "ok", f.RelPath)
	return nil
}

func (a *App) RestoreFile(id, user string) error {
	f, err := a.GetFile(id)
	if err != nil {
		return err
	}
	rows, _ := a.DB.Query(`SELECT id,relpath FROM files WHERE logical=? AND deleted=1`, f.Logical)
	type r struct{ id, rel string }
	var all []r
	for rows.Next() {
		var x r
		rows.Scan(&x.id, &x.rel)
		all = append(all, x)
	}
	rows.Close()
	var clash int
	a.DB.QueryRow(`SELECT count(*) FROM files WHERE logical=? AND deleted=0 AND is_current=1`, f.Logical).Scan(&clash)
	if clash > 0 && f.Current {
		return errors.New("a newer file with the same name exists; restore the older version from its history instead")
	}
	for _, x := range all {
		var roots []string
		rr, _ := a.DB.Query(`SELECT disk_id FROM file_copies WHERE file_id=? AND state='ok'`, x.id)
		var dids []string
		for rr.Next() {
			var s string
			rr.Scan(&s)
			dids = append(dids, s)
		}
		rr.Close()
		for _, did := range dids {
			d, err := a.GetDisk(did)
			if err != nil || !diskReadable(d) {
				continue
			}
			from := filepath.Join(d.MountPath, "_ARCHIVE", "trash", x.id, filepath.FromSlash(x.rel))
			to := filepath.Join(d.MountPath, "Data", filepath.FromSlash(x.rel))
			os.MkdirAll(filepath.Dir(to), 0o755)
			if os.Rename(from, to) == nil {
				roots = append(roots, d.MountPath)
				os.RemoveAll(filepath.Join(d.MountPath, "_ARCHIVE", "trash", x.id))
			}
		}
		a.DB.Exec(`UPDATE files SET deleted=0, deleted_at=0 WHERE id=?`, x.id)
		a.writeManifest(roots, &ManLine{Seq: a.DB.NextSeq(), Op: "restore", ID: x.id})
	}
	a.Audit(user, "", "file.restore", id, "ok", f.RelPath)
	return nil
}

// PurgeTrash permanently removes trashed files older than trash_days (or all, when force).
func (a *App) PurgeTrash(force bool, user string) int {
	cut := now() - int64(a.DB.SettingInt("trash_days"))*86400
	if force {
		cut = now() + 1
	}
	rows, _ := a.DB.Query(`SELECT id FROM files WHERE deleted=1 AND deleted_at<?`, cut)
	var ids []string
	for rows.Next() {
		var s string
		rows.Scan(&s)
		ids = append(ids, s)
	}
	rows.Close()
	for _, id := range ids {
		var roots []string
		for _, d := range a.ListDisks(false) {
			p := filepath.Join(d.MountPath, "_ARCHIVE", "trash", id)
			if _, err := os.Stat(p); err == nil {
				os.RemoveAll(p)
				roots = append(roots, d.MountPath)
			}
		}
		var rid int64
		a.DB.QueryRow(`SELECT rid FROM files WHERE id=?`, id).Scan(&rid)
		a.DB.Exec(`DELETE FROM files_fts WHERE rowid=?`, rid)
		a.DB.Exec(`DELETE FROM trgm WHERE rid=?`, rid)
		a.DB.Exec(`DELETE FROM file_copies WHERE file_id=?`, id)
		a.DB.Exec(`DELETE FROM file_tags WHERE file_id=?`, id)
		a.DB.Exec(`DELETE FROM files WHERE id=?`, id)
		a.writeManifest(roots, &ManLine{Seq: a.DB.NextSeq(), Op: "purge", ID: id})
		a.Audit(user, "", "file.purge", id, "ok", "")
	}
	return len(ids)
}

// SetTags replaces the tags of a file (journalled to manifests so they survive a catalog loss).
func (a *App) SetTags(id string, tags []string, user string) error {
	f, err := a.GetFile(id)
	if err != nil {
		return err
	}
	tags = dedupTags(tags)
	a.DB.Exec(`UPDATE files SET tags=? WHERE id=?`, strings.Join(tags, ","), id)
	a.DB.Exec(`DELETE FROM file_tags WHERE file_id=?`, id)
	for _, t := range tags {
		a.DB.Exec(`INSERT OR IGNORE INTO file_tags(file_id,tag) VALUES(?,?)`, id, t)
	}
	var rid int64
	a.DB.QueryRow(`SELECT rid FROM files WHERE id=?`, id).Scan(&rid)
	f.Tags = tags
	a.indexFile(rid, f, "", false)
	var roots []string
	for _, d := range a.fileCopyDisks(id) {
		roots = append(roots, d.MountPath)
	}
	a.writeManifest(roots, &ManLine{Seq: a.DB.NextSeq(), Op: "tags", ID: id, Tags: tags})
	a.Audit(user, "", "file.tags", id, "ok", strings.Join(tags, ","))
	return nil
}

func (a *App) UpdateFileMeta(id string, desc, device, point, event *string, user string) error {
	f, err := a.GetFile(id)
	if err != nil {
		return err
	}
	if desc != nil {
		f.Description = *desc
	}
	if device != nil {
		f.Device = *device
	}
	if point != nil {
		f.Point = *point
	}
	if event != nil {
		f.EventNo = *event
	}
	a.DB.Exec(`UPDATE files SET description=?, device=?, point=?, event_no=? WHERE id=?`, f.Description, f.Device, f.Point, f.EventNo, id)
	var roots []string
	for _, d := range a.fileCopyDisks(id) {
		roots = append(roots, d.MountPath)
	}
	a.writeManifest(roots, &ManLine{Seq: a.DB.NextSeq(), Op: "meta", ID: id, Desc: f.Description, Device: f.Device, Point: f.Point, Event: f.EventNo, Meta: f.Meta})
	a.Audit(user, "", "file.meta", id, "ok", "")
	return nil
}

// Versions lists all versions of the logical file.
func (a *App) Versions(id string) []*FileRec {
	f, err := a.GetFile(id)
	if err != nil {
		return nil
	}
	rows, _ := a.DB.Query(`SELECT `+fileCols+` FROM files WHERE logical=? ORDER BY version DESC`, f.Logical)
	var out []*FileRec
	for rows.Next() {
		if v, err := scanFile(rows); err == nil {
			out = append(out, v)
		}
	}
	rows.Close()
	return out
}

// RestoreVersion makes an older version the current one by storing it as a new version.
func (a *App) RestoreVersion(id, user string) (*FileRec, error) {
	f, err := a.GetFile(id)
	if err != nil {
		return nil, err
	}
	if f.Current {
		return nil, errors.New("that version is already current")
	}
	h, err := a.OpenFile(id)
	if err != nil {
		return nil, err
	}
	defer h.Close()
	t, _ := time.Parse("2006-01-02", f.AcqDate)
	nf, err := a.Put(PutReq{Project: f.Project, Name: f.Name, Folder: "", Body: h, AcqTime: t, Device: f.Device, Point: f.Point, EventNo: f.EventNo, Description: f.Description, Tags: f.Tags, User: user, Source: "restore", Meta: f.Meta})
	if err == nil {
		a.Audit(user, "", "file.restore_version", id, "ok", "new version "+fmt.Sprint(nf.Version))
	}
	return nf, err
}

// ---------------------------------------------------------------- browse

type DirEntry struct {
	Name  string   `json:"name"`
	Dir   bool     `json:"dir"`
	Files int64    `json:"files,omitempty"`
	Bytes int64    `json:"bytes,omitempty"`
	File  *FileRec `json:"file,omitempty"`
}

// Browse lists one level of the logical tree for the user.
func (a *App) Browse(u *User, p string) ([]DirEntry, error) {
	p = strings.Trim(p, "/")
	var out []DirEntry
	if p == "" {
		rows, err := a.DB.Query(`SELECT project, count(*), COALESCE(sum(size),0) FROM files WHERE deleted=0 AND is_current=1 GROUP BY project ORDER BY project`)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var e DirEntry
			rows.Scan(&e.Name, &e.Files, &e.Bytes)
			e.Dir = true
			if a.CanRead(u, e.Name) {
				out = append(out, e)
			}
		}
		return out, nil
	}
	project := strings.SplitN(p, "/", 2)[0]
	if !a.CanRead(u, project) {
		return nil, errors.New("no access to this project")
	}
	prefix := p + "/"
	lo, hi := prefix, prefix+"\uffff"
	rows, err := a.DB.Query(`SELECT CASE WHEN instr(substr(relpath,?),'/')>0 THEN substr(relpath,?,instr(substr(relpath,?),'/')-1) ELSE '' END AS d, count(*), COALESCE(sum(size),0)
		FROM files WHERE relpath>=? AND relpath<? AND deleted=0 AND is_current=1 GROUP BY d ORDER BY d`, len(prefix)+1, len(prefix)+1, len(prefix)+1, lo, hi)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var e DirEntry
		rows.Scan(&e.Name, &e.Files, &e.Bytes)
		if e.Name != "" {
			e.Dir = true
			out = append(out, e)
		}
	}
	rows.Close()
	frows, err := a.DB.Query(`SELECT `+fileCols+` FROM files WHERE relpath>=? AND relpath<? AND deleted=0 AND is_current=1 AND instr(substr(relpath,?),'/')=0 ORDER BY name LIMIT 5000`, lo, hi, len(prefix)+1)
	if err == nil {
		for frows.Next() {
			if f, err := scanFile(frows); err == nil {
				out = append(out, DirEntry{Name: f.Name, File: f})
			}
		}
		frows.Close()
	}
	// admin-made empty folders
	frs, _ := a.DB.Query(`SELECT path FROM folders WHERE path>=? AND path<?`, lo, hi)
	if frs != nil {
		have := map[string]bool{}
		for _, e := range out {
			have[e.Name] = true
		}
		for frs.Next() {
			var fp string
			frs.Scan(&fp)
			first := strings.SplitN(fp[len(prefix):], "/", 2)[0]
			if first != "" && !have[first] {
				out = append(out, DirEntry{Name: first, Dir: true})
				have[first] = true
			}
		}
		frs.Close()
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Dir != out[j].Dir {
			return out[i].Dir
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out, nil
}

func (a *App) CreateFolder(p, user string) error {
	p = strings.Trim(strings.ReplaceAll(p, "\\", "/"), "/")
	segs := strings.Split(p, "/")
	if len(segs) < 2 {
		return errors.New("folder must be inside a project: project/sub/folder")
	}
	for i, s := range segs {
		segs[i] = SafeName(s)
	}
	p = strings.Join(segs, "/")
	a.DB.Exec(`INSERT OR IGNORE INTO folders(path,created,created_by) VALUES(?,?,?)`, p, now(), user)
	a.Audit(user, "", "folder.create", p, "ok", "")
	return nil
}

// ---------------------------------------------------------------- search

type SearchQuery struct {
	Q                string `json:"q"`
	Name             string `json:"name"`
	Project          string `json:"project"`
	DocType          string `json:"doctype"`
	Ext              string `json:"ext"`
	Tag              string `json:"tag"`
	Device           string `json:"device"`
	Point            string `json:"point"`
	Event            string `json:"event"`
	User             string `json:"user"`
	SetID            string `json:"set"`
	DiskID           string `json:"disk"`
	From             string `json:"from"`
	To               string `json:"to"` // acquisition date YYYY-MM-DD
	MinSize, MaxSize int64
	Dup              bool   `json:"dup"`
	AllVersions      bool   `json:"versions"`
	Trash            bool   `json:"trash"`
	NotTag           string `json:"not_tag"`
	Fuzzy            bool   `json:"fuzzy"`
	Sort             string `json:"sort"`
	Limit, Offset    int
}

type SearchResult struct {
	Total  int                       `json:"total"`
	Files  []*FileRec                `json:"files"`
	Facets map[string]map[string]int `json:"facets"`
	Fuzzy  bool                      `json:"fuzzy_used"`
	// Engine is the engine that answered: builtin or opensearch. Highlights (file id -> snippets)
	// are only filled by OpenSearch.
	Engine     string              `json:"engine"`
	Highlights map[string][]string `json:"highlights,omitempty"`
}

func ftsQuery(q string) string {
	var parts []string
	for _, w := range strings.Fields(q) {
		w = strings.Map(func(r rune) rune {
			if r == '"' || r == '*' || r == '(' || r == ')' || r == ':' || r == '^' || r == '-' || r == '+' {
				return ' '
			}
			return r
		}, w)
		for _, x := range strings.Fields(w) {
			parts = append(parts, `"`+x+`"*`)
		}
	}
	return strings.Join(parts, " ")
}

// ftsQueryPG builds a prefix-AND tsquery from letters and digits only (safe to embed).
func ftsQueryPG(q string) string {
	var parts []string
	for _, w := range strings.FieldsFunc(q, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		parts = append(parts, w+":*")
	}
	return strings.Join(parts, " & ")
}

// Search runs quick and advanced search with access filtering. Never touches the disks.
func (a *App) Search(u *User, q SearchQuery) (*SearchResult, error) {
	if q.Limit <= 0 || q.Limit > 500 {
		q.Limit = 50
	}
	if strings.TrimSpace(q.Q) != "" && a.SearchEngineName() == "opensearch" {
		if r, err := a.searchOS(u, q); err == nil {
			a.DB.Exec(`INSERT INTO recent_searches(user_id,q,ts) VALUES(?,?,?)`, u.ID, q.Q, now())
			return r, nil
		} else {
			a.os.mu.Lock()
			a.os.lastErr = err.Error()
			a.os.checked = time.Time{} // re-check health on the next search
			a.os.mu.Unlock()
		}
	}
	return a.searchBuiltin(u, q)
}

func (a *App) searchBuiltin(u *User, q SearchQuery) (*SearchResult, error) {
	where := []string{}
	args := []any{}
	add := func(c string, v ...any) { where = append(where, c); args = append(args, v...) }
	if q.Trash {
		add("f.deleted=1")
	} else {
		add("f.deleted=0")
	}
	if !q.AllVersions {
		add("f.is_current=1")
	}
	if !a.Has(u, "files.read_all") && !a.Has(u, "files.write_all") {
		projs := []string{u.Name}
		for _, g := range a.Grants(u.ID) {
			projs = append(projs, g.Project)
		}
		ph := strings.TrimSuffix(strings.Repeat("?,", len(projs)), ",")
		add("f.project IN ("+ph+")", anyList(projs)...)
	}
	fuzzy := false
	order := "f.upload_ts DESC"
	join := ""
	if strings.TrimSpace(q.Q) != "" {
		fq := ftsQuery(q.Q)
		var n int
		pgq := ""
		if a.DB.PG {
			pgq = ftsQueryPG(q.Q)
			if pgq != "" {
				a.DB.QueryRow(`SELECT count(*) FROM files_fts WHERE doc @@ to_tsquery('simple','` + pgq + `')`).Scan(&n)
			}
		} else if fq != "" {
			a.DB.QueryRow(`SELECT count(*) FROM files_fts WHERE files_fts MATCH ?`, fq).Scan(&n)
		}
		if n > 0 && a.DB.PG {
			join = " JOIN files_fts ON files_fts.rid=f.rid"
			add("files_fts.doc @@ to_tsquery('simple','" + pgq + "')")
			order = "ts_rank(files_fts.doc, to_tsquery('simple','" + pgq + "')) DESC, f.upload_ts DESC"
		} else if n > 0 {
			join = " JOIN files_fts ON files_fts.rowid=f.rid"
			add("files_fts MATCH ?", fq)
			order = "bm25(files_fts), f.upload_ts DESC"
		} else {
			// fuzzy fallback: trigram similarity
			fuzzy = true
			tris := trigrams(strings.ToLower(strings.TrimSpace(q.Q)))
			if len(tris) > 0 {
				ph := strings.TrimSuffix(strings.Repeat("?,", len(tris)), ",")
				need := (len(tris) * 5) / 10
				if need < 2 {
					need = 1
				}
				add("f.rid IN (SELECT rid FROM trgm WHERE tri IN ("+ph+") GROUP BY rid HAVING count(*)>=?)", append(anyList(tris), need)...)
			}
		}
	}
	if q.Name != "" {
		add("f.name LIKE ? ESCAPE '\\'", "%"+likeEsc(q.Name)+"%")
	}
	for col, v := range map[string]string{"f.project": q.Project, "f.doctype": q.DocType, "f.ext": strings.ToLower(q.Ext), "f.device": q.Device, "f.point": q.Point, "f.event_no": q.Event, "f.uploaded_by": q.User, "f.set_id": q.SetID} {
		if v != "" {
			add(col+"=? COLLATE NOCASE", v)
		}
	}
	if q.Tag != "" {
		add("EXISTS (SELECT 1 FROM file_tags t WHERE t.file_id=f.id AND t.tag=? COLLATE NOCASE)", q.Tag)
	}
	if q.NotTag != "" {
		add("NOT EXISTS (SELECT 1 FROM file_tags t WHERE t.file_id=f.id AND t.tag=? COLLATE NOCASE)", q.NotTag)
	}
	if q.DiskID != "" {
		add("EXISTS (SELECT 1 FROM file_copies c WHERE c.file_id=f.id AND c.disk_id=?)", q.DiskID)
	}
	if q.From != "" {
		add("f.acq_date>=?", q.From)
	}
	if q.To != "" {
		add("f.acq_date<=?", q.To)
	}
	if q.MinSize > 0 {
		add("f.plain_size>=?", q.MinSize)
	}
	if q.MaxSize > 0 {
		add("f.plain_size<=?", q.MaxSize)
	}
	if q.Dup {
		add("f.dup_of!=''")
	}
	switch q.Sort {
	case "name":
		order = "f.name COLLATE NOCASE"
	case "size":
		order = "f.plain_size DESC"
	case "date":
		order = "f.acq_date DESC, f.upload_ts DESC"
	case "oldest":
		order = "f.upload_ts ASC"
	}
	w := strings.Join(where, " AND ")
	res := &SearchResult{Engine: "builtin", Fuzzy: fuzzy, Facets: map[string]map[string]int{}}
	type aggR struct {
		total  int
		facets map[string]map[string]int
	}
	ckey := fmt.Sprint("search|", join, "|", w, "|", args)
	agg := a.DB.Cached(ckey, 10*time.Second, []string{"files", "file_tags", "file_copies", "files_fts", "trgm"}, func() any {
		r := &aggR{facets: map[string]map[string]int{}}
		if err := a.DB.QueryRow("SELECT count(*) FROM files f"+join+" WHERE "+w, args...).Scan(&r.total); err != nil {
			r.total = -1
			return r
		}
		for _, col := range []string{"doctype", "project", "device"} {
			m := map[string]int{}
			fr, err := a.DB.Query("SELECT f."+col+", count(*) FROM files f"+join+" WHERE "+w+" GROUP BY 1 ORDER BY 2 DESC LIMIT 12", args...)
			if err == nil {
				for fr.Next() {
					var k string
					var n int
					fr.Scan(&k, &n)
					if k != "" {
						m[k] = n
					}
				}
				fr.Close()
			}
			r.facets[col] = m
		}
		return r
	}).(*aggR)
	if agg.total < 0 {
		return nil, errors.New("search failed")
	}
	res.Total = agg.total
	res.Facets = agg.facets
	cols := prefixCols("f.", fileCols)
	rows, err := a.DB.Query("SELECT "+cols+" FROM files f"+join+" WHERE "+w+" ORDER BY "+order+" LIMIT ? OFFSET ?", append(append([]any{}, args...), q.Limit, q.Offset)...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		if f, err := scanFile(rows); err == nil {
			res.Files = append(res.Files, f)
		}
	}
	rows.Close()
	if strings.TrimSpace(q.Q) != "" {
		a.DB.Exec(`INSERT INTO recent_searches(user_id,q,ts) VALUES(?,?,?)`, u.ID, q.Q, now())
	}
	return res, nil
}

func anyList[T any](in []T) []any {
	out := make([]any, len(in))
	for i, v := range in {
		out[i] = v
	}
	return out
}

func likeEsc(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, "%", `\%`)
	return strings.ReplaceAll(s, "_", `\_`)
}

// Duplicates reports flagged duplicate groups.
func (a *App) Duplicates() []map[string]any {
	rows, _ := a.DB.Query(`SELECT plain_sha256, count(*), sum(plain_size), group_concat(id) FROM files WHERE deleted=0 AND is_current=1 GROUP BY plain_sha256, plain_size HAVING count(*)>1 ORDER BY sum(plain_size) DESC LIMIT 200`)
	var out []map[string]any
	if rows == nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var sha, ids string
		var n int
		var sz int64
		rows.Scan(&sha, &n, &sz, &ids)
		out = append(out, map[string]any{"sha256": sha, "count": n, "bytes": sz, "ids": strings.Split(ids, ",")})
	}
	return out
}
