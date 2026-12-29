package live

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/osesantos/bobiverse/internal/game"
)

// locationResp is a non-star GET /v1/locations/{code}. Only the moon and belt shapes are documented;
// everything else is read leniently and skipped when absent.
type locationResp struct {
	Location      string           `json:"location"`
	Planet        map[string]any   `json:"planet"`
	Moon          map[string]any   `json:"moon"`
	Belt          map[string]any   `json:"belt"`
	Moons         []map[string]any `json:"moons"`
	Devices       []map[string]any `json:"devices"`
	Inventory     []map[string]any `json:"inventory"`
	ResourceSites []map[string]any `json:"resource_sites"`
	LocationEvent map[string]any   `json:"location_event"`
}

// ttlMined is how long details stay cached where your drones are mining, so sites and scarcity follow the depletion.
var ttlMined = time.Minute

func (f *Feed) miningAt(code string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, r := range f.snap.Replicants {
		if slices.ContainsFunc(r.Devices, func(d game.Device) bool { return d.Location == code && d.Activity == game.Mining }) {
			return true
		}
	}
	return false
}

// Location reads one body's details through the cache, like systems: events that change it drop the entry.
func (f *Feed) Location(ctx context.Context, code string) (game.Location, error) {
	ttl := ttlSystem
	if f.miningAt(code) {
		ttl = ttlMined
	}
	r, err := fetch[locationResp](ctx, f, "locations/"+code, "/v1/locations/"+url.PathEscape(code), nil, ttl)
	if err != nil && r.Location == "" && r.Planet == nil && r.Moon == nil && r.Belt == nil {
		return game.Location{}, err
	}
	loc := locationFrom(code, r)
	if slices.ContainsFunc(loc.Sites, inPercent) {
		loc.Sites = withAmounts(loc.Sites, f.salvageStarts(ctx, loc.Sites))
	}
	return loc, err
}

// ttlArchive caches archived event pages, which never change.
var ttlArchive = 24 * time.Hour

// salvageStarts reads the starting amounts of salvage sites from salvage.discovered events: the recent stream
// first, then up to ten archive pages (cached a day, they never change) while a site in percent is still missing.
func (f *Feed) salvageStarts(ctx context.Context, sites []game.Site) map[string]map[string]float64 {
	q := url.Values{"event": {"salvage.discovered"}, "limit": {"100"}}
	ev, _ := fetch[eventsResp](ctx, f, "events/salvage", "/v1/events", q, ttlSystem)
	start := discovered(ev)
	missing := func() bool {
		return slices.ContainsFunc(sites, func(s game.Site) bool { _, ok := start[s.Code]; return !ok && inPercent(s) })
	}
	for range 10 {
		id, ok := strings.CutPrefix(ev.NextCursor, "archive:")
		if !ok || !missing() {
			break
		}
		q.Set("cursor", ev.NextCursor)
		ev, _ = fetch[eventsResp](ctx, f, "events/salvage-archive/"+id, "/v1/events", q, ttlArchive)
		for code, res := range discovered(ev) {
			if _, seen := start[code]; !seen {
				start[code] = res
			}
		}
	}
	return start
}

// availability places the API's availability words on a 0..1 scale, like the belt scarcity gauge.
var availability = map[string]float64{"scarce": 0.2, "low": 0.4, "moderate": 0.6, "high": 0.8, "rich": 1}

func inPercent(s game.Site) bool {
	return slices.ContainsFunc(s.Resources, func(r game.SiteResource) bool { return strings.HasSuffix(r.Amount, "%") })
}

// discovered reads each salvage site's starting amounts from salvage.discovered events.
func discovered(ev eventsResp) map[string]map[string]float64 {
	out := map[string]map[string]float64{}
	for _, e := range ev.Events {
		res, _ := e.Payload["resources"].(map[string]any)
		code := str(e.Payload, "designation")
		for k, v := range res {
			if n, ok := v.(float64); ok && code != "" {
				if out[code] == nil {
					out[code] = map[string]float64{}
				}
				out[code][k] = n
			}
		}
	}
	return out
}

