package core

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

// OpenSearch (Apache 2.0) is an optional search engine. When it is configured and healthy, text
// searches use it (ranking, fuzzy matching, highlighting, facets, content of office documents and
// PDFs). When it is down, every search silently falls back to the built-in PostgreSQL/SQLite engine,
// so the archive stays searchable. The catalog in the database stays the source of truth: hits are
// only ids, and the file records are always read from the catalog with access rules applied.

const osIndex = "hexarch-files"

type osState struct {
	mu      sync.Mutex
	healthy bool
	checked time.Time
	lastErr string
	queue   chan osJob
	started bool
	indexed atomic.Int64
	failed  atomic.Int64
	reindex struct {
		running           bool
		done, total       int
		started, finished int64
		err               string
	}
	mapped bool
}

type osJob struct {
	f       *FileRec
	content string
}

func (a *App) osURL() string {
	u := a.DB.Setting("opensearch_url")
	if u == "" {
		u = os.Getenv("HEXARCH_OPENSEARCH_URL")
	}
	return strings.TrimRight(u, "/")
}

// SearchEngineName reports which engine a text search would use right now.
func (a *App) SearchEngineName() string {
	if a.DB.Setting("search_engine") == "postgres" || a.osURL() == "" {
		return "builtin"
	}
	if a.osHealthy() {
		return "opensearch"
	}
	return "builtin"
}

func (a *App) osDo(method, path string, body any, timeout time.Duration) (map[string]any, int, error) {
	var rd io.Reader
	if body != nil {
		if s, ok := body.(string); ok {
			rd = strings.NewReader(s)
		} else {
			b, _ := json.Marshal(body)
			rd = bytes.NewReader(b)
		}
	}
	req, err := http.NewRequest(method, a.osURL()+path, rd)
	if err != nil {
		return nil, 0, err
	}
	if body != nil {
		ct := "application/json"
		if strings.HasPrefix(path, "/_bulk") {
			ct = "application/x-ndjson"
		}
		req.Header.Set("Content-Type", ct)
	}
	if u := a.DB.Setting("opensearch_user"); u != "" {
		req.SetBasicAuth(u, a.DB.Setting("opensearch_password"))
	}
	resp, err := (&http.Client{Timeout: timeout}).Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	var out map[string]any
	json.Unmarshal(b, &out)
	if resp.StatusCode >= 300 {
		return out, resp.StatusCode, fmt.Errorf("opensearch HTTP %d: %.200s", resp.StatusCode, b)
	}
	return out, resp.StatusCode, nil
}

func (a *App) osHealthy() bool {
	s := &a.os
	s.mu.Lock()
	defer s.mu.Unlock()
	if time.Since(s.checked) < 10*time.Second {
		return s.healthy
	}
	s.checked = time.Now()
	h, _, err := a.osDo("GET", "/_cluster/health", nil, 2*time.Second)
	was := s.healthy
	s.healthy = err == nil && h != nil && h["status"] != "red"
	if err != nil {
		s.lastErr = err.Error()
	} else if !s.healthy {
		s.lastErr = "cluster status red"
	} else {
		s.lastErr = ""
	}
	if s.healthy && !s.mapped {
		if e := a.osEnsureIndexLocked(); e != nil {
			s.healthy, s.lastErr = false, e.Error()
		}
	}
	if was && !s.healthy {
		go a.Alert("WARNING", "search.opensearch_down", "OpenSearch", "OpenSearch is not answering ("+s.lastErr+"). Searches use the built-in engine until it returns.", "Check the opensearch container (docker compose ps, logs). After it is back, run Reindex on the Logs and metrics page.", "search.opensearch_down")
	}
	if !was && s.healthy {
		go a.ClearAlert("search.opensearch_down")
	}
	return s.healthy
}

