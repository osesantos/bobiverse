package localstate

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"time"
)

// Cache stores JSON values under dir/cache, one file per key, each with its own expiry.
type Cache struct {
	dir          string
	now          func() time.Time
	hits, misses atomic.Int64
}

type entry struct {
	StoredAt  time.Time       `json:"stored_at"`
	ExpiresAt time.Time       `json:"expires_at"`
	Data      json.RawMessage `json:"data"`
}

// Entry is what Get found: the stored time and whether it is still fresh.
type Entry struct {
	StoredAt time.Time
	Fresh    bool
}

var validKey = regexp.MustCompile(`^[A-Za-z0-9._-]+(/[A-Za-z0-9._-]+)*$`)

func NewCache(dir string, now func() time.Time) *Cache {
	return &Cache{dir: filepath.Join(dir, "cache"), now: now}
}

// file maps a key such as "replicants/57F0F6C8" to cache/replicants__57F0F6C8.json.
func (c *Cache) file(key string) (string, error) {
	if !validKey.MatchString(key) || strings.Contains(key, "..") {
		return "", fmt.Errorf("invalid cache key %q", key)
	}
	return filepath.Join(c.dir, strings.ReplaceAll(key, "/", "__")+".json"), nil
}

func (c *Cache) Put(key string, v any, ttl time.Duration) error {
	path, err := c.file(key)
	if err != nil {
		return err
	}
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	now := c.now()
	return writeJSON(path, entry{StoredAt: now, ExpiresAt: now.Add(ttl), Data: data})
}

// Get decodes the value into v. Stale values are still returned, so callers can show them while refreshing.
// A hit counts only when the value is fresh.
func (c *Cache) Get(key string, v any) (Entry, bool, error) {
	path, err := c.file(key)
	if err != nil {
		return Entry{}, false, err
	}
	var e entry
	found, err := readJSON(path, &e)
	if err != nil || !found {
		c.misses.Add(1)
		return Entry{}, false, err
	}
	if err := json.Unmarshal(e.Data, v); err != nil {
		c.misses.Add(1)
		return Entry{}, false, err
	}
	fresh := c.now().Before(e.ExpiresAt)
	if fresh {
		c.hits.Add(1)
	} else {
		c.misses.Add(1)
	}
	return Entry{StoredAt: e.StoredAt, Fresh: fresh}, true, nil
}

func (c *Cache) Delete(key string) error {
	path, err := c.file(key)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// Stats describes the cache for the status screens.
type Stats struct {
	Entries      int
	Bytes        int64
	Hits, Misses int64
}

func (c *Cache) Stats() Stats {
	s := Stats{Hits: c.hits.Load(), Misses: c.misses.Load()}
	files, _ := filepath.Glob(filepath.Join(c.dir, "*.json"))
	for _, f := range files {
		if fi, err := os.Stat(f); err == nil {
			s.Entries++
			s.Bytes += fi.Size()
		}
	}
	return s
}
