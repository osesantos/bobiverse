// Package commands is the catalogue of game actions: what each one targets, needs, risks and sends.
// It is plain data so the TUI builds forms from it today and agents can use it as their tool list later.
package commands

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

type Scope int

const (
	Replicant Scope = iota
	Device
	Event    // a location event; the target is "LOCATION/DESIGNATION"
	Job      // a station job; the target is its id
	Location // a location such as a megastructure; the target is its code
)

// Tier decides how much confirmation a command needs before it is sent.
type Tier int

const (
	Safe         Tier = iota // one confirm showing the request
	Costly                   // spends resources or time: preview first where the API allows, then confirm
	Irreversible             // cannot be undone: the target code must be typed
)

func (t Tier) String() string { return [...]string{"safe", "costly", "irreversible"}[t] }

type ArgKind int

const (
	Text          ArgKind = iota // free text, such as a location code
	Resource                     // one of Resources
	ResourceList                 // amounts such as "250 conductive, 100 silicates"
	Site                         // a site designation; the TUI offers the known sites at the device's location
	DeviceCode                   // another device; the TUI offers your devices in the same system
	DeviceList                   // device codes such as "A1B2C3D4, E5F60718"
	ResourceNames                // resources in priority order, such as "carbon, rares"
	Ratios                       // shares such as "0.5 structural, 0.25 conductive"
	Bool                         // yes or no
	Place                        // a location in the device's system; the TUI offers the system's bodies
	Number                       // a number, such as a queue index or a quantity
	Vector                       // a galactic position "x, y, z" in light years
	DeviceCounts                 // device types and how many, such as "5 point_defence_array"
)

type Arg struct {
	Name     string
	Kind     ArgKind
	Required bool
	Hint     string
	Key      string   // dotted body path such as "configuration.route.collect"; blank means Name
	Choices  []string // fixed values the TUI cycles through
}

type Command struct {
	Name    string
	Summary string
	Scope   Scope
	Tier    Tier
	Args    []Arg
	// Preview marks commands the API can dry-run; the preview request adds "dry_run": true.
	Preview bool
	// Directive makes this a set_directive variant, offered on controllers whose type names Controller.
	Directive  string
	Controller string
	// Patch makes this a device settings change (PATCH /v1/devices/{code} with this body) instead of a command.
	// It is not in available_commands, so it is offered on the device types in Types.
	Patch map[string]any
	Types []string
	// Path makes this a REST call instead of a device command: Method (POST by default) on this path, with
	// {code} the target and {arg} any argument; the other arguments are the body. Offered on Types, like Patch.
	Method string
	Path   string
}

// Title is how the command is listed: the name, or "directive <name>" for set_directive variants.
func (c Command) Title() string {
	if c.Directive != "" {
		return "directive " + c.Directive
	}
	return c.Name
}

func cfg(k string) string { return "configuration." + k }

// terraformers are the device types whose strength can be set (docs: terraforming components).
var terraformers = []string{"orbital_mirror", "thermal_lance", "orbital_shade", "cryo_disperser", "atmo_processor", "gas_separator",
	"filtration_array", "aquifer_tap", "bio_seeder", "harmonic_dampener"}

var (
	recallArg   = Arg{Name: "recall", Kind: Bool, Key: cfg("recall"), Choices: []string{"yes", "no"}}
	priorityArg = Arg{Name: "priority", Kind: ResourceNames, Key: cfg("priority"), Hint: "move first: carbon, rares · blank: all"}
)

func setDirective(controller, directive, summary string, args ...Arg) Command {
	return Command{Name: "set_directive", Summary: summary, Scope: Device, Tier: Safe, Directive: directive, Controller: controller, Args: args}
}

// Resources is the resource_type enum from the OpenAPI spec.
var Resources = []string{"structural", "conductive", "silicates", "carbon", "volatiles", "rares"}

