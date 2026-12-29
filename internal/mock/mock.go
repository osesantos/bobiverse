// Package mock simulates a small fleet so the TUI can run without the backend.
package mock

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"time"

	"github.com/osesantos/bobiverse/internal/game"
)

const maxEvents = 200

var (
	miningCmds = []string{"retarget", "deactivate", "stow", "recall"}
	idleCmds   = []string{"start_mining", "stow", "recall", "travel"}
	drone      = []string{"cruise", "mine", "stow"}
)

// Feed owns a simulated universe and advances it on every Snapshot call.
type Feed struct {
	rng    *rand.Rand
	snap   game.Snapshot
	last   time.Time
	born   time.Time // fixed at New; safe to read from any goroutine
	nextID int64
}

// New seeds a deterministic universe starting at now.
func New(seed uint64, now time.Time) *Feed {
	f := &Feed{rng: rand.New(rand.NewPCG(seed, seed^0x9e3779b9)), last: now, born: now}
	f.snap = game.Snapshot{
		Account: "bob",
		Replicants: []game.Replicant{
			{Code: "57F0F6C8", Name: "Bob-1", Star: "SOL", Location: "SOL-BELT-1", Activity: game.Mining, Hull: 0.92, Energy: 0.71,
				Devices: []game.Device{
					{Code: "F54FA154", Type: "heaven_vessel", Location: "SOL-BELT-1", Activity: game.Idle, Host: true, Commands: []string{"travel", "deactivate"},
						Status: "idle", Capacity: 0.92, Features: []string{"cruise", "surge", "stow", "print", "system_scan"}, StowUsed: 1, StowCap: 6, Description: "HEAVEN vessel hosting Bob-1"},
					{Code: "A1B2C3D4", Type: "mining_drone", Location: "SOL-BELT-1", Activity: game.Mining, Resource: "carbon", Commands: miningCmds,
						Status: "mining (carbon)", Capacity: 0.67, Features: drone, Mined: 128, Tags: []string{"belt-crew"}},
					{Code: "A473F411", Type: "mining_drone", Location: "SOL-BELT-1", Activity: game.Mining, Resource: "structural", Commands: miningCmds,
						Status: "mining (structural)", Capacity: 0.28, Features: drone, Mined: 311},
					{Code: "B0C1E5A2", Type: "mining_drone", Location: "SOL-BELT-1", Activity: game.Idle, Commands: idleCmds,
						Status: "idle", Capacity: 1, Features: drone},
				}},
			{Code: "C2AF4A82", Name: "Riker", Star: "EPSILON-ERIDANI", Location: "EPSILON-ERIDANI-OORT", Activity: game.Traveling, Hull: 0.64, Energy: 0.38,
				Task: &game.Task{Label: "travel → EPSILON-ERIDANI-4", StartedAt: now.Add(-20 * time.Second), EndsAt: now.Add(70 * time.Second)}},
			{Code: "11ADA230", Name: "Bill", Star: "PORRAMA", Location: "PORRAMA-KUIPER", Activity: game.Printing, Hull: 1, Energy: 0.88,
				Task:    &game.Task{Label: "print mining_drone", StartedAt: now.Add(-60 * time.Second), EndsAt: now.Add(120 * time.Second)},
				Devices: []game.Device{{Code: "7FE981A0", Type: "autofactory", Location: "PORRAMA-2-L4", Activity: game.Printing}}},
			{Code: "2AC61214", Name: "Milo", Star: "NANOWWA", Location: "NANOWWA-4", Activity: game.Scanning, Hull: 0.31, Energy: 0.22,
				Task: &game.Task{Label: "scan NANOWWA-4", StartedAt: now.Add(-5 * time.Second), EndsAt: now.Add(40 * time.Second)}},
		},
		Inventory: map[string]int{"structural": 412, "conductive": 96, "carbon": 133, "silicates": 88, "rares": 4},
		Objectives: []game.Objective{
			{Title: "Bootstrap: print a mining drone", Done: true},
			{Title: "Explore a second asteroid belt", Done: true},
			{Title: "Survey a planet for salvage"},
			{Title: "Reach 3 explored star systems"},
		},
		Sync: game.Sync{Source: "mock", Connected: true, LastSync: now, RateLimit: 120, StreamCursor: "0-0"},
	}
	f.snap.Stars = f.stars()
	for range 8 {
		f.emit(now.Add(-time.Duration(f.rng.IntN(600))*time.Second), f.randomEvent())
	}
	slices.SortFunc(f.snap.Events, func(a, b game.Event) int { return b.CreatedAt.Compare(a.CreatedAt) })
	return f
}

func (f *Feed) stars() []game.Star {
	named := map[string]bool{"SOL": true, "EPSILON-ERIDANI": true, "PORRAMA": true, "NANOWWA": true}
	stars := []game.Star{
		{Designation: "SOL", X: 0.5, Y: 0.5}, {Designation: "EPSILON-ERIDANI", X: 0.68, Y: 0.32},
		{Designation: "PORRAMA", X: 0.3, Y: 0.7}, {Designation: "NANOWWA", X: 0.8, Y: 0.75},
	}
	for i := range 40 {
		stars = append(stars, game.Star{Designation: fmt.Sprintf("HD-%04d", 1000+i*37), X: f.rng.Float64(), Y: f.rng.Float64()})
	}
	for i := range stars {
		stars[i].LX, stars[i].LY = stars[i].X*40, stars[i].Y*40
		stars[i].Visited = named[stars[i].Designation]
		stars[i].Explored = stars[i].Visited || f.rng.Float64() < 0.15
	}
	return stars
}

