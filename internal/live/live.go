// Package live builds game snapshots from the Replicant Space API, through the disk cache and a rate limiter.
package live

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/osesantos/bobiverse/internal/game"
	"github.com/osesantos/bobiverse/internal/localstate"
	"github.com/osesantos/bobiverse/internal/replicant"
)

// TTLs per resource: fast-moving state refreshes often, catalogue-like data rarely.
var (
	ttlMe        = 60 * time.Second
	ttlReplicant = 20 * time.Second
	ttlDevices   = 60 * time.Second
	ttlInventory = 30 * time.Second
	ttlEvents    = 15 * time.Second
	ttlStars     = 10 * time.Minute
	ttlTutorials = 5 * time.Minute
)

const (
	refreshEvery = 5 * time.Second
	callTimeout  = 15 * time.Second
)

// Getter is the authenticated read the feed needs; *replicant.Client satisfies it.
// Rate limiting lives in the client, shared with every other caller of the same token.
type Getter interface {
	Get(ctx context.Context, token, path string, query url.Values, out any) error
	Usage() (reads, actions int)
}

// Feed refreshes in the background and hands out the latest snapshot without blocking.
type Feed struct {
	api   Getter
	token string
	cache *localstate.Cache
	clock func() time.Time

	mu         sync.Mutex
	snap       game.Snapshot
	hits, miss int
	apiCalls   int

	once   sync.Once
	cancel context.CancelFunc
	done   chan struct{}
	poke   chan struct{}

	seen map[string]bool // event IDs from the last refresh; nil until the first one

	lastStar map[string]string // replicant code → the last star it was seen in

	// Known remembers every star listed so far, so the map keeps sectors you have left; nil keeps none.
	Known *localstate.KnownStars
	// Comms appends every event received to a durable history; nil keeps none.
	Comms *localstate.CommsLog
}

// New returns a feed that starts fetching on the first Snapshot call.
func New(api Getter, token string, cache *localstate.Cache, clock func() time.Time) *Feed {
	f := &Feed{api: api, token: token, cache: cache, clock: clock, done: make(chan struct{}), poke: make(chan struct{}, 1)}
	f.snap.Sync = game.Sync{Source: "local", RateLimit: replicant.ReadLimit}
	return f
}

func (f *Feed) Snapshot(time.Time) game.Snapshot {
	f.once.Do(f.start)
	f.mu.Lock()
	defer f.mu.Unlock()
	s := f.snap
	s.Sync.APICalls, s.Sync.CacheHits, s.Sync.CacheMisses = f.apiCalls, f.hits, f.miss
	s.Sync.RateUsed, s.Sync.ActionsUsed = f.api.Usage()
	s.Sync.ActionLimit = replicant.ActionLimit
	return s
}

func (f *Feed) Close() error {
	f.once.Do(func() { close(f.done) })
	if f.cancel != nil {
		f.cancel()
		<-f.done
	}
	return nil
}

func (f *Feed) start() {
	ctx, cancel := context.WithCancel(context.Background())
	f.cancel = cancel
	go func() {
		defer close(f.done)
		for {
			f.Refresh(ctx)
			select {
			case <-ctx.Done():
				return
			case <-time.After(refreshEvery):
			case <-f.poke:
			}
		}
	}()
}

// Invalidate drops cache keys a command changed and wakes the loop, so only those are fetched again now.
func (f *Feed) Invalidate(keys ...string) {
	for _, k := range keys {
		_ = f.cache.Delete(k)
	}
	select {
	case f.poke <- struct{}{}:
	default:
	}
}

// Refresh builds one snapshot; it is exported so tests can drive it without the background loop.
func (f *Feed) Refresh(ctx context.Context) {
	s, err := f.build(ctx)
	f.mu.Lock()
	defer f.mu.Unlock()
	s.Sync.Source, s.Sync.RateLimit = "local", replicant.ReadLimit
	s.Sync.Connected = err == nil
	s.Sync.LastSync = f.snap.Sync.LastSync
	if err == nil {
		s.Sync.LastSync = f.clock()
	} else {
		s.Sync.LastError = err.Error()
	}
	if len(s.Replicants) == 0 && err != nil {
		s.Replicants, s.Inventory, s.Stars, s.Events, s.Objectives = f.snap.Replicants, f.snap.Inventory, f.snap.Stars, f.snap.Events, f.snap.Objectives
		s.LocalInventory = f.snap.LocalInventory
	}
	f.snap = s
}

