package live

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/osesantos/bobiverse/internal/game"
	"github.com/osesantos/bobiverse/internal/localstate"
	"github.com/osesantos/bobiverse/internal/replicant"
)

// docsMoon and docsBelt are the examples from https://replicant.space/docs/api/locations/.
const docsMoon = `{"moon": {"atmo_o2_pct": null, "atmo_pressure_atm": null, "atmo_toxicity": null, "atmosphere": false, "biosphere_index": null,
  "category": "frozen", "density_gcc": 2.61, "designation": "DELTA-3-1", "has_subsurface_ocean": false, "hydrosphere_pct": null,
  "life_stage": "none", "location_type": "rocky", "mass_earth": 0.005969, "name": null, "orbital_distance_km": 27567.1,
  "orbital_period_hours": 48.31, "radius_earth": 0.2328, "scanned": true, "surface_gravity": 0.1101, "surface_temp_c": -111.0,
  "surface_temp_k": 162.0, "tags": ["cratered", "rocky"], "tectonic_index": null, "tidally_locked": true, "type": "rocky"}}`

const docsBelt = `{"location_type": "belt", "location": "TARAZEDAR-BELT-1", "belt": {"density": "sparse", "designation": "TARAZEDAR-BELT-1",
  "inner_radius_au": 0.6, "outer_radius_au": 0.9, "resources": {"carbon": "rich", "conductive": "scarce", "rares": "low",
  "silicates": "low", "structural": "moderate", "volatiles": "high"}}, "devices": [], "inventory": [], "resource_sites": []}`

// assumedPlanet guesses the undocumented parts (moons, devices, inventory, sites) from the spec's field names.
const assumedPlanet = `{"location": "CORJORYX-5", "planet": {"type": "terrestrial", "category": "temperate", "surface_gravity": 0.94,
  "surface_temp_c": -12.4, "atmosphere": true, "atmo_pressure_atm": 0.61, "atmo_o2_pct": 4, "life_stage": "primitive", "tags": ["tectonic"]},
  "moons": [{"designation": "CORJORYX-5-1", "type": "rocky", "scanned": false}],
  "devices": [{"device_code": "46720931", "device_type": "survey_drone", "status": "scanning"}],
  "inventory": [{"resource_type": "conductive", "quantity": 40}],
  "resource_sites": [{"designation": "CORJORYX-5-SITE-0", "resource_type": "rares"}],
  "location_event": {"designation": "CORJORYX-5-EVT-001", "title": "Electronics Shortage", "tier": 1, "location": "CORJORYX-5",
    "criteria": [{"resources": {"conductive": 250}}]}}`

func loc(t *testing.T, code, raw string) game.Location {
	var r locationResp
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		t.Fatal(err)
	}
	return locationFrom(code, r)
}

func TestMoonFactsFromDocs(t *testing.T) {
	l := loc(t, "DELTA-3-1", docsMoon)
	want := [][2]string{{"kind", "rocky · frozen"}, {"mass", "0.006 Earths"}, {"radius", "0.23 Earths"}, {"gravity", "0.11 g"},
		{"surface", "−111 °C"}, {"atmosphere", "none"}, {"orbit", "48.3 h · tidally locked"}}
	if !slices.Equal(l.Facts, want) {
		t.Fatalf("facts:\n%v\nwant:\n%v", l.Facts, want)
	}
	if l.LifeStage != "none" || !slices.Equal(l.Tags, []string{"cratered", "rocky"}) {
		t.Fatalf("life/tags = %q %v", l.LifeStage, l.Tags)
	}
}

func TestBeltScarcityFromDocs(t *testing.T) {
	l := loc(t, "TARAZEDAR-BELT-1", docsBelt)
	if l.Density != "sparse" || l.Scarcity[0] != [2]string{"structural", "moderate"} || len(l.Scarcity) != 6 || len(l.Facts) != 0 {
		t.Fatalf("belt = %+v", l)
	}
}

