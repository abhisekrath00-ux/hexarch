package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/hexmon/hexarch/internal/core"
)

// fileFor loads a file and applies project access control.
func (s *Server) fileFor(c *Ctx, write bool) (*core.FileRec, bool) {
	f, err := s.App.GetFile(c.id())
	if err != nil {
		c.fail(404, err)
		return nil, false
	}
	ok := s.App.CanRead(c.User, f.Project)
	if write {
		ok = s.App.CanWrite(c.User, f.Project)
	}
	if !ok {
		jerr(c.W, 403, "no access to this project")
		return nil, false
	}
	return f, true
}

func (s *Server) download(c *Ctx) {
	f, ok := s.fileFor(c, false)
	if !ok {
		return
	}
	h, err := s.App.OpenFile(c.id())
	if err != nil {
		c.fail(statusFor(err), err)
		return
	}
	defer h.Close()
	disp := "attachment"
	if c.q("inline") == "1" {
		disp = "inline"
	}
	c.W.Header().Set("Content-Disposition", fmt.Sprintf("%s; filename=%q", disp, f.Name))
	s.App.Audit(c.uname(), c.ip(), "file.download", f.ID, "ok", f.Name)
	http.ServeContent(c.W, c.R, f.Name, time.Unix(f.UploadTS, 0), h)
}

func (s *Server) putReqFrom(c *Ctx, body io.Reader, q func(string) string) core.PutReq {
	req := core.PutReq{Project: q("project"), Name: q("name"), Folder: q("folder"), Body: body, Device: q("device"), Point: q("point"), EventNo: q("event"),
		Description: q("description"), User: c.uname(), Source: "web", ExpectSHA: q("sha256"), Size: -1}
	for _, x := range strings.Split(q("tags"), ",") {
		if x = strings.TrimSpace(x); x != "" {
			req.Tags = append(req.Tags, x)
		}
	}
	if t := q("acq_time"); t != "" {
		if tt, err := time.Parse(time.RFC3339, t); err == nil {
			req.AcqTime = tt
		}
	}
	if n, err := strconv.ParseInt(q("size"), 10, 64); err == nil {
		req.Size = n
	}
	return req
}

func (s *Server) upload(c *Ctx) {
	body := io.Reader(c.R.Body)
	q := c.q
	if strings.HasPrefix(c.R.Header.Get("Content-Type"), "multipart/form-data") {
		mr, err := c.R.MultipartReader()
		if err != nil {
			c.bad(err)
			return
		}
		fields := map[string]string{}
		for {
			p, err := mr.NextPart()
			if err != nil {
				c.bad(errors.New("no 'file' part in the multipart body"))
				return
			}
			if p.FormName() == "file" {
				if fields["name"] == "" {
					fields["name"] = p.FileName()
				}
				body = p
				q = func(k string) string {
					if v := c.q(k); v != "" {
						return v
					}
					return fields[k]
				}
				break
			}
			b, _ := io.ReadAll(io.LimitReader(p, 1<<16))
			fields[p.FormName()] = string(b)
		}
	}
	req := s.putReqFrom(c, body, q)
	if req.Project == "" || req.Name == "" {
		jerr(c.W, 400, "project and name are required")
		return
	}
	if !s.App.CanWrite(c.User, req.Project) {
		jerr(c.W, 403, "no write access to this project")
		return
	}
	if req.Size < 0 && !strings.HasPrefix(c.R.Header.Get("Content-Type"), "multipart/form-data") && c.R.ContentLength > 0 {
		req.Size = c.R.ContentLength
	}
	if err := s.App.CanFit(req.Project, req.Name, req.Size); err != nil {
		c.fail(507, err) // refused before any byte is written
		return
	}
	f, err := s.App.Put(req)
	if err != nil {
		c.W.Header().Set("Retry-After", "30")
		c.fail(statusFor(err), err)
		return
	}
	writeJSON(c.W, 201, f)
}

// ---- resumable uploads ------------------------------------------------------

type upl struct {
	ID      string            `json:"upload_id"`
	Meta    map[string]string `json:"meta"`
	Path    string            `json:"-"`
	Size    int64             `json:"size"`
	Got     int64             `json:"received"`
	User    string            `json:"user"`
	Notices []string          `json:"notices,omitempty"`
	mu      sync.Mutex
}

var uploadIDRe = regexp.MustCompile(`^up-[0-9]{6,}$`)

// saveMeta writes the sidecar next to the staged bytes, so a restart of the server
// does not lose a half-finished upload of hundreds of gigabytes.
func (u *upl) saveMeta() error {
	b, _ := json.Marshal(u)
	return core.WriteFileAtomic(u.Path+".json", b, 0o600)
}