// Catalogue holds the commands bobctl can send; device commands are offered only when the device lists them.
var Catalogue = []Command{
	{Name: "travel", Summary: "Fly the vessel to a location or star", Scope: Replicant, Tier: Costly, Preview: true,
		Args: []Arg{{Name: "destination", Required: true, Hint: "SOL-BELT-1, or a star such as PORRAMA"}}},
	{Name: "scan", Summary: "Scan the current system", Scope: Replicant, Tier: Safe},
	{Name: "print", Summary: "Print a device on the vessel's printer", Scope: Replicant, Tier: Costly,
		Args: []Arg{{Name: "device_type", Required: true, Hint: "mining_drone"}}},

	{Name: "deploy", Summary: "Deploy from the hold to the current location", Scope: Device, Tier: Safe},
	{Name: "stow", Summary: "Stow back into the owner's vessel", Scope: Device, Tier: Safe},
	{Name: "recall", Summary: "Come home and stow", Scope: Device, Tier: Safe},
	{Name: "start_mining", Summary: "Start mining a resource, or salvage from a site", Scope: Device, Tier: Safe,
		Args: []Arg{{Name: "resource_type", Kind: Resource, Required: true},
			{Name: "target", Kind: Site, Hint: "site, e.g. SOL-4-SAL-1 · blank: any"}}},
	{Name: "retarget", Summary: "Switch the mined resource", Scope: Device, Tier: Safe,
		Args: []Arg{{Name: "resource_type", Kind: Resource, Required: true}}},
	{Name: "deactivate", Summary: "Stop what the device is doing (a searching drone loses its site)", Scope: Device, Tier: Safe},
	{Name: "travel", Summary: "Fly the device to a location in this system", Scope: Device, Tier: Costly, Preview: true,
		Args: []Arg{{Name: "destination", Kind: Place, Required: true, Hint: "CORJORYX-2, or a belt such as CORJORYX-BELT-1"}}},
	{Name: "scan", Summary: "Scan the planet, moon or belt the drone is at", Scope: Device, Tier: Safe},
	{Name: "collect_resources", Summary: "Load resources from this location into the cargo hold", Scope: Device, Tier: Safe,
		Args: []Arg{{Name: "resources", Kind: ResourceList, Required: true, Hint: "250 conductive, 100 silicates"}}},
	{Name: "deposit_resources", Summary: "Unload cargo here (leave blank to empty the hold)", Scope: Device, Tier: Safe,
		Args: []Arg{{Name: "resources", Kind: ResourceList, Hint: "blank empties the hold"}}},
	{Name: "repair", Summary: "Repair one of your devices (only while no directive runs)", Scope: Device, Tier: Safe,
		Args: []Arg{{Name: "target", Kind: DeviceCode, Required: true, Hint: "device code, such as A473F411"}}},

	{Name: "adopt", Summary: "Bring devices into this controller's fleet", Scope: Device, Tier: Safe,
		Args: []Arg{{Name: "devices", Kind: DeviceList, Required: true, Hint: "A1B2C3D4, E5F60718"}}},
	{Name: "release", Summary: "Hand devices back to direct control", Scope: Device, Tier: Safe,
		Args: []Arg{{Name: "devices", Kind: DeviceList, Required: true, Hint: "A1B2C3D4, E5F60718"}}},
	{Name: "launch", Summary: "Deploy the fleet and start the directive", Scope: Device, Tier: Safe},
	{Name: "withdraw", Summary: "Recall the fleet and pause; in-flight work stops", Scope: Device, Tier: Safe},
	{Name: "assemble", Summary: "Bring the fleet to the controller, directive kept", Scope: Device, Tier: Safe},
	{Name: "activate", Summary: "Switch the device on (a relay at an L4/L5 point), or resume a paused directive", Scope: Device, Tier: Safe},
	{Name: "clear_directive", Summary: "Drop the current directive", Scope: Device, Tier: Safe},

	setDirective("transport", "delivery", "Move exact amounts from one place to another, then stop",
		Arg{Name: "collect", Kind: Place, Required: true, Key: cfg("route.collect"), Hint: "SOL-BELT-1"},
		Arg{Name: "deliver", Kind: Place, Required: true, Key: cfg("route.deliver"), Hint: "SOL-3-L4"},
		Arg{Name: "requirement", Kind: ResourceList, Required: true, Key: cfg("requirement"), Hint: "250 conductive, 100 silicates"}),
	setDirective("transport", "shuttle", "Keep moving everything between two places in this system",
		Arg{Name: "collect", Kind: Place, Required: true, Key: cfg("collect"), Hint: "SOL-BELT-1"},
		Arg{Name: "deliver", Kind: Place, Required: true, Key: cfg("deliver"), Hint: "SOL-3-L4"}, priorityArg),
	setDirective("transport", "ferry", "Shuttle between systems linked by FTL",
		Arg{Name: "collect", Required: true, Key: cfg("collect"), Hint: "TARAZEDAR-BELT-1"},
		Arg{Name: "deliver", Required: true, Key: cfg("deliver"), Hint: "SOL-3-L4"}, priorityArg),
	setDirective("transport", "consolidate", "Sweep resources from the whole system to one place",
		Arg{Name: "deliver", Kind: Place, Required: true, Key: cfg("deliver"), Hint: "SOL-3-L4"}, priorityArg),
	setDirective("mining", "gather_resources", "Mine exact amounts, then stop (drones at one location)",
		Arg{Name: "amounts", Kind: ResourceList, Required: true, Key: "configuration", Hint: "60 structural, 30 conductive"}),
	setDirective("mining", "gather_evenly", "Spread the drones evenly over the resources"),
	setDirective("mining", "maintain_ratios", "Keep stockpiles in proportion",
		Arg{Name: "ratios", Kind: Ratios, Required: true, Key: "configuration", Hint: "0.5 structural, 0.25 conductive"}),
	setDirective("mining", "deplete_smallest", "Mine the scarcest resource first"),
	setDirective("mining", "gather_salvage", "Send every drone to a salvage location until it is empty",
		Arg{Name: "location", Kind: Place, Required: true, Key: cfg("location"), Hint: "CORJORYX-1"}, recallArg),
	setDirective("survey", "survey_system", "Scan the planets and moons of this system",
		Arg{Name: "planets", Key: cfg("planets"), Choices: []string{"all", "none"}},
		Arg{Name: "moons", Key: cfg("moons"), Choices: []string{"all", "none"}}, recallArg),
	setDirective("survey", "belt_search", "Keep hunting the belt for new sites"),
	setDirective("maintenance", "patrol", "Repair your most damaged device in the system, then the next"),

	{Name: "attach", Summary: "Couple a device at this location to the carrier", Scope: Device, Tier: Safe,
		Args: []Arg{{Name: "device", Kind: DeviceCode, Required: true, Hint: "device code, such as 7FE981A0"}}},
	{Name: "detach", Summary: "Release every attached device here", Scope: Device, Tier: Safe},
	{Name: "compact", Summary: "Fold a large device to carry it; offline for 30% of its print time", Scope: Device, Tier: Costly},
	{Name: "unfurl", Summary: "Rebuild a compacted device; offline for 30% of its print time", Scope: Device, Tier: Costly},
	{Name: "taxi_on", Summary: "Lend this plate to transport controllers for ferry runs", Scope: Device, Tier: Safe,
		Patch: map[string]any{"configuration": map[string]any{"add_tags": []string{"taxi"}}}, Types: []string{"surge_plate"}},
	{Name: "taxi_off", Summary: "Take this plate out of the ferry pool", Scope: Device, Tier: Safe,
		Patch: map[string]any{"configuration": map[string]any{"remove_tags": []string{"taxi"}}}, Types: []string{"surge_plate"}},

	{Name: "enqueue_print", Summary: "Add devices to the autofactory's print queue", Scope: Device, Tier: Costly,
		Args: []Arg{{Name: "device_type", Required: true, Hint: "mining_drone"}, {Name: "quantity", Kind: Number, Hint: "1"}}},
	{Name: "dequeue_print", Summary: "Remove one entry from the print queue", Scope: Device, Tier: Safe,
		Args: []Arg{{Name: "index", Kind: Number, Required: true, Hint: "0 is the next print"}}},
	{Name: "clear_queue", Summary: "Empty the whole print queue", Scope: Device, Tier: Irreversible},
	{Name: "set_welcome_message", Summary: "Greet replicants who enter this hub's system", Scope: Device, Tier: Safe,
		Args: []Arg{{Name: "message", Required: true, Hint: "up to 500 characters"}}},
	{Name: "rename", Summary: "Rename a body in this hub's system", Scope: Device, Tier: Irreversible,
		Args: []Arg{{Name: "designation", Kind: Place, Required: true}, {Name: "new_name", Required: true, Hint: "New Havana"}}},
	{Name: "prospect", Summary: "Search beyond the catalogue for new stars (once per star)", Scope: Device, Tier: Costly},
	{Name: "triangulate", Summary: "Locate a spectral signature (1 hour)", Scope: Device, Tier: Safe,
		Args: []Arg{{Name: "signature", Required: true, Hint: "a3f7c2e8b1d94f06"}, {Name: "target", Kind: Vector, Required: true, Hint: "-372.5, 13.1, 0"}}},
	{Name: "comment", Summary: "Leave a comment on this information beacon", Scope: Device, Tier: Safe,
		Args: []Arg{{Name: "message", Required: true, Hint: "up to 2000 characters"}}},
	{Name: "decommission", Summary: "Fly to an autofactory and break down (about 60% of materials back)", Scope: Device, Tier: Irreversible},
	{Name: "replicate", Summary: "Copy this replicant into an empty matrix: a new replicant", Scope: Device, Tier: Irreversible,
		Args: []Arg{{Name: "target", Kind: DeviceCode, Required: true, Hint: "empty matrix code"}}},
	{Name: "change_owner", Summary: "Give this device to another replicant", Scope: Device, Tier: Irreversible,
		Args: []Arg{{Name: "target", Required: true, Hint: "replicant code"}}},
	{Name: "teleport", Summary: "Move your matrix to an empty one in another system (about 30 s offline)", Scope: Replicant, Tier: Irreversible,
		Args: []Arg{{Name: "target", Required: true, Hint: "empty matrix or slingshot code"}}},
	{Name: "transfer", Summary: "Move your matrix to an empty one at this location", Scope: Replicant, Tier: Irreversible,
		Args: []Arg{{Name: "target", Required: true, Hint: "empty matrix code"}}},
	{Name: "research", Summary: "Research a topic at this interface (once per account)", Scope: Device, Tier: Irreversible,
		Path: "/v1/devices/{code}/research/{topic}", Types: []string{"replicant_interface"},
		Args: []Arg{{Name: "topic", Required: true, Hint: "a topic from RESEARCH"}}},
	{Name: "upload", Summary: "Upload one of your deployed devices here for analysis; it is destroyed", Scope: Device, Tier: Irreversible,
		Path: "/v1/devices/{code}/upload", Types: []string{"replicant_interface"},
		Args: []Arg{{Name: "device_code", Kind: DeviceCode, Required: true, Hint: "a device of yours deployed here"}}},
	{Name: "retrieve", Summary: "Take this locker's loadout (once per account)", Scope: Device, Tier: Irreversible,
		Path: "/v1/devices/{code}/retrieve", Types: []string{"equipment_locker"}},

	{Name: "detect_object", Summary: "Search the Kuiper belt for objects (about 1 hour; found ones stay 24 hours)", Scope: Device, Tier: Safe},
	{Name: "detonate", Summary: "Fire this vector charge: launch a Kuiper object at a planet or moon (consumed)", Scope: Device, Tier: Irreversible,
		Args: []Arg{{Name: "target", Required: true, Hint: "DELTA-KUIPER-001"}, {Name: "destination", Kind: Place, Required: true}}},
	{Name: "set_strength", Summary: "Set a terraforming device's strength (0 to 1)", Scope: Device, Tier: Safe,
		Method: http.MethodPatch, Path: "/v1/devices/{code}", Types: terraformers,
		Args: []Arg{{Name: "strength", Kind: Number, Required: true, Hint: "0.75", Key: "configuration.settings.strength"}}},
	{Name: "set_direction", Summary: "Run a reversible terraformer forwards or in reverse", Scope: Device, Tier: Safe,
		Method: http.MethodPatch, Path: "/v1/devices/{code}", Types: []string{"atmo_processor", "gas_separator", "aquifer_tap"},
		Args: []Arg{{Name: "direction", Required: true, Key: "configuration.settings.direction", Choices: []string{"increase", "decrease"}}}},
	{Name: "propulsor_mode", Summary: "Divert the asteroid, or speed it up or slow it down", Scope: Device, Tier: Safe,
		Method: http.MethodPatch, Path: "/v1/devices/{code}", Types: []string{"propulsor"},
		Args: []Arg{{Name: "direction", Required: true, Key: "configuration.settings.direction", Choices: []string{"diversion", "increase", "decrease"}}}},
	{Name: "deflector_angle", Summary: "Steepen or shallow the asteroid's approach", Scope: Device, Tier: Safe,
		Method: http.MethodPatch, Path: "/v1/devices/{code}", Types: []string{"trajectory_deflector"},
		Args: []Arg{{Name: "direction", Required: true, Key: "configuration.settings.direction", Choices: []string{"steepen", "shallow"}}}},

	setDirective("trade", "trade", "Open the shop: its name, description and BobNet announcement",
		Arg{Name: "name", Required: true, Key: cfg("name"), Hint: "Bob's Bits and Bobs"},
		Arg{Name: "description", Key: cfg("description")}, Arg{Name: "announcement", Key: cfg("announcement")}),
	{Name: "buy", Summary: "Pay this trade's price and take its reward (your replicant must be at the shop)", Scope: Device, Tier: Irreversible,
		Path: "/v1/devices/{code}/trades/{trade_code}", Types: []string{"ami_trade_controller"},
		Args: []Arg{{Name: "trade_code", Required: true, Hint: "TRD-1A893F"}}},
	{Name: "create_trade", Summary: "List a trade; its rewards go into escrow", Scope: Device, Tier: Costly,
		Path: "/v1/devices/{code}/trades", Types: []string{"ami_trade_controller"},
		Args: []Arg{{Name: "name", Required: true, Hint: "Cheap mining drones"}, {Name: "stock", Kind: Number, Required: true, Hint: "3"},
			{Name: "pay_resources", Kind: ResourceList, Key: "criteria.resources", Hint: "100 structural"},
			{Name: "pay_devices", Kind: DeviceCounts, Key: "criteria.devices", Hint: "1 compute_core"},
			{Name: "give_resources", Kind: ResourceList, Key: "rewards.resources", Hint: "150 volatiles"},
			{Name: "give_devices", Kind: DeviceCounts, Key: "rewards.devices", Hint: "5 mining_drone"}}},
	{Name: "delete_trade", Summary: "Remove a trade; its escrow comes back to you", Scope: Device, Tier: Safe,
		Method: http.MethodDelete, Path: "/v1/devices/{code}/trades/{trade_code}", Types: []string{"ami_trade_controller"},
		Args: []Arg{{Name: "trade_code", Required: true, Hint: "TRD-E400B1"}}},
	{Name: "accept_job", Summary: "Take this job (one at a time; the deadline starts)", Scope: Job, Tier: Costly, Path: "/v1/jobs/{code}/accept"},
	{Name: "complete_job", Summary: "Hand in the job at the station", Scope: Job, Tier: Safe, Path: "/v1/jobs/{code}/complete"},
	{Name: "abandon_job", Summary: "Drop the job (reputation loss with its faction)", Scope: Job, Tier: Irreversible,
		Method: http.MethodDelete, Path: "/v1/jobs/{code}"},
	{Name: "contribute", Summary: "Give devices here to the megastructure; they are consumed", Scope: Location, Tier: Irreversible,
		Path: "/v1/locations/{code}/contribute", Args: []Arg{{Name: "devices", Kind: DeviceList, Required: true, Hint: "devices at this location"}}},

	{Name: "link_slingshot", Summary: "Bond this slingshot to an empty matrix at the same location; teleport to it from anywhere after", Scope: Device, Tier: Safe,
		Method: http.MethodPatch, Path: "/v1/devices/{code}", Types: []string{"ftl_slingshot"},
		Args: []Arg{{Name: "matrix", Kind: DeviceCode, Required: true, Key: "configuration.linked_device", Hint: "empty matrix here"}}},

	{Name: "simulate", Summary: "Enter a speed-trial simulation; the entry devices deployed here are consumed", Scope: Device, Tier: Irreversible,
		Path: "/v1/devices/{code}/simulate", Types: []string{"replicant_interface"},
		Args: []Arg{{Name: "scenario", Required: true, Hint: "mining_rush"}, {Name: "replicant_code", Kind: DeviceCode, Required: true, Hint: "your replicant here"}}},
	{Name: "abandon_simulation", Summary: "Quit your simulation: no score, no refund", Scope: Device, Tier: Irreversible,
		Method: http.MethodDelete, Path: "/v1/devices/{code}/simulate/{simulation_id}", Types: []string{"replicant_interface"},
		Args: []Arg{{Name: "simulation_id", Required: true, Hint: "42"}}},
	{Name: "message", Summary: "Say something on a BobNet channel (needs an active relay)", Scope: Replicant, Tier: Safe,
		Args: []Arg{{Name: "channel", Required: true, Hint: "#general"}, {Name: "text", Required: true, Hint: "hey bob"}}},
	{Name: "edit_profile", Summary: "Set your public profile: pronouns, description, plan, project", Scope: Replicant, Tier: Safe,
		Method: http.MethodPatch, Path: "/v1/replicants/{code}",
		Args: []Arg{{Name: "pronouns"}, {Name: "description"}, {Name: "plan"}, {Name: "project"}}},

	{Name: "resolve", Summary: "Hand over the requirements and complete the event", Scope: Event, Tier: Costly},
	{Name: "search", Summary: "Find and track a new resource site on this belt", Scope: Device, Tier: Safe},
}

