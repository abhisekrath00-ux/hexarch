package core

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type IngestCred struct {
	Endpoint string `json:"endpoint"`
	Username string `json:"username"`
	Project  string `json:"project"`
}

func (a *App) IngestCreds() []IngestCred {
	out := []IngestCred{}
	rows, err := a.DB.Query(`SELECT endpoint,user,project FROM ingest_creds ORDER BY endpoint,user`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var c IngestCred
		rows.Scan(&c.Endpoint, &c.Username, &c.Project)
		out = append(out, c)
	}
	return out
}

func (a *App) SetIngestCred(endpoint, user, pw, project string) error {
	if endpoint == "" || user == "" || project == "" {
		return errors.New("endpoint, username and project are required")
	}
	if len(pw) < 8 {
		return errors.New("ingest password must be at least 8 characters")
	}
	_, err := a.DB.Exec(`INSERT OR REPLACE INTO ingest_creds(endpoint,user,pass_hash,project) VALUES(?,?,?,?)`, endpoint, user, hashPassword(pw), project)
	return err
}

// CheckIngestCred returns the project bound to the credential.
func (a *App) CheckIngestCred(endpoint, user, pw string) (string, bool) {
	var h, proj string
	if a.DB.QueryRow(`SELECT pass_hash,project FROM ingest_creds WHERE endpoint=? AND user=?`, endpoint, user).Scan(&h, &proj) != nil {
		checkPassword(hashPassword("x"), "y") // equalise timing
		return "", false
	}
	return proj, checkPassword(h, pw)
}

// IngestFile stores a finished file from an ingest endpoint, returning the record.
func (a *App) IngestFile(endpoint, project, sub, name, path, who string) (*FileRec, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, _ := f.Stat()
	return a.Put(PutReq{Project: project, Name: name, Folder: sub, Body: f, User: who, Source: endpoint, Endpoint: endpoint, Size: st.Size(), AcqTime: st.ModTime()})
}

// hotFolderLoop watches Cfg.HotFolder. Each first-level sub-folder is a
// project name; loose files go to the "Inbox" project. A file is taken when
// its size and mtime have not changed for two polls. Successes move to
// .done, failures to .failed (and raise an alert).
func (a *App) hotFolderLoop(ctx context.Context) {
	root := a.Cfg.HotFolder
	if root == "" {
		return
	}
	os.MkdirAll(root, 0o755)
	type sig struct {
		size int64
		mt   time.Time
	}
	seen := map[string]sig{}
	t := time.NewTicker(3 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if a.IsStandby() || a.Frozen() != "" {
			continue
		}
		filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			rel, _ := filepath.Rel(root, p)
			if d.IsDir() {
				if strings.HasPrefix(d.Name(), ".") && rel != "." {
					return filepath.SkipDir
				}
				return nil
			}
			if strings.HasPrefix(d.Name(), ".") || strings.HasSuffix(d.Name(), ".part") || strings.HasSuffix(d.Name(), ".tmp") {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return nil
			}
			cur := sig{info.Size(), info.ModTime()}
			if prev, ok := seen[p]; !ok || prev != cur {
				seen[p] = cur
				return nil
			}
			delete(seen, p)
			parts := strings.Split(filepath.ToSlash(rel), "/")
			project, sub := "Inbox", ""
			if len(parts) > 1 {
				project = parts[0]
				sub = strings.Join(parts[1:len(parts)-1], "/")
			}
			_, err = a.IngestFile("hotfolder", project, sub, d.Name(), p, "hotfolder")
			dest := ".done"
			if err != nil {
				dest = ".failed"
				a.Alert("WARNING", "ingest.failed", rel, fmt.Sprintf("Hot folder could not store %s: %v", rel, err), "Check the file and the message, fix it and drop it again from .failed.", "ingest.hot."+rel)
			}
			dd := filepath.Join(root, dest, time.Now().Format("2006-01-02"))
			os.MkdirAll(dd, 0o755)
			if os.Rename(p, filepath.Join(dd, d.Name())) != nil {
				// cross-device or collision: copy-less fallback by unique name
				os.Rename(p, filepath.Join(dd, fmt.Sprintf("%d-%s", time.Now().UnixNano(), d.Name())))
			}
			return nil
		})
	}
}
