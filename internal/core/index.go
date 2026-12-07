package core

import (
	"encoding/json"
	"errors"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"mime"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

func jsonUnmarshalSafe(s string, v any) { _ = json.Unmarshal([]byte(s), v) }

func mimeFor(ext string) string {
	if t := mime.TypeByExtension("." + ext); t != "" {
		return t
	}
	return "application/octet-stream"
}

var textExts = map[string]bool{"txt": true, "md": true, "csv": true, "json": true, "xml": true, "log": true, "py": true, "go": true, "js": true, "ts": true, "c": true, "h": true, "cpp": true, "java": true, "sql": true, "sh": true, "yaml": true, "yml": true, "html": true, "cs": true}

func trigrams(s string) []string {
	s = "  " + strings.ToLower(s) + " "
	r := []rune(s)
	seen := map[string]bool{}
	var out []string
	for i := 0; i+3 <= len(r); i++ {
		t := string(r[i : i+3])
		if !seen[t] {
			seen[t] = true
			out = append(out, t)
		}
	}
	return out
}

// indexFile adds a file to the search index (names, tags, text, trigrams).
func (a *App) indexFile(rid int64, f *FileRec, content string, plain bool) {
	if !plain || !textExts[f.Ext] || !utf8.ValidString(content) {
		content = ""
	}
	a.osQueue(f, content)
	tx, err := a.DB.Begin()
	if err != nil {
		return
	}
	if a.DB.PG {
		if len(content) > 400000 {
			content = content[:400000]
		}
		tx.Exec(`INSERT INTO files_fts(rid,doc) VALUES(?, setweight(to_tsvector('simple',?),'A') || setweight(to_tsvector('simple',?),'B') || setweight(to_tsvector('simple',?),'C') || to_tsvector('simple',?))
			ON CONFLICT (rid) DO UPDATE SET doc=excluded.doc`, rid, f.Name+" "+f.OrigName, strings.Join(f.Tags, " "), f.Description+" "+f.Project+" "+f.Device, content)
	} else {
		tx.Exec(`DELETE FROM files_fts WHERE rowid=?`, rid)
		tx.Exec(`INSERT INTO files_fts(rowid,name,tags,description,content,project,device) VALUES(?,?,?,?,?,?,?)`, rid, f.Name+" "+f.OrigName, strings.Join(f.Tags, " "), f.Description, content, f.Project, f.Device)
	}
	tx.Exec(`DELETE FROM trgm WHERE rid=?`, rid)
	tris := trigrams(strings.TrimSuffix(f.Name, filepath.Ext(f.Name)) + " " + strings.Join(f.Tags, " "))
	for len(tris) > 0 {
		n := len(tris)
		if n > 200 {
			n = 200
		}
		var sb strings.Builder
		args := make([]any, 0, n*2)
		sb.WriteString(`INSERT INTO trgm(tri,rid) VALUES `)
		for k, t := range tris[:n] {
			if k > 0 {
				sb.WriteByte(',')
			}
			sb.WriteString("(?,?)")
			args = append(args, t, rid)
		}
		tx.Exec(sb.String(), args...)
		tris = tris[n:]
	}
	tx.Commit()
}

// reindexMissing indexes catalog rows (e.g. after a rebuild) that have no search entry.
func (a *App) reindexMissing() {
	rows, err := a.DB.Query(`SELECT rid FROM files WHERE rid NOT IN (SELECT rowid FROM files_fts)`)
	if err != nil {
		return
	}
	var rids []int64
	for rows.Next() {
		var r int64
		rows.Scan(&r)
		rids = append(rids, r)
	}
	rows.Close()
	for _, r := range rids {
		f, err := scanFile(a.DB.QueryRow(`SELECT `+fileCols+` FROM files WHERE rid=?`, r))
		if err == nil {
			a.indexFile(r, f, "", false)
		}
	}
}

// asyncDerive generates a thumbnail for images (proxy) off the ingest path.
func (a *App) asyncDerive(f *FileRec) {
	a.QueueProxy(f)
}

// ThumbPath returns the cached thumbnail path, generating it from a copy on demand.
func (a *App) Thumbnail(id string) ([]byte, error) {
	cache := filepath.Join(a.Cfg.DataDir, "proxies", id+".jpg")
	if b, err := os.ReadFile(cache); err == nil {
		return b, nil
	}
	if f, err := a.GetFile(id); err == nil && f.Size > 64<<20 {
		return nil, errors.New("image is too large for a thumbnail (over 64 MB); download the original")
	}
	h, err := a.OpenFile(id)
	if err != nil {
		return nil, err
	}
	defer h.Close()
	if cfg, _, err := image.DecodeConfig(h); err == nil && int64(cfg.Width)*int64(cfg.Height) > 100_000_000 {
		return nil, errors.New("image has too many pixels for a thumbnail; download the original")
	}
	h.Seek(0, io.SeekStart)
	img, _, err := image.Decode(h)
	if err != nil {
		return nil, err
	}
	b := img.Bounds()
	w, hh := b.Dx(), b.Dy()
	tw := 320
	th := hh * tw / maxInt(w, 1)
	if th < 1 {
		th = 1
	}
	dst := image.NewRGBA(image.Rect(0, 0, tw, th))
	for y := 0; y < th; y++ {
		for x := 0; x < tw; x++ {
			dst.Set(x, y, img.At(b.Min.X+x*w/tw, b.Min.Y+y*hh/th))
		}
	}
	os.MkdirAll(filepath.Dir(cache), 0o755)
	tmp, err := os.Create(cache + ".tmp")
	if err != nil {
		return nil, err
	}
	jpeg.Encode(tmp, dst, &jpeg.Options{Quality: 70})
	tmp.Close()
	os.Rename(cache+".tmp", cache)
	return os.ReadFile(cache)
}
