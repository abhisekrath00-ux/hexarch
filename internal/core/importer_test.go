package core

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestImportTreeResumeAndDates(t *testing.T) {
	a := newTestApp(t, 3)
	d := a.ListDisks(false)
	a.CreateSet("P1", []string{d[0].DiskID, d[1].DiskID}, "", "admin")
	src := t.TempDir()
	mk := func(rel, body string, mt time.Time) {
		p := filepath.Join(src, filepath.FromSlash(rel))
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(body), 0o644)
		os.Chtimes(p, mt, mt)
	}
	old := time.Date(2019, 3, 14, 10, 0, 0, 0, time.UTC)
	mk("Trial-7/cam1/shot1.jpg", "aaa", old)
	mk("Trial-7/cam2/clip.mp4", "bbb", old)
	mk("loose.txt", "ccc", old)
	r, err := a.ImportTree(context.Background(), ImportReq{Source: src, Tags: []string{"legacy"}, KeepFolder: true})
	if err != nil || r.Files != 3 || r.Failed != 0 {
		t.Fatalf("%+v %v", r, err)
	}
	var rel string
	a.DB.QueryRow(`SELECT relpath FROM files WHERE name='shot1.jpg'`).Scan(&rel)
	if !strings.Contains(rel, "cam1") || !strings.HasPrefix(rel, "Trial-7/") {
		t.Fatalf("folder not kept: %s", rel)
	}
	var acq string
	a.DB.QueryRow(`SELECT acq_date FROM files WHERE name='loose.txt'`).Scan(&acq)
	if acq != "2019-03-14" {
		t.Fatalf("capture date not kept: %s", acq)
	}
	// resume: nothing is copied again; a new file is picked up
	mk("Trial-7/cam1/shot2.jpg", "ddd", old)
	r2, err := a.ImportTree(context.Background(), ImportReq{Source: src, Tags: []string{"legacy"}, KeepFolder: true})
	if err != nil || r2.Files != 1 || r2.Skipped != 3 {
		t.Fatalf("resume: %+v %v", r2, err)
	}
	// default (date template) puts files under Year/Month/Date
	a2, _ := a.ImportTree(context.Background(), ImportReq{Source: src, Project: "Old", Journal: filepath.Join(t.TempDir(), "j")})
	if a2.Files != 4 {
		t.Fatalf("%+v", a2)
	}
	a.DB.QueryRow(`SELECT relpath FROM files WHERE project='Old' AND name='shot1.jpg'`).Scan(&rel)
	if !strings.Contains(rel, "/2019/03/14/") {
		t.Fatalf("date folders: %s", rel)
	}
}