// applyDigests names each controller's directive and marks the devices it manages, from the newest
// ami.*.digest per controller; the device list only says whether a directive is active.
func applyDigests(reps []game.Replicant, ev eventsResp) {
	type digest struct {
		at        time.Time
		directive string
		devices   []string
	}
	latest := map[string]digest{}
	for _, e := range ev.Events {
		if !strings.HasPrefix(e.Event, "ami.") || !strings.HasSuffix(e.Event, ".digest") {
			continue
		}
		d := digest{at: parseTime(e.CreatedAt), directive: str(e.Payload, "directive")}
		if old, seen := latest[e.DeviceCode]; seen && !d.at.After(old.at) {
			continue
		}
		devs, _ := e.Payload["devices"].([]any)
		for _, x := range devs {
			if m, ok := x.(map[string]any); ok {
				d.devices = append(d.devices, str(m, "device_code"))
			}
		}
		latest[e.DeviceCode] = d
	}
	manager := map[string]string{}
	for ctl, d := range latest {
		for _, code := range d.devices {
			manager[code] = ctl
		}
	}
	for i := range reps {
		for j := range reps[i].Devices {
			dev := &reps[i].Devices[j]
			dev.DirectiveName, dev.Manager = latest[dev.Code].directive, manager[dev.Code]
		}
	}
}

// statusActivity reads activities the API reports only in the status text, such as "repairing (36D4711F)",
// with the device being worked on.
func statusActivity(status string) (game.Activity, string) {
	if rest, ok := strings.CutPrefix(status, "repairing"); ok {
		return game.Repairing, strings.Trim(rest, " ()")
	}
	return game.Idle, ""
}

// sortDevices puts the host vessel first, then groups devices by type, by code within a type.
func sortDevices(ds []game.Device) {
	slices.SortStableFunc(ds, func(a, b game.Device) int {
		if a.Host != b.Host {
			return map[bool]int{true: -1, false: 1}[a.Host]
		}
		return cmp.Or(cmp.Compare(a.Type, b.Type), cmp.Compare(a.Code, b.Code))
	})
}

// fetch reads key from the cache, calling the API only when the entry is missing or stale.
// On an API error it falls back to the stale value, so the screen keeps the last known state.
func fetch[T any](ctx context.Context, f *Feed, key, path string, q url.Values, ttl time.Duration) (T, error) {
	var cached T
	e, ok, _ := f.cache.Get(key, &cached)
	if ok && e.Fresh {
		f.count(true)
		return cached, nil
	}
	f.count(false)
	var out T
	if err := f.call(ctx, path, q, &out); err != nil {
		if ok {
			return cached, err
		}
		return out, err
	}
	_ = f.cache.Put(key, out, ttl)
	return out, nil
}

func (f *Feed) count(hit bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if hit {
		f.hits++
	} else {
		f.miss++
	}
}

func (f *Feed) call(ctx context.Context, path string, q url.Values, out any) error {
	cctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	err := f.api.Get(cctx, f.token, path, q, out)
	if ae := (*replicant.APIError)(nil); !errors.As(err, &ae) || !ae.Local {
		f.mu.Lock()
		f.apiCalls++
		f.mu.Unlock()
	}
	return err
}

// ── wire types: only the fields we use; unknown fields are ignored ─────────

type meResp struct {
	Email      string `json:"email"`
	Name       string `json:"name"`
	Replicants []struct {
		Code string `json:"replicant_code"`
		Name string `json:"name"`
		Star string `json:"current_star"`
	} `json:"replicants"`
}

type timed struct {
	Target        string `json:"target"`
	QuantityMined int    `json:"quantity_mined"`
	StartedAt     string `json:"started_at"`
	DepartedAt    string `json:"departed_at"`
	ArrivesAt     string `json:"arrives_at"`
	CompletesAt   string `json:"completes_at"`
	Destination   string `json:"destination"`
	DeviceType    string `json:"device_type"`
	Resource      string `json:"resource_type"`
}

type replicantResp struct {
	Code       string `json:"replicant_code"`
	Name       string `json:"name"`
	Status     string `json:"status"`
	Location   string `json:"location"`
	HostedCode string `json:"hosted_device_code"`
	Travel     *timed `json:"travel"`
	Mining     *timed `json:"mining"`
	Printing   *timed `json:"printing"`
}

