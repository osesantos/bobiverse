package localstate

import (
	"path/filepath"
	"slices"
)

// maxReadMarks bounds read.json; the oldest marks drop first, long after those events left the feed.
var maxReadMarks = 5000

// ReadMarks reads and writes the IDs of events opened in COMMS, in dir/read.json, oldest first.
type ReadMarks struct{ Dir string }

func (r ReadMarks) path() string { return filepath.Join(r.Dir, "read.json") }

func (r ReadMarks) Load() ([]string, error) {
	var ids []string
	_, err := readJSON(r.path(), &ids)
	return ids, err
}

// Add appends id unless it is already marked, keeping the newest maxReadMarks.
func (r ReadMarks) Add(ids []string, id string) ([]string, error) {
	if slices.Contains(ids, id) {
		return ids, nil
	}
	ids = append(ids, id)
	if len(ids) > maxReadMarks {
		ids = ids[len(ids)-maxReadMarks:]
	}
	return ids, writeJSON(r.path(), ids)
}
