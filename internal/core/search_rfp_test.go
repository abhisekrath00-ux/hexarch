package core

import (
	"strings"
	"testing"
	"time"
)

// RFP 6.6.6: search by metadata, keyword, file type and date range, plus fuzzy matching.
func TestBuiltinSearchKeywordTypeDateFuzzy(t *testing.T) {
	a := newTestApp(t, 3)
	d := a.ListDisks(false)
	a.CreateSet("P1", []string{d[0].DiskID, d[1].DiskID}, "", "admin")
	admin := &User{ID: 1, Name: "admin", Role: "admin"}
	put := func(name, body string, day int, tags ...string) *FileRec {
		f, err := a.Put(PutReq{Project: "Range", Name: name, Body: strings.NewReader(body), User: "admin", Size: -1, AcqTime: time.Date(2025, 5, day, 9, 0, 0, 0, time.UTC), Tags: tags, Device: "CAM-" + name[:1]})
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	put("trajectory-alpha.csv", "x,y\n1,2\n", 3, "firing")
	put("trajectory-bravo.csv", "x,y\n3,4\n", 20, "firing")
	put("observation.log", "ok", 21)
	r, err := a.Search(admin, SearchQuery{Q: "trajectory", Limit: 20})
	if err != nil || len(r.Files) != 2 {
		t.Fatalf("keyword: %+v %v", r, err)
	}
	r, _ = a.Search(admin, SearchQuery{Q: "trajectory", From: "2025-05-10", To: "2025-05-31", Limit: 20})
	if len(r.Files) != 1 || r.Files[0].Name != "trajectory-bravo.csv" {
		t.Fatalf("date range: %+v", r.Files)
	}
	r, _ = a.Search(admin, SearchQuery{Tag: "firing", Limit: 20})
	if len(r.Files) != 2 {
		t.Fatalf("tag: %d", len(r.Files))
	}
	r, _ = a.Search(admin, SearchQuery{Q: "trajectry", Fuzzy: true, Limit: 20}) // typo
	if len(r.Files) < 2 {
		t.Fatalf("fuzzy typo found %d files", len(r.Files))
	}
}