func (a *App) osEnsureIndexLocked() error {
	_, code, err := a.osDo("HEAD", "/"+osIndex, nil, 3*time.Second)
	if err == nil && code == 200 {
		a.os.mapped = true
		return nil
	}
	mapping := map[string]any{
		"settings": map[string]any{"number_of_shards": 1, "number_of_replicas": 0,
			"analysis": map[string]any{"analyzer": map[string]any{"names": map[string]any{"type": "custom", "tokenizer": "names_tok", "filter": []string{"lowercase"}}},
				"tokenizer": map[string]any{"names_tok": map[string]any{"type": "pattern", "pattern": "[^A-Za-z0-9]+"}}}},
		"mappings": map[string]any{"properties": map[string]any{
			"rid": map[string]any{"type": "long"}, "name": map[string]any{"type": "text", "analyzer": "names", "fields": map[string]any{"raw": map[string]any{"type": "keyword", "normalizer": nil}}},
			"orig_name": map[string]any{"type": "text", "analyzer": "names"}, "description": map[string]any{"type": "text"}, "content": map[string]any{"type": "text"},
			"tags": map[string]any{"type": "keyword"}, "project": map[string]any{"type": "keyword"}, "doctype": map[string]any{"type": "keyword"},
			"ext": map[string]any{"type": "keyword"}, "device": map[string]any{"type": "keyword"}, "point": map[string]any{"type": "keyword"},
			"event_no": map[string]any{"type": "keyword"}, "uploaded_by": map[string]any{"type": "keyword"}, "set_id": map[string]any{"type": "keyword"},
			"acq_date": map[string]any{"type": "keyword"}, "upload_ts": map[string]any{"type": "long"}, "size": map[string]any{"type": "long"},
			"deleted": map[string]any{"type": "boolean"}, "is_current": map[string]any{"type": "boolean"}, "dup": map[string]any{"type": "boolean"},
		}},
	}
	// "normalizer": nil is not valid: drop it
	mapping["mappings"].(map[string]any)["properties"].(map[string]any)["name"] = map[string]any{"type": "text", "analyzer": "names"}
	if _, _, err := a.osDo("PUT", "/"+osIndex, mapping, 10*time.Second); err != nil {
		return err
	}
	a.os.mapped = true
	return nil
}

func osDoc(f *FileRec, rid int64, content string) map[string]any {
	return map[string]any{"rid": rid, "name": f.Name, "orig_name": f.OrigName, "description": f.Description, "content": content, "tags": f.Tags,
		"project": f.Project, "doctype": f.DocType, "ext": f.Ext, "device": f.Device, "point": f.Point, "event_no": f.EventNo, "uploaded_by": f.UploadedBy,
		"set_id": f.SetID, "acq_date": f.AcqDate, "upload_ts": f.UploadTS, "size": f.PlainSize, "deleted": f.Deleted, "is_current": f.Current, "dup": f.DupOf != ""}
}

// osQueue hands a file to the background indexer. It never blocks or fails the caller.
func (a *App) osQueue(f *FileRec, content string) {
	if a.osURL() == "" || a.DB.Setting("search_engine") == "postgres" {
		return
	}
	s := &a.os
	s.mu.Lock()
	if !s.started {
		s.started = true
		s.queue = make(chan osJob, 4096)
		go a.osWorker()
	}
	q := s.queue
	s.mu.Unlock()
	cp := *f
	select {
	case q <- osJob{&cp, content}:
	default:
		s.failed.Add(1) // queue full: a reindex will pick it up
	}
}

func (a *App) osWorker() {
	for {
		var batch []osJob
		j := <-a.os.queue
		batch = append(batch, j)
		deadline := time.After(300 * time.Millisecond)
	collect:
		for len(batch) < 100 {
			select {
			case j := <-a.os.queue:
				batch = append(batch, j)
			case <-deadline:
				break collect
			}
		}
		if !a.osHealthy() {
			a.os.failed.Add(int64(len(batch)))
			continue
		}
		if err := a.osBulk(batch); err != nil {
			a.os.failed.Add(int64(len(batch)))
			a.os.mu.Lock()
			a.os.lastErr = err.Error()
			a.os.mu.Unlock()
		}
	}
}

func (a *App) osBulk(batch []osJob) error {
	var b bytes.Buffer
	for _, j := range batch {
		var rid int64
		a.DB.QueryRow(`SELECT rid FROM files WHERE id=?`, j.f.ID).Scan(&rid)
		content := j.content
		if content == "" {
			content = a.extractContent(j.f)
		}
		meta, _ := json.Marshal(map[string]any{"index": map[string]any{"_index": osIndex, "_id": j.f.ID}})
		doc, _ := json.Marshal(osDoc(j.f, rid, content))
		b.Write(meta)
		b.WriteByte('\n')
		b.Write(doc)
		b.WriteByte('\n')
	}
	res, _, err := a.osDo("POST", "/_bulk", b.String(), 60*time.Second)
	if err != nil {
		return err
	}
	if res != nil && res["errors"] == true {
		a.os.failed.Add(1)
		return errors.New("some documents were rejected by OpenSearch")
	}
	a.os.indexed.Add(int64(len(batch)))
	return nil
}