// For lists the catalogue commands for a scope. For devices, available is the server's available_commands;
// nil means the server did not say, so every device command is offered and the server stays the judge.
func For(scope Scope, available []string) []Command {
	var out []Command
	for _, c := range Catalogue {
		if c.Scope == scope && (scope != Device || available == nil || slices.Contains(available, c.Name)) && c.Patch == nil && (c.Path == "" || scope == Replicant) {
			out = append(out, c)
		}
	}
	return out
}

// ForDevice is For on one device, keeping only the directives its type runs (a mining_controller gets the
// mining ones, a maintenance_drone patrol). Unknown types get none, rather than every directive.
func ForDevice(deviceType string, available []string) []Command {
	out := slices.DeleteFunc(For(Device, available), func(c Command) bool {
		return c.Directive != "" && !strings.Contains(deviceType, c.Controller)
	})
	for _, c := range Catalogue {
		if (c.Patch != nil || c.Path != "") && slices.Contains(c.Types, deviceType) {
			out = append(out, c)
		}
	}
	return out
}

// Request is one HTTP call, ready for the API client.
type Request struct {
	Method string
	Path   string
	Body   map[string]any
}

func (r Request) String() string {
	if len(r.Body) == 0 {
		return r.Method + " " + r.Path
	}
	keys := make([]string, 0, len(r.Body))
	for k := range r.Body {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		v, _ := json.Marshal(r.Body[k])
		parts[i] = fmt.Sprintf("%q: %s", k, v)
	}
	return r.Method + " " + r.Path + " {" + strings.Join(parts, ", ") + "}"
}

