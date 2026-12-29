package live

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/osesantos/bobiverse/internal/game"
	"github.com/osesantos/bobiverse/internal/localstate"
	"github.com/osesantos/bobiverse/internal/replicant"
)

// Fixtures use the field names from the OpenAPI spec, plus an unknown field to prove it is ignored.
var fixtures = map[string]string{
	"/v1/accounts/me": `{"email":"bob@example.com","name":"Bob","replicants":[{"replicant_code":"57F0F6C8","name":"bob-1","current_star":"SOL"}],"new_field":true}`,
	"/v1/replicants/57F0F6C8": `{"replicant_code":"57F0F6C8","name":"bob-1","location":"SOL-OORT","hosted_device_code":"F54FA154",
		"travel":{"destination":"SOL-BELT-1","departed_at":"2026-12-28T12:00:00+00:00","arrives_at":"2026-12-28T12:01:00+00:00"}}`,
	"/v1/devices": `{"devices":[
		{"device_code":"F54FA154","device_type":"heaven_vessel","replicant_code":"57F0F6C8","location":"SOL-OORT","operational_capacity":80,"status":"travelling","features":["cruise","surge","stow"],"stow_used":2,"stow_capacity":6,"travel":{"destination":"SOL-BELT-1","departed_at":"2026-12-28T12:00:00+00:00","arrives_at":"2026-12-28T12:01:00+00:00"}},
		{"device_code":"A1B2C3D4","device_type":"mining_drone","replicant_code":"57F0F6C8","location":"SOL-BELT-1","mining":{"resource_type":"carbon"},"available_commands":["retarget","deactivate"]}]}`,
	"/v1/inventory": `{"locations":[{"location":"SOL-BELT-1","items":[{"resource_type":"carbon","quantity":25},{"resource_type":"structural","quantity":100}]},
		{"location":"SOL-4","items":[{"resource_type":"carbon","quantity":5}]}]}`,
	"/v1/events": `{"events":[
		{"id":"1-0","category":"mining","event":"mining.started","device_code":"A1B2C3D4","payload":{"resource_type":"carbon","site":"SOL-BELT-1-SITE-3"},"created_at":"2026-12-28T11:00:00Z"},
		{"id":"2-0","category":"travel","event":"travel.departed","device_code":"F54FA154","payload":{"destination":"SOL-BELT-1"},"created_at":"2026-12-28T12:00:00.123456"}]}`,
	"/v1/replicants/57F0F6C8/stars": `{"stars":[{"designation":"SOL","explored":false,"position":{"x":0,"y":0,"z":0}},{"designation":"PORRAMA","explored":true,"position":{"x":10,"y":-5,"z":2}}]}`,
	"/v1/blueprints": `{"blueprints":[{"device_type":"survey_drone","print_time":300,"resources":{"carbon":10,"conductive":30},"features":["cruise","survey","stow"]},
		{"device_type":"mining_drone","short_description":"Mines a belt.","print_time":600,"resources":{"carbon":25,"structural":100},"cargo_capacity":0}]}`,
	"/v1/tutorials": `{"tutorials":[{"name":"Exploration","order":2,"completed":false},{"name":"Bootstrap","order":1,"completed":true}]}`,
}

type fakeAPI struct {
	srv    *httptest.Server
	calls  atomic.Int64
	status atomic.Int64
}

