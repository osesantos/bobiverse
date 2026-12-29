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
	if len(For(Device, nil)) != 12 || len(For(Device, []string{})) != 0 {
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

func TestStartMiningNamesTheSiteWhenSeveralShareALocation(t *testing.T) {
	r, err := get("start_mining").Build("A1B2C3D4", map[string]string{"resource_type": "structural", "target": "SOL-4-SAL-1"})
	if err != nil || r.Body["target"] != "SOL-4-SAL-1" {
		t.Fatalf("start_mining should send the site as target, got %v, %v", r, err)
	}
	if r, _ := get("start_mining").Build("A1B2C3D4", map[string]string{"resource_type": "structural"}); r.Body["target"] != nil {
		t.Fatalf("a blank target stays out so the server picks, got %v", r)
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

func TestParseResources(t *testing.T) {
	got, err := ParseResources(" 250 conductive, silicates 100 ,rares:5 ")
	if err != nil || len(got) != 3 || got["conductive"] != 250 || got["silicates"] != 100 || got["rares"] != 5 {
		t.Fatalf("parsed = %v, %v", got, err)
	}
	for _, bad := range []string{"250 gold", "conductive", "-5 carbon", "x carbon"} {
		if _, err := ParseResources(bad); err == nil {
			t.Errorf("%q should be rejected", bad)
		}
	}
	if got, err := ParseResources("  "); err != nil || len(got) != 0 {
		t.Fatal("blank means none")
	}
}

func TestTransportCommands(t *testing.T) {
	r, err := getIn(Device, "collect_resources").Build("7FE981A0", map[string]string{"resources": "50 carbon, 30 structural"})
	res, _ := r.Body["resources"].(map[string]int)
	if err != nil || r.Body["command"] != "collect_resources" || res["carbon"] != 50 || res["structural"] != 30 {
		t.Fatalf("collect = %+v %v", r, err)
	}
	if _, err := getIn(Device, "collect_resources").Build("7FE981A0", nil); err == nil {
		t.Fatal("collect needs amounts")
	}
	r, err = getIn(Device, "deposit_resources").Build("7FE981A0", nil)
	if err != nil || r.Body["resources"] != nil || r.Body["command"] != "deposit_resources" {
		t.Fatalf("a blank deposit should empty the hold (no resources key): %+v %v", r, err)
	}
}

func TestResolveEvent(t *testing.T) {
	c := getIn(Event, "resolve")
	r, err := c.Build("CORJORYX-5/CORJORYX-5-EVT-001", nil)
	if err != nil || r.Method != "POST" || r.Path != "/v1/locations/CORJORYX-5/events/CORJORYX-5-EVT-001" || len(r.Body) != 0 || c.Tier != Costly {
		t.Fatalf("resolve = %+v %v tier=%v", r, err, c.Tier)
	}
	if _, err := c.Build("no-slash", nil); err == nil {
		t.Fatal("resolve needs location/designation")
	}
	keys := c.Invalidates("")
	for _, k := range []string{"inventory", "events"} {
		if !slices.Contains(keys, k) {
			t.Errorf("resolve should invalidate %s", k)
		}
	}
}

func TestRepairNamesTheDevice(t *testing.T) {
	c := get("repair")
	if c.Tier != Safe {
		t.Fatalf("repair tier = %v", c.Tier)
	}
	if _, err := c.Build("B448D4AC", map[string]string{}); err == nil {
		t.Fatal("repair needs a target device")
	}
	r, err := c.Build("B448D4AC", map[string]string{"target": "A473F411"})
	if err != nil || r.Path != "/v1/devices/B448D4AC" || r.Body["command"] != "repair" || r.Body["target"] != "A473F411" {
		t.Fatalf("repair = %v, %v", r, err)
	}
}