type deviceResp struct {
	Devices []struct {
		Code      string   `json:"device_code"`
		Type      string   `json:"device_type"`
		Replicant string   `json:"replicant_code"`
		Location  string   `json:"location"`
		Capacity  *float64 `json:"operational_capacity"`
		Commands  []string `json:"available_commands"`
		Travel    *timed   `json:"travel"`
		Mining    *timed   `json:"mining"`
		Printing  *timed   `json:"printing"`
		Scan      *timed   `json:"scan"`
		Status    string   `json:"status"`
		Features  []string `json:"features"`
		CargoUsed int      `json:"cargo_used"`
		CargoCap  int      `json:"cargo_capacity"`
		StowUsed  int      `json:"stow_used"`
		StowCap   int      `json:"stow_capacity"`
		Tags      []string `json:"tags"`
		Directive string   `json:"ami_directive_status"`
		Short     string   `json:"short_description"`
	} `json:"devices"`
}

type inventoryResp struct {
	Locations []struct {
		Location string `json:"location"`
		Items    []struct {
			Resource string `json:"resource_type"`
			Quantity int    `json:"quantity"`
		} `json:"items"`
	} `json:"locations"`
}

type eventsResp struct {
	Events []struct {
		ID         string         `json:"id"`
		Category   string         `json:"category"`
		Event      string         `json:"event"`
		DeviceCode string         `json:"device_code"`
		Replicant  string         `json:"replicant_code"`
		Star       string         `json:"star"`
		Location   string         `json:"location"`
		Payload    map[string]any `json:"payload"`
		CreatedAt  string         `json:"created_at"`
	} `json:"events"`
	NextCursor string `json:"next_cursor"`
}

type starsResp struct {
	Stars []apiStar `json:"stars"`
}

type apiStar struct {
	Designation string `json:"designation"`
	Explored    bool   `json:"explored"`
	Position    struct {
		X, Y float64
	} `json:"position"`
}

type tutorialsResp struct {
	Tutorials []struct {
		Name      string `json:"name"`
		Order     int    `json:"order"`
		Completed bool   `json:"completed"`
	} `json:"tutorials"`
}