// syncGot makes the received count equal to what is really on disk.
func (u *upl) syncGot() {
	if st, err := os.Stat(u.Path); err == nil {
		u.Got = st.Size()
	}
}

func (s *Server) uploadStart(c *Ctx) {
	var b map[string]any
	if !c.in(&b) {
		return
	}
	m := map[string]string{}
	for k, v := range b {
		switch x := v.(type) {
		case string:
			m[k] = x
		case float64:
			m[k] = strconv.FormatInt(int64(x), 10)
		case []any:
			var parts []string
			for _, e := range x {
				parts = append(parts, fmt.Sprint(e))
			}
			m[k] = strings.Join(parts, ",")
		}
	}
	if m["project"] == "" || m["name"] == "" {
		jerr(c.W, 400, "project and name are required")
		return
	}
	if !s.App.CanWrite(c.User, m["project"]) {
		jerr(c.W, 403, "no write access to this project")
		return
	}
	size, _ := strconv.ParseInt(m["size"], 10, 64)
	if err := s.App.CanFit(m["project"], m["name"], size); err != nil {
		c.fail(507, err)
		return
	}
	_, notices, _ := s.App.PlanPlacement(m["project"], m["name"], size)
	if err := s.App.CheckStaging(size); err != nil {
		c.fail(507, err)
		return
	}
	id := fmt.Sprintf("up-%d", time.Now().UnixNano())
	u := &upl{Notices: notices, ID: id, Meta: m, Path: filepath.Join(s.App.StagingDir(), id), User: c.uname(), Size: size}
	f, err := os.OpenFile(u.Path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err != nil {
		c.fail(500, err)
		return
	}
	f.Close()
	if err := u.saveMeta(); err != nil {
		os.Remove(u.Path)
		c.fail(500, err)
		return
	}
	s.uploads.Store(id, u)
	c.ok(u)
}

// findUpload returns a known upload, loading it from its sidecar after a restart.
func (s *Server) findUpload(id string) *upl {
	if v, ok := s.uploads.Load(id); ok {
		return v.(*upl)
	}
	if !uploadIDRe.MatchString(id) {
		return nil
	}
	for _, d := range s.App.StagingDirs() {
		b, err := os.ReadFile(filepath.Join(d, id+".json"))
		if err != nil {
			continue
		}
		u := &upl{}
		if json.Unmarshal(b, u) != nil || u.ID != id {
			continue
		}
		u.Path = filepath.Join(d, id)
		if _, err := os.Stat(u.Path); err != nil {
			continue
		}
		u.syncGot()
		v, _ := s.uploads.LoadOrStore(id, u)
		return v.(*upl)
	}
	return nil
}

func (s *Server) upl(c *Ctx) *upl {
	u := s.findUpload(c.id())
	if u == nil {
		jerr(c.W, 404, "upload not found (it may have expired)")
		return nil
	}
	if u.User != c.uname() {
		jerr(c.W, 403, "not your upload")
		return nil
	}
	return u
}

func (s *Server) uploadStatus(c *Ctx) {
	if u := s.upl(c); u != nil {
		u.mu.Lock()
		defer u.mu.Unlock()
		u.syncGot()
		c.ok(u)
	}
}

func (s *Server) uploadChunk(c *Ctx) {
	u := s.upl(c)
	if u == nil {
		return
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	u.syncGot()
	off, _ := strconv.ParseInt(c.R.Header.Get("X-Offset"), 10, 64)
	if off != u.Got {
		writeJSON(c.W, 409, map[string]any{"error": "offset mismatch, resume from received", "received": u.Got})
		return
	}
	f, err := os.OpenFile(u.Path, os.O_WRONLY, 0o600)
	if err != nil {
		c.fail(500, err)
		return
	}
	defer f.Close()
	f.Seek(off, io.SeekStart)
	var body io.Reader = c.R.Body
	if u.Size > 0 {
		if off >= u.Size {
			writeJSON(c.W, 409, map[string]any{"error": "upload is already complete, call complete", "received": u.Got})
			return
		}
		body = io.LimitReader(c.R.Body, u.Size-off+1) // one byte over reveals a too-long chunk
	}
	n, err := io.Copy(f, body)
	if u.Size > 0 && off+n > u.Size {
		f.Truncate(u.Size)
		u.syncGot()
		writeJSON(c.W, 413, map[string]any{"error": "chunk goes past the declared size", "received": u.Got})
		return
	}
	if err == nil {
		err = f.Sync()
	}
	u.syncGot()
	if err != nil {
		code := 400
		if errors.Is(err, syscall.ENOSPC) || strings.Contains(strings.ToLower(err.Error()), "no space left") {
			code = 507
		}
		writeJSON(c.W, code, map[string]any{"error": err.Error(), "received": u.Got})
		return
	}
	c.ok(u)
}

func (s *Server) uploadComplete(c *Ctx) {
	u := s.upl(c)
	if u == nil {
		return
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	u.syncGot()
	if u.Size > 0 && u.Got != u.Size {
		writeJSON(c.W, 409, map[string]any{"error": "incomplete", "received": u.Got, "size": u.Size})
		return
	}
	f, err := os.Open(u.Path)
	if err != nil {
		c.fail(500, err)
		return
	}
	defer f.Close()
	req := s.putReqFrom(c, f, func(k string) string { return u.Meta[k] })
	req.Size = u.Got
	rec, err := s.App.Put(req)
	if err != nil {
		c.fail(statusFor(err), err) // the staged bytes stay, so the client can retry complete
		return
	}
	os.Remove(u.Path)
	os.Remove(u.Path + ".json")
	s.uploads.Delete(u.ID)
	writeJSON(c.W, 201, rec)
}

func (s *Server) uploadAbort(c *Ctx) {
	u := s.upl(c)
	if u == nil {
		return
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	os.Remove(u.Path)
	os.Remove(u.Path + ".json")
	s.uploads.Delete(u.ID)
	s.App.Audit(c.uname(), c.ip(), "upload.abort", u.ID, "ok", u.Meta["name"])
	c.done()
}

// CleanUploads removes abandoned staged uploads (see core.CleanStaging) every hour.
func (s *Server) CleanUploads(ctx context.Context) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.App.CleanStaging()
			s.uploads.Range(func(k, v any) bool {
				if _, err := os.Stat(v.(*upl).Path); err != nil {
					s.uploads.Delete(k)
				}
				return true
			})
		}
	}
}

func (s *Server) summary(c *Ctx) {
	a := s.App
	disks := a.ListDisks(false)
	sets := a.ListSets()
	alerts := a.ListAlerts("open", 200)
	lv := map[string]int{}
	for _, al := range alerts {
		lv[al.Level]++
	}
	byState := map[string]int{}
	for _, d := range disks {
		byState[d.State]++
	}
	type aggT struct {
		files, bytes, trash int64
		perDay, types       []map[string]any
	}
	ag := a.DB.Cached("summary.agg", 5*time.Second, []string{"files"}, func() any {
		r := &aggT{perDay: []map[string]any{}, types: []map[string]any{}}
		a.DB.QueryRow(`SELECT count(*), coalesce(sum(plain_size),0) FROM files WHERE is_current=1 AND deleted=0`).Scan(&r.files, &r.bytes)
		a.DB.QueryRow(`SELECT count(*) FROM files WHERE deleted=1`).Scan(&r.trash)
		if rows, err := a.DB.Query(`SELECT date(upload_ts,'unixepoch') d, count(*), coalesce(sum(plain_size),0) FROM files WHERE upload_ts > ? GROUP BY d ORDER BY d`, time.Now().Add(-30*24*time.Hour).Unix()); err == nil {
			for rows.Next() {
				var d string
				var n, b int64
				rows.Scan(&d, &n, &b)
				r.perDay = append(r.perDay, map[string]any{"day": d, "files": n, "bytes": b})
			}
			rows.Close()
		}
		if rows, err := a.DB.Query(`SELECT doctype, count(*), coalesce(sum(plain_size),0) FROM files WHERE is_current=1 AND deleted=0 GROUP BY doctype ORDER BY 3 DESC LIMIT 12`); err == nil {
			for rows.Next() {
				var d string
				var n, b int64
				rows.Scan(&d, &n, &b)
				r.types = append(r.types, map[string]any{"doctype": d, "files": n, "bytes": b})
			}
			rows.Close()
		}
		return r
	}).(*aggT)
	files, bytes, trash, perDay, types := ag.files, ag.bytes, ag.trash, ag.perDay, ag.types
	worst := "OK"
	for _, st := range sets {
		if st.Level == "CRITICAL" {
			worst = "CRITICAL"
		} else if st.Level == "WARNING" && worst == "OK" {
			worst = "WARNING"
		}
	}
	if lv["CRITICAL"] > 0 {
		worst = "CRITICAL"
	}
	sort.Slice(alerts, func(i, j int) bool { return alerts[i].ID > alerts[j].ID })
	if len(alerts) > 8 {
		alerts = alerts[:8]
	}
	c.ok(map[string]any{"health": worst, "disks": disks, "disk_states": byState, "sets": sets, "capacity": a.Capacity(), "files": files, "bytes": bytes, "trash": trash,
		"alerts": alerts, "alert_levels": lv, "jobs": a.ListJobs(8), "ha": a.HAStatus(), "keys": a.KeyStatus(), "per_day": perDay, "types": types,
		"version": s.Version, "node": a.Cfg.NodeID, "now": time.Now().Unix()})
}
