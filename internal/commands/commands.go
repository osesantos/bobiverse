// Package commands is the catalogue of game actions: what each one targets, needs, risks and sends.
// It is plain data so the TUI builds forms from it today and agents can use it as their tool list later.
package commands

import (
	"fmt"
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
	Event // a location event; the target is "LOCATION/DESIGNATION"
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
	Text         ArgKind = iota // free text, such as a location code
	Resource                    // one of Resources
	ResourceList                // amounts such as "250 conductive, 100 silicates"
	Site                        // a site designation; the TUI offers the known sites at the device's location
	DeviceCode                  // another device; the TUI offers your devices in the same system
)

type Arg struct {
	Name     string
	Kind     ArgKind
	Required bool
	Hint     string
}

type Command struct {
	Name    string
	Summary string
	Scope   Scope
	Tier    Tier
	Args    []Arg
	// Preview marks commands the API can dry-run; the preview request adds "dry_run": true.
	Preview bool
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
		Args: []Arg{{Name: "destination", Required: true, Hint: "CORJORYX-2, or a belt such as CORJORYX-BELT-1"}}},
	{Name: "scan", Summary: "Scan the planet, moon or belt the drone is at", Scope: Device, Tier: Safe},
	{Name: "collect_resources", Summary: "Load resources from this location into the cargo hold", Scope: Device, Tier: Safe,
		Args: []Arg{{Name: "resources", Kind: ResourceList, Required: true, Hint: "250 conductive, 100 silicates"}}},
	{Name: "deposit_resources", Summary: "Unload cargo here (leave blank to empty the hold)", Scope: Device, Tier: Safe,
		Args: []Arg{{Name: "resources", Kind: ResourceList, Hint: "blank empties the hold"}}},
	{Name: "repair", Summary: "Repair one of your devices (only while no directive runs)", Scope: Device, Tier: Safe,
		Args: []Arg{{Name: "target", Kind: DeviceCode, Required: true, Hint: "device code, such as A473F411"}}},

	{Name: "resolve", Summary: "Hand over the requirements and complete the event", Scope: Event, Tier: Costly},
	{Name: "search", Summary: "Find and track a new resource site on this belt", Scope: Device, Tier: Safe},
}

// For lists the catalogue commands for a scope. For devices, available is the server's available_commands;
// nil means the server did not say, so every device command is offered and the server stays the judge.
func For(scope Scope, available []string) []Command {
	var out []Command
	for _, c := range Catalogue {
		if c.Scope == scope && (scope != Device || available == nil || slices.Contains(available, c.Name)) {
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
		parts[i] = fmt.Sprintf("%q: %#v", k, r.Body[k])
	}
	return r.Method + " " + r.Path + " {" + strings.Join(parts, ", ") + "}"
}

// Build validates args and returns the request for target, a replicant or device code.
func (c Command) Build(target string, args map[string]string) (Request, error) {
	body := map[string]any{}
	for _, a := range c.Args {
		v := strings.TrimSpace(args[a.Name])
		switch {
		case v == "" && a.Required:
			return Request{}, fmt.Errorf("%s is required", a.Name)
		case v == "":
			continue
		case a.Kind == Resource && !slices.Contains(Resources, v):
			return Request{}, fmt.Errorf("unknown resource %q", v)
		case a.Kind == ResourceList:
			amounts, err := ParseResources(v)
			if err != nil {
				return Request{}, err
			}
			body[a.Name] = amounts
			continue
		}
		body[a.Name] = v
	}
	if c.Scope == Event {
		loc, designation, ok := strings.Cut(target, "/")
		if !ok || loc == "" || designation == "" {
			return Request{}, fmt.Errorf("event target must be LOCATION/DESIGNATION, got %q", target)
		}
		return Request{Method: http.MethodPost, Path: "/v1/locations/" + url.PathEscape(loc) + "/events/" + url.PathEscape(designation), Body: body}, nil
	}
	code := url.PathEscape(target)
	if c.Scope == Device {
		body["command"] = c.Name
		return Request{Method: http.MethodPost, Path: "/v1/devices/" + code, Body: body}, nil
	}
	return Request{Method: http.MethodPost, Path: "/v1/replicants/" + code + "/" + c.Name, Body: body}, nil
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
