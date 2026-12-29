package live

import (
	"sort"
	"time"

	"github.com/osesantos/bobiverse/internal/game"
)

// Blueprints change only when one is unlocked, which watchEvents notices, so the TTL is a safety net.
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

// invalidations names the cached data each event changes; results of slow work (scans, searches) land as events.
var invalidations = map[string]func(e game.Event) []string{
	"blueprint.unlocked":       func(game.Event) []string { return []string{"blueprints"} },
	"scan.completed":           systemAndPlace,
	"search.completed":         systemAndPlace,
	"event.discovered":         missionsAt,
	"event.completed":          missionsAt,
	"salvage.discovered":       func(e game.Event) []string { return append(systemAndPlace(e), "events/salvage") },
	"travel.arrived":           place,
	"device.deployed":          place,
	"device.stowed":            place,
	"mining.started":           place,
	"mining.stopped":           place,
	"mining.resource_depleted": place,
	"site.depleted":            place,
	"salvage.depleted":         place,
	"mining.relocated":         place,
	"transport.delivered":      place,
	"transport.collected":      place,
}

// place drops the details of the location an event happened at: devices, stock and sites there change.
func place(e game.Event) []string {
	if e.Location == "" {
		return nil
	}
	return []string{"locations/" + e.Location}
}

// systemAndPlace also drops the whole system, for results that change what the system map shows.
func systemAndPlace(e game.Event) []string {
	if e.Star == "" {
		return place(e)
	}
	return append(place(e), "systems/"+e.Star)
}

// missionsAt also drops the list of location events at that place.
func missionsAt(e game.Event) []string {
	keys := systemAndPlace(e)
	if e.Location != "" {
		keys = append(keys, "location-events/"+e.Location)
	}
	return keys
}

// watchEvents drops cached data for events that are new since the last refresh.
// The first call only records what is there, so a restart does not refetch.
func (f *Feed) watchEvents(events []game.Event) {
	next := make(map[string]bool, len(events))
	for _, e := range events {
		next[e.ID] = true
		if f.seen == nil || f.seen[e.ID] {
			continue
		}
		if rule, ok := invalidations[e.Name]; ok {
			for _, k := range rule(e) {
				_ = f.cache.Delete(k)
			}
		}
	}
	f.seen = next
}