// withAmounts turns "50%" into "60/120" (left/start) for sites whose starting amounts are known.
// ponytail: assumes the API's percentage is of the discovered amount; close to the unit since the % is rounded.
func withAmounts(sites []game.Site, start map[string]map[string]float64) []game.Site {
	out := slices.Clone(sites)
	for i, s := range out {
		res := slices.Clone(s.Resources)
		for j, r := range res {
			if n, ok := start[s.Code][r.Resource]; ok && strings.HasSuffix(r.Amount, "%") {
				res[j].Amount = fmt.Sprintf("%.0f/%.0f", math.Round(n*r.Left), n)
			}
		}
		out[i].Resources = res
	}
	return out
}

func locationFrom(code string, r locationResp) game.Location {
	loc := game.Location{Code: cmp.Or(r.Location, code), Stock: map[string]int{}}
	body := r.Planet
	if body == nil {
		body = r.Moon
	}
	if body != nil {
		loc.Facts = bodyFacts(body)
		loc.LifeStage = str(body, "life_stage")
		if tags, ok := body["tags"].([]any); ok {
			for _, t := range tags {
				v, _ := scalar(t)
				loc.Tags = append(loc.Tags, v)
			}
		}
	}
	if b := r.Belt; b != nil {
		loc.Density = str(b, "density")
		res, _ := b["resources"].(map[string]any)
		for _, k := range resourceOrder(res) {
			v, _ := scalar(res[k])
			loc.Scarcity = append(loc.Scarcity, [2]string{k, v})
		}
		sites, _ := b["resource_sites"].([]any)
		for _, x := range sites {
			if m, ok := x.(map[string]any); ok {
				loc.Sites = append(loc.Sites, siteFrom(m))
			}
		}
	}
	for _, mn := range r.Moons {
		scanned, _ := mn["scanned"].(bool)
		loc.Moons = append(loc.Moons, game.Moon{Designation: str(mn, "designation"),
			Type: cmp.Or(str(mn, "type"), str(mn, "category"), str(mn, "location_type")), Scanned: scanned})
	}
	for _, s := range r.ResourceSites {
		loc.Sites = append(loc.Sites, siteFrom(s))
	}
	for _, d := range r.Devices {
		loc.Devices = append(loc.Devices, game.Device{Code: str(d, "device_code"), Type: str(d, "device_type"), Status: str(d, "status")})
	}
	for _, it := range r.Inventory {
		if q, ok := it["quantity"].(float64); ok {
			loc.Stock[cmp.Or(str(it, "resource_type"), str(it, "resource"))] += int(q)
		}
	}
	if r.LocationEvent != nil {
		loc.Mission = mission(map[string]any{"report": map[string]any{"location_event": r.LocationEvent}})
	}
	return loc
}

