// Command bobctl is the terminal command center for a Replicant Space fleet.
package main

import (
	"fmt"
	"os"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/osesantos/bobiverse/internal/live"
	"github.com/osesantos/bobiverse/internal/localstate"
	"github.com/osesantos/bobiverse/internal/mock"
	"github.com/osesantos/bobiverse/internal/replicant"
	"github.com/osesantos/bobiverse/internal/secret"
	"github.com/osesantos/bobiverse/internal/tui"
)

type keyring struct{}

func (keyring) Load() (string, error) { return secret.Load() }
func (keyring) Save(t string) error   { return secret.Save(t) }
func (keyring) Delete() error         { return secret.Delete() }

func main() {
	cfgDir, err := localstate.ConfigDir()
	if err != nil {
		fail(err)
	}
	state, err := localstate.StateDir()
	if err != nil {
		fail(err)
	}
	cache, err := localstate.CacheDir()
	if err != nil {
		fail(err)
	}
	local := tui.Local{ConfigDir: cfgDir, Configs: localstate.Configs{Dir: cfgDir}, StateDir: state, CacheDir: cache, Profiles: localstate.Profiles{Dir: state}, Cache: localstate.NewCache(cache, time.Now), Reads: localstate.ReadMarks{Dir: state}}
	api := replicant.New()
	comms := &localstate.CommsLog{Dir: state}
	sources := func(cfg localstate.Config, token string) tui.Feed {
		switch {
		case cfg.Source == localstate.SourceBobd:
			return live.NewRemote(cfg.BobdURL, time.Now)
		case token == "":
			return mock.New(uint64(time.Now().UnixNano()), time.Now())
		}
		f := live.New(api, token, local.Cache, time.Now)
		f.Known = &localstate.KnownStars{Dir: state}
		f.Comms = comms
		return f
	}
	m := tui.New(sources, keyring{}, api, local, time.Now, tui.OmarchyDir())
	_, err = tea.NewProgram(m).Run()
	m.FlushReadsNow()
	m.Close()
	if err != nil {
		fail(err)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "bobctl:", err)
	os.Exit(1)
}