func newFakeAPI(t *testing.T) *fakeAPI {
	f := &fakeAPI{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.calls.Add(1)
		if r.Header.Get("Authorization") != "Bearer tok" || r.Method != http.MethodGet {
			t.Errorf("bad request %s auth=%q", r.Method, r.Header.Get("Authorization"))
		}
		if s := f.status.Load(); s != 0 {
			w.Header().Set("Retry-After", "30")
			w.WriteHeader(int(s))
			_, _ = w.Write([]byte(`{"error":"nope"}`))
			return
		}
		body, ok := fixtures[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func newFeed(t *testing.T, api *fakeAPI, now *time.Time) *Feed {
	clock := func() time.Time { return *now }
	client := &replicant.Client{BaseURL: api.srv.URL, HTTP: api.srv.Client()}
	f := New(client, "tok", localstate.NewCache(t.TempDir(), clock), clock)
	f.once.Do(func() {}) // tests drive Refresh themselves; never start the background loop
	return f
}

func TestMapsAPIIntoSnapshot(t *testing.T) {
	now := time.Date(2026, 12, 28, 12, 0, 30, 0, time.UTC)
	f := newFeed(t, newFakeAPI(t), &now)
	f.Refresh(context.Background())
	s := f.Snapshot(now)

	if s.Sync.LastError != "" || !s.Sync.Connected || s.Sync.Source != "local" {
		t.Fatalf("sync = %+v", s.Sync)
	}
	r := s.Replicants[0]
	if r.Code != "57F0F6C8" || r.Activity != game.Traveling || r.Hull != 0.8 || r.Energy != game.Unknown {
		t.Fatalf("replicant = %+v", r)
	}
	if r.Task == nil || r.Task.Progress(now) != 0.5 {
		t.Fatalf("travel task = %+v", r.Task)
	}
	if len(r.Devices) != 2 || !r.Devices[0].Host || r.Devices[0].Code != "F54FA154" || r.Devices[1].Activity != game.Mining || r.Devices[1].Resource != "carbon" {
		t.Fatalf("the host vessel should come first, then the drones: %+v", r.Devices)
	}
	if h := r.Devices[0]; h.Status != "travelling" || h.Capacity != 0.8 || h.StowCap != 6 || h.Task == nil || len(h.Features) != 3 {
		t.Fatalf("device details should map through: %+v", h)
	}
	if r.Devices[1].Capacity != game.Unknown {
		t.Fatal("a missing capacity should be Unknown")
	}
	if !slices.Equal(r.Devices[1].Commands, []string{"retarget", "deactivate"}) || r.Devices[0].Commands != nil {
		t.Fatalf("available_commands should map through, nil when absent: %+v", r.Devices)
	}
	if s.Inventory["carbon"] != 30 || s.Inventory["structural"] != 100 {
		t.Fatalf("inventory = %v", s.Inventory)
	}
	if s.LocalInventory["SOL-BELT-1"]["carbon"] != 25 || s.LocalInventory["SOL-4"]["carbon"] != 5 {
		t.Fatalf("local inventory = %v", s.LocalInventory)
	}
	if len(s.Blueprints) != 2 || s.Blueprints[0].DeviceType != "mining_drone" || s.Blueprints[0].PrintTime != 10*time.Minute || s.Blueprints[0].Cost["structural"] != 100 {
		t.Fatalf("blueprints should map and sort by name: %+v", s.Blueprints)
	}
	if s.Events[0].ID != "2-0" || s.Events[1].Summary != "mining carbon at SOL-BELT-1-SITE-3" || !slices.Contains(s.Events[1].Fields, [2]string{"site", "SOL-BELT-1-SITE-3"}) {
		t.Fatalf("events = %+v", s.Events)
	}
	near := func(a, b float64) bool { return math.Abs(a-b) < 1e-9 }
	if len(s.Stars) != 2 || !s.Stars[0].Visited || !near(s.Stars[0].X, 0.05) || !near(s.Stars[1].X, 0.95) || !near(s.Stars[0].Y, 0.95) {
		t.Fatalf("stars = %+v", s.Stars)
	}
	if s.Objectives[0].Title != "Bootstrap" || !s.Objectives[0].Done {
		t.Fatalf("objectives = %+v", s.Objectives)
	}
}

// withBudget turns on the client's rate budget for tests that check usage or the 429 pause.
func withBudget(f *Feed, now *time.Time) {
	f.api.(*replicant.Client).Budget = replicant.NewBudget(func() time.Time { return *now })
}

func TestCacheAvoidsCallsWithinTTL(t *testing.T) {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	api := newFakeAPI(t)
	f := newFeed(t, api, &now)
	withBudget(f, &now)
	f.Refresh(context.Background())
	first := api.calls.Load()
	if first != 8 {
		t.Fatalf("first refresh made %d calls, want 8", first)
	}
	now = now.Add(5 * time.Second)
	f.Refresh(context.Background())
	if api.calls.Load() != first {
		t.Fatalf("refresh within TTL made %d extra calls", api.calls.Load()-first)
	}
	now = now.Add(20 * time.Second)
	f.Refresh(context.Background())
	if extra := api.calls.Load() - first; extra != 2 {
		t.Fatalf("after 25s want only replicant and events refetched, got %d calls", extra)
	}
	s := f.Snapshot(now)
	if s.Sync.CacheHits == 0 || s.Sync.APICalls != 10 || s.Sync.RateUsed != 10 {
		t.Fatalf("sync = %+v", s.Sync)
	}
}

func TestErrorsKeepLastKnownState(t *testing.T) {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	api := newFakeAPI(t)
	f := newFeed(t, api, &now)
	f.Refresh(context.Background())
	api.status.Store(500)
	now = now.Add(time.Hour)
	f.Refresh(context.Background())
	s := f.Snapshot(now)
	if s.Sync.Connected || s.Sync.LastError == "" {
		t.Fatal("an API error should mark the link down")
	}
	if len(s.Replicants) != 1 || s.Inventory["carbon"] != 30 {
		t.Fatal("stale cached data should still be shown")
	}
}

func TestRateLimitPausesFetching(t *testing.T) {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	api := newFakeAPI(t)
	api.status.Store(429)
	f := newFeed(t, api, &now)
	withBudget(f, &now)
	f.Refresh(context.Background())
	after429 := api.calls.Load()
	now = now.Add(10 * time.Second)
	f.Refresh(context.Background())
	if api.calls.Load() != after429 {
		t.Fatal("no calls should be made while paused by Retry-After")
	}
	if s := f.Snapshot(now).Sync; !strings.Contains(s.LastError, "rate limited") || int64(s.APICalls) != after429 {
		t.Fatal("pause should be visible")
	}
	api.status.Store(0)
	now = now.Add(30 * time.Second)
	f.Refresh(context.Background())
	if api.calls.Load() == after429 {
		t.Fatal("fetching should resume after Retry-After")
	}
}

func TestRemoteReadsBobdSnapshot(t *testing.T) {
	up := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !up || r.URL.Path != SnapshotPath {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		_ = json.NewEncoder(w).Encode(game.Snapshot{Account: "bob", Replicants: []game.Replicant{{Code: "57F0F6C8"}}})
	}))
	defer srv.Close()
	r := NewRemote(srv.URL+"/", time.Now)
	r.Refresh(context.Background())
	s := r.snap
	if !s.Sync.Connected || s.Sync.Source != "bobd" || s.Replicants[0].Code != "57F0F6C8" {
		t.Fatalf("snapshot = %+v", s)
	}
	up = false
	r.Refresh(context.Background())
	if r.snap.Sync.Connected || len(r.snap.Replicants) != 1 {
		t.Fatal("bobd down should keep the last snapshot and mark the link down")
	}
}

func TestCloseWithoutStart(t *testing.T) {
	now := time.Now()
	if err := newFeed(t, newFakeAPI(t), &now).Close(); err != nil {
		t.Fatal(err)
	}
	if err := NewRemote("http://127.0.0.1:1", time.Now).Close(); err != nil {
		t.Fatal(err)
	}
}

func TestBackgroundLoopStartsAndStops(t *testing.T) {
	api := newFakeAPI(t)
	client := &replicant.Client{BaseURL: api.srv.URL, HTTP: api.srv.Client()}
	f := New(client, "tok", localstate.NewCache(t.TempDir(), time.Now), time.Now)
	f.Snapshot(time.Now())
	deadline := time.Now().Add(2 * time.Second)
	for api.calls.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if err := f.Close(); err != nil || api.calls.Load() == 0 {
		t.Fatalf("loop never fetched (calls=%d, err=%v)", api.calls.Load(), err)
	}
	stopped := api.calls.Load()
	time.Sleep(50 * time.Millisecond)
	if api.calls.Load() != stopped {
		t.Fatal("loop kept fetching after Close")
	}
}

func TestMessageEventsReadAsText(t *testing.T) {
	p := map[string]any{"title": "Welcome to Replicant Space", "body": "Line one.\nLine two is longer.", "message_id": 1424618.0, "message_type": "account"}
	if got := summary(p); got != "Welcome to Replicant Space" {
		t.Fatalf("summary = %q", got)
	}
	d := detail(p)
	if d != "Welcome to Replicant Space\n\nLine one.\nLine two is longer." {
		t.Fatalf("detail should be title and body only, as text:\n%s", d)
	}
	f := fields("46B758F7", "", "", p)
	want := [][2]string{{"replicant", "46B758F7"}, {"message id", "1424618"}, {"message type", "account"}}
	if !slices.Equal(f, want) {
		t.Fatalf("fields = %v, want %v", f, want)
	}
	if messageID(p) != 1424618 || messageID(map[string]any{}) != 0 {
		t.Fatal("message_id should map to MessageID")
	}
	if got := summary(map[string]any{"body": "First line\nsecond"}); got != "First line" {
		t.Fatalf("without a title the summary is the first body line, got %q", got)
	}
	if got := summary(map[string]any{"quantity": 1200.0, "resource_type": "carbon"}); got != "quantity=1200 resource_type=carbon" {
		t.Fatalf("non-text payloads keep key=value with plain numbers, got %q", got)
	}
}

func TestNestedPayloadBecomesATree(t *testing.T) {
	p := map[string]any{"destination": "SOL-BELT-1", "legs": []any{map[string]any{"leg": 1.0}}}
	if f := fields("", "SOL", "", p); !slices.Equal(f, [][2]string{{"star", "SOL"}, {"destination", "SOL-BELT-1"}}) {
		t.Fatalf("fields = %v", f)
	}
	if d := detail(p); d != "legs:\n  - leg: 1" {
		t.Fatalf("only nested values belong in the detail, as a readable tree:\n%s", d)
	}
}

func TestInvalidateRefetchesOnlyThoseKeys(t *testing.T) {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	api := newFakeAPI(t)
	f := newFeed(t, api, &now)
	f.Refresh(context.Background())
	before := api.calls.Load()
	f.Invalidate("devices", "events")
	f.Refresh(context.Background())
	if got := api.calls.Load() - before; got != 2 {
		t.Fatalf("invalidating 2 keys should cost 2 calls, got %d", got)
	}
	select {
	case <-f.poke:
	default:
		t.Fatal("Invalidate should wake the refresh loop")
	}
}

func TestEventSentences(t *testing.T) {
	for _, c := range []struct {
		name string
		p    map[string]any
		want string
	}{
		{"experience.gained", map[string]any{"amount": 100.0, "source": "achievement"}, "+100 XP from achievement"},
		{"mining.started", map[string]any{"resource_type": "carbon", "site": "CORJORYX-BELT-1-SITE-0", "salvage_type": ""}, "mining carbon at CORJORYX-BELT-1-SITE-0"},
		{"device.deployed", map[string]any{"deployed_from": "36D4711F"}, "deployed from 36D4711F"},
		{"travel.departed", map[string]any{"travel_type": "surge_hop", "destination": "CORJORYX-BELT-1"}, "surge hop to CORJORYX-BELT-1"},
		{"travel.arrived", map[string]any{"destination": "CORJORYX-BELT-1", "origin": "CORJORYX-KUIPER"}, "arrived at CORJORYX-BELT-1 from CORJORYX-KUIPER"},
		{"blueprint.unlocked", map[string]any{"device_type": "ami_controller", "source": "achievement", "description": "Life inside a belt…", "components": ""}, "ami_controller blueprint unlocked (achievement)"},
		{"mining.resource_depleted", map[string]any{"location": "CORJORYX-BELT-1", "quantity_mined": 66.0, "resource": "carbon", "resource_type": "carbon", "site": "CORJORYX-BELT-1-SITE-0"},
			"carbon ran out at CORJORYX-BELT-1-SITE-0 after 66 mined"},
		{"site.depleted", map[string]any{"site": "CORJORYX-BELT-1-SITE-0"}, "CORJORYX-BELT-1-SITE-0 is depleted"},
		{"salvage.depleted", map[string]any{"location": "SOL-4"}, "salvage at SOL-4 is depleted"},
		{"scan.started", map[string]any{"completes_at": "2026-12-29T01:08:18.840947Z", "eta_seconds": 200.0, "scan_target": "CORJORYX-5", "scan_type": "planet"},
			"scanning planet CORJORYX-5, done in 3m 20s"},
		{"scan.completed", map[string]any{"scan_target": "CORJORYX-5", "scan_type": "planet"}, "planet CORJORYX-5 scanned"},
		{"travel.departed", map[string]any{"travel_type": "cruise", "destination": "X", "travel_time_seconds": 87.8}, "cruise to X, arriving in 1m 28s"},
		{"travel.departed", map[string]any{"destination": "X"}, "destination=X"},
		{"weird.event", map[string]any{"a": "", "b": "2"}, "b=2"},
	} {
		if got := eventSummary(c.name, c.p); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
	if d := detail(map[string]any{"device_type": "ami_controller", "description": "Life inside a belt…"}); d != "Life inside a belt…" {
		t.Errorf("description is prose and belongs in the detail, got %q", d)
	}
	if f := fields("", "", "", map[string]any{"components": "", "source": "achievement"}); len(f) != 1 {
		t.Errorf("empty values should be skipped in fields, got %v", f)
	}
}

func TestNewEventsDropTheCacheTheyChange(t *testing.T) {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	f := newFeed(t, newFakeAPI(t), &now)
	cached := func(key string) bool {
		var v map[string]any
		_, ok, _ := f.cache.Get(key, &v)
		return ok
	}
	_ = f.cache.Put("blueprints", map[string]any{}, time.Hour)
	_ = f.cache.Put("systems/CORJORYX", map[string]any{}, time.Hour)
	old := []game.Event{{ID: "1-0", Name: "blueprint.unlocked"}, {ID: "0-9", Name: "scan.completed", Star: "CORJORYX"}}

	f.watchEvents(old)
	if !cached("blueprints") || !cached("systems/CORJORYX") {
		t.Fatal("events already there at startup must not drop anything")
	}
	f.watchEvents(old)
	if !cached("blueprints") || !cached("systems/CORJORYX") {
		t.Fatal("events seen before must not drop anything again")
	}
	f.watchEvents(append([]game.Event{{ID: "2-0", Name: "scan.completed", Star: "CORJORYX"}}, old...))
	if cached("systems/CORJORYX") || !cached("blueprints") {
		t.Fatal("a new scan.completed should drop only that system")
	}
	f.watchEvents(append([]game.Event{{ID: "3-0", Name: "blueprint.unlocked"}}, old...))
	if cached("blueprints") {
		t.Fatal("a new blueprint.unlocked should drop the blueprints")
	}
}

func TestRetargetedEventFromLiveScreenshot(t *testing.T) {
	p := map[string]any{"availability": "high", "cycle_time_seconds": 66.0, "density": "dense", "location": "CORJORYX-BELT-1",
		"location_type": "belt", "new_resource": "structural", "old_resource": "rares", "site": "CORJORYX-BELT-1-SITE-0"}
	if got := eventSummary("mining.retargeted", p); got != "switched from rares to structural" {
		t.Fatalf("summary = %q", got)
	}
	if got := eventDetail("mining.retargeted", p); got != "switched from rares to structural" {
		t.Fatalf("without prose the detail should be the sentence, got %q", got)
	}
	if got := eventDetail("weird.event", map[string]any{"a": "1"}); got != "" {
		t.Fatalf("no sentence and no prose means no detail, got %q", got)
	}
	f := fields("46B758F7", "CORJORYX\t", "CORJORYX-BELT-1", p)
	n := 0
	for _, kv := range f {
		if kv[0] == "location" {
			n++
		}
		if strings.ContainsAny(kv[1], "\t") {
			t.Errorf("value %q still has a tab", kv[1])
		}
	}
	if n != 1 {
		t.Fatalf("location should appear once, got %d in %v", n, f)
	}
}

func TestAFailedInventoryReadKeepsTheLastStock(t *testing.T) {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	api := newFakeAPI(t)
	f := newFeed(t, api, &now)
	f.Refresh(context.Background())
	before := f.Snapshot(now).LocalInventory
	if len(before) == 0 {
		t.Fatal("fixture should have stock")
	}
	_ = f.cache.Delete("inventory") // a collect or deposit drops it on purpose
	api.status.Store(500)
	f.Refresh(context.Background())
	s := f.Snapshot(now)
	if len(s.Replicants) == 0 || !reflect.DeepEqual(s.LocalInventory, before) || s.Inventory["carbon"] != 30 {
		t.Fatalf("a failed inventory read should keep the last stock, got %v", s.LocalInventory)
	}
}

func TestDevicesSortHostFirstThenByType(t *testing.T) {
	ds := []game.Device{{Code: "C", Type: "transport_drone"}, {Code: "B", Type: "mining_drone"}, {Code: "V", Type: "heaven_vessel", Host: true},
		{Code: "A", Type: "mining_drone"}, {Code: "D", Type: "compute_core"}}
	sortDevices(ds)
	var got []string
	for _, d := range ds {
		got = append(got, d.Code)
	}
	if want := []string{"V", "D", "A", "B", "C"}; !slices.Equal(got, want) {
		t.Fatalf("order = %v, want %v", got, want)
	}
}

func TestRepairingStatusBecomesAnActivity(t *testing.T) {
	act, target := statusActivity("repairing (36D4711F)")
	if act != game.Repairing || target != "36D4711F" {
		t.Fatalf("got %q %q", act, target)
	}
	if act, _ := statusActivity("idle"); act != game.Idle {
		t.Fatalf("idle stays idle, got %q", act)
	}
}

func TestDigestsNameTheDirectiveAndTheManagedDevices(t *testing.T) {
	var ev eventsResp
	_ = json.Unmarshal([]byte(`{"events":[
		{"event":"ami.mining.digest","device_code":"MC91FF22","created_at":"2026-12-29T12:00:10Z","payload":{"directive":"gather_evenly","devices":[{"device_code":"4EC618A9"}]}},
		{"event":"ami.mining.digest","device_code":"MC91FF22","created_at":"2026-12-29T12:00:00Z","payload":{"directive":"deplete_smallest","devices":[{"device_code":"OLD00000"}]}},
		{"event":"mining.started","device_code":"4EC618A9","created_at":"2026-12-29T12:00:05Z","payload":{}}]}`), &ev)
	reps := []game.Replicant{{Devices: []game.Device{{Code: "MC91FF22"}, {Code: "4EC618A9"}, {Code: "OLD00000"}}}}
	applyDigests(reps, ev)
	d := reps[0].Devices
	if d[0].DirectiveName != "gather_evenly" || d[1].Manager != "MC91FF22" || d[2].Manager != "" {
		t.Fatalf("the newest digest should win: %+v", d)
	}
}

func TestStarsFromEarlierSectorsStayOnTheMap(t *testing.T) {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	f := newFeed(t, newFakeAPI(t), &now)
	f.Known = &localstate.KnownStars{Dir: t.TempDir()}
	_, _ = f.Known.Merge([]localstate.KnownStar{{Designation: "CORJORYX", X: -373, Y: 13, Explored: true}})
	f.Refresh(context.Background())
	stars := f.Snapshot(now).Stars
	i := slices.IndexFunc(stars, func(s game.Star) bool { return s.Designation == "CORJORYX" })
	if i < 0 || stars[i].LX != -373 || !stars[i].Explored || len(stars) < 2 {
		t.Fatalf("a star seen before should stay, at its position: %+v", stars)
	}
}

func TestMidSurgeTheOriginIsTheLastStarSeen(t *testing.T) {
	f := &Feed{}
	if got := f.origin("46B758F7", "CORJORYX"); got != "" {
		t.Fatalf("in a system there is no origin, got %q", got)
	}
	if got := f.origin("46B758F7", ""); got != "CORJORYX" {
		t.Fatalf("mid-surge the API reports no star; the origin should be the last one seen, got %q", got)
	}
	f.origin("46B758F7", "KENUEL")
	if got := f.origin("46B758F7", ""); got != "KENUEL" {
		t.Fatalf("the next jump should start from the newest star, got %q", got)
	}
}

func TestMidSurgeOriginFallsBackToTheLastArrival(t *testing.T) {
	reps := []game.Replicant{{Code: "46B758F7", Activity: game.Traveling, Devices: []game.Device{{Code: "36D4711F", Host: true}}}}
	events := []game.Event{ // as the API sends them: arrivals carry no star, departures the star left
		{Name: "travel.departed", DeviceCode: "F36948C7", Star: "CORJORYX"},
		{Name: "travel.departed", DeviceCode: "36D4711F", Star: "ALQUELIA"},
		{Name: "travel.arrived", DeviceCode: "36D4711F"},
		{Name: "travel.departed", DeviceCode: "36D4711F", Star: "HELKLEUS"},
	}
	originFromEvents(reps, events)
	if reps[0].From != "ALQUELIA" {
		t.Fatalf("the vessel's newest departure is where the surge started, got %q", reps[0].From)
	}
}

func TestAScanRewardMarksTheStarExplored(t *testing.T) {
	var ev eventsResp
	_ = json.Unmarshal([]byte(`{"events":[
		{"event":"experience.gained","star":"KENUEL","payload":{"amount":500,"source":"scan"}},
		{"event":"experience.gained","star":"HELKLEUS","payload":{"amount":200,"source":"achievement"}}]}`), &ev)
	if got := scannedStars(ev); !got["KENUEL"] || got["HELKLEUS"] {
		t.Fatalf("only scan rewards count, got %v", got)
	}
	f := &Feed{Known: &localstate.KnownStars{Dir: t.TempDir()}}
	var st starsResp
	_ = json.Unmarshal([]byte(`{"stars":[{"designation":"KENUEL","explored":false,"position":{"X":1,"Y":2}}]}`), &st)
	out := f.remember(st, map[string]bool{"KENUEL": true})
	if len(out.Stars) != 1 || !out.Stars[0].Explored {
		t.Fatalf("a scanned star should be explored even when the cached list says not yet: %+v", out)
	}
	again, _ := f.Known.Merge(nil)
	if !again[0].Explored {
		t.Fatal("and it should be remembered as explored")
	}
}
