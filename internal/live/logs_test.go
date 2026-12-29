package live

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/osesantos/bobiverse/internal/localstate"
	"github.com/osesantos/bobiverse/internal/replicant"
)

// docsLogs is the example from https://replicant.space/docs/api/devices/logging/.
const docsLogs = `{"events": [
  {"created_at": "2026-06-06T22:00:05+01:00", "device_code": "8F748260", "device_type": "heaven_vessel", "event_type": "device_cruise_arrived",
   "id": 125836, "message": "Arrived at object MUROPE-OBJ-1", "payload": {"from_location": "MUROPE-5-L4", "location": "MUROPE-OBJ-1", "recalling": false}},
  {"created_at": "2026-06-06T22:00:03+01:00", "device_code": "8F748260", "device_type": "heaven_vessel", "event_type": "device_cruise_departed",
   "id": 125835, "message": "Cruising to object MUROPE-OBJ-1",
   "payload": {"attached_devices": [], "destination": "MUROPE-OBJ-1", "distance_au": 0.328, "origin": "MUROPE-5-L4", "recalling": false, "travel_time_seconds": 1.1}}]}`

func TestLogEventsFromDocs(t *testing.T) {
	var r logsResp
	if err := json.Unmarshal([]byte(docsLogs), &r); err != nil {
		t.Fatal(err)
	}
	ev := logEvents(r)
	if len(ev) != 2 || ev[0].ID != "125836" || ev[0].Summary != "Arrived at object MUROPE-OBJ-1" || ev[0].Name != "device_cruise_arrived" {
		t.Fatalf("events = %+v", ev)
	}
	if ev[0].Detail != "Arrived at object MUROPE-OBJ-1" || !slices.Contains(ev[0].Fields, [2]string{"from location", "MUROPE-5-L4"}) {
		t.Fatalf("detail/fields = %q %v", ev[0].Detail, ev[0].Fields)
	}
	if !slices.Contains(ev[1].Fields, [2]string{"distance au", "0.328"}) {
		t.Fatalf("numbers should print as written: %v", ev[1].Fields)
	}
}

func TestDeviceLogsRequestAndCache(t *testing.T) {
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Path != "/v1/devices/8F748260/logs" || r.URL.Query().Get("latest") != "true" || r.URL.Query().Get("limit") != "20" {
			t.Errorf("unexpected %s", r.URL)
		}
		_, _ = w.Write([]byte(docsLogs))
	}))
	defer srv.Close()
	now := time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	f := New(&replicant.Client{BaseURL: srv.URL, HTTP: srv.Client()}, "tok", localstate.NewCache(t.TempDir(), clock), clock)
	if ev, err := f.DeviceLogs(context.Background(), "8F748260"); err != nil || len(ev) != 2 {
		t.Fatalf("logs = %v, %v", ev, err)
	}
	now = now.Add(10 * time.Second)
	_, _ = f.DeviceLogs(context.Background(), "8F748260")
	now = now.Add(10 * time.Second)
	_, _ = f.DeviceLogs(context.Background(), "8F748260")
	if calls != 2 {
		t.Fatalf("logs should be cached for 15s, calls = %d", calls)
	}
}
