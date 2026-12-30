package localstate

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"sync"
)

// CommsLog keeps every event ever received, one JSON object per line in dir/comms.jsonl, oldest first.
// The events cache holds only the latest page; this is the history.
type CommsLog struct {
	Dir  string
	mu   sync.Mutex
	seen map[string]bool
}

func (c *CommsLog) path() string { return filepath.Join(c.Dir, "comms.jsonl") }

type idOnly struct {
	ID string `json:"id"`
}

func (c *CommsLog) load() error {
	c.seen = map[string]bool{}
	f, err := os.Open(c.path())
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		var e idOnly
		if json.Unmarshal(sc.Bytes(), &e) == nil {
			c.seen[e.ID] = true
		}
	}
	return sc.Err()
}

// Append writes the events not logged yet; newestFirst is in the API's order, so the file stays oldest first.
func (c *CommsLog) Append(newestFirst []any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.seen == nil {
		if err := c.load(); err != nil {
			c.seen = nil
			return err
		}
	}
	var out []byte
	var ids []string
	for _, e := range slices.Backward(newestFirst) {
		b, err := json.Marshal(e)
		if err != nil {
			return err
		}
		var id idOnly
		if json.Unmarshal(b, &id) != nil || id.ID == "" || c.seen[id.ID] || slices.Contains(ids, id.ID) {
			continue
		}
		ids, out = append(ids, id.ID), append(append(out, b...), '\n')
	}
	if len(out) == 0 {
		return nil
	}
	if err := os.MkdirAll(c.Dir, 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(c.path(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(out); err != nil {
		f.Close()
		return err
	}
	for _, id := range ids {
		c.seen[id] = true
	}
	return f.Close()
}