var xmlTag = regexp.MustCompile(`<[^>]+>`)

// extractContent returns searchable text for common formats. Best effort, bounded.
func (a *App) extractContent(f *FileRec) string {
	if f.Deleted || f.PlainSize > 64<<20 || f.PlainSize == 0 {
		return ""
	}
	switch f.Ext {
	case "docx", "xlsx", "pptx", "odt", "ods", "odp", "pdf", "txt", "md", "csv", "log", "json", "xml", "yaml", "yml", "html", "htm", "rtf":
	default:
		return ""
	}
	h, err := a.OpenFile(f.ID)
	if err != nil {
		return ""
	}
	defer h.Close()
	data, err := io.ReadAll(io.LimitReader(h, 64<<20))
	if err != nil {
		return ""
	}
	return ExtractText(f.Ext, data)
}

// ExtractText pulls text out of file bytes. Office/OpenDocument files use the standard library;
// PDF uses pdftotext when the host has it (the container image includes poppler-utils).
func ExtractText(ext string, data []byte) string {
	const max = 1 << 20
	var out string
	switch ext {
	case "docx", "xlsx", "pptx", "odt", "ods", "odp":
		zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return ""
		}
		var sb strings.Builder
		for _, zf := range zr.File {
			n := zf.Name
			if !(strings.HasSuffix(n, ".xml") && (strings.HasPrefix(n, "word/") || strings.HasPrefix(n, "xl/sharedStrings") || strings.HasPrefix(n, "ppt/slides/") || n == "content.xml")) {
				continue
			}
			rc, err := zf.Open()
			if err != nil {
				continue
			}
			b, _ := io.ReadAll(io.LimitReader(rc, 16<<20))
			rc.Close()
			sb.WriteString(xmlTag.ReplaceAllString(strings.NewReplacer("</w:p>", "\n", "</text:p>", "\n", "</si>", "\n").Replace(string(b)), " "))
			sb.WriteByte('\n')
			if sb.Len() > max {
				break
			}
		}
		out = sb.String()
	case "pdf":
		path, err := exec.LookPath("pdftotext")
		if err != nil {
			return ""
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		c := exec.CommandContext(ctx, path, "-q", "-", "-")
		c.Stdin = bytes.NewReader(data)
		b, err := c.Output()
		if err != nil {
			return ""
		}
		out = string(b)
	default:
		out = string(data)
		if ext == "html" || ext == "htm" || ext == "xml" {
			out = xmlTag.ReplaceAllString(out, " ")
		}
	}
	if !utf8.ValidString(out) {
		out = strings.ToValidUTF8(out, " ")
	}
	out = strings.Join(strings.Fields(out), " ")
	if len(out) > max {
		out = out[:max]
	}
	return out
}

type SearchHit struct {
	Highlights map[string][]string `json:"highlights,omitempty"`
}

