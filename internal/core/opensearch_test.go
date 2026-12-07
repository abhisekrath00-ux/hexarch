package core

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeOS speaks just enough of the OpenSearch REST API to test the integration:
// it is NOT OpenSearch. A real OpenSearch container is untested in the build environment.
type fakeOS struct {
	mu      sync.Mutex
	up      bool
	docs    map[string]map[string]any
	queries []map[string]any
}

func (f *fakeOS) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.up {
		http.Error(w, "down", 503)
		return
	}
	b, _ := io.ReadAll(r.Body)
	switch {
	case r.URL.Path == "/_cluster/health":
		io.WriteString(w, `{"status":"green"}`)
	case r.Method == "HEAD":
		w.WriteHeader(404)
	case r.Method == "PUT":
		io.WriteString(w, `{"acknowledged":true}`)
	case r.URL.Path == "/_bulk":
		lines := strings.Split(strings.TrimSpace(string(b)), "\n")
		for i := 0; i+1 < len(lines); i += 2 {
			var meta map[string]map[string]string
			var doc map[string]any
			json.Unmarshal([]byte(lines[i]), &meta)
			json.Unmarshal([]byte(lines[i+1]), &doc)
			f.docs[meta["index"]["_id"]] = doc
		}
		io.WriteString(w, `{"errors":false}`)
	case strings.HasSuffix(r.URL.Path, "/_delete_by_query"):
		f.docs = map[string]map[string]any{}
		io.WriteString(w, `{}`)
	case strings.HasSuffix(r.URL.Path, "/_search"):
		var q map[string]any
		json.Unmarshal(b, &q)
		f.queries = append(f.queries, q)
		s := string(b)
		hits := []any{}
		for id, d := range f.docs {
			if strings.Contains(strings.ToLower(d["content"].(string)), "zebra") && strings.Contains(s, "zebra") {
				hits = append(hits, map[string]any{"_id": id, "highlight": map[string]any{"content": []string{"a <mark>zebra</mark> crossing"}}})
			}
		}
		json.NewEncoder(w).Encode(map[string]any{"hits": map[string]any{"total": map[string]any{"value": len(hits)}, "hits": hits},
			"aggregations": map[string]any{"doctype": map[string]any{"buckets": []any{map[string]any{"key": "Document", "doc_count": len(hits)}}}}})
	default:
		w.WriteHeader(404)
	}
}

func TestOpenSearchIntegrationAndFallback(t *testing.T) {
	a := newTestApp(t, 4)
	d := a.ListDisks(false)
	if _, err := a.CreateSet("P1", []string{d[0].DiskID, d[1].DiskID}, "", "admin"); err != nil {
		t.Fatal(err)
	}
	fk := &fakeOS{up: true, docs: map[string]map[string]any{}}
	srv := httptest.NewServer(fk)
	defer srv.Close()
	a.DB.SetSetting("opensearch_url", srv.URL)
	admin := &User{ID: 1, Name: "admin", Role: "admin"}

	// a docx whose text lives only in the file body, not in the name
	var zb bytes.Buffer
	zw := zip.NewWriter(&zb)
	w, _ := zw.Create("word/document.xml")
	w.Write([]byte(`<w:document><w:p><w:t>The quick zebra jumps</w:t></w:p></w:document>`))
	zw.Close()
	f := putStr(t, a, "P", "report.docx", zb.String())
	var got bool
	for i := 0; i < 50 && !got; i++ {
		time.Sleep(100 * time.Millisecond)
		fk.mu.Lock()
		d, ok := fk.docs[f.ID]
		got = ok && strings.Contains(d["content"].(string), "zebra")
		fk.mu.Unlock()
	}
	if !got {
		t.Fatal("document text was not extracted and indexed")
	}
	r, err := a.Search(admin, SearchQuery{Q: "zebra", Fuzzy: true, Limit: 10})
	if err != nil || r.Engine != "opensearch" || len(r.Files) != 1 || r.Files[0].ID != f.ID || len(r.Highlights[f.ID]) == 0 || r.Facets["doctype"]["Document"] != 1 {
		t.Fatalf("opensearch search: %+v %v", r, err)
	}
	// a user without access to the project sees nothing even if the engine returns the id
	nobody := &User{ID: 99, Name: "nobody", Role: "standard"}
	if r, _ := a.Search(nobody, SearchQuery{Q: "zebra", Limit: 10}); len(r.Files) != 0 {
		t.Fatalf("access filter leaked: %+v", r.Files)
	}
	// engine goes down: search keeps working through the built-in engine
	fk.mu.Lock()
	fk.up = false
	fk.mu.Unlock()
	a.os.mu.Lock()
	a.os.checked = time.Time{}
	a.os.mu.Unlock()
	r, err = a.Search(admin, SearchQuery{Q: "report", Limit: 10})
	if err != nil || r.Engine != "builtin" || len(r.Files) != 1 {
		t.Fatalf("fallback: %+v %v", r, err)
	}
	if st := a.SearchStatus(); st["active"] != "builtin" || st["opensearch_healthy"] != false {
		t.Fatalf("status %v", st)
	}
	if err := a.Reindex(); err == nil {
		t.Fatal("reindex should refuse while down")
	}
	// back up: reindex rebuilds from the catalog
	fk.mu.Lock()
	fk.up = true
	fk.docs = map[string]map[string]any{}
	fk.mu.Unlock()
	a.os.mu.Lock()
	a.os.checked = time.Time{}
	a.os.mu.Unlock()
	if err := a.Reindex(); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 50; i++ {
		time.Sleep(100 * time.Millisecond)
		if s := a.SearchStatus()["reindex"].(map[string]any); s["running"] == false {
			break
		}
	}
	fk.mu.Lock()
	n := len(fk.docs)
	fk.mu.Unlock()
	if n != 1 {
		t.Fatalf("reindex produced %d docs", n)
	}
	// operator forces the built-in engine
	a.DB.SetSetting("search_engine", "postgres")
	if a.SearchEngineName() != "builtin" {
		t.Fatal("forced builtin ignored")
	}
}

func TestExtractText(t *testing.T) {
	if got := ExtractText("html", []byte("<p>Hello <b>world</b></p>")); got != "Hello world" {
		t.Fatalf("%q", got)
	}
	if ExtractText("docx", []byte("not a zip")) != "" {
		t.Fatal("garbage must give empty text")
	}
}