// bodyFacts lists the physical facts of a planet or moon that the API reported, labelled and in reading order.
func bodyFacts(b map[string]any) [][2]string {
	f := func(k string) (float64, bool) { v, ok := b[k].(float64); return v, ok }
	var out [][2]string
	add := func(label, value string) { out = append(out, [2]string{label, value}) }
	if t := strings.Trim(str(b, "type")+" · "+str(b, "category"), " ·"); t != "" {
		add("kind", strings.ReplaceAll(t, "_", " "))
	}
	if v, ok := f("mass_earth"); ok {
		add("mass", trim(v, 3)+" Earths")
	}
	if v, ok := f("radius_earth"); ok {
		add("radius", trim(v, 2)+" Earths")
	}
	if v, ok := f("surface_gravity"); ok {
		add("gravity", trim(v, 2)+" g")
	}
	if v, ok := f("surface_temp_c"); ok {
		add("surface", trim(v, 0)+" °C")
	}
	switch atmo, _ := b["atmosphere"].(bool); {
	case atmo:
		parts := []string{"yes"}
		if v, ok := f("atmo_pressure_atm"); ok {
			parts = append(parts, trim(v, 2)+" atm")
		}
		if v, ok := f("atmo_o2_pct"); ok {
			parts = append(parts, "O₂ "+trim(v, 0)+"%")
		}
		if t := str(b, "atmo_toxicity"); t != "" {
			parts = append(parts, "toxicity "+t)
		}
		add("atmosphere", strings.Join(parts, " · "))
	case b["atmosphere"] != nil:
		add("atmosphere", "none")
	}
	if v, ok := f("hydrosphere_pct"); ok {
		add("water", trim(v, 0)+"% of the surface")
	}
	if ocean, _ := b["has_subsurface_ocean"].(bool); ocean {
		add("ocean", "subsurface ocean")
	}
	if v, ok := f("orbital_period_hours"); ok {
		day := trim(v, 1) + " h"
		if locked, _ := b["tidally_locked"].(bool); locked {
			day += " · tidally locked"
		}
		add("orbit", day)
	}
	return out
}

// trim prints a float with at most digits decimals and no trailing zeros.
func trim(v float64, digits int) string {
	s := strconv.FormatFloat(v, 'f', digits, 64)
	if strings.Contains(s, ".") {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	if s == "-0" {
		s = "0"
	}
	return strings.Replace(s, "-", "−", 1)
}

type locationEventsResp struct {
	Events []map[string]any `json:"events"`
}

// LocationEvents reads the location events discovered at one body, as missions, through the cache.
func (f *Feed) LocationEvents(ctx context.Context, code string) ([]game.Mission, error) {
	r, err := fetch[locationEventsResp](ctx, f, "location-events/"+code, "/v1/locations/"+url.PathEscape(code)+"/events", nil, ttlSystem)
	out := make([]game.Mission, 0, len(r.Events))
	for _, ev := range r.Events {
		if m := mission(map[string]any{"report": map[string]any{"location_event": ev}}); m != nil {
			out = append(out, *m)
		}
	}
	return out, err
}

// siteFrom reads a resource site in each documented shape: plain amounts (salvage.discovered), objects with
// remaining (scan.completed), or resources_remaining_pct (asteroid docs).
func siteFrom(s map[string]any) game.Site {
	site := game.Site{Code: cmp.Or(str(s, "designation"), str(s, "site"), str(s, "name")), Kind: strings.ReplaceAll(str(s, "salvage_type"), "_", " ")}
	if str(s, "site_type") == "salvage" {
		site.Kind = cmp.Or(str(s, "name"), site.Kind)
	}
	res, _ := s["resources"].(map[string]any)
	for _, k := range resourceOrder(res) {
		r := game.SiteResource{Resource: k, Left: game.Unknown}
		r.Amount, _ = scalar(res[k])
		if o, ok := res[k].(map[string]any); ok {
			left, hasLeft := o["remaining"].(float64)
			start, hasStart := o["original"].(float64)
			switch level, isLevel := availability[str(o, "availability")]; {
			case hasLeft && hasStart && start > 0:
				r.Amount, r.Left = fmt.Sprintf("%.0f/%.0f", left, start), left/start
			case hasLeft:
				r.Amount, _ = scalar(left)
			case isLevel:
				r.Amount, r.Left = str(o, "availability"), level
			}
		}
		site.Resources = append(site.Resources, r)
	}
	pct, _ := s["resources_remaining_pct"].(map[string]any)
	for _, k := range resourceOrder(pct) {
		n, _ := pct[k].(float64)
		site.Resources = append(site.Resources, game.SiteResource{Resource: k, Amount: strconv.FormatFloat(n, 'f', -1, 64) + "%", Left: n / 100})
	}
	return site
}
