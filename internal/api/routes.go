package api

import (
	"archive/zip"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/hexmon/hexarch/internal/core"
	qrcode "github.com/skip2/go-qrcode"
)

func (s *Server) table() []Route {
	a := s.App
	var R []Route
	add := func(m, p, role, tag, sum string, h func(*Ctx), extra ...string) {
		rt := Route{Method: m, Path: "/api/v1" + p, Role: role, Tag: tag, Summary: sum, H: h}
		if len(extra) > 0 && extra[0] != "" {
			rt.Params = strings.Split(extra[0], ",")
		}
		if len(extra) > 1 {
			rt.Body = extra[1]
		}
		R = append(R, rt)
	}

	// ---- system / auth
	add("GET", "/health", Public, "System", "Liveness probe. Returns 200 when the service answers.", func(c *Ctx) {
		c.ok(map[string]any{"status": "ok", "version": s.Version, "time": time.Now().Unix()})
	})
	add("GET", "/ready", Public, "System", "Readiness probe: 200 when the catalog is reachable, the node is active and writes are not frozen; 503 with the failing checks otherwise.", func(c *Ctx) {
		ok, checks := a.Ready()
		if !ok {
			c.W.Header().Set("Content-Type", "application/json")
			c.W.WriteHeader(503)
			json.NewEncoder(c.W).Encode(map[string]any{"ready": false, "checks": checks})
			return
		}
		c.ok(map[string]any{"ready": true, "checks": checks})
	})
	add("GET", "/diagnostics", Admin, "System", "Download a support bundle (tar.gz): version, host facts, redacted settings, disks, alerts, logs. No secrets, no file contents.", func(c *Ctx) {
		c.W.Header().Set("Content-Type", "application/gzip")
		c.W.Header().Set("Content-Disposition", `attachment; filename="hexarch-diagnostics-`+time.Now().UTC().Format("20060102-150405")+`.tar.gz"`)
		a.Audit(c.uname(), c.ip(), "diagnostics.download", "", "ok", "")
		a.WriteDiagnostics(c.W, s.Version)
	})
	add("GET", "/setup/status", Public, "System", "Whether first-run setup (first administrator) is still needed.", func(c *Ctx) {
		c.ok(map[string]any{"needs_setup": a.UserCount() == 0, "version": s.Version, "node": a.Cfg.NodeID, "org": a.DB.Setting("org_name")})
	})
	add("POST", "/setup", Public, "System", "Create the first administrator. Only works while there are no users.", func(c *Ctx) {
		var b struct {
			Name              string `json:"name"`
			FullName          string `json:"full_name"`
			Password          string `json:"password"`
			Org               string `json:"org"`
			ReleasePassphrase string `json:"release_passphrase"`
		}
		if !c.in(&b) {
			return
		}
		if a.UserCount() != 0 {
			jerr(c.W, 409, "setup already completed")
			return
		}
		if b.Name == "" {
			b.Name = "admin"
		}
		u, err := a.CreateUser(b.Name, b.FullName, b.Password, "admin", "", false)
		if err != nil {
			c.bad(err)
			return
		}
		if b.Org != "" {
			a.DB.SetSetting("org_name", b.Org)
		}
		a.Audit(u.Name, c.ip(), "setup.admin", u.Name, "ok", "")
		if b.ReleasePassphrase != "" {
			info, err := a.GenerateReleaseKey(b.ReleasePassphrase)
			if err != nil {
				c.bad(err)
				return
			}
			a.Audit(u.Name, c.ip(), "release-key.generate", info.Fingerprint, "ok", "during first-run setup")
			c.ok(map[string]any{"user": u, "release_key": info})
			return
		}
		c.ok(u)
	}, "", "{name, full_name, password, org, release_passphrase?}")
	add("GET", "/system/release-key", Admin, "System", "Whether this device holds a release signing key (public key and fingerprint only).", func(c *Ctx) {
		c.ok(a.ReleaseKeyStatus())
	})
	add("POST", "/system/release-key", Admin, "System", "Generate the release signing key ON THIS DEVICE. Body {passphrase} (12+ chars). Refuses to overwrite an existing key. The private key never leaves the device; only the passphrase is chosen by the owner.", func(c *Ctx) {
		var b struct {
			Passphrase string `json:"passphrase"`
		}
		if !c.in(&b) {
			return
		}
		info, err := a.GenerateReleaseKey(b.Passphrase)
		if err != nil {
			jerr(c.W, 409, err.Error())
			return
		}
		a.Audit(c.uname(), c.ip(), "release-key.generate", info.Fingerprint, "ok", "")
		c.ok(info)
	}, "", "{passphrase}")
	add("POST", "/auth/login", Public, "Auth", "Sign in. Sets the hx_session cookie and also returns the token for scripts.", func(c *Ctx) {
		var b struct {
			Name     string `json:"name"`
			Password string `json:"password"`
		}
		if !c.in(&b) {
			return
		}
		tok, u, err := a.Login(b.Name, b.Password, c.ip())
		if err != nil {
			jerr(c.W, 401, err.Error())
			return
		}
		http.SetCookie(c.W, &http.Cookie{Name: "hx_session", Value: tok, Path: "/", HttpOnly: true, Secure: c.R.TLS != nil, SameSite: http.SameSiteStrictMode})
		c.ok(map[string]any{"token": tok, "user": u})
	}, "", "{name, password}")
	add("POST", "/auth/logout", Any, "Auth", "Sign out.", func(c *Ctx) {
		tok := bearer(c.R)
		if ck, err := c.R.Cookie("hx_session"); err == nil && tok == "" {
			tok = ck.Value
		}
		a.Logout(tok, c.ip())
		http.SetCookie(c.W, &http.Cookie{Name: "hx_session", Path: "/", MaxAge: -1})
		c.done()
	})
	add("GET", "/me", Any, "Auth", "The signed-in user, their grants and the server version.", func(c *Ctx) {
		c.ok(map[string]any{"user": c.User, "grants": a.Grants(c.User.ID), "permissions": a.PermsOf(c.User), "version": s.Version, "node": a.Cfg.NodeID, "org": a.DB.Setting("org_name"), "database": map[bool]string{true: "postgresql", false: "sqlite"}[a.DB.PG]})
	})
	add("POST", "/me/password", Any, "Auth", "Change own password.", func(c *Ctx) {
		var b struct {
			Old string `json:"old"`
			New string `json:"new"`
		}
		if !c.in(&b) {
			return
		}
		if err := a.ChangePassword(c.User.ID, b.Old, b.New, true); err != nil {
			c.bad(err)
			return
		}
		a.DB.Exec(`UPDATE users SET must_change=0 WHERE id=?`, c.User.ID)
		c.done()
	}, "", "{old, new}")
	add("GET", "/me/tokens", Any, "Auth", "List own API tokens (the secret is shown only once at creation).", func(c *Ctx) { c.ok(a.ListAPITokens(c.User.ID)) })
	add("POST", "/me/tokens", Any, "Auth", "Create an API token. The token is returned once.", func(c *Ctx) {
		var b struct {
			Name     string `json:"name"`
			Scope    string `json:"scope"`
			Days     int    `json:"expires_days"`
			Projects string `json:"projects"`
		}
		if !c.in(&b) {
			return
		}
		if c.User.TokenScope != "" && c.User.TokenScope != "full" {
			c.bad(errors.New("a limited API key cannot create keys"))
			return
		}
		t, err := a.CreateScopedToken(c.User.ID, b.Name, b.Scope, b.Days, b.Projects)
		if err != nil {
			c.bad(err)
			return
		}
		a.Audit(c.uname(), c.ip(), "token.create", b.Name, "ok", "scope "+b.Scope)
		c.ok(map[string]any{"token": t})
	}, "", "{name, scope: read|write|full, expires_days, projects}")
	add("DELETE", "/me/tokens/{id}", Any, "Auth", "Delete an API token.", func(c *Ctx) {
		a.DeleteAPIToken(c.User.ID, c.num())
		c.done()
	})

	// ---- dashboard
	add("GET", "/summary", Any, "Dashboard", "Everything the dashboard needs in one call: disks, sets, capacity, alerts, jobs, HA.", s.summary)
	add("GET", "/capacity", Any, "Dashboard", "Capacity per set and in total.", func(c *Ctx) { c.ok(a.Capacity()) })

	// ---- disks
	add("GET", "/disks", Any, "Disks", "All disks with state, bay, SMART and temperature.", func(c *Ctx) { c.ok(a.ListDisks(c.q("retired") == "1")) }, "retired")
	add("GET", "/disks/scan", Admin, "Disks", "Scan configured paths for blank and HexArch disks.", func(c *Ctx) { c.ok(a.ScanCandidates()) })
	add("POST", "/disks/init", Admin, "Disks", "Register a blank disk. Refuses a directory with foreign data unless the typed confirmation is supplied.", func(c *Ctx) {
		var b core.InitDiskReq
		if !c.in(&b) {
			return
		}
		d, err := a.InitializeDisk(b, c.uname())
		if err != nil {
			c.bad(err)
			return
		}
		c.ok(d)
	}, "", "{path, role: free|spare, confirm, serial, model}")
	add("GET", "/disks/{id}", Any, "Disks", "One disk.", func(c *Ctx) {
		d, err := a.GetDisk(c.id())
		if err != nil {
			c.fail(404, err)
			return
		}
		c.ok(d)
	})
	add("POST", "/disks/{id}/locate", Write, "Disks", "Light the locate LED of the disk's bay for N seconds (activity-blink fallback when no SES).", func(c *Ctx) {
		msg, err := a.Locate(c.id(), c.qi("seconds", 60), c.uname())
		if err != nil {
			c.bad(err)
			return
		}
		c.ok(map[string]any{"result": msg})
	}, "seconds")
	add("POST", "/disks/{id}/spare", Admin, "Disks", "Mark or unmark a free disk as a hot spare.", func(c *Ctx) {
		var b struct {
			Spare bool `json:"spare"`
		}
		if !c.in(&b) {
			return
		}
		if err := a.MarkSpare(c.id(), b.Spare, c.uname()); err != nil {
			c.bad(err)
			return
		}
		c.done()
	}, "", "{spare}")
	add("POST", "/disks/{id}/bay", Admin, "Disks", "Assign a disk to an enclosure bay.", func(c *Ctx) {
		var b struct {
			Enclosure string `json:"enclosure"`
			Bay       int    `json:"bay"`
		}
		if !c.in(&b) {
			return
		}
		if err := a.SetBay(c.id(), b.Enclosure, b.Bay, c.uname()); err != nil {
			c.bad(err)
			return
		}
		c.done()
	}, "", "{enclosure, bay}")
	add("GET", "/disks/{id}/label.png", Any, "Disks", "QR label image for the disk.", func(c *Ctx) {
		d, err := a.GetDisk(c.id())
		if err != nil {
			c.fail(404, err)
			return
		}
		png, _ := qrcode.Encode(a.LabelText(d), qrcode.Medium, 256)
		c.W.Header().Set("Content-Type", "image/png")
		c.W.Write(png)
	})
	add("POST", "/smart/poll", Admin, "Disks", "Poll SMART now.", func(c *Ctx) { a.PollSMARTNow(); c.done() })

	// ---- sets
	add("GET", "/sets", Any, "Sets", "Redundancy sets (mirror groups).", func(c *Ctx) { c.ok(a.ListSets()) })
	add("GET", "/sets/propose", Admin, "Sets", "Propose disk groupings for a profile (P1, P2).", func(c *Ctx) { c.ok(a.ProposeSets(c.q("profile"))) }, "profile")
	add("POST", "/sets", Admin, "Sets", "Create a set from free disks.", func(c *Ctx) {
		var b struct {
			Profile string   `json:"profile"`
			Disks   []string `json:"disks"`
			Label   string   `json:"label"`
		}
		if !c.in(&b) {
			return
		}
		r, err := a.CreateSet(b.Profile, b.Disks, b.Label, c.uname())
		if err != nil {
			c.bad(err)
			return
		}
		c.ok(r)
	}, "", "{profile: P1|P2, disks: [disk_id], label}")
	add("GET", "/sets/{id}", Any, "Sets", "One set with members.", func(c *Ctx) {
		r, err := a.GetSet(c.id())
		if err != nil {
			c.fail(404, err)
			return
		}
		c.ok(r)
	})
	add("POST", "/sets/{id}/replace", Admin, "Sets", "Replace a failed member with a new disk and rebuild.", func(c *Ctx) {
		var b struct {
			Failed string `json:"failed"`
			New    string `json:"new"`
		}
		if !c.in(&b) {
			return
		}
		if err := a.ReplaceMember(c.id(), b.Failed, b.New, c.uname()); err != nil {
			c.bad(err)
			return
		}
		c.done()
	}, "", "{failed, new}")
	add("POST", "/sets/{id}/convert", Admin, "Sets", "Convert a set to another profile (for example P1 to P2) using one more disk.", func(c *Ctx) {
		var b struct {
			Profile string `json:"profile"`
			Disk    string `json:"disk"`
		}
		if !c.in(&b) {
			return
		}
		if err := a.ConvertSet(c.id(), b.Profile, b.Disk, c.uname()); err != nil {
			c.bad(err)
			return
		}
		c.done()
	}, "", "{profile, disk}")
	add("POST", "/sets/{id}/scrub", Admin, "Sets", "Queue a scrub (verify every file, repair from good copies).", func(c *Ctx) {
		j, err := a.QueueScrub(c.id(), c.uname())
		if err != nil {
			c.bad(err)
			return
		}
		c.ok(map[string]any{"job_id": j})
	})
	add("POST", "/sets/{id}/service", Admin, "Sets", "Enter or leave service mode (suppresses alerts while disks are being swapped).", func(c *Ctx) {
		var b struct {
			On bool `json:"on"`
		}
		if !c.in(&b) {
			return
		}
		if err := a.SetServiceMode(c.id(), b.On, c.uname()); err != nil {
			c.bad(err)
			return
		}
		c.done()
	}, "", "{on}")

	// ---- files
	add("GET", "/browse", Any, "Files", "List one level of the logical tree.", func(c *Ctx) {
		r, err := a.Browse(c.User, c.q("path"))
		if err != nil {
			c.bad(err)
			return
		}
		c.ok(r)
	}, "path")
	add("POST", "/folders", Write, "Files", "Create a folder.", func(c *Ctx) {
		var b struct {
			Path string `json:"path"`
		}
		if !c.in(&b) {
			return
		}
		if !a.CanWrite(c.User, strings.SplitN(strings.Trim(b.Path, "/"), "/", 2)[0]) {
			jerr(c.W, 403, "no write access to this project")
			return
		}
		if err := a.CreateFolder(b.Path, c.uname()); err != nil {
			c.bad(err)
			return
		}
		c.done()
	}, "", "{path}")
	add("POST", "/files", Write, "Files", "Upload one file. Send the raw bytes as the body (or multipart/form-data with a 'file' part). Metadata in query parameters. Streams to disk, not memory.", s.upload,
		"project,name,folder,device,point,event,description,tags,acq_time,sha256,size")
	add("GET", "/files/{id}", Any, "Files", "File metadata, copies and tags.", func(c *Ctx) {
		if f, ok := s.fileFor(c, false); ok {
			c.ok(f)
		}
	})
	add("GET", "/files/{id}/download", Any, "Files", "Download (supports Range). Fails over to another copy automatically; decrypts transparently when keys are unlocked.", s.download, "inline")
	add("GET", "/files/{id}/thumbnail", Any, "Files", "Thumbnail image for images.", func(c *Ctx) {
		if _, ok := s.fileFor(c, false); !ok {
			return
		}
		b, err := a.Thumbnail(c.id())
		if err != nil {
			c.fail(404, err)
			return
		}
		c.W.Header().Set("Content-Type", "image/jpeg")
		c.W.Header().Set("Cache-Control", "private, max-age=3600")
		c.W.Write(b)
	})
	serveProxy := func(c *Ctx, poster bool) {
		f, ok := s.fileFor(c, false)
		if !ok {
			return
		}
		media, post := a.ProxyPaths(f)
		p := media
		if poster {
			p = post
		}
		if p == "" || f.Enc {
			c.fail(404, fmt.Errorf("no proxy for this file"))
			return
		}
		fh, err := os.Open(p)
		if err != nil {
			a.QueueProxy(f)
			c.fail(404, fmt.Errorf("proxy not ready yet (queued)"))
			return
		}
		defer fh.Close()
		st, _ := fh.Stat()
		ct := "video/mp4"
		switch filepath.Ext(p) {
		case ".m4a":
			ct = "audio/mp4"
		case ".jpg":
			ct = "image/jpeg"
		case ".png":
			ct = "image/png"
		}
		c.W.Header().Set("Content-Type", ct)
		c.W.Header().Set("Cache-Control", "private, max-age=3600")
		http.ServeContent(c.W, c.R, filepath.Base(p), st.ModTime(), fh)
	}
	add("GET", "/files/{id}/proxy", Any, "Files", "Preview copy of a video (480p MP4) or audio (AAC M4A) file. Supports Range. 404 while it is still being made.", func(c *Ctx) { serveProxy(c, false) })
	add("GET", "/files/{id}/poster", Any, "Files", "Poster frame of a video or waveform picture of an audio file.", func(c *Ctx) { serveProxy(c, true) })
	add("GET", "/files/{id}/proxy-info", Any, "Files", "Whether a preview exists, is queued, or why there is none.", func(c *Ctx) {
		if f, ok := s.fileFor(c, false); ok {
			c.ok(a.ProxyInfoFor(f))
		}
	})
	add("POST", "/files/{id}/proxy", Write, "Files", "Queue preview generation for this file (add wait=1 to wait for it).", func(c *Ctx) {
		f, ok := s.fileFor(c, true)
		if !ok {
			return
		}
		if c.q("wait") == "1" {
			if err := a.MakeProxy(c.R.Context(), f); err != nil {
				c.bad(err)
				return
			}
			c.ok(a.ProxyInfoFor(f))
			return
		}
		a.QueueProxy(f)
		c.ok(a.ProxyInfoFor(f))
	}, "wait")
	add("GET", "/proxies/status", Any, "Files", "Preview generator status: ffmpeg, queue, done, failed, missing.", func(c *Ctx) { c.ok(a.ProxyStatusNow()) })
	add("POST", "/proxies/backfill", Admin, "Files", "Queue previews for every video and audio file that has none.", func(c *Ctx) { c.ok(map[string]int{"queued": a.BackfillProxies()}) })
	add("GET", "/formats", Any, "Files", "Support matrix: every known file extension with its class, preview and searchable-text support. Unknown types are stored as class Other.", func(c *Ctx) { c.ok(a.SupportMatrix()) })
	add("DELETE", "/files/{id}", Write, "Files", "Not a direct delete any more. Deleting needs a request, a super admin approval and a typed confirmation: see POST /files/{id}/delete-request.", func(c *Ctx) {
		c.fail(409, fmt.Errorf("files are deleted in three steps: POST /files/{id}/delete-request, then a super admin approves and executes it (see /delete-requests)"))
	})
	add("POST", "/files/{id}/delete-request", Write, "Deletion", "Step 1 of 3: ask for a file to be deleted. Body: {reason} (at least 10 characters).", func(c *Ctx) {
		var b struct {
			Reason string `json:"reason"`
		}
		if _, ok := s.fileFor(c, true); !ok || !c.in(&b) {
			return
		}
		r, err := a.RequestDelete(c.id(), c.uname(), c.ip(), b.Reason)
		if err != nil {
			c.bad(err)
			return
		}
		c.ok(r)
	})
	add("GET", "/delete-requests", Any, "Deletion", "List deletion requests. Super admins see all; other users see their own. Filter with state.", func(c *Ctx) {
		mine := c.uname()
		if a.Has(c.User, "files.delete") || a.Has(c.User, "audit.read") {
			mine = ""
		}
		c.ok(a.ListDeleteRequests(c.q("state"), mine, 200))
	}, "state")
	add("POST", "/delete-requests/{id}/approve", Admin, "Deletion", "Step 2 of 3 (super admin, files.delete): approve. Body: {password, note}. The requester cannot approve their own request when another super admin exists.", func(c *Ctx) {
		var b struct{ Password, Note string }
		if !c.in(&b) {
			return
		}
		r, err := a.ApproveDelete(c.num(), c.uname(), c.ip(), b.Password, b.Note)
		if err != nil {
			c.bad(err)
			return
		}
		c.ok(r)
	})
	add("POST", "/delete-requests/{id}/execute", Admin, "Deletion", "Step 3 of 3 (super admin, files.delete): move the file to the recycle bin. Body: {password, confirm} where confirm is exactly 'DELETE <file name>'.", func(c *Ctx) {
		var b struct{ Password, Confirm string }
		if !c.in(&b) {
			return
		}
		r, err := a.ExecuteDelete(c.num(), c.uname(), c.ip(), b.Password, b.Confirm)
		if err != nil {
			c.bad(err)
			return
		}
		c.ok(r)
	})
	add("POST", "/delete-requests/{id}/close", Write, "Deletion", "Cancel a request (requester) or reject it (super admin). Body: {note}.", func(c *Ctx) {
		var b struct{ Note string }
		if !c.in(&b) {
			return
		}
		r, err := a.CloseDelete(c.num(), c.uname(), c.ip(), b.Note, a.Has(c.User, "files.delete"))
		if err != nil {
			c.bad(err)
			return
		}
		c.ok(r)
	})
	add("POST", "/files/{id}/restore", Write, "Files", "Restore from trash.", func(c *Ctx) {
		if _, ok := s.fileFor(c, true); !ok {
			return
		}
		if err := a.RestoreFile(c.id(), c.uname()); err != nil {
			c.bad(err)
			return
		}
		c.done()
	})
	add("PUT", "/files/{id}/tags", Write, "Files", "Replace the tags of a file.", func(c *Ctx) {
		var b struct {
			Tags []string `json:"tags"`
		}
		if _, ok := s.fileFor(c, true); !ok || !c.in(&b) {
			return
		}
		if err := a.SetTags(c.id(), b.Tags, c.uname()); err != nil {
			c.bad(err)
			return
		}
		c.done()
	}, "", "{tags: [string]}")
	add("PUT", "/files/{id}/meta", Write, "Files", "Edit description, device, point, event number.", func(c *Ctx) {
		var b struct {
			Description *string `json:"description"`
			Device      *string `json:"device"`
			Point       *string `json:"point"`
			Event       *string `json:"event"`
		}
		if _, ok := s.fileFor(c, true); !ok || !c.in(&b) {
			return
		}
		if err := a.UpdateFileMeta(c.id(), b.Description, b.Device, b.Point, b.Event, c.uname()); err != nil {
			c.bad(err)
			return
		}
		c.done()
	}, "", "{description, device, point, event}")
	add("GET", "/files/{id}/versions", Any, "Files", "All versions of a file.", func(c *Ctx) {
		if _, ok := s.fileFor(c, false); ok {
			c.ok(a.Versions(c.id()))
		}
	})
	add("POST", "/files/{id}/restore-version", Write, "Files", "Make an older version current again (a new version is written; nothing is overwritten).", func(c *Ctx) {
		if _, ok := s.fileFor(c, true); !ok {
			return
		}
		f, err := a.RestoreVersion(c.id(), c.uname())
		if err != nil {
			c.bad(err)
			return
		}
		c.ok(f)
	})
	add("GET", "/search", Any, "Files", "Search files with full text, fuzzy names and facet filters.", func(c *Ctx) {
		q := core.SearchQuery{Q: c.q("q"), Name: c.q("name"), Project: c.q("project"), DocType: c.q("doctype"), Ext: c.q("ext"), Tag: c.q("tag"), NotTag: c.q("not_tag"),
			Device: c.q("device"), Point: c.q("point"), Event: c.q("event"), User: c.q("user"), SetID: c.q("set"), DiskID: c.q("disk"), From: c.q("from"), To: c.q("to"),
			Dup: c.q("dup") == "1", AllVersions: c.q("versions") == "1", Trash: c.q("trash") == "1", Fuzzy: c.q("fuzzy") != "0", Sort: c.q("sort"),
			Limit: c.qi("limit", 50), Offset: c.qi("offset", 0)}
		q.MinSize, _ = strconv.ParseInt(c.q("min_size"), 10, 64)
		q.MaxSize, _ = strconv.ParseInt(c.q("max_size"), 10, 64)
		r, err := a.Search(c.User, q)
		if err != nil {
			c.bad(err)
			return
		}
		c.ok(r)
	}, "q,name,project,doctype,ext,tag,not_tag,device,point,event,user,set,disk,from,to,min_size,max_size,dup,versions,trash,fuzzy,sort,limit,offset")
	add("GET", "/duplicates", Any, "Files", "Groups of files with identical content.", func(c *Ctx) { c.ok(a.Duplicates()) })
	add("POST", "/trash/purge", Admin, "Deletion", "Permanently remove everything in the recycle bin (super admin, files.delete). Body: {password, confirm} where confirm is exactly 'PURGE <n> FILES'. This cannot be undone.", func(c *Ctx) {
		var b struct{ Password, Confirm string }
		if !c.in(&b) {
			return
		}
		n, err := a.PurgeGated(c.uname(), c.ip(), b.Password, b.Confirm)
		if err != nil {
			c.bad(err)
			return
		}
		c.ok(map[string]any{"purged": n})
	}, "force")
	add("POST", "/download-zip", Any, "Files", "Download several files as a ZIP stream.", func(c *Ctx) {
		var b struct {
			IDs []string `json:"ids"`
		}
		if !c.in(&b) {
			return
		}
		c.W.Header().Set("Content-Type", "application/zip")
		c.W.Header().Set("Content-Disposition", `attachment; filename="hexarch-export.zip"`)
		zw := zip.NewWriter(c.W)
		defer zw.Close()
		used := map[string]bool{}
		for _, id := range b.IDs {
			f, err := a.GetFile(id)
			if err != nil || !a.CanRead(c.User, f.Project) {
				continue
			}
			h, err := a.OpenFile(id)
			if err != nil {
				continue
			}
			n := f.Project + "/" + f.Name
			for i := 2; used[n]; i++ {
				n = fmt.Sprintf("%s/%d-%s", f.Project, i, f.Name)
			}
			used[n] = true
			w, _ := zw.Create(n)
			io.Copy(w, h)
			h.Close()
			a.Audit(c.uname(), c.ip(), "file.download", id, "ok", "zip")
		}
	}, "", "{ids: [file_id]}")
	add("POST", "/uploads", Write, "Files", "Start a resumable upload. Returns upload_id. Then PUT chunks and POST complete.", s.uploadStart, "", "{project, name, size, tags, ...}")
	add("GET", "/uploads/{id}", Write, "Files", "Bytes received so far (use to resume).", s.uploadStatus)
	add("PUT", "/uploads/{id}", Write, "Files", "Append a chunk. Header X-Offset must equal the bytes already received.", s.uploadChunk)
	add("DELETE", "/uploads/{id}", Write, "Files", "Abort a resumable upload and delete the staged bytes.", s.uploadAbort)
	add("POST", "/uploads/{id}/complete", Write, "Files", "Finish: verifies size, then stores the file on all copies.", s.uploadComplete)

	// ---- alerts, jobs, audit
	add("GET", "/alerts", Any, "Alerts", "Alerts. state=open|acked|closed|all.", func(c *Ctx) { c.ok(a.ListAlerts(c.q("state"), c.qi("limit", 200))) }, "state,limit")
	add("POST", "/alerts/{id}/ack", Write, "Alerts", "Acknowledge an alert with an optional note.", func(c *Ctx) {
		var b struct {
			Note string `json:"note"`
		}
		if !c.in(&b) {
			return
		}
		if err := a.AckAlert(c.num(), c.uname(), b.Note); err != nil {
			c.bad(err)
			return
		}
		c.done()
	}, "", "{note}")
	add("GET", "/jobs", Any, "Jobs", "Background jobs (rebuild, scrub, copy, convert).", func(c *Ctx) { c.ok(a.ListJobs(c.qi("limit", 100))) }, "limit")
	add("POST", "/jobs/{id}/cancel", Admin, "Jobs", "Cancel a job.", func(c *Ctx) {
		if err := a.CancelJob(c.num(), c.uname()); err != nil {
			c.bad(err)
			return
		}
		c.done()
	})
	add("POST", "/urgent", Admin, "Jobs", "Toggle urgent mode: rebuilds run at full speed instead of the throttled rate.", func(c *Ctx) {
		var b struct {
			On bool `json:"on"`
		}
		if !c.in(&b) {
			return
		}
		a.SetUrgent(b.On, c.uname())
		c.done()
	}, "", "{on}")
	add("GET", "/audit", Auditor, "Audit", "Query the tamper-evident audit log.", func(c *Ctx) {
		q := core.AuditQuery{}
		b, _ := json.Marshal(map[string]any{"user": c.q("user"), "action": c.q("action"), "limit": c.qi("limit", 100), "offset": c.qi("offset", 0)})
		json.Unmarshal(b, &q)
		recs, total := a.QueryAudit(q)
		c.ok(map[string]any{"records": recs, "total": total})
	}, "user,action,limit,offset")
	add("GET", "/audit/verify", Auditor, "Audit", "Verify the hash chain. Reports the first broken record, if any.", func(c *Ctx) {
		id, n, err := a.VerifyAudit()
		r := map[string]any{"records": n, "intact": err == nil, "broken_at": id}
		if err != nil {
			r["error"] = err.Error()
		}
		c.ok(r)
	})

	// ---- users
	add("GET", "/users", Admin, "Users", "List users.", func(c *Ctx) { c.ok(a.ListUsers()) })
	add("POST", "/users", Admin, "Users", "Create a user. The user must change the password at first login.", func(c *Ctx) {
		var b struct {
			Name     string `json:"name"`
			FullName string `json:"full_name"`
			Password string `json:"password"`
			Role     string `json:"role"`
			Email    string `json:"email"`
		}
		if !c.in(&b) {
			return
		}
		u, err := a.CreateUser(b.Name, b.FullName, b.Password, b.Role, b.Email, true)
		if err != nil {
			c.bad(err)
			return
		}
		a.Audit(c.uname(), c.ip(), "user.create", b.Name, "ok", b.Role)
		c.ok(u)
	}, "", "{name, full_name, password, role: any role name from GET /roles, email}")
	add("PUT", "/users/{id}", Admin, "Users", "Change role, name, e-mail or disable a user.", func(c *Ctx) {
		var b struct {
			Role     string `json:"role"`
			FullName string `json:"full_name"`
			Email    string `json:"email"`
			Disabled *bool  `json:"disabled"`
		}
		if !c.in(&b) {
			return
		}
		if err := a.UpdateUser(c.num(), b.Role, b.FullName, b.Email, b.Disabled); err != nil {
			c.bad(err)
			return
		}
		c.done()
	}, "", "{role, full_name, email, disabled}")
	add("DELETE", "/users/{id}", Admin, "Users", "Delete a user.", func(c *Ctx) {
		if c.num() == c.User.ID {
			jerr(c.W, 400, "you cannot delete yourself")
			return
		}
		if err := a.DeleteUser(c.num()); err != nil {
			c.bad(err)
			return
		}
		a.Audit(c.uname(), c.ip(), "user.delete", c.id(), "ok", "")
		c.done()
	})
	add("POST", "/users/{id}/password", Admin, "Users", "Reset a user's password (forces change at next login).", func(c *Ctx) {
		var b struct {
			Password string `json:"password"`
		}
		if !c.in(&b) {
			return
		}
		if err := a.ChangePassword(c.num(), "", b.Password, false); err != nil {
			c.bad(err)
			return
		}
		a.DB.Exec(`UPDATE users SET must_change=1 WHERE id=?`, c.num())
		a.Audit(c.uname(), c.ip(), "user.reset_password", c.id(), "ok", "")
		c.done()
	}, "", "{password}")
	add("GET", "/users/{id}/grants", Admin, "Users", "Per-project grants of a user.", func(c *Ctx) { c.ok(a.Grants(c.num())) })
	add("PUT", "/users/{id}/grants", Admin, "Users", "Set a project grant: level none|read|write.", func(c *Ctx) {
		var b struct {
			Project string `json:"project"`
			Level   string `json:"level"`
		}
		if !c.in(&b) {
			return
		}
		if err := a.SetGrant(c.num(), b.Project, b.Level); err != nil {
			c.bad(err)
			return
		}
		a.Audit(c.uname(), c.ip(), "grant.set", c.id(), "ok", b.Project+"="+b.Level)
		c.done()
	}, "", "{project, level}")

	add("GET", "/permissions", Admin, "Users", "Catalog of permissions a role can hold.", func(c *Ctx) { c.ok(core.Permissions) })
	add("GET", "/roles", Any, "Users", "List roles with their permissions and user counts.", func(c *Ctx) { c.ok(a.ListRoles()) })
	add("POST", "/roles", Admin, "Users", "Create or update a custom role. Built-in roles (admin, standard, auditor) are fixed.", func(c *Ctx) {
		var b struct {
			Name        string   `json:"name"`
			Description string   `json:"description"`
			Permissions []string `json:"permissions"`
		}
		if !c.in(&b) {
			return
		}
		if err := a.SaveRole(b.Name, b.Description, b.Permissions); err != nil {
			c.bad(err)
			return
		}
		a.Audit(c.uname(), c.ip(), "role.save", b.Name, "ok", strings.Join(b.Permissions, ","))
		c.done()
	}, "", "{name, description, permissions: [key]}")
	add("DELETE", "/roles/{id}", Admin, "Users", "Delete a custom role that no user holds.", func(c *Ctx) {
		if err := a.DeleteRole(c.id()); err != nil {
			c.bad(err)
			return
		}
		a.Audit(c.uname(), c.ip(), "role.delete", c.id(), "ok", "")
		c.done()
	})
	add("GET", "/users/{id}/sessions", Admin, "Users", "Active sessions of a user.", func(c *Ctx) { c.ok(a.Sessions(c.num())) })
	add("DELETE", "/users/{id}/sessions", Admin, "Users", "Force logout: end every session of a user.", func(c *Ctx) {
		a.ForceLogout(c.num())
		a.Audit(c.uname(), c.ip(), "user.force_logout", c.id(), "ok", "")
		c.done()
	})
	add("POST", "/users/{id}/unlock", Admin, "Users", "Clear a lockout after failed logins.", func(c *Ctx) {
		a.Unlock(c.num())
		a.Audit(c.uname(), c.ip(), "user.unlock", c.id(), "ok", "")
		c.done()
	})
	add("GET", "/users/{id}/logins", Admin, "Users", "Sign-in history (time, address, result) of a user.", func(c *Ctx) {
		u, err := a.GetUser(c.num())
		if err != nil {
			jerr(c.W, 404, "no such user")
			return
		}
		c.ok(a.LoginHistory(u.Name, 100))
	})

	add("GET", "/reports/audit", Auditor, "Reports", "Audit log as CSV. Query: from, to (unix seconds).", func(c *Ctx) {
		c.W.Header().Set("Content-Type", "text/csv")
		c.W.Header().Set("Content-Disposition", `attachment; filename="hexarch-audit.csv"`)
		a.WriteAuditCSV(c.W, int64(c.qi("from", 0)), int64(c.qi("to", 0)))
		a.Audit(c.uname(), c.ip(), "report.audit", "csv", "ok", "")
	}, "from,to")
	add("GET", "/reports/compliance", Auditor, "Reports", "Compliance report (users, roles, sign-ins, integrity, controls). format=json or html (printable).", func(c *Ctx) {
		rep := a.ComplianceReport()
		a.Audit(c.uname(), c.ip(), "report.compliance", c.q("format"), "ok", "")
		if c.q("format") == "html" {
			c.W.Header().Set("Content-Type", "text/html; charset=utf-8")
			io.WriteString(c.W, rep.HTML())
			return
		}
		c.ok(rep)
	}, "format")

	add("GET", "/search/engine", Any, "Files", "Which search engine answers (opensearch or builtin), its health, queue and reindex progress.", func(c *Ctx) { c.ok(a.SearchStatus()) })
	add("POST", "/search/reindex", Admin, "Files", "Rebuild the OpenSearch index from the catalog (runs in the background).", func(c *Ctx) {
		if err := a.Reindex(); err != nil {
			c.bad(err)
			return
		}
		a.Audit(c.uname(), c.ip(), "search.reindex", "opensearch", "started", "")
		c.done()
	})
	add("GET", "/backup", Admin, "Backup", "Status of the data backup to the external drive (target, last run, counts).", func(c *Ctx) { c.ok(a.BackupStatus()) })
	add("POST", "/backup/run", Admin, "Backup", "Start a data backup now (incremental, verified). Needs setting backup_target pointing at a mounted external drive.", func(c *Ctx) {
		if err := a.RunBackup(c.uname()); err != nil {
			c.bad(err)
			return
		}
		c.done()
	})
	add("POST", "/backup/verify", Admin, "Backup", "Re-read the backup drive and check every file against the catalog.", func(c *Ctx) {
		n, bad, first, err := a.BackupVerify()
		if err != nil {
			c.bad(err)
			return
		}
		c.ok(map[string]any{"checked": n, "bad": bad, "first_problem": first})
	})
	add("POST", "/backup/restore/{id}", Admin, "Backup", "Restore one file from the backup drive onto its set when no good copy is left on the archive disks.", func(c *Ctx) {
		if err := a.RestoreFromBackup(c.id(), c.uname()); err != nil {
			c.bad(err)
			return
		}
		c.done()
	})
	add("GET", "/webhooks", Admin, "Integration", "List outbound webhooks.", func(c *Ctx) { c.ok(a.ListWebhooks()) })
	add("POST", "/webhooks", Admin, "Integration", "Create a webhook. Events are sent as signed JSON (header X-HexArch-Signature: sha256=HMAC of the body with the secret). The secret is returned once.", func(c *Ctx) {
		var b struct{ Name, URL, Events string }
		if !c.in(&b) {
			return
		}
		sec, id, err := a.CreateWebhook(b.Name, b.URL, b.Events)
		if err != nil {
			c.bad(err)
			return
		}
		a.Audit(c.uname(), c.ip(), "webhook.create", b.Name, "ok", b.URL)
		c.ok(map[string]any{"id": id, "secret": sec})
	}, "", "{name, url, events: comma list or *}")
	add("DELETE", "/webhooks/{id}", Admin, "Integration", "Delete a webhook.", func(c *Ctx) {
		a.DB.Exec(`DELETE FROM webhooks WHERE id=?`, c.num())
		a.Audit(c.uname(), c.ip(), "webhook.delete", strconv.FormatInt(c.num(), 10), "ok", "")
		c.done()
	})
	add("POST", "/webhooks/{id}/test", Admin, "Integration", "Send a test event now and report the result.", func(c *Ctx) {
		c.ok(a.TestWebhook(c.num()))
	})
	add("GET", "/events", Any, "Integration", "List the event names a webhook can subscribe to.", func(c *Ctx) { c.ok(core.EventNames) })

	// ---- network, time, host, logs, metrics
	add("GET", "/network", Admin, "Network", "Interfaces, addresses, gateway, DNS, detected network manager, pending change.", func(c *Ctx) { c.ok(a.NetworkState()) })
	add("POST", "/network/validate", Admin, "Network", "Check a static configuration without applying it. Returns the generated files and commands.", func(c *Ctx) {
		var b core.NetConfig
		if !c.in(&b) {
			return
		}
		st := a.NetworkState()
		files, cmds, err := b.Render(st.Manager)
		if err != nil && b.Validate() != nil {
			c.bad(err)
			return
		}
		script, _ := b.ContainerScript()
		c.ok(map[string]any{"valid": true, "manager": st.Manager, "files": files, "commands": cmds, "container_script": script})
	}, "", "{interface, address: 192.168.10.20/24, gateway, dns: [], mtu}")
	add("POST", "/network/apply", Admin, "Network", "Apply a static IP. Rolls back by itself unless confirmed within confirm_seconds (default 90). In a container it returns a host script instead.", func(c *Ctx) {
		var b struct {
			core.NetConfig
			ConfirmSeconds int `json:"confirm_seconds"`
		}
		if !c.in(&b) {
			return
		}
		script, applied, err := a.ApplyNetwork(b.NetConfig, c.uname(), b.ConfirmSeconds)
		if err != nil {
			c.bad(err)
			return
		}
		c.ok(map[string]any{"applied": applied, "host_script": script, "confirm_within_seconds": b.ConfirmSeconds})
	}, "", "{interface, address, gateway, dns, mtu, confirm_seconds}")
	add("POST", "/network/confirm", Admin, "Network", "Keep the network change that was just applied.", func(c *Ctx) {
		if err := a.ConfirmNetwork(c.uname()); err != nil {
			c.bad(err)
			return
		}
		c.done()
	})
	add("GET", "/time", Any, "Time", "Clock status: mode, NTP offset, built-in NTP server.", func(c *Ctx) { c.ok(a.TimeStatus()) })
	add("PUT", "/time", Admin, "Time", "Set time mode (host|ntp) and the built-in NTP server.", func(c *Ctx) {
		var b struct {
			Mode          string   `json:"mode"`
			Servers       []string `json:"servers"`
			ServerEnabled *bool    `json:"ntp_server_enabled"`
			ServerListen  string   `json:"ntp_server_listen"`
		}
		if !c.in(&b) {
			return
		}
		if b.Mode != "" {
			if b.Mode != "host" && b.Mode != "ntp" {
				jerr(c.W, 400, "mode must be host or ntp")
				return
			}
			a.DB.SetSetting("time_mode", b.Mode)
		}
		if b.Servers != nil {
			a.DB.SetSetting("ntp_servers", strings.Join(b.Servers, ","))
		}
		if b.ServerEnabled != nil {
			a.DB.SetSetting("ntp_server_enabled", fmt.Sprint(*b.ServerEnabled))
		}
		if b.ServerListen != "" {
			a.DB.SetSetting("ntp_server_listen", b.ServerListen)
		}
		a.ApplyTimeSettings()
		a.Audit(c.uname(), c.ip(), "time.configure", b.Mode, "ok", strings.Join(b.Servers, ","))
		c.ok(a.TimeStatus())
	}, "", "{mode, servers: [], ntp_server_enabled, ntp_server_listen}")
	add("GET", "/time/chrony", Admin, "Time", "chrony configuration that matches the time settings.", func(c *Ctx) {
		c.W.Header().Set("Content-Type", "text/plain")
		io.WriteString(c.W, a.ChronyConf())
	})
	add("GET", "/host", Any, "Monitoring", "Server health: load, memory, temperatures, uptime.", func(c *Ctx) { c.ok(a.HostStats()) })
	add("GET", "/logs", Auditor, "Monitoring", "Search the stored log. Query: q, level (INFO|WARNING|CRITICAL minimum), since, until, limit.", func(c *Ctx) {
		q := c.R.URL.Query()
		since, _ := strconv.ParseInt(q.Get("since"), 10, 64)
		until, _ := strconv.ParseInt(q.Get("until"), 10, 64)
		lim, _ := strconv.Atoi(q.Get("limit"))
		c.ok(a.QueryLogs(q.Get("q"), q.Get("level"), since, until, lim))
	})
	add("GET", "/logs/histogram", Auditor, "Monitoring", "Log lines per time bucket and level, for charts.", func(c *Ctx) {
		q := c.R.URL.Query()
		h, _ := strconv.Atoi(q.Get("hours"))
		b, _ := strconv.Atoi(q.Get("bucket_minutes"))
		c.ok(a.LogHistogram(h, b))
	})
	add("GET", "/metrics/history", Auditor, "Monitoring", "Stored samples of one host metric: host.load1, host.mem_used_pct, host.temp_max_c.", func(c *Ctx) {
		q := c.R.URL.Query()
		h, _ := strconv.Atoi(q.Get("hours"))
		c.ok(a.MetricHistory(q.Get("k"), h))
	})
	add("GET", "/metrics", Auditor, "Monitoring", "Prometheus text format. Scrape with an API token as bearer token.", func(c *Ctx) {
		c.W.Header().Set("Content-Type", "text/plain; version=0.0.4")
		io.WriteString(c.W, a.PrometheusText())
	})

	// ---- policy / settings
	add("GET", "/policies", Any, "Policy", "Redundancy and encryption policies.", func(c *Ctx) { c.ok(a.ListPolicies()) })
	add("POST", "/policies", Admin, "Policy", "Create or update a policy (match by project, doctype, ext, endpoint, tag).", func(c *Ctx) {
		var b core.Policy
		if !c.in(&b) {
			return
		}
		id, err := a.SavePolicy(b)
		if err != nil {
			c.bad(err)
			return
		}
		a.Audit(c.uname(), c.ip(), "policy.save", fmt.Sprint(id), "ok", "")
		c.ok(map[string]any{"id": id})
	})
	add("DELETE", "/policies/{id}", Admin, "Policy", "Delete a policy.", func(c *Ctx) {
		a.DB.Exec(`DELETE FROM policies WHERE id=?`, c.id())
		a.Audit(c.uname(), c.ip(), "policy.delete", c.id(), "ok", "")
		c.done()
	})
	add("GET", "/templates", Any, "Policy", "Folder templates.", func(c *Ctx) { c.ok(a.ListTemplates()) })
	add("GET", "/doctypes", Any, "Policy", "Extension to document-type map.", func(c *Ctx) { c.ok(a.DocTypeMap()) })
	add("PUT", "/doctypes", Admin, "Policy", "Override the extension to document-type map.", func(c *Ctx) {
		var b map[string]string
		if !c.in(&b) {
			return
		}
		if err := a.SetDocTypeMap(b); err != nil {
			c.bad(err)
			return
		}
		c.done()
	})
	add("GET", "/settings", Admin, "Settings", "All settings.", func(c *Ctx) { c.ok(a.DB.AllSettings()) })
	add("PUT", "/settings", Admin, "Settings", "Change settings (object of key: value). Unknown keys are rejected.", func(c *Ctx) {
		var b map[string]string
		if !c.in(&b) {
			return
		}
		known := a.DB.AllSettings()
		for k := range b {
			if _, ok := known[k]; !ok {
				jerr(c.W, 400, "unknown setting: "+k)
				return
			}
		}
		for k, v := range b {
			a.DB.SetSetting(k, v)
			if strings.Contains(k, "pass") || strings.Contains(k, "secret") {
				v = "***"
			}
			a.Audit(c.uname(), c.ip(), "settings.change", k, "ok", v)
		}
		c.done()
	})
	add("POST", "/alerts/test", Admin, "Settings", "Send a test notification through every configured channel.", func(c *Ctx) {
		a.Alert("INFO", "test", "test", "Test notification from HexArch.", "No action needed.", fmt.Sprintf("test.%d", time.Now().UnixNano()))
		c.done()
	})

	// ---- encryption
	add("GET", "/keys", Admin, "Encryption", "Key ring status (locked/unlocked, mode).", func(c *Ctx) { c.ok(a.KeyStatus()) })
	add("POST", "/keys/init", Admin, "Encryption", "Create the key ring. mode=passphrase or shamir (k of n shares, shown once).", func(c *Ctx) {
		var b struct {
			Mode       string `json:"mode"`
			Passphrase string `json:"passphrase"`
			K          int    `json:"k"`
			N          int    `json:"n"`
		}
		if !c.in(&b) {
			return
		}
		sh, err := a.InitKeyring(b.Mode, b.Passphrase, b.K, b.N, c.uname())
		if err != nil {
			c.bad(err)
			return
		}
		c.ok(map[string]any{"shares": sh})
	}, "", "{mode, passphrase, k, n}")
	add("POST", "/keys/unlock", Admin, "Encryption", "Unlock with the passphrase or shares.", func(c *Ctx) {
		var b struct {
			Secret []string `json:"secret"`
		}
		if !c.in(&b) {
			return
		}
		if err := a.UnlockKeys(b.Secret, c.uname()); err != nil {
			c.bad(err)
			return
		}
		c.done()
	}, "", "{secret: [passphrase] or [share, share, ...]}")
	add("GET", "/keys/overview", Admin, "Encryption", "Encryption page data: key ring status, whether all new files are encrypted, policies that encrypt, counts.", func(c *Ctx) { c.ok(a.EncryptionOverview()) })
	add("PUT", "/keys/default", Admin, "Encryption", "Encrypt all new files (on=true, needs an unlocked key ring) or only files matching a policy with Encrypt (on=false). Existing files are not changed.", func(c *Ctx) {
		var b struct {
			On bool `json:"on"`
		}
		if !c.in(&b) {
			return
		}
		if err := a.SetEncryptionDefault(b.On, c.uname()); err != nil {
			c.bad(err)
			return
		}
		c.done()
	}, "", "{on}")
	add("POST", "/keys/passphrase", Admin, "Encryption", "Change the passphrase (passphrase key ring). Needs the current one. Files are not re-encrypted.", func(c *Ctx) {
		var b struct {
			Current string `json:"current"`
			New     string `json:"new"`
		}
		if !c.in(&b) {
			return
		}
		if err := a.ChangePassphrase(b.Current, b.New, c.uname()); err != nil {
			c.bad(err)
			return
		}
		c.done()
	}, "", "{current, new}")
	add("GET", "/keys/backup", Admin, "Encryption", "Download the key ring file (the wrapped data key). Safe to store: it is useless without the passphrase or shares.", func(c *Ctx) {
		b, err := a.KeyringBackup(c.uname())
		if err != nil {
			c.bad(err)
			return
		}
		c.W.Header().Set("Content-Type", "application/json")
		c.W.Header().Set("Content-Disposition", `attachment; filename="hexarch-keyring.json"`)
		c.W.Write(b)
	})
	add("POST", "/keys/lock", Admin, "Encryption", "Lock the key ring (encrypted files become unreadable until unlock).", func(c *Ctx) { a.LockKeys(c.uname()); c.done() })
	add("GET", "/standalone", Admin, "Disks", "Last standalone readability result per disk (could this one disk be plugged into a Windows PC and give back everything of its set).", func(c *Ctx) { c.ok(a.LastStandalone()) })
	add("POST", "/standalone/check", Admin, "Disks", "Run the standalone readability check. Body {disk, deep}: one disk or all set disks; deep re-reads every file and checks its checksum. Also rewrites the Windows README and FILE-LIST.csv on the disk.", func(c *Ctx) {
		var b struct {
			Disk string `json:"disk"`
			Deep bool   `json:"deep"`
		}
		if !c.in(&b) {
			return
		}
		if b.Disk == "" {
			c.ok(a.StandaloneCheckAll(b.Deep, c.uname()))
			return
		}
		rep, err := a.StandaloneCheck(b.Disk, b.Deep)
		if err != nil {
			c.bad(err)
			return
		}
		a.WriteStandaloneArtifacts(b.Disk, rep)
		c.ok(rep)
	}, "", "{disk?, deep?}")
	add("GET", "/bitlocker/status", Admin, "Encryption", "BitLocker status per disk (Windows host: manage-bde). On other hosts it says what is not possible.", func(c *Ctx) { c.ok(a.BitLockerStatus()) })
	add("POST", "/bitlocker/{id}/enable", Admin, "Encryption", "Turn BitLocker on for a disk (Windows host). Needs an unlocked key ring and the confirmation text ENABLE <disk>. The recovery password is stored sealed.", func(c *Ctx) {
		var b core.BitLockerReq
		if !c.in(&b) {
			return
		}
		if err := a.BitLockerEnable(c.id(), b, c.uname()); err != nil {
			c.bad(err)
			return
		}
		c.done()
	}, "", "{confirm: \"ENABLE <disk>\"}")
	add("POST", "/bitlocker/{id}/lock", Admin, "Encryption", "Lock a disk (Windows host). Needs the confirmation text LOCK <disk>. A disk of a live set also needs ack_live_set and a stored recovery key.", func(c *Ctx) {
		var b core.BitLockerReq
		if !c.in(&b) {
			return
		}
		if err := a.BitLockerLock(c.id(), b, c.uname()); err != nil {
			c.bad(err)
			return
		}
		c.done()
	}, "", "{confirm: \"LOCK <disk>\", ack_live_set}")
	add("POST", "/bitlocker/{id}/unlock", Admin, "Encryption", "Unlock a disk with the stored recovery password (Windows host, key ring unlocked).", func(c *Ctx) {
		if err := a.BitLockerUnlock(c.id(), c.uname()); err != nil {
			c.bad(err)
			return
		}
		c.done()
	})
	add("POST", "/bitlocker/{id}/import-key", Admin, "Encryption", "Read the recovery password of an already protected volume and store it sealed (Windows host).", func(c *Ctx) {
		if err := a.BitLockerImportKey(c.id(), c.uname()); err != nil {
			c.bad(err)
			return
		}
		c.done()
	})
	add("PUT", "/keys/suite", Admin, "Encryption", "Choose the algorithm suite for new encrypted files: aes256gcm (default), xchacha20, hybrid-pqc (X25519 + ML-KEM-768 key wrapping, AES-256-GCM) or hybrid-pqc-xc. Needs an unlocked key ring.", func(c *Ctx) {
		var b struct {
			Suite string `json:"suite"`
		}
		if !c.in(&b) {
			return
		}
		if err := a.SetEncryptionSuite(b.Suite, c.uname()); err != nil {
			c.bad(err)
			return
		}
		c.done()
	}, "", "{suite}")
	add("GET", "/bitlocker", Admin, "Encryption", "Which disks have a stored BitLocker recovery key.", func(c *Ctx) { c.ok(a.BitLockerStored()) })
	add("PUT", "/bitlocker/{id}", Admin, "Encryption", "Store a BitLocker recovery key for a disk (encrypted at rest).", func(c *Ctx) {
		var b struct {
			Recovery string `json:"recovery"`
			Note     string `json:"note"`
		}
		if !c.in(&b) {
			return
		}
		if err := a.StoreBitLockerKey(c.id(), b.Recovery, b.Note, c.uname()); err != nil {
			c.bad(err)
			return
		}
		c.done()
	}, "", "{recovery, note}")
	add("POST", "/bitlocker/{id}/reveal", Admin, "Encryption", "Reveal a stored recovery key (audited).", func(c *Ctx) {
		k, err := a.RevealBitLockerKey(c.id(), c.uname())
		if err != nil {
			c.bad(err)
			return
		}
		c.ok(map[string]any{"recovery": k})
	})

	// ---- HA
	add("GET", "/ha", Any, "High availability", "Node mode, epoch, frozen state, foreign disks.", func(c *Ctx) { c.ok(a.HAStatus()) })
	add("GET", "/ha/vip", Any, "High availability", "Floating service address (VIP): configured, held by this node. The active node holds it, a standby releases it.", func(c *Ctx) { c.ok(a.VIPInfo()) })
	add("GET", "/ha/keepalived", Admin, "High availability", "Generate a keepalived config (VRRP) for the VIP, as an alternative to the built-in VIP manager. Query: priority, state=MASTER|BACKUP.", func(c *Ctx) {
		pr, _ := strconv.Atoi(c.R.URL.Query().Get("priority"))
		if pr <= 0 {
			pr = 100
		}
		c.W.Header().Set("Content-Type", "text/plain; charset=utf-8")
		io.WriteString(c.W, a.KeepalivedConf(pr, c.R.URL.Query().Get("state")))
	}, "priority,state")
	add("POST", "/ha/backup", Admin, "High availability", "Write a catalog snapshot to every disk now.", func(c *Ctx) {
		n, err := a.BackupCatalog(c.uname())
		if err != nil {
			c.bad(err)
			return
		}
		c.ok(map[string]any{"snapshot": n})
	})
	add("POST", "/ha/takeover", Admin, "High availability", "Adopt disks plugged in from another server. Needs {confirm:'SERVER-OFF'} unless a fence command is configured or the disks were released.", func(c *Ctx) {
		var b core.TakeoverReq
		if !c.in(&b) {
			return
		}
		r, err := a.Takeover(b, c.uname())
		if err != nil {
			jerr(c.W, 409, err.Error())
			return
		}
		c.ok(r)
	}, "", "{confirm}")
	add("POST", "/ha/release", Admin, "High availability", "Planned switchover: stop writing and mark the disks released so the other server can take them cleanly.", func(c *Ctx) {
		if err := a.Release(c.uname()); err != nil {
			c.bad(err)
			return
		}
		c.done()
	})
	add("POST", "/ha/switchover", Admin, "High availability", "One-click failback: release this node and ask the peer to take over. The peer must have rejoined (catalog replica in sync).", func(c *Ctx) {
		if err := a.Switchover(c.uname()); err != nil {
			jerr(c.W, 409, err.Error())
			return
		}
		c.done()
	})
	add("POST", "/ha/peer-release", Public, "High availability", "Peer-called release before an automatic failback (X-HexArch-Peer: peer_token). Not for direct use.", func(c *Ctx) {
		if a.Cfg.PeerToken == "" || subtle.ConstantTimeCompare([]byte(c.R.Header.Get("X-HexArch-Peer")), []byte(a.Cfg.PeerToken)) != 1 {
			jerr(c.W, 403, "bad peer token")
			return
		}
		if err := a.Release("peer"); err != nil {
			jerr(c.W, 409, err.Error())
			return
		}
		c.done()
	})
	add("GET", "/ha/replication", Admin, "High availability", "Catalog replication health: streaming peers (primary) or receiver state and replay lag (standby).", func(c *Ctx) { c.ok(a.ReplicationStatus()) })
	add("GET", "/ha/peer-status", Public, "High availability", "Node status for the paired peer (X-HexArch-Peer: peer_token). Powers the Add second node wizard. Not for direct use.", func(c *Ctx) {
		if a.Cfg.PeerToken == "" || subtle.ConstantTimeCompare([]byte(c.R.Header.Get("X-HexArch-Peer")), []byte(a.Cfg.PeerToken)) != 1 {
			jerr(c.W, 403, "bad peer token")
			return
		}
		c.ok(map[string]any{"version": s.Version, "peer_status": a.PeerStatus()})
	})
	add("POST", "/ha/pair-check", Admin, "High availability", "Add second node wizard: verify a peer by IP (reachability, version, role, replication direction). Body {peer:'ip'}.", func(c *Ctx) {
		var b struct {
			Peer string `json:"peer"`
		}
		if !c.in(&b) {
			return
		}
		if strings.TrimSpace(b.Peer) == "" {
			c.bad(errors.New("peer IP required"))
			return
		}
		c.ok(a.PairCheckPeer(strings.TrimSpace(b.Peer), s.Version))
	}, "", "{peer}")
	add("POST", "/ha/peer-takeover", Public, "High availability", "Peer-called takeover after a release (X-HexArch-Peer: peer_token). Not for direct use.", func(c *Ctx) {
		if a.Cfg.PeerToken == "" || subtle.ConstantTimeCompare([]byte(c.R.Header.Get("X-HexArch-Peer")), []byte(a.Cfg.PeerToken)) != 1 {
			jerr(c.W, 403, "bad peer token")
			return
		}
		r, err := a.PeerTakeover()
		if err != nil {
			jerr(c.W, 409, err.Error())
			return
		}
		c.ok(r)
	})
	add("POST", "/ha/rebuild-catalog", Admin, "High availability", "Rebuild the catalog from the manifests on the disks (disaster recovery).", func(c *Ctx) {
		r, err := a.RebuildCatalog(c.uname())
		if err != nil {
			c.bad(err)
			return
		}
		c.ok(r)
	})

	// ---- ingest
	add("GET", "/ingest", Admin, "Ingest", "Configured ingest endpoints and credentials (usernames only).", func(c *Ctx) {
		c.ok(map[string]any{"endpoints": a.Cfg.Ingest, "credentials": a.IngestCreds()})
	})
	add("POST", "/ingest/credentials", Admin, "Ingest", "Create or replace an SFTP ingest credential bound to a project.", func(c *Ctx) {
		var b struct {
			Endpoint string `json:"endpoint"`
			Username string `json:"username"`
			Password string `json:"password"`
			Project  string `json:"project"`
		}
		if !c.in(&b) {
			return
		}
		if err := a.SetIngestCred(b.Endpoint, b.Username, b.Password, b.Project); err != nil {
			c.bad(err)
			return
		}
		a.Audit(c.uname(), c.ip(), "ingest.cred", b.Username, "ok", b.Endpoint)
		c.done()
	}, "", "{endpoint, username, password, project}")
	add("DELETE", "/ingest/credentials", Admin, "Ingest", "Delete an ingest credential.", func(c *Ctx) {
		a.DB.Exec(`DELETE FROM ingest_creds WHERE endpoint=? AND user=?`, c.q("endpoint"), c.q("username"))
		c.done()
	}, "endpoint,username")
	return R
}
