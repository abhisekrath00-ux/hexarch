package core

import (
	"regexp"
	"strings"
	"sync"
	"time"
)

// Query cache. Entries are keyed by name, expire after a short TTL, and are dropped the
// moment any table they depend on is written (the DB layer counts writes per table), so a
// cached dashboard never shows data older than the last write. The TTL only bounds how long
// a change made by another process (for example a second server on the same PostgreSQL)
// can stay invisible.
type qcache struct {
	mu     sync.Mutex
	writes map[string]uint64
	items  map[string]cacheItem
	hits   uint64
	misses uint64
}

type cacheItem struct {
	val  any
	exp  time.Time
	deps map[string]uint64
}

var reWrite = regexp.MustCompile(`(?is)^\s*(?:INSERT(?:\s+OR\s+\w+)?\s+INTO|UPDATE|DELETE\s+FROM)\s+(?:main\.)?(\w+)`)

func (d *DB) noteWrite(q string) {
	if m := reWrite.FindStringSubmatch(q); m != nil {
		d.noteTable(strings.ToLower(m[1]))
	}
}

func (d *DB) noteTable(t string) {
	d.cache().mu.Lock()
	d.cache().writes[t]++
	d.cache().mu.Unlock()
}

func (d *DB) cache() *qcache {
	d.cacheOnce.Do(func() { d.qc = &qcache{writes: map[string]uint64{}, items: map[string]cacheItem{}} })
	return d.qc
}

// Cached returns the stored value for key while it is fresh and none of tables changed;
// otherwise it runs fn and stores the result.
func (d *DB) Cached(key string, ttl time.Duration, tables []string, fn func() any) any {
	c := d.cache()
	c.mu.Lock()
	if it, ok := c.items[key]; ok && time.Now().Before(it.exp) {
		fresh := true
		for t, n := range it.deps {
			if c.writes[t] != n {
				fresh = false
				break
			}
		}
		if fresh {
			c.hits++
			c.mu.Unlock()
			return it.val
		}
	}
	c.misses++
	deps := map[string]uint64{}
	for _, t := range tables {
		deps[t] = c.writes[t]
	}
	c.mu.Unlock()
	v := fn()
	c.mu.Lock()
	if len(c.items) > 2000 {
		c.items = map[string]cacheItem{}
	}
	c.items[key] = cacheItem{val: v, exp: time.Now().Add(ttl), deps: deps}
	c.mu.Unlock()
	return v
}

// CacheStats reports hits and misses (shown in the diagnostics).
func (d *DB) CacheStats() (hits, misses uint64) {
	c := d.cache()
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.hits, c.misses
}