// Build validates args and returns the request for target, a replicant or device code.
func (c Command) Build(target string, args map[string]string) (Request, error) {
	body := map[string]any{}
	path := c.Path
	for _, a := range c.Args {
		v := strings.TrimSpace(args[a.Name])
		if hole := "{" + a.Name + "}"; strings.Contains(path, hole) {
			if v == "" {
				return Request{}, fmt.Errorf("%s is required", a.Name)
			}
			path = strings.ReplaceAll(path, hole, url.PathEscape(v))
			continue
		}
		switch {
		case v == "" && a.Required:
			return Request{}, fmt.Errorf("%s is required", a.Name)
		case v == "" && a.Kind == ResourceNames:
			put(body, cmp.Or(a.Key, a.Name), []string{}) // blank: no order, the directive still moves everything
			continue
		case v == "":
			continue
		case a.Kind == Resource && !slices.Contains(Resources, v):
			return Request{}, fmt.Errorf("unknown resource %q", v)
		}
		val, err := a.value(v)
		if err != nil {
			return Request{}, err
		}
		put(body, cmp.Or(a.Key, a.Name), val)
	}
	if c.Directive != "" {
		body["directive"] = c.Directive
	}
	if path != "" {
		return Request{Method: cmp.Or(c.Method, http.MethodPost), Path: strings.ReplaceAll(path, "{code}", url.PathEscape(target)), Body: body}, nil
	}
	if c.Scope == Event {
		loc, designation, ok := strings.Cut(target, "/")
		if !ok || loc == "" || designation == "" {
			return Request{}, fmt.Errorf("event target must be LOCATION/DESIGNATION, got %q", target)
		}
		return Request{Method: http.MethodPost, Path: "/v1/locations/" + url.PathEscape(loc) + "/events/" + url.PathEscape(designation), Body: body}, nil
	}
	code := url.PathEscape(target)
	if c.Patch != nil {
		return Request{Method: http.MethodPatch, Path: "/v1/devices/" + code, Body: maps.Clone(c.Patch)}, nil
	}
	if c.Scope == Device {
		body["command"] = c.Name
		return Request{Method: http.MethodPost, Path: "/v1/devices/" + code, Body: body}, nil
	}
	return Request{Method: http.MethodPost, Path: "/v1/replicants/" + code + "/" + c.Name, Body: body}, nil
}

