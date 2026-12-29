package localstate

import (
	"cmp"
	"maps"
	"path/filepath"
	"slices"
)

// KnownStar is one star bobctl has seen, at its galactic position in light years.
type KnownStar struct {
	Designation string  `json:"designation"`
	X           float64 `json:"x"`
	Y           float64 `json:"y"`
	Explored    bool    `json:"explored,omitempty"`
}

// KnownStars remembers every star the API has listed, in dir/stars.json. The API lists only the stars near a
// replicant, so without it the map forgets a sector as soon as you leave it.
type KnownStars struct{ Dir string }

func (k KnownStars) path() string { return filepath.Join(k.Dir, "stars.json") }

// Merge adds stars to the remembered ones (explored sticks once set), saves when something changed, and
// returns them all, sorted by designation.
func (k KnownStars) Merge(stars []KnownStar) ([]KnownStar, error) {
	var old []KnownStar
	_, err := readJSON(k.path(), &old)
	byName := map[string]KnownStar{}
	for _, s := range old {
		byName[s.Designation] = s
	}
	changed := false
	for _, s := range stars {
		prev, seen := byName[s.Designation]
		s.Explored = s.Explored || prev.Explored
		if !seen || prev != s {
			byName[s.Designation], changed = s, true
		}
	}
	all := slices.SortedFunc(maps.Values(byName), func(a, b KnownStar) int { return cmp.Compare(a.Designation, b.Designation) })
	if changed {
		err = cmp.Or(err, writeJSON(k.path(), all))
	}
	return all, err
}
