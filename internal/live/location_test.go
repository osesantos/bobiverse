package live

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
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
	if len(l.Sites) != 1 || l.Sites[0].Code != "CORJORYX-5-SITE-0" || l.Mission == nil || l.Mission.Title != "Electronics Shortage" {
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
	l := loc(t, "NUNKA-BELT-1", beltSites)
	if len(l.Sites) != 2 || l.Sites[0].Code != "NUNKA-BELT-1-SITE-0" || l.Sites[1].Code != "NUNKA-BELT-1-SITE-17" {
		t.Fatalf("sites = %+v", l.Sites)
	}
}

// siteShapes holds one site per documented resources shape: salvage.discovered amounts, scan.completed
// objects with remaining, and the asteroid docs' resources_remaining_pct.
const siteShapes = `{"location": "CORJORYX-1", "resource_sites": [
  {"designation": "CORJORYX-1-SAL-1", "name": "Wrecked Relay", "salvage_type": "wrecked_relay", "resources": {"volatiles": 120, "structural": 80}},
  {"designation": "NUNKA-BELT-1-SITE-17", "resources": {"carbon": {"availability": "high", "remaining": 0, "original": 20},
    "structural": {"availability": "moderate", "remaining": 57, "original": 57}}},
  {"designation": "DELTA-OBJ-3-SITE-0", "resources_remaining_pct": {"carbon": 100, "volatiles": 72}},
  {"designation": "CORJORYX-1-SAL-2"}]}`

func TestSiteResourcesFromEveryDocumentedShape(t *testing.T) {
	l := loc(t, "CORJORYX-1", siteShapes)
	want := []game.Site{
		{Code: "CORJORYX-1-SAL-1", Kind: "wrecked relay", Resources: []game.SiteResource{sr("structural", "80", game.Unknown), sr("volatiles", "120", game.Unknown)}},
		{Code: "NUNKA-BELT-1-SITE-17", Resources: []game.SiteResource{sr("structural", "57/57", 1), sr("carbon", "0/20", 0)}},
		{Code: "DELTA-OBJ-3-SITE-0", Resources: []game.SiteResource{sr("carbon", "100%", 1), sr("volatiles", "72%", 0.72)}},
		{Code: "CORJORYX-1-SAL-2"},
	}
	if len(l.Sites) != len(want) {
		t.Fatalf("sites = %+v", l.Sites)
	}
	for i, w := range want {
		if g := l.Sites[i]; g.Code != w.Code || g.Kind != w.Kind || !slices.Equal(g.Resources, w.Resources) {
			t.Fatalf("site %d = %+v, want %+v", i, g, w)
		}
	}
}

func TestSalvageAmountsComeFromDiscoveryTimesPercentLeft(t *testing.T) {
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.URL.Path+"?"+r.URL.RawQuery)
		switch r.URL.Path {
		case "/v1/locations/CORJORYX-1":
			_, _ = w.Write([]byte(`{"location": "CORJORYX-1", "resource_sites": [
				{"designation": "CORJORYX-1-SAL-1", "resources_remaining_pct": {"silicates": 50, "rares": 0}},
				{"designation": "CORJORYX-1-SAL-2", "resources_remaining_pct": {"carbon": 100}}]}`))
		case "/v1/events":
			_, _ = w.Write([]byte(`{"events": [{"event": "salvage.discovered", "location": "CORJORYX-1",
				"payload": {"designation": "CORJORYX-1-SAL-1", "resources": {"silicates": 120, "rares": 45}}}]}`))
		}
	}))
	defer srv.Close()
	now := time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	f := New(&replicant.Client{BaseURL: srv.URL, HTTP: srv.Client()}, "tok", localstate.NewCache(t.TempDir(), clock), clock)
	l, err := f.Location(context.Background(), "CORJORYX-1")
	if err != nil {
		t.Fatal(err)
	}
	if got := l.Sites[0].Resources; !slices.Equal(got, []game.SiteResource{sr("silicates", "60/120", 0.5), sr("rares", "0/45", 0)}) {
		t.Fatalf("SAL-1 = %v", got)
	}
	if got := l.Sites[1].Resources; !slices.Equal(got, []game.SiteResource{sr("carbon", "100%", 1)}) {
		t.Fatalf("a site without a discovery event keeps its percentage, got %v", got)
	}
	if len(calls) != 2 || !strings.Contains(calls[1], "event=salvage.discovered") {
		t.Fatalf("calls = %v", calls)
	}
}

