package localstate

import "path/filepath"

const (
	SourceLocal = "local"
	SourceBobd  = "bobd"
)

// Config holds user settings; missing fields take the defaults below.
type Config struct {
	Source  string `json:"source"`
	BobdURL string `json:"bobd_url"`
}

var DefaultConfig = Config{Source: SourceLocal, BobdURL: "http://localhost:8080"}

// Configs reads and writes dir/config.json.
type Configs struct{ Dir string }

func (c Configs) path() string { return filepath.Join(c.Dir, "config.json") }

func (c Configs) Load() (Config, error) {
	cfg := DefaultConfig
	_, err := readJSON(c.path(), &cfg)
	if cfg.Source != SourceBobd {
		cfg.Source = SourceLocal
	}
	if cfg.BobdURL == "" {
		cfg.BobdURL = DefaultConfig.BobdURL
	}
	return cfg, err
}

func (c Configs) Save(cfg Config) error { return writeJSON(c.path(), cfg) }
