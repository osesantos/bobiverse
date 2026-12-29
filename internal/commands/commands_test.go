package commands

import (
	"slices"
	"strings"
	"testing"
)

func names(cs []Command) []string {
	out := make([]string, len(cs))
	for i, c := range cs {
		out[i] = c.Name
	}
	return out
}

// get finds a command by name in either scope; getIn when the scope matters, as for scan and travel.
func get(name string) Command {
	i := slices.IndexFunc(Catalogue, func(c Command) bool { return c.Name == name })
	return Catalogue[i]
}

func getIn(scope Scope, name string) Command {
	i := slices.IndexFunc(Catalogue, func(c Command) bool { return c.Name == name && c.Scope == scope })
	return Catalogue[i]
}

func TestForFiltersByScopeAndServerList(t *testing.T) {
	if got := names(For(Replicant, nil)); !slices.Equal(got, []string{"travel", "scan", "print"}) {
		t.Fatalf("replicant commands = %v", got)
	}
	if got := names(For(Device, []string{"stow", "retarget", "detonate"})); !slices.Equal(got, []string{"stow", "retarget"}) {
		t.Fatalf("device commands should be the catalogue ∩ available_commands, got %v", got)
	}
	if len(For(Device, nil)) != 9 || len(For(Device, []string{})) != 0 {
		t.Fatal("nil means unknown (offer all), empty means none")
	}
}

func TestBuildDeviceCommand(t *testing.T) {
	r, err := get("start_mining").Build("A1B2C3D4", map[string]string{"resource_type": "carbon"})
	if err != nil || r.Method != "POST" || r.Path != "/v1/devices/A1B2C3D4" || r.Body["command"] != "start_mining" || r.Body["resource_type"] != "carbon" {
		t.Fatalf("request = %+v, %v", r, err)
	}
	if s := r.String(); !strings.Contains(s, `"command": "start_mining"`) {
		t.Fatalf("String = %s", s)
	}
}

func TestBuildReplicantCommand(t *testing.T) {
	r, err := get("scan").Build("57F0F6C8", nil)
	if err != nil || r.Path != "/v1/replicants/57F0F6C8/scan" || len(r.Body) != 0 {
		t.Fatalf("request = %+v, %v", r, err)
	}
}

func TestBuildValidates(t *testing.T) {
	if _, err := get("travel").Build("57F0F6C8", map[string]string{"destination": "  "}); err == nil {
		t.Fatal("missing destination accepted")
	}
	if _, err := get("retarget").Build("A1", map[string]string{"resource_type": "gold"}); err == nil {
		t.Fatal("unknown resource accepted")
	}
}

func TestPreviewOnlyForTravel(t *testing.T) {
	r, ok, err := get("travel").BuildPreview("57F0F6C8", map[string]string{"destination": "SOL-BELT-1"})
	if !ok || err != nil || r.Body["dry_run"] != true || r.Body["destination"] != "SOL-BELT-1" {
		t.Fatalf("preview = %+v %v %v", r, ok, err)
	}
	if _, ok, _ := get("print").BuildPreview("57F0F6C8", map[string]string{"device_type": "mining_drone"}); ok {
		t.Fatal("print has no dry run")
	}
}

func TestFirstSliceHasNoIrreversibleCommands(t *testing.T) {
	for _, c := range Catalogue {
		if c.Tier == Irreversible {
			t.Fatalf("%s is irreversible; the first slice leaves those out", c.Name)
		}
	}
}

func TestInvalidates(t *testing.T) {
	keys := get("print").Invalidates("57F0F6C8")
	for _, k := range []string{"devices", "events", "replicants/57F0F6C8", "inventory"} {
		if !slices.Contains(keys, k) {
			t.Errorf("print should invalidate %s", k)
		}
	}
}

func TestSurveyDroneCommands(t *testing.T) {
	got := names(For(Device, []string{"change_owner", "deactivate", "decommission", "deploy", "recall", "scan", "search", "stow", "travel"}))
	for _, want := range []string{"scan", "search", "travel"} {
		if !slices.Contains(got, want) {
			t.Fatalf("a survey drone should be offered %s, got %v", want, got)
		}
	}
	r, err := getIn(Device, "search").Build("46720931", nil)
	if err != nil || r.Path != "/v1/devices/46720931" || r.Body["command"] != "search" {
		t.Fatalf("search = %+v %v", r, err)
	}
	if r, _ := getIn(Device, "scan").Build("46720931", nil); r.Path != "/v1/devices/46720931" || r.Body["command"] != "scan" {
		t.Fatalf("device scan must go to the device endpoint, got %+v", r)
	}
	p, ok, err := getIn(Device, "travel").BuildPreview("46720931", map[string]string{"destination": "CORJORYX-2"})
	if !ok || err != nil || p.Path != "/v1/devices/46720931" || p.Body["command"] != "travel" || p.Body["dry_run"] != true {
		t.Fatalf("device travel should dry-run on the device endpoint, got %+v %v %v", p, ok, err)
	}
}