// value turns the typed text into what the API expects for the arg's kind.
func (a Arg) value(v string) (any, error) {
	switch a.Kind {
	case ResourceList:
		return ParseResources(v)
	case Ratios:
		return parseRatios(v)
	case Bool:
		return v == "yes", nil
	case DeviceList:
		return strings.Fields(strings.ToUpper(strings.ReplaceAll(v, ",", " "))), nil
	case DeviceCode:
		return strings.ToUpper(v), nil
	case DeviceCounts:
		return parseCounts(v)
	case Number:
		n, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return nil, fmt.Errorf("%s must be a number, got %q", a.Name, v)
		}
		return n, nil
	case Vector:
		parts := strings.Split(v, ",")
		out := make([]float64, 0, 3)
		for _, p := range parts {
			n, err := strconv.ParseFloat(strings.TrimSpace(p), 64)
			if err != nil {
				return nil, fmt.Errorf("write %s as \"x, y, z\", got %q", a.Name, v)
			}
			out = append(out, n)
		}
		if len(out) != 3 {
			return nil, fmt.Errorf("write %s as \"x, y, z\", got %q", a.Name, v)
		}
		return out, nil
	case ResourceNames:
		names := strings.Fields(strings.ReplaceAll(v, ",", " "))
		for _, n := range names {
			if !slices.Contains(Resources, n) {
				return nil, fmt.Errorf("unknown resource %q", n)
			}
		}
		return names, nil
	}
	return v, nil
}