// searchOS runs the query on OpenSearch and loads the matching records from the catalog.
func (a *App) searchOS(u *User, q SearchQuery) (*SearchResult, error) {
	filter := []any{}
	term := func(field, v string) {
		if v != "" {
			filter = append(filter, map[string]any{"term": map[string]any{field: v}})
		}
	}
	filter = append(filter, map[string]any{"term": map[string]any{"deleted": q.Trash}})
	if !q.AllVersions {
		filter = append(filter, map[string]any{"term": map[string]any{"is_current": true}})
	}
	if !a.Has(u, "files.read_all") && !a.Has(u, "files.write_all") {
		projs := []string{u.Name}
		for _, g := range a.Grants(u.ID) {
			projs = append(projs, g.Project)
		}
		filter = append(filter, map[string]any{"terms": map[string]any{"project": projs}})
	}
	if len(u.TokenProjects) > 0 {
		filter = append(filter, map[string]any{"terms": map[string]any{"project": u.TokenProjects}})
	}
	term("project", q.Project)
	term("doctype", q.DocType)
	term("ext", strings.ToLower(q.Ext))
	term("tags", q.Tag)
	term("device", q.Device)
	term("point", q.Point)
	term("event_no", q.Event)
	term("uploaded_by", q.User)
	term("set_id", q.SetID)
	if q.Dup {
		filter = append(filter, map[string]any{"term": map[string]any{"dup": true}})
	}
	rng := func(field string, gte, lte any) {
		r := map[string]any{}
		if gte != nil {
			r["gte"] = gte
		}
		if lte != nil {
			r["lte"] = lte
		}
		filter = append(filter, map[string]any{"range": map[string]any{field: r}})
	}
	if q.From != "" || q.To != "" {
		var f, t any
		if q.From != "" {
			f = q.From
		}
		if q.To != "" {
			t = q.To
		}
		rng("acq_date", f, t)
	}
	if q.MinSize > 0 {
		rng("size", q.MinSize, nil)
	}
	if q.MaxSize > 0 {
		rng("size", nil, q.MaxSize)
	}
	must := []any{}
	if q.Q != "" {
		fz := "0"
		if q.Fuzzy {
			fz = "AUTO"
		}
		must = append(must, map[string]any{"bool": map[string]any{"should": []any{
			map[string]any{"multi_match": map[string]any{"query": q.Q, "fields": []string{"name^4", "orig_name^3", "tags^3", "description^2", "project", "device", "content"}, "fuzziness": fz, "operator": "and"}},
			map[string]any{"query_string": map[string]any{"query": osEscapeWildcard(q.Q), "fields": []string{"name^4", "orig_name^2", "content"}, "analyze_wildcard": true}},
		}, "minimum_should_match": 1}})
	}
	if q.Name != "" {
		must = append(must, map[string]any{"wildcard": map[string]any{"name": map[string]any{"value": "*" + strings.ToLower(q.Name) + "*"}}})
	}
	sort := []any{"_score", map[string]any{"upload_ts": "desc"}}
	switch q.Sort {
	case "name":
		sort = []any{map[string]any{"name": "asc"}}
	case "size":
		sort = []any{map[string]any{"size": "desc"}}
	case "date":
		sort = []any{map[string]any{"acq_date": "desc"}, map[string]any{"upload_ts": "desc"}}
	case "oldest":
		sort = []any{map[string]any{"upload_ts": "asc"}}
	}
	body := map[string]any{
		"from": q.Offset, "size": q.Limit, "track_total_hits": true, "_source": false,
		"query": map[string]any{"bool": map[string]any{"filter": filter, "must": must}},
		"sort":  sort,
		"highlight": map[string]any{"pre_tags": []string{"<mark>"}, "post_tags": []string{"</mark>"}, "fragment_size": 140, "number_of_fragments": 2,
			"fields": map[string]any{"content": map[string]any{}, "name": map[string]any{"number_of_fragments": 0}, "description": map[string]any{}}},
		"aggs": map[string]any{
			"doctype": map[string]any{"terms": map[string]any{"field": "doctype", "size": 12}},
			"project": map[string]any{"terms": map[string]any{"field": "project", "size": 12}},
			"device":  map[string]any{"terms": map[string]any{"field": "device", "size": 12}},
			"ext":     map[string]any{"terms": map[string]any{"field": "ext", "size": 12}},
		},
	}
	if len(must) == 0 {
		delete(body["query"].(map[string]any)["bool"].(map[string]any), "must")
	}
	res, _, err := a.osDo("POST", "/"+osIndex+"/_search", body, 8*time.Second)
	if err != nil {
		return nil, err
	}
	out := &SearchResult{Facets: map[string]map[string]int{}, Engine: "opensearch", Highlights: map[string][]string{}}
	hits, _ := res["hits"].(map[string]any)
	if t, ok := hits["total"].(map[string]any); ok {
		if v, ok := t["value"].(float64); ok {
			out.Total = int(v)
		}
	}
	list, _ := hits["hits"].([]any)
	for _, h := range list {
		hm, _ := h.(map[string]any)
		id, _ := hm["_id"].(string)
		f, err := a.GetFile(id)
		if err != nil || !a.CanRead(u, f.Project) {
			continue
		}
		out.Files = append(out.Files, f)
		if hl, ok := hm["highlight"].(map[string]any); ok {
			for _, frs := range hl {
				for _, fr := range frs.([]any) {
					out.Highlights[id] = append(out.Highlights[id], fmt.Sprint(fr))
				}
			}
		}
	}
	if ag, ok := res["aggregations"].(map[string]any); ok {
		for name, v := range ag {
			m := map[string]int{}
			if bk, ok := v.(map[string]any)["buckets"].([]any); ok {
				for _, b := range bk {
					bm := b.(map[string]any)
					if k := fmt.Sprint(bm["key"]); k != "" {
						m[k] = int(bm["doc_count"].(float64))
					}
				}
			}
			out.Facets[name] = m
		}
	}
	return out, nil
}