// build assembles a snapshot; the first error is returned but every part that could load is kept.
func (f *Feed) build(ctx context.Context) (game.Snapshot, error) {
	var errs []error
	keep := func(err error) {
		if err != nil {
			errs = append(errs, err)
		}
	}
	var s game.Snapshot
	me, err := fetch[meResp](ctx, f, "accounts/me", "/v1/accounts/me", nil, ttlMe)
	keep(err)
	s.Account = me.Name

	devs, err := fetch[deviceResp](ctx, f, "devices", "/v1/devices", url.Values{"limit": {"100"}}, ttlDevices)
	keep(err)
	capacity := map[string]float64{}
	byReplicant := map[string][]game.Device{}
	for _, d := range devs.Devices {
		if d.Capacity != nil {
			capacity[d.Code] = normalise(*d.Capacity)
		}
		dev := game.Device{Code: d.Code, Type: d.Type, Location: d.Location, Activity: game.Idle, Commands: d.Commands,
			Status: d.Status, Capacity: game.Unknown, Features: d.Features, CargoUsed: d.CargoUsed, CargoCap: d.CargoCap,
			StowUsed: d.StowUsed, StowCap: d.StowCap, Tags: d.Tags, Directive: d.Directive, Description: d.Short}
		if d.Capacity != nil {
			dev.Capacity = normalise(*d.Capacity)
		}
		switch {
		case d.Mining != nil:
			dev.Activity, dev.Resource, dev.Mined = game.Mining, d.Mining.Resource, d.Mining.QuantityMined
		case d.Travel != nil:
			dev.Activity = game.Traveling
			dev.Task = task("travel → "+d.Travel.Destination, first(d.Travel.DepartedAt, d.Travel.StartedAt), d.Travel.ArrivesAt)
		case d.Printing != nil:
			dev.Activity = game.Printing
			dev.Task = task("print "+d.Printing.DeviceType, d.Printing.StartedAt, d.Printing.CompletesAt)
		case d.Scan != nil:
			dev.Activity = game.Scanning
			dev.Task = task("scan "+d.Scan.Target, d.Scan.StartedAt, d.Scan.CompletesAt)
		default:
			var target string
			if dev.Activity, target = statusActivity(d.Status); target != "" {
				dev.Resource = "→ " + target
			}
		}
		byReplicant[d.Replicant] = append(byReplicant[d.Replicant], dev)
	}

	stars := map[string]bool{}
	for _, mr := range me.Replicants {
		r, err := fetch[replicantResp](ctx, f, "replicants/"+mr.Code, "/v1/replicants/"+url.PathEscape(mr.Code), nil, ttlReplicant)
		keep(err)
		rep := game.Replicant{Code: mr.Code, Name: first(r.Name, mr.Name), Star: mr.Star, Location: r.Location, Activity: game.Idle, Hull: 1, Energy: game.Unknown,
			From: f.origin(mr.Code, mr.Star)}
		if c, ok := capacity[r.HostedCode]; ok {
			rep.Hull = c
		}
		switch {
		case r.Travel != nil:
			rep.Activity, rep.Destination = game.Traveling, r.Travel.Destination
			rep.Task = task("travel → "+r.Travel.Destination, first(r.Travel.DepartedAt, r.Travel.StartedAt), r.Travel.ArrivesAt)
		case r.Printing != nil:
			rep.Activity = game.Printing
			rep.Task = task("print "+r.Printing.DeviceType, r.Printing.StartedAt, r.Printing.CompletesAt)
		case r.Mining != nil:
			rep.Activity = game.Mining
		}
		for _, d := range byReplicant[mr.Code] {
			if d.Code == r.HostedCode {
				d.Host = true
				rep.Devices = append([]game.Device{d}, rep.Devices...)
			} else {
				rep.Devices = append(rep.Devices, d)
			}
		}
		sortDevices(rep.Devices)
		stars[mr.Star] = true
		s.Replicants = append(s.Replicants, rep)
	}

	inv, err := fetch[inventoryResp](ctx, f, "inventory", "/v1/inventory", nil, ttlInventory)
	keep(err)
	if err != nil && len(inv.Locations) == 0 {
		// collect and deposit drop the cached stock, so a failed re-read must not blank every location
		f.mu.Lock()
		s.Inventory, s.LocalInventory = f.snap.Inventory, f.snap.LocalInventory
		f.mu.Unlock()
	} else {
		s.Inventory, s.LocalInventory = map[string]int{}, map[string]map[string]int{}
	}
	for _, l := range inv.Locations {
		if s.LocalInventory[l.Location] == nil {
			s.LocalInventory[l.Location] = map[string]int{}
		}
		for _, it := range l.Items {
			s.Inventory[it.Resource] += it.Quantity
			s.LocalInventory[l.Location][it.Resource] += it.Quantity
		}
	}

	ev, err := fetch[eventsResp](ctx, f, "events", "/v1/events", url.Values{"limit": {"50"}}, ttlEvents)
	keep(err)
	if f.Comms != nil {
		raw := make([]any, len(ev.Events))
		for i, e := range ev.Events {
			raw[i] = e
		}
		keep(f.Comms.Append(raw))
	}
	for _, e := range ev.Events {
		s.Events = append(s.Events, game.Event{
			ID: e.ID, Name: e.Event, Category: e.Category, DeviceCode: e.DeviceCode, Star: e.Star, Location: e.Location,
			Summary: eventSummary(e.Event, e.Payload), Detail: eventDetail(e.Event, e.Payload), Fields: fields(e.Replicant, e.Star, e.Location, withoutMission(e.Payload)), Mission: mission(e.Payload),
			MessageID: messageID(e.Payload),
			CreatedAt: parseTime(e.CreatedAt),
		})
	}
	applyDigests(s.Replicants, ev)
	sort.SliceStable(s.Events, func(i, j int) bool { return s.Events[i].CreatedAt.After(s.Events[j].CreatedAt) })
	originFromEvents(s.Replicants, s.Events)
	if len(s.Events) > 0 {
		s.Sync.StreamCursor, s.Sync.EventsSeen = s.Events[0].ID, len(s.Events)
	}
	f.watchEvents(s.Events)
	bp, err := fetch[blueprintsResp](ctx, f, "blueprints", "/v1/blueprints", nil, ttlBlueprints)
	keep(err)
	s.Blueprints = blueprints(bp)

	if len(me.Replicants) > 0 {
		code := me.Replicants[0].Code
		st, err := fetch[starsResp](ctx, f, "stars/"+code, "/v1/replicants/"+url.PathEscape(code)+"/stars", url.Values{"per_page": {"100"}}, ttlStars)
		keep(err)
		s.Stars = project(f.remember(st, scannedStars(ev)), stars)
	}

	tut, err := fetch[tutorialsResp](ctx, f, "tutorials", "/v1/tutorials", nil, ttlTutorials)
	keep(err)
	sort.SliceStable(tut.Tutorials, func(i, j int) bool { return tut.Tutorials[i].Order < tut.Tutorials[j].Order })
	for _, t := range tut.Tutorials {
		s.Objectives = append(s.Objectives, game.Objective{Title: t.Name, Done: t.Completed})
	}
	return s, errors.Join(errs...)
}

