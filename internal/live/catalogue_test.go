package live

import (
	"encoding/json"
	"os"
	"sort"
	"strings"
	"testing"
)

// testdata/catalogue.json holds the example payload of every event in the docs' event catalogue
// (https://replicant.space/docs/api/events/catalogue/). Refresh it from there when new events appear.
func catalogue(t *testing.T) map[string]map[string]any {
	b, err := os.ReadFile("testdata/catalogue.json")
	if err != nil {
		t.Fatal(err)
	}
	var c map[string]map[string]any
	if err := json.Unmarshal(b, &c); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestEveryCatalogueEventReadsAsASentence(t *testing.T) {
	c := catalogue(t)
	names := make([]string, 0, len(c))
	for n := range c {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		if s := eventSummary(n, c[n]); s == "" || strings.Contains(s, "=") || strings.Contains(s, "{") {
			t.Errorf("%s reads as %q; add a sentence in live.go", n, s)
		}
	}
}

func TestCatalogueSentences(t *testing.T) {
	c := catalogue(t)
	for name, want := range map[string]string{
		"transport.delivered":        "delivered 200 structural",
		"transport.collected":        "collected 200 structural, 50 volatiles",
		"mining.relocated":           "moved from SOL-BELT-1-SITE-0 to SOL-BELT-1-SITE-3",
		"ami.adopted":                "adopted 2 devices",
		"directive.paused":           "mine belt directive paused",
		"device.decommissioned":      "decommissioned · recovered 50 structural",
		"salvage.discovered":         "salvage found at SOL-4: Wrecked Relay",
		"trade.completed":            "Structural for Volatiles traded as buyer · 9 left",
		"teleport.started":           "teleporting from SOL to CHAMAKUY",
		"triangulation.failed":       "triangulation of a3f7c2e8b1d94f06 failed: signature not found",
		"multiplayer.replicant_left": "Bob-1 left the system",
	} {
		if got := eventSummary(name, c[name]); got != want {
			t.Errorf("%s: got %q, want %q", name, got, want)
		}
	}
}
