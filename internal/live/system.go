package live

import (
	"cmp"
	"context"
	"net/url"
	"slices"
	"sort"
	"time"

	"github.com/osesantos/bobiverse/internal/game"
)

// Systems change only through scans and rare events, so they are cached far longer than fleet state.
var ttlSystem = 10 * time.Minute

type distance struct {
	Designation string  `json:"designation"`
	AU          float64 `json:"distance_au"`
}

// systemResp is the system part shared by GET /v1/locations/{star} and POST /v1/replicants/{code}/scan.
type systemResp struct {
	Star struct {
		Designation   string  `json:"designation"`
		Name          string  `json:"name"`
		SpectralType  string  `json:"spectral_type"`
		TemperatureK  float64 `json:"temperature_k"`
		HabitableZone *struct {
			Inner float64 `json:"inner_au"`
			Outer float64 `json:"outer_au"`
		} `json:"habitable_zone"`
	} `json:"star"`
	SystemScanned *bool   `json:"system_scanned"`
	EntryPoint    string  `json:"entry_point"`
	Life          bool    `json:"life_detected"`
	MiningBonus   float64 `json:"mining_bonus_pct"`
	Planets       []struct {
		Designation string  `json:"designation"`
		Name        string  `json:"name"`
		Type        string  `json:"type"`
		AU          float64 `json:"orbital_distance_au"`
		Habitable   bool    `json:"in_habitable_zone"`
		Moons       int     `json:"moon_count"`
		Scanned     bool    `json:"scanned"`
		Salvage     []any   `json:"salvage"`
	} `json:"planets"`
	AsteroidBelt struct {
		Belts []struct {
			Designation string         `json:"designation"`
			Inner       float64        `json:"inner_radius_au"`
			Outer       float64        `json:"outer_radius_au"`
			Density     string         `json:"density"`
			Resources   map[string]any `json:"resources"`
		} `json:"belts"`
	} `json:"asteroid_belt"`
	OuterSystem struct {
		Kuiper *distance `json:"kuiper"`
		Oort   *distance `json:"oort"`
	} `json:"outer_system"`
	Stations []struct {
		Name string `json:"name"`
	} `json:"stations"`
	Shops []struct {
		Name string `json:"shop_name"`
	} `json:"shops"`
	Events []struct {
		Title string `json:"title"`
	} `json:"active_location_events"`
}

// systemFrom maps the wire shape onto game.System; star is the fallback designation when the payload omits it.
func systemFrom(star string, r systemResp) game.System {
	s := game.System{
		Star: first(r.Star.Designation, star), Name: r.Star.Name, Spectral: r.Star.SpectralType, TempK: int(r.Star.TemperatureK),
		Scanned: r.SystemScanned == nil || *r.SystemScanned, EntryPoint: r.EntryPoint, Life: r.Life, MiningBonus: r.MiningBonus,
	}
	if hz := r.Star.HabitableZone; hz != nil {
		s.HabInner, s.HabOuter = hz.Inner, hz.Outer
	}
	for _, p := range r.Planets {
		s.Bodies = append(s.Bodies, game.Body{Designation: p.Designation, Name: p.Name, Kind: game.Planet, Type: p.Type,
			AU: p.AU, Moons: p.Moons, Habitable: p.Habitable, Scanned: p.Scanned, Salvage: len(p.Salvage), SalvageSites: siteNames(p.Salvage)})
	}
	for _, b := range r.AsteroidBelt.Belts {
		body := game.Body{Designation: b.Designation, Kind: game.Belt, Type: "asteroid belt", AU: b.Inner, AUOuter: b.Outer, Density: b.Density, Scanned: true}
		for _, res := range resourceOrder(b.Resources) {
			v, _ := scalar(b.Resources[res])
			body.Resources = append(body.Resources, [2]string{res, v})
		}
		s.Bodies = append(s.Bodies, body)
	}
	for kind, d := range map[game.BodyKind]*distance{game.Kuiper: r.OuterSystem.Kuiper, game.Oort: r.OuterSystem.Oort} {
		if d != nil {
			s.Bodies = append(s.Bodies, game.Body{Designation: d.Designation, Kind: kind, Type: string(kind), AU: d.AU})
		}
	}
	sort.SliceStable(s.Bodies, func(i, j int) bool { return s.Bodies[i].AU < s.Bodies[j].AU })
	for _, x := range r.Stations {
		s.Stations = append(s.Stations, x.Name)
	}
	for _, x := range r.Shops {
		s.Shops = append(s.Shops, x.Name)
	}
	for _, x := range r.Events {
		s.Events = append(s.Events, x.Title)
	}
	return s
}

// resourceOrder lists the known resources first, then any others alphabetically.
func resourceOrder(m map[string]any) []string {
	known := []string{"structural", "conductive", "silicates", "carbon", "volatiles", "rares"}
	var out, extra []string
	for _, k := range known {
		if _, ok := m[k]; ok {
			out = append(out, k)
		}
	}
	for k := range m {
		if !slices.Contains(known, k) {
			extra = append(extra, k)
		}
	}
	sort.Strings(extra)
	return append(out, extra...)
}

// System reads one star system through the cache: one GET at most every ttlSystem.
func (f *Feed) System(ctx context.Context, star string) (game.System, error) {
	r, err := fetch[systemResp](ctx, f, "systems/"+star, "/v1/locations/"+url.PathEscape(star), nil, ttlSystem)
	if err != nil && r.Star.Designation == "" && len(r.Planets) == 0 {
		return game.System{}, err
	}
	return systemFrom(star, r), err
}

// siteNames reads salvage designations leniently: the entry shape is undocumented, so objects and plain strings both count.
func siteNames(entries []any) []string {
	var out []string
	for _, e := range entries {
		name, _ := e.(string)
		if o, ok := e.(map[string]any); ok {
			name = cmp.Or(str(o, "designation"), str(o, "site"))
		}
		if name != "" {
			out = append(out, name)
		}
	}
	return out
}
