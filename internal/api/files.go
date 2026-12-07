package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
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
	ID   string            `json:"upload_id"`
	Meta map[string]string `json:"-"`
	Path string            `json:"-"`
	Size int64             `json:"size"`
	Got  int64             `json:"received"`
	User string            `json:"-"`
	mu   sync.Mutex
}

func (s *Server) uploadDir() string {
	d := filepath.Join(s.App.Cfg.DataDir, "uploads")
	os.MkdirAll(d, 0o700)
	return d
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
	id := fmt.Sprintf("up-%d", time.Now().UnixNano())
	u := &upl{ID: id, Meta: m, Path: filepath.Join(s.uploadDir(), id), User: c.uname()}
	u.Size, _ = strconv.ParseInt(m["size"], 10, 64)
	f, err := os.OpenFile(u.Path, os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		c.fail(500, err)
		return
	}
	f.Close()
	s.uploads.Store(id, u)
	c.ok(u)
}

func (s *Server) upl(c *Ctx) *upl {
	v, ok := s.uploads.Load(c.id())
	if !ok {
		jerr(c.W, 404, "upload not found (it may have expired)")
		return nil
	}
	u := v.(*upl)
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
	n, err := io.Copy(f, c.R.Body)
	u.Got += n
	if err != nil {
		writeJSON(c.W, 400, map[string]any{"error": err.Error(), "received": u.Got})
		return
	}
	f.Sync()
	c.ok(u)
}

func (s *Server) uploadComplete(c *Ctx) {
	u := s.upl(c)
	if u == nil {
		return
	}
	u.mu.Lock()
	defer u.mu.Unlock()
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
		c.fail(statusFor(err), err)
		return
	}
	os.Remove(u.Path)
	s.uploads.Delete(u.ID)
	writeJSON(c.W, 201, rec)
}

// CleanUploads removes abandoned partial uploads older than a day.
func (s *Server) CleanUploads(ctx context.Context) {
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			ents, _ := os.ReadDir(s.uploadDir())
			for _, e := range ents {
				if i, err := e.Info(); err == nil && time.Since(i.ModTime()) > 24*time.Hour {
					os.Remove(filepath.Join(s.uploadDir(), e.Name()))
					s.uploads.Delete(e.Name())
				}
			}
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