func TestLocationsBeingMinedAreReadAgainWithinAMinute(t *testing.T) {
	calls := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls[r.URL.Path]++
		_, _ = w.Write([]byte(`{"location": "x"}`))
	}))
	defer srv.Close()
	now := time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	f := New(&replicant.Client{BaseURL: srv.URL, HTTP: srv.Client()}, "tok", localstate.NewCache(t.TempDir(), clock), clock)
	f.snap.Replicants = []game.Replicant{{Devices: []game.Device{{Code: "08115975", Location: "CORJORYX-1", Activity: game.Mining}}}}
	ctx := context.Background()
	_, _ = f.Location(ctx, "CORJORYX-1")
	_, _ = f.Location(ctx, "CORJORYX-2")
	now = now.Add(61 * time.Second)
	_, _ = f.Location(ctx, "CORJORYX-1")
	_, _ = f.Location(ctx, "CORJORYX-2")
	if calls["/v1/locations/CORJORYX-1"] != 2 || calls["/v1/locations/CORJORYX-2"] != 1 {
		t.Fatalf("a mined location should be read again after a minute, others stay cached: %v", calls)
	}
}

func TestDepletionDropsThePlace(t *testing.T) {
	for _, name := range []string{"salvage.depleted", "site.depleted", "mining.relocated", "mining.resource_depleted"} {
		if keys := invalidations[name](game.Event{Location: "CORJORYX-1"}); !slices.Contains(keys, "locations/CORJORYX-1") {
			t.Errorf("%s should drop the location, got %v", name, keys)
		}
	}
}

func sr(resource, amount string, left float64) game.SiteResource {
	return game.SiteResource{Resource: resource, Amount: amount, Left: left}
}

// TestSalvageStartsAreFoundInTheArchive uses the real CORJORYX-1 and salvage.discovered responses from 2026-12-29:
// SAL-2's discovery is in the stream, SAL-1's is older, behind the "archive:" next_cursor. The archive page is
// assumed to hold SAL-1's discovery in the same shape as SAL-2's (its amounts are made up).
func TestSalvageStartsAreFoundInTheArchive(t *testing.T) {
	planet, err := os.ReadFile("testdata/corjoryx-1.json")
	if err != nil {
		t.Fatal(err)
	}
	stream, err := os.ReadFile("testdata/salvage-discovered.json")
	if err != nil {
		t.Fatal(err)
	}
	archive := `{"events": [{"event": "salvage.discovered", "location": "CORJORYX-1", "payload": {"designation": "CORJORYX-1-SAL-1",
		"name": "Ejected Instrument Package", "resources": {"rares": 45, "silicates": 120, "volatiles": 80}, "salvage_type": "instrument_package"}}],
		"next_cursor": null, "previous_cursor": null}`
	calls := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.URL.Path + " " + r.URL.Query().Get("cursor")
		calls[key]++
		switch {
		case r.URL.Path == "/v1/locations/CORJORYX-1":
			_, _ = w.Write(planet)
		case r.URL.Query().Get("event") != "salvage.discovered":
			t.Errorf("salvage reads must keep the event filter: %s", r.URL)
		case r.URL.Query().Get("cursor") == "archive:228313838":
			_, _ = w.Write([]byte(archive))
		default:
			_, _ = w.Write(stream)
		}
	}))
	defer srv.Close()
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	f := New(&replicant.Client{BaseURL: srv.URL, HTTP: srv.Client()}, "tok", localstate.NewCache(t.TempDir(), clock), clock)
	l, err := f.Location(context.Background(), "CORJORYX-1")
	if err != nil {
		t.Fatal(err)
	}
	want := []game.Site{
		{Code: "CORJORYX-1-SAL-1", Kind: "Ejected Instrument Package", Resources: []game.SiteResource{sr("silicates", "120/120", 1), sr("volatiles", "80/80", 1), sr("rares", "0/45", 0)}},
		{Code: "CORJORYX-1-SAL-2", Kind: "Crashed Vessel", Resources: []game.SiteResource{sr("structural", "250/250", 1), sr("conductive", "167/167", 1), sr("carbon", "83/83", 1)}},
	}
	for i, w := range want {
		if g := l.Sites[i]; g.Code != w.Code || g.Kind != w.Kind || !slices.Equal(g.Resources, w.Resources) {
			t.Fatalf("site %d = %+v\nwant %+v", i, g, w)
		}
	}
	_, _ = f.Location(context.Background(), "CORJORYX-1")
	if calls["/v1/events archive:228313838"] != 1 {
		t.Fatalf("the archive page should be read once and then cached, calls = %v", calls)
	}
}

func TestBeltSitesShowAmountsLeftOfOriginal(t *testing.T) {
	l := loc(t, "NUNKA-BELT-1", `{"location":"NUNKA-BELT-1","belt":{"density":"moderate","resources":{"carbon":"high"},
		"resource_sites":[{"designation":"NUNKA-BELT-1-SITE-17","resources":{"structural":{"availability":"moderate","original":57,"remaining":40}}}]}}`)
	if len(l.Sites) != 1 || l.Sites[0].Resources[0].Amount != "40/57" {
		t.Fatalf("belt sites = %+v", l.Sites)
	}
}