func osEscapeWildcard(q string) string {
	r := strings.NewReplacer(`\`, `\\`, `/`, `\/`, `:`, `\:`, `(`, `\(`, `)`, `\)`, `[`, `\[`, `]`, `\]`, `{`, `\{`, `}`, `\}`, `^`, `\^`, `"`, `\"`, `!`, `\!`, `~`, `\~`)
	return r.Replace(q)
}

// SearchStatus is what the UI and /search/engine show.
func (a *App) SearchStatus() map[string]any {
	s := &a.os
	healthy := false
	if a.osURL() != "" {
		healthy = a.osHealthy()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	st := map[string]any{
		"mode": a.DB.Setting("search_engine"), "active": "builtin", "opensearch_configured": a.osURL() != "", "opensearch_healthy": healthy,
		"indexed_since_start": s.indexed.Load(), "failed_since_start": s.failed.Load(), "last_error": s.lastErr,
		"reindex": map[string]any{"running": s.reindex.running, "done": s.reindex.done, "total": s.reindex.total, "started": s.reindex.started, "finished": s.reindex.finished, "error": s.reindex.err},
	}
	if healthy && a.DB.Setting("search_engine") != "postgres" {
		st["active"] = "opensearch"
	}
	return st
}

// Reindex rebuilds the OpenSearch index from the catalog in the background.
func (a *App) Reindex() error {
	if a.osURL() == "" {
		return errors.New("OpenSearch is not configured (set opensearch_url or HEXARCH_OPENSEARCH_URL)")
	}
	if !a.osHealthy() {
		return errors.New("OpenSearch is not reachable")
	}
	s := &a.os
	s.mu.Lock()
	if s.reindex.running {
		s.mu.Unlock()
		return errors.New("a reindex is already running")
	}
	s.reindex.running, s.reindex.done, s.reindex.err, s.reindex.started, s.reindex.finished = true, 0, "", now(), 0
	s.mu.Unlock()
	go func() {
		var err error
		defer func() {
			s.mu.Lock()
			s.reindex.running, s.reindex.finished = false, now()
			if err != nil {
				s.reindex.err = err.Error()
			}
			s.mu.Unlock()
		}()
		var total int
		a.DB.QueryRow(`SELECT count(*) FROM files`).Scan(&total)
		s.mu.Lock()
		s.reindex.total = total
		s.mu.Unlock()
		a.osDo("POST", "/"+osIndex+"/_delete_by_query?conflicts=proceed", map[string]any{"query": map[string]any{"match_all": map[string]any{}}}, 60*time.Second)
		var last int64
		for {
			rows, e := a.DB.Query(`SELECT rid,`+fileCols+` FROM files WHERE rid>? ORDER BY rid LIMIT 100`, last)
			if e != nil {
				err = e
				return
			}
			var batch []osJob
			for rows.Next() {
				var rid int64
				f, e := scanFileRid(rows, &rid)
				if e == nil {
					batch = append(batch, osJob{f, ""})
					last = rid
				}
			}
			rows.Close()
			if len(batch) == 0 {
				return
			}
			if e := a.osBulk(batch); e != nil {
				err = e
				return
			}
			s.mu.Lock()
			s.reindex.done += len(batch)
			s.mu.Unlock()
		}
	}()
	return nil
}

type ridScanner struct {
	sc  interface{ Scan(...any) error }
	rid *int64
}

func (r ridScanner) Scan(dst ...any) error {
	return r.sc.Scan(append([]any{r.rid}, dst...)...)
}

func scanFileRid(sc interface{ Scan(...any) error }, rid *int64) (*FileRec, error) {
	return scanFile(ridScanner{sc, rid})
}
