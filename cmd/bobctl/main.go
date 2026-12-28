// Command bobctl is the terminal command center for a Replicant Space fleet.
package main

import (
	"fmt"
	"os"
	"time"

	tea "charm.land/bubbletea/v2"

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
	state, err := localstate.StateDir()
	if err != nil {
		fail(err)
	}
	cache, err := localstate.CacheDir()
	if err != nil {
		fail(err)
	}
	local := tui.Local{StateDir: state, CacheDir: cache, Profiles: localstate.Profiles{Dir: state}, Cache: localstate.NewCache(cache, time.Now)}
	feed := mock.New(uint64(time.Now().UnixNano()), time.Now())
	if _, err := tea.NewProgram(tui.New(feed, keyring{}, replicant.New(), local, time.Now, tui.OmarchyDir())).Run(); err != nil {
		fail(err)
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "bobctl:", err)
	os.Exit(1)
}
