package core

import (
	"bufio"
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// ImportReq describes a bulk import of an existing archive (for example the old 10 TB
// of data on loose drives) into HexArch.
type ImportReq struct {
	Source     string   // folder to import (read only, never changed)
	Project    string   // target project; empty = first-level sub-folders of Source are projects, loose files go to "Inbox"
	Journal    string   // resume journal file; default <data>/import-<name>.journal
	Tags       []string // tags added to every file
	KeepFolder bool     // keep the source sub-folders under the project instead of the date template
	Device     string   // acquisition device recorded on every file
	DryRun     bool
	User       string
	Progress   func(done, failed, skipped int64, bytes int64, current string)
}

type ImportResult struct {
	Files, Failed, Skipped, Bytes int64
	Journal                       string
	Errors                        []string
}

// ImportTree copies every file of a source tree into the archive. Files keep their
// modification time as the acquisition date (so the Year/Month/Date folders follow the
// real capture date). It is resumable: finished files are written to a journal and
// skipped on the next run. Failed files are listed and retried on the next run.
func (a *App) ImportTree(ctx context.Context, r ImportReq) (*ImportResult, error) {
	st, err := os.Stat(r.Source)
	if err != nil || !st.IsDir() {
		return nil, fmt.Errorf("source %q is not a folder", r.Source)
	}
	if r.User == "" {
		r.User = "import"
	}
	if r.Journal == "" {
		r.Journal = filepath.Join(a.Cfg.DataDir, "import-"+SafeName(filepath.Base(r.Source))+".journal")
	}
	done := map[string]bool{}
	if f, err := os.Open(r.Journal); err == nil {
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 1<<20), 1<<20)
		for sc.Scan() {
			done[sc.Text()] = true
		}
		f.Close()
	}
	var jf *os.File
	if !r.DryRun {
		jf, err = os.OpenFile(r.Journal, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			return nil, err
		}
		defer jf.Close()
	}
	res := &ImportResult{Journal: r.Journal}
	var paths []string
	filepath.WalkDir(r.Source, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			paths = append(paths, p)
		}
		return nil
	})
	sort.Strings(paths)
	for _, p := range paths {
		if ctx.Err() != nil {
			return res, ctx.Err()
		}
		rel, _ := filepath.Rel(r.Source, p)
		rel = filepath.ToSlash(rel)
		info, err := os.Stat(p)
		if err != nil {
			res.Failed++
			res.Errors = append(res.Errors, rel+": "+err.Error())
			continue
		}
		key := fmt.Sprintf("%s\t%d\t%d", rel, info.Size(), info.ModTime().Unix())
		if done[key] {
			res.Skipped++
			continue
		}
		project, folder, name := r.Project, "", filepath.Base(p)
		parts := strings.Split(rel, "/")
		if project == "" {
			if len(parts) > 1 {
				project, parts = parts[0], parts[1:]
			} else {
				project = "Inbox"
			}
		}
		if r.KeepFolder && len(parts) > 1 {
			folder = strings.Join(parts[:len(parts)-1], "/")
		}
		if r.DryRun {
			res.Files++
			res.Bytes += info.Size()
			continue
		}
		f, err := os.Open(p)
		if err != nil {
			res.Failed++
			res.Errors = append(res.Errors, rel+": "+err.Error())
			continue
		}
		_, err = a.Put(PutReq{Project: project, Name: name, Folder: folder, Body: f, User: r.User, Source: "import", Size: info.Size(), AcqTime: info.ModTime(), Tags: r.Tags, Device: r.Device})
		f.Close()
		if err != nil {
			res.Failed++
			res.Errors = append(res.Errors, rel+": "+err.Error())
			if strings.Contains(err.Error(), "not enough space") {
				return res, err // nothing more will fit: stop, the journal lets you resume after adding disks
			}
		} else {
			res.Files++
			res.Bytes += info.Size()
			fmt.Fprintln(jf, key)
		}
		if r.Progress != nil {
			r.Progress(res.Files, res.Failed, res.Skipped, res.Bytes, rel)
		}
	}
	return res, nil
}
