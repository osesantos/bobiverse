package live

import (
	"cmp"
	"context"
	"net/url"
	"strconv"
	"strings"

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

// Location reads one body's details through the cache, like systems: events that change it drop the entry.
func (f *Feed) Location(ctx context.Context, code string) (game.Location, error) {
	r, err := fetch[locationResp](ctx, f, "locations/"+code, "/v1/locations/"+url.PathEscape(code), nil, ttlSystem)
	if err != nil && r.Location == "" && r.Planet == nil && r.Moon == nil && r.Belt == nil {
		return game.Location{}, err
	}
	return locationFrom(code, r), err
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
	res, _ := s["resources"].(map[string]any)
	for _, k := range resourceOrder(res) {
		v := res[k]
		if o, ok := v.(map[string]any); ok {
			v = cmp.Or(o["remaining"], o["availability"])
		}
		n, _ := scalar(v)
		site.Resources = append(site.Resources, [2]string{k, n})
	}
	pct, _ := s["resources_remaining_pct"].(map[string]any)
	for _, k := range resourceOrder(pct) {
		n, _ := scalar(pct[k])
		site.Resources = append(site.Resources, [2]string{k, n + "%"})
	}
	return site
}