// put sets a dotted key such as "configuration.route.collect", creating the maps on the way.
func put(body map[string]any, key string, v any) {
	head, rest, nested := strings.Cut(key, ".")
	if !nested {
		body[head] = v
		return
	}
	m, ok := body[head].(map[string]any)
	if !ok {
		m = map[string]any{}
		body[head] = m
	}
	put(m, rest, v)
}

func parseRatios(s string) (map[string]float64, error) {
	out := map[string]float64{}
	for part := range strings.SplitSeq(s, ",") {
		f := strings.Fields(strings.ReplaceAll(part, ":", " "))
		if len(f) == 0 {
			continue
		}
		if len(f) == 2 {
			if _, err := strconv.ParseFloat(f[0], 64); err != nil {
				f[0], f[1] = f[1], f[0]
			}
		}
		n, err := 0.0, error(nil)
		if len(f) == 2 {
			n, err = strconv.ParseFloat(f[0], 64)
		}
		switch {
		case len(f) != 2 || err != nil || n <= 0:
			return nil, fmt.Errorf("write ratios like \"0.5 structural\", got %q", strings.TrimSpace(part))
		case !slices.Contains(Resources, f[1]):
			return nil, fmt.Errorf("unknown resource %q", f[1])
		}
		out[f[1]] = n
	}
	return out, nil
}

