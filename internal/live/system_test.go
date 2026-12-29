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

// scanCorjoryx is the real scan response from 2026-12-29, trimmed, plus star and a second planet.
const scanCorjoryx = `{
  "active_location_events": [],
  "asteroid_belt": {"belts": [{"density": "dense", "designation": "CORJORYX-BELT-1", "inner_radius_au": 1.06, "outer_radius_au": 1.6,
      "resources": {"carbon": "moderate", "conductive": "moderate", "rares": "low", "silicates": "high", "structural": "high", "volatiles": "moderate"}}],
    "present": true},
  "entry_point": "CORJORYX-1-L4",
  "info": [],
  "life_detected": false,
  "mining_bonus_pct": 0,
  "outer_system": {"kuiper": {"designation": "CORJORYX-KUIPER", "distance_au": 19.32}, "oort": {"designation": "CORJORYX-OORT", "distance_au": 2675.65}},
  "planets": [
    {"designation": "CORJORYX-2", "in_habitable_zone": true, "moon_count": 0, "name": null, "orbital_distance_au": 0.9, "scanned": true, "type": "ocean"},
    {"designation": "CORJORYX-1", "in_habitable_zone": false, "moon_count": 1, "name": null, "orbital_distance_au": 0.081, "scanned": false, "type": "terrestrial"}],
  "star": {"designation": "CORJORYX", "spectral_type": "K", "temperature_k": 4820, "habitable_zone": {"inner_au": 0.7, "outer_au": 1.2}}
}`

func TestSystemFromRealScan(t *testing.T) {
	var r systemResp
	if err := json.Unmarshal([]byte(scanCorjoryx), &r); err != nil {
		t.Fatal(err)
	}
	s := systemFrom("CORJORYX", r)
	if s.Star != "CORJORYX" || s.Spectral != "K" || s.TempK != 4820 || s.HabInner != 0.7 || !s.Scanned || s.EntryPoint != "CORJORYX-1-L4" {
		t.Fatalf("system = %+v", s)
	}
	var order []string
	for _, b := range s.Bodies {
		order = append(order, b.Designation)
	}
	want := []string{"CORJORYX-1", "CORJORYX-2", "CORJORYX-BELT-1", "CORJORYX-KUIPER", "CORJORYX-OORT"}
	if len(order) != len(want) {
		t.Fatalf("bodies = %v", order)
	}
	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("bodies should sort outwards: %v", order)
		}
	}
	belt := s.Bodies[2]
	if belt.Kind != game.Belt || belt.AUOuter != 1.6 || belt.Density != "dense" || belt.Resources[0] != [2]string{"structural", "high"} || len(belt.Resources) != 6 {
		t.Fatalf("belt = %+v", belt)
	}
	if p := s.Bodies[0]; p.Moons != 1 || p.Scanned || p.Type != "terrestrial" {
		t.Fatalf("planet = %+v", p)
	}
}

func TestSystemIsCachedForTenMinutes(t *testing.T) {
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Path != "/v1/locations/CORJORYX" {
			t.Errorf("path %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"system_scanned": false, "star": {"designation": "CORJORYX"}}`))
	}))
	defer srv.Close()
	now := time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	f := New(&replicant.Client{BaseURL: srv.URL, HTTP: srv.Client()}, "tok", localstate.NewCache(t.TempDir(), clock), clock)
	s, err := f.System(context.Background(), "CORJORYX")
	if err != nil || s.Scanned {
		t.Fatalf("system = %+v, %v", s, err)
	}
	now = now.Add(9 * time.Minute)
	_, _ = f.System(context.Background(), "CORJORYX")
	if calls != 1 {
		t.Fatalf("a system read within 10 minutes should come from the cache, calls = %d", calls)
	}
}

func TestSystemKeepsSalvageSiteDesignations(t *testing.T) {
	var r systemResp
	payload := `{"planets": [{"designation": "SOL-4", "salvage": [
		{"designation": "SOL-4-SAL-1", "name": "Wrecked Relay", "salvage_type": "wrecked_relay"},
		{"site": "SOL-4-SAL-2"}, "SOL-4-SAL-3", {"salvage_type": "unnamed"}]}]}`
	if err := json.Unmarshal([]byte(payload), &r); err != nil {
		t.Fatal(err)
	}
	b := systemFrom("SOL", r).Bodies[0]
	if b.Salvage != 4 || !slices.Equal(b.SalvageSites, []string{"SOL-4-SAL-1", "SOL-4-SAL-2", "SOL-4-SAL-3"}) {
		t.Fatalf("salvage = %d %v", b.Salvage, b.SalvageSites)
	}
}