// project scales star positions into the unit square the starmap draws.
// origin tracks the last star each replicant was in. Mid-surge the API reports no star at all, so the star
// it left is the last one seen; in a system there is no origin.
func (f *Feed) origin(code, star string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if star != "" {
		if f.lastStar == nil {
			f.lastStar = map[string]string{}
		}
		f.lastStar[code] = star
		return ""
	}
	return f.lastStar[code]
}

// originFromEvents fills the origin of replicants mid-surge that bobctl did not see leave (it was started
// during the jump): the star its vessel's newest travel.departed event left from. travel.arrived carries no
// star, so it cannot tell. events are newest first.
func originFromEvents(reps []game.Replicant, events []game.Event) {
	for i := range reps {
		r := &reps[i]
		host := slices.IndexFunc(r.Devices, func(d game.Device) bool { return d.Host })
		if r.Star != "" || r.From != "" || r.Activity != game.Traveling || host < 0 {
			continue
		}
		if j := slices.IndexFunc(events, func(e game.Event) bool {
			return e.Name == "travel.departed" && e.DeviceCode == r.Devices[host].Code && e.Star != ""
		}); j >= 0 {
			r.From = events[j].Star
		}
	}
}

// scannedStars names the stars a scan rewarded recently. The star list is cached for minutes, so it lags behind
// a scan, and no scan-completed event reaches the feed; the scan's XP does, with its star.
func scannedStars(ev eventsResp) map[string]bool {
	out := map[string]bool{}
	for _, e := range ev.Events {
		if e.Event == "experience.gained" && str(e.Payload, "source") == "scan" && e.Star != "" {
			out[e.Star] = true
		}
	}
	return out
}

// remember merges the stars the API lists now into the ones seen before, marks scanned ones explored, and
// returns them all.
func (f *Feed) remember(st starsResp, scanned map[string]bool) starsResp {
	if f.Known == nil {
		for i := range st.Stars {
			st.Stars[i].Explored = st.Stars[i].Explored || scanned[st.Stars[i].Designation]
		}
		return st
	}
	now := make([]localstate.KnownStar, len(st.Stars))
	for i, s := range st.Stars {
		now[i] = localstate.KnownStar{Designation: s.Designation, X: s.Position.X, Y: s.Position.Y, Explored: s.Explored || scanned[s.Designation]}
	}
	all, _ := f.Known.Merge(now)
	var out starsResp
	for _, s := range all {
		r := apiStar{Designation: s.Designation, Explored: s.Explored}
		r.Position.X, r.Position.Y = s.X, s.Y
		out.Stars = append(out.Stars, r)
	}
	return out
}

func project(st starsResp, visited map[string]bool) []game.Star {
	if len(st.Stars) == 0 {
		return nil
	}
	minX, maxX, minY, maxY := st.Stars[0].Position.X, st.Stars[0].Position.X, st.Stars[0].Position.Y, st.Stars[0].Position.Y
	for _, s := range st.Stars {
		minX, maxX = min(minX, s.Position.X), max(maxX, s.Position.X)
		minY, maxY = min(minY, s.Position.Y), max(maxY, s.Position.Y)
	}
	scale := func(v, lo, hi float64) float64 {
		if hi == lo {
			return 0.5
		}
		return 0.05 + 0.9*(v-lo)/(hi-lo)
	}
	out := make([]game.Star, 0, len(st.Stars))
	for _, s := range st.Stars {
		out = append(out, game.Star{
			Designation: s.Designation,
			X:           scale(s.Position.X, minX, maxX),
			Y:           scale(s.Position.Y, minY, maxY),
			LX:          s.Position.X,
			LY:          s.Position.Y,
			Explored:    s.Explored || visited[s.Designation],
			Visited:     visited[s.Designation],
		})
	}
	return out
}

func task(label, start, end string) *game.Task {
	s, e := parseTime(start), parseTime(end)
	if e.IsZero() {
		return nil
	}
	if s.IsZero() {
		s = e
	}
	return &game.Task{Label: label, StartedAt: s, EndsAt: e}
}

// parseTime accepts RFC 3339 and the naive ISO form some endpoints return; zero when empty or unknown.
func parseTime(v string) time.Time {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999", "2006-01-02T15:04:05"} {
		if t, err := time.Parse(layout, v); err == nil {
			return t
		}
	}
	return time.Time{}
}