// Snapshot advances the simulation to now and returns a copy safe to keep.
func (f *Feed) Snapshot(now time.Time) game.Snapshot {
	for ; f.last.Add(time.Second).Before(now) || f.last.Add(time.Second).Equal(now); f.last = f.last.Add(time.Second) {
		f.step(f.last.Add(time.Second))
	}
	return f.clone()
}

func (f *Feed) step(now time.Time) {
	s := &f.snap
	s.Sync.LastSync = now
	s.Sync.RateUsed = 20 + f.rng.IntN(15)
	if f.rng.IntN(4) == 0 {
		s.Sync.APICalls++
		s.Sync.CacheMisses++
	} else {
		s.Sync.CacheHits += 1 + f.rng.IntN(3)
	}
	for i := range s.Replicants {
		r := &s.Replicants[i]
		r.Energy = min(1, max(0, r.Energy+(f.rng.Float64()-0.48)*0.01))
		if r.Task != nil && !now.Before(r.Task.EndsAt) {
			f.emit(now, game.Event{Name: completed(r.Activity), Category: string(r.Activity), DeviceCode: r.Code, Summary: r.Name + " finished " + r.Task.Label})
			f.restart(r, now)
		}
	}
	if f.rng.IntN(3) == 0 {
		res := game.Resources[f.rng.IntN(len(game.Resources))]
		s.Inventory[res] += 1 + f.rng.IntN(6)
	}
	if f.rng.IntN(5) == 0 {
		f.emit(now, f.randomEvent())
	}
}

// restart loops each replicant through a new timed task so progress bars keep moving.
func (f *Feed) restart(r *game.Replicant, now time.Time) {
	d := time.Duration(30+f.rng.IntN(90)) * time.Second
	r.Task = &game.Task{Label: r.Task.Label, StartedAt: now, EndsAt: now.Add(d)}
}

func completed(a game.Activity) string {
	switch a {
	case game.Traveling:
		return "travel.arrived"
	case game.Printing:
		return "print.completed"
	case game.Scanning:
		return "scan.completed"
	}
	return "mining.stopped"
}

func (f *Feed) randomEvent() game.Event {
	r := f.snap.Replicants[f.rng.IntN(len(f.snap.Replicants))]
	res := game.Resources[f.rng.IntN(len(game.Resources))]
	pool := []game.Event{
		{Name: "mining.started", Category: "mining", Summary: fmt.Sprintf("drone started mining %s at %s", res, r.Location)},
		{Name: "mining.relocated", Category: "mining", Summary: "site depleted, drone relocated to " + r.Location + "-SITE-2"},
		{Name: "experience.gained", Category: "experience", Summary: fmt.Sprintf("%s gained %d XP", r.Name, 10+f.rng.IntN(90))},
		{Name: "multiplayer.replicant_entered", Category: "multiplayer", Summary: "unknown replicant entered " + r.Star},
		{Name: "system.impact_warning", Category: "system", Summary: "incoming object on collision course with " + r.Location},
		{Name: "salvage.discovered", Category: "salvage", Summary: "salvage site found near " + r.Location},
		{Name: "message.new", Category: "message", Summary: "new message in your inbox",
			Detail: "From: Bill (BOB-NET relay)\n\nBob, the Deltans are restless again. Archimedes says the gorilloids have been circling the village for three nights and the spear-tips we printed are not holding up. If you can spare a drone with a fabrication module, swing by Eden on your way back from the belt.\n\nAlso: Riker wants to know if anyone has seen the last batch of rares. The ledger says 40 units left SOL-BELT-1 and only 12 arrived at the autofactory. Either a transport drone is lost, or someone is skimming.\n\nGuppy says hello. Guppy does not say hello. Guppy says: \"Fish heads.\"\n\n— Bill"},
	}
	e := pool[f.rng.IntN(len(pool))]
	e.DeviceCode = r.Code
	return e
}

func (f *Feed) emit(at time.Time, e game.Event) {
	f.nextID++
	e.ID = fmt.Sprintf("%d-%d", at.UnixMilli(), f.nextID)
	e.CreatedAt = at
	f.snap.Events = append([]game.Event{e}, f.snap.Events...)[:min(len(f.snap.Events)+1, maxEvents)]
	f.snap.Sync.EventsSeen++
	f.snap.Sync.StreamCursor = e.ID
}

func (f *Feed) clone() game.Snapshot {
	s := f.snap
	s.Replicants = slices.Clone(s.Replicants)
	for i, r := range s.Replicants {
		s.Replicants[i].Devices = slices.Clone(r.Devices)
		if r.Task != nil {
			t := *r.Task
			s.Replicants[i].Task = &t
		}
	}
	s.Inventory = make(map[string]int, len(f.snap.Inventory))
	for k, v := range f.snap.Inventory {
		s.Inventory[k] = v
	}
	s.Stars = slices.Clone(s.Stars)
	s.Events = slices.Clone(s.Events)
	s.Objectives = slices.Clone(s.Objectives)
	s.LocalInventory = map[string]map[string]int{"SOL-BELT-1": s.Inventory}
	s.Blueprints = starterBlueprints
	return s
}
