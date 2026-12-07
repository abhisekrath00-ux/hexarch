package core

import (
	"fmt"
	"os"
	"sort"
	"sync"
	"testing"
	"time"
)

// TestLoad measures catalog speed with many files and many concurrent users.
// Run with HEXARCH_LOAD=20000 (rows). Add HEXARCH_TEST_PG to measure PostgreSQL.
func TestLoad(t *testing.T) {
	var n int
	fmt.Sscan(os.Getenv("HEXARCH_LOAD"), &n)
	if n == 0 {
		t.Skip("set HEXARCH_LOAD=<rows> to run")
	}
	a := newTestApp(t, 3)
	d := a.ListDisks(false)
	s, _ := a.CreateSet("P1", []string{d[0].DiskID, d[1].DiskID}, "", "admin")
	t0 := time.Now()
	for i := 0; i < n; {
		tx, _ := a.DB.Begin()
		for j := 0; j < 500 && i < n; j, i = j+1, i+1 {
			proj := fmt.Sprintf("Proj%02d", i%20)
			name := fmt.Sprintf("sensor-%05d-run%d.csv", i, i%7)
			tx.Exec(`INSERT INTO files(id,logical,set_id,relpath,name,orig_name,project,doctype,ext,size,plain_size,sha256,plain_sha256,acq_date,upload_ts,uploaded_by,tags,seq,source)
				VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, fmt.Sprint("f", i), proj+"/"+name, s.SetID, proj+"/"+name, name, name, proj, []string{"Data", "Images", "Reports"}[i%3], "csv", 1000+i, 1000+i,
				fmt.Sprintf("%064d", i), fmt.Sprintf("%064d", i), fmt.Sprintf("2026-%02d-%02d", 1+i%12, 1+i%28), time.Now().Unix()-int64(i*60), "admin", "", i)
			tx.Exec(`INSERT INTO file_tags(file_id,tag) VALUES(?,?)`, fmt.Sprint("f", i), fmt.Sprint("tag", i%50))
		}
		tx.Commit()
	}
	t.Logf("backend=%s rows=%d bulk insert %.1fs", map[bool]string{true: "postgresql", false: "sqlite"}[a.DB.PG], n, time.Since(t0).Seconds())
	t0 = time.Now()
	for i := 0; i < n; i++ {
		a.indexFile(int64(i+1), &FileRec{Name: fmt.Sprintf("sensor-%05d-run%d.csv", i, i%7), Project: fmt.Sprintf("Proj%02d", i%20), Tags: []string{fmt.Sprint("tag", i%50)}}, "", false)
	}
	t.Logf("index %d files: %.1fs (%.0f files/s)", n, time.Since(t0).Seconds(), float64(n)/time.Since(t0).Seconds())
	adm := &User{Name: "admin", Role: "admin"}
	pct := func(l []time.Duration, p float64) time.Duration {
		sort.Slice(l, func(i, j int) bool { return l[i] < l[j] })
		return l[int(float64(len(l)-1)*p)]
	}
	run := func(label string, users, each int, fn func(u, i int)) {
		var mu sync.Mutex
		var lat []time.Duration
		var wg sync.WaitGroup
		st := time.Now()
		for u := 0; u < users; u++ {
			wg.Add(1)
			go func(u int) {
				defer wg.Done()
				for i := 0; i < each; i++ {
					t1 := time.Now()
					fn(u, i)
					mu.Lock()
					lat = append(lat, time.Since(t1))
					mu.Unlock()
				}
			}(u)
		}
		wg.Wait()
		el := time.Since(st)
		t.Logf("%-28s %2d users x %3d: %6.0f req/s  p50 %-8v p95 %-8v", label, users, each, float64(users*each)/el.Seconds(), pct(lat, .5).Round(time.Microsecond), pct(lat, .95).Round(time.Microsecond))
	}
	words := []string{"sensor", "run3", "tag7", "sensor-0042", "Proj05", "sensr"}
	run("search (text, paged 50)", 1, 100, func(u, i int) { a.Search(adm, SearchQuery{Q: words[i%len(words)], Limit: 50}) })
	run("search (text, paged 50)", 20, 25, func(u, i int) {
		a.Search(adm, SearchQuery{Q: words[(u+i)%len(words)], Limit: 50, Offset: 50 * (i % 3)})
	})
	run("filter project+type", 20, 25, func(u, i int) {
		a.Search(adm, SearchQuery{Project: fmt.Sprintf("Proj%02d", (u+i)%20), DocType: "Data", Limit: 50})
	})
	run("browse project root", 20, 50, func(u, i int) { a.Browse(adm, "") })
	run("set list (dashboard)", 20, 50, func(u, i int) { a.ListSets() })
	run("recent uploads page", 20, 25, func(u, i int) { a.Search(adm, SearchQuery{Limit: 100, Offset: 100 * (i % 5), Sort: "date"}) })
	h, m := a.DB.CacheStats()
	t.Logf("cache hits=%d misses=%d", h, m)
}