// normalise maps capacity to 0..1 whether the API reports a fraction or a percentage.
func normalise(v float64) float64 {
	if v > 1 {
		v /= 100
	}
	return min(max(v, 0), 1)
}

// Text fields carry prose; headings are shown before bodies.
var (
	headingFields = []string{"title", "subject"}
	bodyFields    = []string{"body", "message", "text", "content", "description", "short_description"}
)

// textField returns the first non-empty string among keys.
func textField(p map[string]any, keys []string) string {
	for _, k := range keys {
		if v, ok := p[k].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// sentences phrase common events for the COMMS list; the first template whose fields are all present wins.
var sentences = map[string][]string{
	"ami.adopted":                   {"adopted {devices|count} devices"},
	"ami.assembling":                {"assembling {assembling_count} devices at {destination}"},
	"ami.launched":                  {"launched {devices_deployed} devices · directive {directive_status}", "launched {devices_deployed} devices"},
	"ami.released":                  {"released {devices|count} devices"},
	"ami.withdrawn":                 {"recalled {devices_recalled} devices"},
	"blueprint.unlocked":            {"{device_type} blueprint unlocked ({source})", "{device_type} blueprint unlocked"},
	"device.attached":               {"attached to {target_type|words} {target_code}"},
	"device.commented":              {"{replicant_name} commented at {location}: {comment}"},
	"device.compacting":             {"compacting, ready at {completes_at|clock}", "compacting"},
	"device.decommissioned":         {"decommissioned · recovered {resources_recovered|res}", "decommissioned"},
	"device.deployed":               {"deployed from {deployed_from}", "deployed"},
	"device.detached":               {"detached from {target_type|words} {target_code}"},
	"device.discovered":             {"found a {device_type|words} ({device_code})"},
	"device.stowed":                 {"stowed in {stowed_in}", "stowed"},
	"device.unfurling":              {"unfurling, ready at {completes_at|clock}", "unfurling"},
	"directive.cleared":             {"{previous_directive|words} directive cleared", "directive cleared"},
	"directive.completed":           {"{directive|words} directive completed"},
	"directive.paused":              {"{directive|words} directive paused"},
	"directive.resumed":             {"{directive|words} directive resumed"},
	"directive.set":                 {"{directive|words} directive set"},
	"diversion.activated":           {"propulsor locked onto {object_designation} ({size_class})", "propulsor locked onto {object_designation}"},
	"diversion.deactivated":         {"propulsor {device_code} deactivated", "propulsor deactivated"},
	"diversion.diverted":            {"{object_designation} {outcome}"},
	"diversion.impacted":            {"{object_designation} impacted"},
	"event.completed":               {"{event_type|words} at {location} completed · tier {tier}", "{event_type|words} completed"},
	"event.discovered":              {"event found at {location}: {title}", "event found: {title}"},
	"experience.gained":             {"+{amount} XP from {source}", "+{amount} XP"},
	"hub.activated":                 {"system hub active at {location}"},
	"hub.destroyed":                 {"system hub at {location} destroyed"},
	"hub.maintained":                {"hub repaired to {capacity}% · used {resources_consumed|res}", "hub repaired to {capacity}%"},
	"megastructure.contributed":     {"{accepted_count} devices contributed to {megastructure_designation}"},
	"mining.relocated":              {"moved from {old_site} to {new_site}", "moved to {new_site}"},
	"mining.resource_depleted":      {"{resource_type} ran out at {site} after {quantity_mined} mined", "{resource_type} ran out at {site}"},
	"mining.retargeted":             {"switched from {old_resource} to {new_resource}", "now mining {new_resource}"},
	"mining.started":                {"mining {resource_type} at {site}", "mining {resource_type}"},
	"mining.stopped":                {"stopped mining {resource_type} after {quantity_mined} mined", "stopped mining {resource_type}"},
	"multiplayer.replicant_entered": {"{replicant_name} entered the system"},
	"multiplayer.replicant_left":    {"{replicant_name} left the system"},
	"print.completed":               {"{device_type} printed"},
	"print.started":                 {"printing {device_type}"},
	"prospect.completed":            {"prospect from {origin} found {stars_generated} stars"},
	"relay.activated":               {"FTL relay active at {location}"},
	"replicant.transferred":         {"matrix moved from {old_host} to {new_host}"},
	"salvage.depleted":              {"salvage {site} is depleted", "salvage at {location} is depleted"},
	"salvage.discovered":            {"salvage found at {location}: {name}", "salvage found at {location}"},
	"scan.completed":                {"{scan_type} {scan_target} scanned", "{scan_target} scanned", "scan complete"},
	"scan.started":                  {"scanning {scan_type} {scan_target}, done in {eta_seconds|dur}", "scanning {scan_type} {scan_target}", "scanning {scan_target}"},
	"search.completed":              {"search of {search_target} complete"},
	"search.started":                {"searching {search_target}, done in {eta_seconds|dur}", "searching {search_target}"},
	"simulation.abandoned":          {"simulation {scenario_code|words} abandoned"},
	"simulation.completed":          {"simulation {scenario_code|words} completed in {score_seconds|dur}", "simulation {scenario_code|words} completed"},
	"simulation.expired":            {"simulation {scenario_code|words} expired"},
	"simulation.started":            {"simulation {scenario_code|words} started at {starting_star}", "simulation {scenario_code|words} started"},
	"site.depleted":                 {"{site} is depleted"},
	"story.awakened":                {"{new_replicant_name} awakened ({new_replicant_code})"},
	"story.hint":                    {"hint: {hint|words} at {planet}", "hint: {hint|words}"},
	"system.body_renamed":           {"{designation} renamed {new_name}"},
	"system.devices_halted":         {"{devices_halted} devices halted in {star}"},
	"system.entry_point_set":        {"entry point of {star} set to {entry_point}"},
	"system.impact_warning":         {"impact warning: object heading for {destination}, impact at {impact_eta|clock}", "impact warning at {destination}"},
	"system.object_diverted":        {"{object_designation} diverted away from {impact_target}"},
	"system.object_off_target":      {"{object_designation} pushed off course from {impact_target}"},
	"teleport.completed":            {"teleported to {destination_star}"},
	"teleport.failed":               {"teleport failed: {reason}"},
	"teleport.started":              {"teleporting from {source_star} to {destination_star}"},
	"trade.completed":               {"{trade_name} traded as {role} · {remaining_stock} left", "{trade_name} traded as {role}"},
	"trade.created":                 {"{name} listed · {stock} in stock", "{name} listed"},
	"trade.deleted":                 {"{name} removed · {remaining_stock} returned", "{name} removed"},
	"transport.collected":           {"collected {resources|res}", "collected {total}"},
	"transport.delivered":           {"delivered {resources|res}", "delivered {total}"},
	"travel.arrived":                {"arrived at {destination} from {origin}", "arrived at {destination}"},
	"travel.cancelled":              {"travel to {destination} cancelled", "travel cancelled"},
	"travel.departed":               {"{travel_type} to {destination}, arriving in {travel_time_seconds|dur}", "{travel_type} to {destination}"},
	"triangulation.complete":        {"triangulation of {signature} complete"},
	"triangulation.failed":          {"triangulation of {signature} failed: {reason|words}"},
	"triangulation.started":         {"triangulating {signature}, done at {completes_at|clock}", "triangulating {signature}"},
}

// sentence phrases an event from its templates; false when none fits the payload.
func sentence(name string, p map[string]any) (string, bool) {
	for _, tmpl := range sentences[name] {
		if s, ok := fill(tmpl, p); ok {
			return s, true
		}
	}
	return "", false
}

// eventSummary phrases an event as a sentence, falling back to the generic summary,
// and names any mission the event found.
func eventSummary(name string, p map[string]any) string {
	s, ok := sentence(name, p)
	if !ok {
		s = summary(withoutMission(p))
	}
	if m := mission(p); m != nil && name != "event.discovered" {
		s += " · event found: " + m.Title
	}
	return s
}

// eventDetail is the popup body: prose and nested values, else the sentence, else nothing,
// because every simple value is already listed in the header fields.
func eventDetail(name string, p map[string]any) string {
	if mission(p) != nil {
		p = withoutMission(p)
	}
	if d := detail(p); d != "" {
		return d
	}
	s, _ := sentence(name, p)
	return s
}

// fill replaces {key} with payload values, formatted by an optional |kind (see format);
// false when any key is missing or empty, so the next template is tried.
func fill(tmpl string, p map[string]any) (string, bool) {
	var b strings.Builder
	for {
		open := strings.IndexByte(tmpl, '{')
		if open < 0 {
			b.WriteString(tmpl)
			return b.String(), true
		}
		end := strings.IndexByte(tmpl[open:], '}')
		key, kind, _ := strings.Cut(tmpl[open+1:open+end], "|")
		v, ok := scalar(p[key])
		if kind == "count" || kind == "res" {
			v, ok = "", p[key] != nil
		}
		if !ok || (v == "" && kind == "") {
			return "", false
		}
		if v, ok = format(p[key], v, kind); !ok {
			return "", false
		}
		if key == "travel_type" {
			v = strings.ReplaceAll(v, "_", " ")
		}
		b.WriteString(tmpl[:open] + v)
		tmpl = tmpl[open+end+1:]
	}
}

// format applies a template's |kind to a payload value: dur (seconds as "3m 20s"), clock (a time as "15:22"),
// words (snake_case as words), count (items in a list or map), res (a resource map as "200 structural, 50 volatiles").
func format(raw any, v, kind string) (string, bool) {
	switch kind {
	case "":
		return v, true
	case "dur":
		secs, ok := raw.(float64)
		return game.Duration(time.Duration(secs+0.5) * time.Second), ok
	case "clock":
		t := parseTime(v)
		return t.Local().Format("15:04"), !t.IsZero()
	case "words":
		return strings.ReplaceAll(v, "_", " "), v != ""
	case "count":
		switch x := raw.(type) {
		case []any:
			return strconv.Itoa(len(x)), len(x) > 0
		case map[string]any:
			return strconv.Itoa(len(x)), len(x) > 0
		}
	case "res":
		m, _ := raw.(map[string]any)
		parts := make([]string, 0, len(m))
		for _, r := range resourceOrder(m) {
			if n, _ := scalar(m[r]); n != "" && n != "0" {
				parts = append(parts, n+" "+r)
			}
		}
		return strings.Join(parts, ", "), len(parts) > 0
	}
	return "", false
}

// summary is the one-line form for the COMMS list: a heading, else the first body line, else key=value pairs.
func summary(p map[string]any) string {
	if h := textField(p, headingFields); h != "" {
		return h
	}
	if b := textField(p, bodyFields); b != "" {
		line, _, _ := strings.Cut(b, "\n")
		return line
	}
	keys := make([]string, 0, len(p))
	for k := range p {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		if v, ok := scalar(p[k]); ok && v != "" {
			parts = append(parts, k+"="+v)
		}
	}
	return strings.Join(parts, " ")
}

// isText reports whether payload key k holds prose already shown as heading or body.
func isText(p map[string]any, k string) bool {
	v, ok := p[k].(string)
	return ok && strings.TrimSpace(v) != "" && (slices.Contains(headingFields, k) || slices.Contains(bodyFields, k))
}

// fields lists where the event happened, then every simple payload value, for the popup header.
func fields(replicantCode, star, location string, p map[string]any) [][2]string {
	var out [][2]string
	for _, kv := range [][2]string{{"replicant", replicantCode}, {"star", star}, {"location", location}} {
		if v := strings.TrimSpace(kv[1]); v != "" {
			out = append(out, [2]string{kv[0], v})
		}
	}
	keys := make([]string, 0, len(p))
	for k := range p {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	seen := map[string]bool{}
	for _, kv := range out {
		seen[kv[0]] = true
	}
	for _, k := range keys {
		label := strings.ReplaceAll(k, "_", " ")
		if label == "id" || label == "device" || label == "category" {
			label = "payload " + label
		}
		if isText(p, k) || seen[label] {
			continue
		}
		if v, ok := scalar(p[k]); ok && v != "" {
			out = append(out, [2]string{label, v})
			seen[label] = true
		}
	}
	return out
}

// detail is the popup body: heading and body as text, then any nested payload values as JSON.
func detail(p map[string]any) string {
	var sections []string
	if h := textField(p, headingFields); h != "" {
		sections = append(sections, h)
	}
	if b := textField(p, bodyFields); b != "" {
		sections = append(sections, b)
	}
	nested := map[string]any{}
	for k, v := range p {
		if _, ok := scalar(v); !ok {
			nested[k] = v
		}
	}
	if t := tree(nested, 0); t != "" {
		sections = append(sections, t)
	}
	return strings.Join(sections, "\n\n")
}

// scalar formats a JSON value on one line; false for objects and arrays.
// Whole numbers print without an exponent, because encoding/json decodes every number as float64.
func scalar(v any) (string, bool) {
	switch v := v.(type) {
	case map[string]any, []any:
		return "", false
	case nil:
		return "", true
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64), true
	case string:
		return strings.TrimSpace(v), true
	default:
		return fmt.Sprint(v), true
	}
}

// messageID is the inbox id a message event points at, or 0.
func messageID(p map[string]any) int64 {
	if v, ok := p["message_id"].(float64); ok && v > 0 {
		return int64(v)
	}
	return 0
}

func first(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