func TestPlanetExtras(t *testing.T) {
	l := loc(t, "CORJORYX-5", assumedPlanet)
	if !slices.Contains(l.Facts, [2]string{"atmosphere", "yes · 0.61 atm · O₂ 4%"}) || l.LifeStage != "primitive" {
		t.Fatalf("facts = %v", l.Facts)
	}
	if len(l.Moons) != 1 || l.Moons[0].Designation != "CORJORYX-5-1" || l.Devices[0].Status != "scanning" || l.Stock["conductive"] != 40 {
		t.Fatalf("extras = %+v", l)
	}
	if !slices.Equal(l.Sites, []string{"CORJORYX-5-SITE-0 rares"}) || l.Mission == nil || l.Mission.Title != "Electronics Shortage" {
		t.Fatalf("sites/mission = %v %+v", l.Sites, l.Mission)
	}
}

func TestArrivalDropsThePlaceDetails(t *testing.T) {
	now := time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC)
	f := newFeed(t, newFakeAPI(t), &now)
	_ = f.cache.Put("locations/CORJORYX-5", map[string]any{}, time.Hour)
	_ = f.cache.Put("systems/CORJORYX", map[string]any{}, time.Hour)
	f.watchEvents(nil)
	f.watchEvents([]game.Event{{ID: "1", Name: "travel.arrived", Star: "CORJORYX", Location: "CORJORYX-5"}})
	var v map[string]any
	if _, ok, _ := f.cache.Get("locations/CORJORYX-5", &v); ok {
		t.Fatal("an arrival should drop that location's details")
	}
	if _, ok, _ := f.cache.Get("systems/CORJORYX", &v); !ok {
		t.Fatal("an arrival should not drop the whole system")
	}
}

func TestLocationEventsListAndInvalidation(t *testing.T) {
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Path != "/v1/locations/CORJORYX-5/events" {
			t.Errorf("path %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"events": [{"designation": "CORJORYX-5-EVT-001", "title": "Electronics Shortage", "tier": 1, "status": "active",
			"location": "CORJORYX-5", "criteria": [{"resources": {"conductive": 250}}], "rewards": {"xp": 500}}]}`))
	}))
	defer srv.Close()
	now := time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	f := New(&replicant.Client{BaseURL: srv.URL, HTTP: srv.Client()}, "tok", localstate.NewCache(t.TempDir(), clock), clock)
	ms, err := f.LocationEvents(context.Background(), "CORJORYX-5")
	if err != nil || len(ms) != 1 || ms[0].Title != "Electronics Shortage" || ms[0].Status != "active" || ms[0].RewardXP != 500 {
		t.Fatalf("missions = %+v, %v", ms, err)
	}
	_, _ = f.LocationEvents(context.Background(), "CORJORYX-5")
	f.watchEvents(nil)
	f.watchEvents([]game.Event{{ID: "9", Name: "event.discovered", Star: "CORJORYX", Location: "CORJORYX-5"}})
	_, _ = f.LocationEvents(context.Background(), "CORJORYX-5")
	if calls != 2 {
		t.Fatalf("cached once, then refetched after a new event.discovered: calls = %d", calls)
	}
}

// beltSites follows the resource_sites shape from the scan.completed catalogue payload.
const beltSites = `{"location": "NUNKA-BELT-1", "belt": {"designation": "NUNKA-BELT-1"}, "resource_sites": [
  {"designation": "NUNKA-BELT-1-SITE-0", "name": "NUNKA-BELT-1 Site 0"},
  {"designation": "NUNKA-BELT-1-SITE-17", "name": "NUNKA-BELT-1 Site 17", "resources": {"structural": {"remaining": 57}}}]}`

func TestLocationKeepsSiteDesignations(t *testing.T) {
	if l := loc(t, "NUNKA-BELT-1", beltSites); !slices.Equal(l.SiteCodes, []string{"NUNKA-BELT-1-SITE-0", "NUNKA-BELT-1-SITE-17"}) {
		t.Fatalf("site codes = %v", l.SiteCodes)
	}
}
