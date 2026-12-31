package commands

import (
	"fmt"
	"net/http"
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
	if got := names(For(Replicant, nil)); !slices.Equal(got, []string{"travel", "scan", "print", "teleport", "transfer", "message", "edit_profile"}) {
		t.Fatalf("replicant commands = %v", got)
	}
	if got := names(For(Device, []string{"stow", "retarget", "self_destruct"})); !slices.Equal(got, []string{"stow", "retarget"}) {
		t.Fatalf("device commands should be the catalogue ∩ available_commands, got %v", got)
	}
	if len(For(Device, nil)) != 49 || len(For(Device, []string{})) != 0 {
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

// The first slice had no irreversible commands. The Android roadmap (José, 2026-12-30) offers them behind the
// typed-code confirm, so this pins exactly which ones are irreversible instead.
func TestOnlyCommandsThatCannotBeUndoneAreIrreversible(t *testing.T) {
	var got []string
	for _, c := range Catalogue {
		if c.Tier == Irreversible {
			got = append(got, c.Name)
		}
	}
	want := []string{"clear_queue", "rename", "decommission", "replicate", "change_owner", "teleport", "transfer", "research", "upload", "retrieve", "detonate", "buy", "abandon_job", "contribute", "simulate", "abandon_simulation"}
	if !slices.Equal(got, want) {
		t.Fatalf("irreversible = %v, want %v", got, want)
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

func directive(name string) Command {
	i := slices.IndexFunc(Catalogue, func(c Command) bool { return c.Directive == name })
	return Catalogue[i]
}

func TestDirectivesBuildTheDocumentedBodies(t *testing.T) {
	cases := []struct {
		directive string
		args      map[string]string
		want      string
	}{
		{"delivery", map[string]string{"collect": "SOL-BELT-1", "deliver": "SOL-3-L4", "requirement": "50 carbon, 100 silicates"},
			`map[command:set_directive configuration:map[requirement:map[carbon:50 silicates:100] route:map[collect:SOL-BELT-1 deliver:SOL-3-L4]] directive:delivery]`},
		{"shuttle", map[string]string{"collect": "SOL-BELT-1", "deliver": "SOL-3-L4", "priority": "carbon, rares"},
			`map[command:set_directive configuration:map[collect:SOL-BELT-1 deliver:SOL-3-L4 priority:[carbon rares]] directive:shuttle]`},
		{"consolidate", map[string]string{"deliver": "SOL-3-L4"},
			`map[command:set_directive configuration:map[deliver:SOL-3-L4 priority:[structural conductive silicates carbon volatiles rares]] directive:consolidate]`},
		{"gather_resources", map[string]string{"amounts": "10 carbon, 60 structural"},
			`map[command:set_directive configuration:map[carbon:10 structural:60] directive:gather_resources]`},
		{"gather_evenly", nil, `map[command:set_directive directive:gather_evenly]`},
		{"maintain_ratios", map[string]string{"ratios": "0.5 structural, 0.25 conductive"},
			`map[command:set_directive configuration:map[conductive:0.25 structural:0.5] directive:maintain_ratios]`},
		{"gather_salvage", map[string]string{"location": "SOL-3-L4", "recall": "yes"},
			`map[command:set_directive configuration:map[location:SOL-3-L4 recall:true] directive:gather_salvage]`},
		{"survey_system", map[string]string{"planets": "all", "moons": "none", "recall": "yes"},
			`map[command:set_directive configuration:map[moons:none planets:all recall:true] directive:survey_system]`},
		{"belt_search", nil, `map[command:set_directive directive:belt_search]`},
	}
	for _, c := range cases {
		r, err := directive(c.directive).Build("MC91FF22", c.args)
		if got := fmt.Sprint(r.Body); err != nil || got != c.want || r.Path != "/v1/devices/MC91FF22" {
			t.Errorf("%s: %v\n got  %s\n want %s", c.directive, err, got, c.want)
		}
	}
	if _, err := directive("maintain_ratios").Build("X", map[string]string{"ratios": "lots structural"}); err == nil {
		t.Error("bad ratios should be rejected")
	}
}

func TestAdoptSendsTheDeviceList(t *testing.T) {
	r, err := getIn(Device, "adopt").Build("SC74F210", map[string]string{"devices": "a1b2c3d4, E5F60718"})
	if err != nil || fmt.Sprint(r.Body) != "map[command:adopt devices:[A1B2C3D4 E5F60718]]" {
		t.Fatalf("adopt = %v %v", r.Body, err)
	}
	for _, n := range []string{"launch", "withdraw", "assemble", "clear_directive", "activate", "release"} {
		if !slices.ContainsFunc(Catalogue, func(c Command) bool { return c.Name == n && c.Scope == Device }) {
			t.Errorf("missing AMI command %s", n)
		}
	}
}

func TestDirectivesMatchTheController(t *testing.T) {
	var got []string
	for _, c := range ForDevice("mining_controller", []string{"set_directive", "launch"}) {
		got = append(got, c.Title())
	}
	if !slices.Contains(got, "directive gather_evenly") || slices.Contains(got, "directive delivery") || !slices.Contains(got, "launch") {
		t.Fatalf("a mining controller should get mining directives only, got %v", got)
	}
	if len(ForDevice("transport_controller", []string{"launch"})) != 1 {
		t.Fatal("no set_directive in available_commands means no directives")
	}
}

func TestMaintenanceDroneOnlyPatrols(t *testing.T) {
	var got []string
	for _, c := range ForDevice("maintenance_drone", []string{"set_directive", "adopt", "repair"}) {
		got = append(got, c.Title())
	}
	if !slices.Contains(got, "directive patrol") || slices.ContainsFunc(got, func(s string) bool { return s != "directive patrol" && strings.HasPrefix(s, "directive ") }) {
		t.Fatalf("a maintenance drone should only offer patrol, got %v", got)
	}
	r, err := directive("patrol").Build("M0123456", nil)
	if err != nil || fmt.Sprint(r.Body) != "map[command:set_directive directive:patrol]" {
		t.Fatalf("patrol = %v %v", r.Body, err)
	}
	if slices.ContainsFunc(ForDevice("mystery_box", []string{"set_directive"}), func(c Command) bool { return c.Directive != "" }) {
		t.Fatal("an unknown type should get no directives rather than every one")
	}
}

func TestCarrierCommandsBuildTheDocumentedBodies(t *testing.T) {
	cases := []struct {
		name string
		args map[string]string
		want string
		tier Tier
	}{
		{"attach", map[string]string{"device": "7FE981A0"}, "map[command:attach device:7FE981A0]", Safe},
		{"detach", nil, "map[command:detach]", Safe},
		{"compact", nil, "map[command:compact]", Costly},
		{"unfurl", nil, "map[command:unfurl]", Costly},
	}
	for _, c := range cases {
		cmd := getIn(Device, c.name)
		r, err := cmd.Build("SP120A4F", c.args)
		if err != nil || r.Method != http.MethodPost || r.Path != "/v1/devices/SP120A4F" || fmt.Sprint(r.Body) != c.want || cmd.Tier != c.tier {
			t.Errorf("%s = %v %v %v, want %s (%v)", c.name, r, err, cmd.Tier, c.want, c.tier)
		}
	}
	if _, err := getIn(Device, "attach").Build("SP120A4F", nil); err == nil {
		t.Error("attach needs the device to couple")
	}
}

func TestTaxiTagsASurgePlate(t *testing.T) {
	for name, want := range map[string]string{"taxi_on": "map[configuration:map[add_tags:[taxi]]]", "taxi_off": "map[configuration:map[remove_tags:[taxi]]]"} {
		r, err := getIn(Device, name).Build("SP120A4F", nil)
		if err != nil || r.Method != http.MethodPatch || r.Path != "/v1/devices/SP120A4F" || fmt.Sprint(r.Body) != want {
			t.Errorf("%s = %v %v, want PATCH %s", name, r, err, want)
		}
	}
	titles := func(typ string) []string {
		var out []string
		for _, c := range ForDevice(typ, []string{"attach", "detach", "travel"}) {
			out = append(out, c.Title())
		}
		return out
	}
	if got := titles("surge_plate"); !slices.Contains(got, "taxi_on") || !slices.Contains(got, "taxi_off") || !slices.Contains(got, "attach") {
		t.Errorf("a plate should offer taxi on and off beside its commands, got %v", got)
	}
	if got := titles("surge_carrier"); slices.Contains(got, "taxi_on") {
		t.Errorf("only plates run taxi, got %v", got)
	}
}

func TestEndpointsFillTheirPathAndSendTheRestAsBody(t *testing.T) {
	r, err := find(Device, "research").Build("IF01", map[string]string{"topic": "terraforming"})
	if err != nil || r.Method != http.MethodPost || r.Path != "/v1/devices/IF01/research/terraforming" || len(r.Body) != 0 {
		t.Fatalf("research = %+v %v", r, err)
	}
	r, _ = find(Device, "upload").Build("IF01", map[string]string{"device_code": "a1b2c3d4"})
	if r.Path != "/v1/devices/IF01/upload" || r.Body["device_code"] != "A1B2C3D4" {
		t.Fatalf("upload = %+v", r)
	}
	if _, err := find(Device, "research").Build("IF01", nil); err == nil {
		t.Fatal("a path argument is required")
	}
	r, _ = find(Device, "retrieve").Build("LOCK1", nil)
	if r.Path != "/v1/devices/LOCK1/retrieve" || r.Body["command"] != nil {
		t.Fatalf("retrieve = %+v", r)
	}
}

func TestEndpointsAreOfferedByTypeNotByAvailableCommands(t *testing.T) {
	var got []string
	for _, c := range ForDevice("replicant_interface", []string{}) {
		got = append(got, c.Name)
	}
	if !slices.Equal(got, []string{"research", "upload", "simulate", "abandon_simulation"}) {
		t.Fatalf("interface offers %v", got)
	}
	if slices.ContainsFunc(For(Device, nil), func(c Command) bool { return c.Path != "" }) {
		t.Fatal("endpoints are not device commands")
	}
}

func TestNumbersAndVectorsAreSentAsNumbers(t *testing.T) {
	r, _ := find(Device, "enqueue_print").Build("AF01", map[string]string{"device_type": "mining_drone", "quantity": "3"})
	if r.Body["quantity"] != 3.0 || r.Body["command"] != "enqueue_print" {
		t.Fatalf("enqueue = %#v", r.Body)
	}
	r, err := find(Device, "triangulate").Build("OBS1", map[string]string{"signature": "a3f7", "target": "-372.5, 13.1, 0"})
	if err != nil || fmt.Sprint(r.Body["target"]) != "[-372.5 13.1 0]" {
		t.Fatalf("triangulate = %#v %v", r.Body, err)
	}
	if _, err := find(Device, "triangulate").Build("OBS1", map[string]string{"signature": "a", "target": "1, 2"}); err == nil {
		t.Fatal("a vector needs three numbers")
	}
	if _, err := find(Device, "dequeue_print").Build("AF01", map[string]string{"index": "first"}); err == nil {
		t.Fatal("an index must be a number")
	}
}

func TestDestructiveCommandsNeedTheTypedCode(t *testing.T) {
	for _, n := range []string{"decommission", "replicate", "change_owner", "upload", "retrieve", "research", "clear_queue", "rename"} {
		if find(Device, n).Tier != Irreversible {
			t.Errorf("%s should be irreversible", n)
		}
	}
	for _, n := range []string{"teleport", "transfer"} {
		if find(Replicant, n).Tier != Irreversible {
			t.Errorf("%s should be irreversible", n)
		}
	}
}

func find(scope Scope, name string) Command {
	i := slices.IndexFunc(Catalogue, func(c Command) bool { return c.Scope == scope && c.Name == name })
	if i < 0 {
		panic("no command " + name)
	}
	return Catalogue[i]
}

func TestTerraformSettingsArePatchedByType(t *testing.T) {
	r, err := find(Device, "set_strength").Build("7a3f1b2e", map[string]string{"strength": "0.75"})
	if err != nil || r.Method != http.MethodPatch || r.Path != "/v1/devices/7a3f1b2e" || fmt.Sprint(r.Body) != "map[configuration:map[settings:map[strength:0.75]]]" {
		t.Fatalf("set_strength = %+v %v", r, err)
	}
	if got := names(ForDevice("gas_separator", []string{})); !slices.Equal(got, []string{"set_strength", "set_direction"}) {
		t.Fatalf("gas separator offers %v", got)
	}
	if got := names(ForDevice("orbital_mirror", []string{})); !slices.Equal(got, []string{"set_strength"}) {
		t.Fatalf("a mirror is not reversible, got %v", got)
	}
	r, _ = find(Device, "propulsor_mode").Build("P1", map[string]string{"direction": "diversion"})
	if fmt.Sprint(r.Body) != "map[configuration:map[settings:map[direction:diversion]]]" {
		t.Fatalf("propulsor_mode = %+v", r.Body)
	}
}

func TestDetonateLaunchesAKuiperObject(t *testing.T) {
	c := find(Device, "detonate")
	r, err := c.Build("FC838B3F", map[string]string{"target": "DELTA-KUIPER-001", "destination": "DELTA-3"})
	if err != nil || c.Tier != Irreversible || r.Body["command"] != "detonate" || r.Body["target"] != "DELTA-KUIPER-001" || r.Body["destination"] != "DELTA-3" {
		t.Fatalf("detonate = %+v %v", r, err)
	}
}

func TestShopsJobsAndMegastructures(t *testing.T) {
	r, err := find(Device, "buy").Build("93C4B199", map[string]string{"trade_code": "TRD-1A893F"})
	if err != nil || r.Path != "/v1/devices/93C4B199/trades/TRD-1A893F" || len(r.Body) != 0 || find(Device, "buy").Tier != Irreversible {
		t.Fatalf("buy = %+v %v", r, err)
	}
	r, err = find(Device, "create_trade").Build("TC4488AA", map[string]string{"name": "PDA x5", "stock": "3",
		"pay_resources": "100 structural, 100 volatiles", "give_devices": "5 point_defence_array"})
	if err != nil || r.Path != "/v1/devices/TC4488AA/trades" ||
		fmt.Sprint(r.Body) != "map[criteria:map[resources:map[structural:100 volatiles:100]] name:PDA x5 rewards:map[devices:map[point_defence_array:5]] stock:3]" {
		t.Fatalf("create_trade = %+v %v", r.Body, err)
	}
	if r, _ := find(Device, "delete_trade").Build("TC1", map[string]string{"trade_code": "TRD-E400B1"}); r.Method != http.MethodDelete || r.Path != "/v1/devices/TC1/trades/TRD-E400B1" {
		t.Fatalf("delete_trade = %+v", r)
	}
	if got := names(ForDevice("ami_trade_controller", []string{"set_directive"})); !slices.Contains(got, "set_directive") || !slices.Contains(got, "create_trade") {
		t.Fatalf("trade controller offers %v", got)
	}
	for name, want := range map[string]string{"accept_job": "POST /v1/jobs/42/accept", "complete_job": "POST /v1/jobs/42/complete", "abandon_job": "DELETE /v1/jobs/42"} {
		r, _ := find(Job, name).Build("42", nil)
		if r.Method+" "+r.Path != want {
			t.Errorf("%s = %s %s", name, r.Method, r.Path)
		}
	}
	r, _ = find(Location, "contribute").Build("FLARM-OBJ-1", map[string]string{"devices": "a473f411, F54FA154"})
	if r.Path != "/v1/locations/FLARM-OBJ-1/contribute" || fmt.Sprint(r.Body) != "map[devices:[A473F411 F54FA154]]" {
		t.Fatalf("contribute = %+v", r)
	}
	if _, err := find(Device, "create_trade").Build("TC1", map[string]string{"name": "x", "stock": "1", "give_devices": "five drones"}); err == nil {
		t.Fatal("device counts need a number")
	}
}

func TestSlingshotsAreLinkedByPatch(t *testing.T) {
	r, err := find(Device, "link_slingshot").Build("SL3FA90B", map[string]string{"matrix": "0799a49d"})
	if err != nil || r.Method != http.MethodPatch || r.Path != "/v1/devices/SL3FA90B" || fmt.Sprint(r.Body) != "map[configuration:map[linked_device:0799A49D]]" {
		t.Fatalf("link_slingshot = %+v %v", r, err)
	}
	if got := names(ForDevice("ftl_slingshot", []string{})); !slices.Equal(got, []string{"link_slingshot"}) {
		t.Fatalf("slingshot offers %v", got)
	}
}

func TestSimulationsAndProfile(t *testing.T) {
	r, err := find(Device, "simulate").Build("A1B2C3D4", map[string]string{"scenario": "mining_rush", "replicant_code": "7a303e2a"})
	if err != nil || r.Path != "/v1/devices/A1B2C3D4/simulate" || fmt.Sprint(r.Body) != "map[replicant_code:7A303E2A scenario:mining_rush]" {
		t.Fatalf("simulate = %+v %v", r, err)
	}
	r, _ = find(Device, "abandon_simulation").Build("A1B2C3D4", map[string]string{"simulation_id": "42"})
	if r.Method != http.MethodDelete || r.Path != "/v1/devices/A1B2C3D4/simulate/42" {
		t.Fatalf("abandon = %+v", r)
	}
	r, _ = find(Replicant, "edit_profile").Build("46B758F7", map[string]string{"plan": "Two more autofactories"})
	if r.Method != http.MethodPatch || r.Path != "/v1/replicants/46B758F7" || fmt.Sprint(r.Body) != "map[plan:Two more autofactories]" {
		t.Fatalf("edit_profile = %+v", r)
	}
	if !slices.Contains(names(ForDevice("replicant_interface", []string{})), "simulate") {
		t.Fatal("interfaces offer simulate")
	}
}

func TestBobNetMessagesGoThroughTheReplicant(t *testing.T) {
	r, err := find(Replicant, "message").Build("C2AF4A82", map[string]string{"channel": "#general", "text": "hey bob"})
	if err != nil || r.Method != http.MethodPost || r.Path != "/v1/replicants/C2AF4A82/message" || fmt.Sprint(r.Body) != "map[channel:#general text:hey bob]" {
		t.Fatalf("message = %+v %v", r, err)
	}
}
