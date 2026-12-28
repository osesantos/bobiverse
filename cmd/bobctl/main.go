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
	dir, err := localstate.Dir()
	if err != nil {
		fmt.Fprintln(os.Stderr, "bobctl:", err)
		os.Exit(1)
	}
	local := tui.Local{Dir: dir, Profiles: localstate.Profiles{Dir: dir}, Cache: localstate.NewCache(dir, time.Now)}
	feed := mock.New(uint64(time.Now().UnixNano()), time.Now())
	if _, err := tea.NewProgram(tui.New(feed, keyring{}, replicant.New(), local, time.Now, tui.OmarchyDir())).Run(); err != nil {
		fmt.Fprintln(os.Stderr, "bobctl:", err)
		os.Exit(1)
	}
}
