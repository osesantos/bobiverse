package live

import (
	"sort"
	"time"

	"github.com/osesantos/bobiverse/internal/game"
)

// Blueprints change only when one is unlocked, which watchUnlocks notices, so the TTL is a safety net.
var ttlBlueprints = 30 * time.Minute

type blueprintsResp struct {
	Blueprints []struct {
		DeviceType  string         `json:"device_type"`
		Short       string         `json:"short_description"`
		Description string         `json:"description"`
		Features    []string       `json:"features"`
		Directives  []string       `json:"directives"`
		PrintTime   float64        `json:"print_time"`
		Resources   map[string]int `json:"resources"`
		Cargo       int            `json:"cargo_capacity"`
		Stow        int            `json:"stow_capacity"`
		Attach      int            `json:"attach_capacity"`
	} `json:"blueprints"`
}

func blueprints(r blueprintsResp) []game.Blueprint {
	out := make([]game.Blueprint, 0, len(r.Blueprints))
	for _, b := range r.Blueprints {
		out = append(out, game.Blueprint{
			DeviceType: b.DeviceType, Short: b.Short, Description: b.Description, Features: b.Features, Directives: b.Directives,
			PrintTime: time.Duration(b.PrintTime * float64(time.Second)), Cost: b.Resources, Cargo: b.Cargo, Stow: b.Stow, Attach: b.Attach,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].DeviceType < out[j].DeviceType })
	return out
}

// watchUnlocks drops the cached blueprints when a blueprint.unlocked event newer than the last one appears.
// The first call only records the newest, so a restart does not refetch.
func (f *Feed) watchUnlocks(events []game.Event) {
	for _, e := range events {
		if e.Name != "blueprint.unlocked" {
			continue
		}
		if f.lastUnlock != "" && e.ID != f.lastUnlock {
			_ = f.cache.Delete("blueprints")
		}
		f.lastUnlock = e.ID
		return
	}
	if f.lastUnlock == "" {
		f.lastUnlock = "none"
	}
}
