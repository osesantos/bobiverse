package live

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/osesantos/bobiverse/internal/game"
)

// Payloads rebuilt from José's live screens on 2026-12-29 (progress was cut off after "current": 0).
const discoveredPayload = `{"category": "resource_trade", "designation": "CORJORYX-5-EVT-001", "event_type": "electronics_shortage", "tier": 1,
  "location": "CORJORYX-5", "title": "Electronics Shortage",
  "description": "A civilisation's conductive material reserves are exhausted. Communications infrastructure is failing.",
  "criteria": [{"devices": [], "name": "default", "resources": {"conductive": 250, "silicates": 100}}],
  "rewards": {"civilisation_points": 1, "completion_achievement": "electronics_shortage_completed", "resources": {"rares": 350}, "xp": 500}}`

const scanPayload = `{"scan_target": "CORJORYX-5", "scan_type": "planet", "report": {"life_detected": true, "location_event": {
  "broadcast_message": "...our communication networks are degrading. We lack the conductive materials to manufacture replacement components. Any vessel carrying refined conductors, please respond...",
  "category": "resource_trade", "criteria": [{"devices": [], "name": "default", "resources": {"conductive": 250, "silicates": 100}}],
  "description": "A civilisation's conductive material reserves are exhausted. Communications infrastructure is failing.\n\nRequires: 250 conductive, 100 silicates",
  "designation": "CORJORYX-5-EVT-001", "discovered_at": "2026-12-29T01:08:19.274053Z", "event_type": "electronics_shortage",
  "location": "CORJORYX-5", "location_name": null, "title": "Electronics Shortage", "tier": 1,
  "progress": {"met": false, "met_option": null, "options": [{"devices": [], "met": false, "name": "default",
    "resources": [{"resource_type": "conductive", "current": 40, "required": 250}, {"resource_type": "silicates", "current": 0, "required": 100}]}]}}}}`

func payload(t *testing.T, s string) map[string]any {
	var p map[string]any
	if err := json.Unmarshal([]byte(s), &p); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestMissionFromDiscoveredEvent(t *testing.T) {
	m := mission(payload(t, discoveredPayload))
	if m == nil || m.Title != "Electronics Shortage" || m.Designation != "CORJORYX-5-EVT-001" || m.Tier != 1 || m.Location != "CORJORYX-5" {
		t.Fatalf("mission = %+v", m)
	}
	if len(m.Needs) != 2 || m.Needs[0] != (game.Need{Resource: "conductive", Have: 0, Required: 250}) {
		t.Fatalf("needs = %+v", m.Needs)
	}
	if m.RewardXP != 500 || m.RewardResources["rares"] != 350 || !slices.Contains(m.RewardOther, [2]string{"civilisation points", "1"}) {
		t.Fatalf("rewards = %+v", m)
	}
	if got := eventSummary("event.discovered", payload(t, discoveredPayload)); got != "event found at CORJORYX-5: Electronics Shortage" {
		t.Fatalf("summary = %q", got)
	}
}

func TestMissionFromScanReport(t *testing.T) {
	p := payload(t, scanPayload)
	m := mission(p)
	if m == nil || !strings.HasPrefix(m.Broadcast, "...our communication") || m.Needs[0].Have != 40 || m.Needs[1].Required != 100 {
		t.Fatalf("mission = %+v", m)
	}
	if got := eventSummary("scan.completed", p); got != "planet CORJORYX-5 scanned · event found: Electronics Shortage" {
		t.Fatalf("summary = %q", got)
	}
	d := eventDetail("scan.completed", p)
	if strings.ContainsAny(d, "{}\"") || strings.Contains(d, "location_event") || !strings.Contains(d, "life detected: true") {
		t.Fatalf("detail should be a readable tree without the mission part:\n%s", d)
	}
}

func TestTreeRendersNestedValuesReadably(t *testing.T) {
	got := tree(map[string]any{"legs": []any{map[string]any{"leg": 1.0, "to": "SOL-4-L4"}}, "empty": []any{}, "note": "line one\nline two"}, 0)
	want := "legs:\n  - leg: 1\n    to: SOL-4-L4\nnote:\n  line one\n  line two"
	if got != want {
		t.Fatalf("tree:\n%s\nwant:\n%s", got, want)
	}
}

func TestClashingPayloadLabelsAreRenamed(t *testing.T) {
	f := fields("", "", "", map[string]any{"category": "resource_trade", "id": 7.0, "device": "X"})
	for _, want := range [][2]string{{"payload category", "resource_trade"}, {"payload id", "7"}, {"payload device", "X"}} {
		if !slices.Contains(f, want) {
			t.Fatalf("fields = %v, want %v", f, want)
		}
	}
}