// BuildPreview is the dry-run form of the request; false when the command has none.
func (c Command) BuildPreview(target string, args map[string]string) (Request, bool, error) {
	if !c.Preview {
		return Request{}, false, nil
	}
	r, err := c.Build(target, args)
	if err != nil {
		return r, true, err
	}
	r.Body["dry_run"] = true
	return r, true, nil
}

// ParseResources reads amounts written the way bobctl shows them: "250 conductive, silicates 100, rares:5".
// Blank means none.
func parseCounts(s string) (map[string]int, error) {
	out := map[string]int{}
	for part := range strings.SplitSeq(s, ",") {
		f := strings.Fields(part)
		if len(f) == 0 {
			continue
		}
		n, err := strconv.Atoi(f[0])
		if len(f) != 2 || err != nil || n <= 0 {
			return nil, fmt.Errorf("write devices like \"5 point_defence_array\", got %q", strings.TrimSpace(part))
		}
		out[f[1]] += n
	}
	return out, nil
}

func ParseResources(s string) (map[string]int, error) {
	out := map[string]int{}
	for part := range strings.SplitSeq(s, ",") {
		fields := strings.Fields(strings.ReplaceAll(part, ":", " "))
		if len(fields) == 0 {
			continue
		}
		if len(fields) != 2 {
			return nil, fmt.Errorf("write amounts like \"250 conductive\", got %q", strings.TrimSpace(part))
		}
		name, num := fields[0], fields[1]
		if _, err := strconv.Atoi(name); err == nil {
			name, num = num, name
		}
		n, err := strconv.Atoi(num)
		switch {
		case err != nil || n <= 0:
			return nil, fmt.Errorf("%q needs a positive amount", strings.TrimSpace(part))
		case !slices.Contains(Resources, name):
			return nil, fmt.Errorf("unknown resource %q", name)
		}
		out[name] += n
	}
	return out, nil
}

// Invalidates names the cache keys whose data a command changes, so only those are fetched again.
func (c Command) Invalidates(replicantCode string) []string {
	keys := []string{"devices", "events"}
	if replicantCode != "" {
		keys = append(keys, "replicants/"+replicantCode)
	}
	if slices.Contains([]string{"print", "start_mining", "deploy", "stow", "collect_resources", "deposit_resources", "resolve"}, c.Name) {
		keys = append(keys, "inventory")
	}
	return keys
}
