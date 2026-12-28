package localstate

import (
	"path/filepath"
	"time"
)

// Profile is what we know about the account, minus the token.
type Profile struct {
	Email         string    `json:"email,omitempty"`
	Name          string    `json:"name,omitempty"`
	Timezone      string    `json:"timezone,omitempty"`
	ReplicantCode string    `json:"replicant_code,omitempty"`
	ReplicantName string    `json:"replicant_name,omitempty"`
	VerifiedAt    time.Time `json:"verified_at,omitzero"`
	UpdatedAt     time.Time `json:"updated_at,omitzero"`
}

// Profiles reads and writes dir/profile.json.
type Profiles struct{ Dir string }

func (p Profiles) path() string { return filepath.Join(p.Dir, "profile.json") }

// Load returns an empty profile when none is saved yet.
func (p Profiles) Load() (Profile, error) {
	var out Profile
	_, err := readJSON(p.path(), &out)
	return out, err
}

func (p Profiles) Save(pr Profile) error { return writeJSON(p.path(), pr) }
