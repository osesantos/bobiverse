package tui

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/osesantos/bobiverse/internal/commands"
	"github.com/osesantos/bobiverse/internal/game"
	"github.com/osesantos/bobiverse/internal/localstate"
)

type cmdStage int

const (
	stagePick cmdStage = iota
	stageForm
	stageReview
	stageDone
)

// cmdPopup walks one command from choice to result: pick → form → review (preview, confirm) → done.
type cmdPopup struct {
	scope         commands.Scope
	target, label string
	replicantCode string
	star          string   // the replicant's system, refreshed after a scan
	location      string   // where the device stands, for site choices
	sites         []string // salvage and resource sites known at location; empty keeps Site args as free text
	loadingSites  bool
	checks        []game.Device      // adopt/release: the devices to tick
	ticked        map[string]bool    // the ticked device codes
	places        map[int]*placePick // place args as system / location / lagrange steppers, by arg index
	units         []string           // your other devices in the system, most damaged first, for DeviceCode args
	unitLabels    map[string]string  // device type and condition, by code
	here          []string           // units at the device's own location, for attach
	stock         map[string]int     // collect_resources: stock where the device stands; nil keeps the text field
	load          map[string]int     // collect_resources: the amount chosen per resource
	free          int                // free cargo, or -1 when the hold has no known capacity
	row           int                // the focused resource row
	typed         bool               // digits extend the amount until the row changes
	prefill       map[string]string  // arg values chosen elsewhere, such as a travel destination from the SYSTEM view
	offset        int                // first visible line when the popup scrolls
	entries       []cmdEntry
	heading       string // replaces the "Target" line when entries have their own targets
	filter        string
	pick          int

	cmd     commands.Command
	inputs  []textinput.Model // one per arg; args with options use choice instead
	choice  []int
	focus   int
	stage   cmdStage
	confirm textinput.Model // the typed target code, for irreversible commands

	busy    bool
	preview string
	result  string
	err     string
}

type cmdPreviewMsg struct {
	out map[string]any
	err error
}

type cmdSentMsg struct {
	out map[string]any
	err error
}

// Invalidator is implemented by feeds that cache API data, so a command can refresh just what it changed.
type Invalidator interface{ Invalidate(keys ...string) }

// cmdEntry is one menu row: a command and who receives it. Most menus share one target;
// the SYSTEM menu offers the same command to every unit that can carry it out.
type cmdEntry struct {
	cmd           commands.Command
	target, label string
	replicantCode string
	star          string
	note          string
	prefill       map[string]string // arg values for this entry only, such as amounts still needed
}

// sameTarget turns a command list into entries that all go to the popup's own target.
func (p *cmdPopup) sameTarget(cmds []commands.Command) []cmdEntry {
	out := make([]cmdEntry, len(cmds))
	for i, c := range cmds {
		out[i] = cmdEntry{cmd: c, target: p.target, label: p.label, replicantCode: p.replicantCode, star: p.star}
	}
	return out
}

func (p *cmdPopup) visible() []cmdEntry {
	var out []cmdEntry
	for _, e := range p.entries {
		if strings.Contains(e.cmd.Title(), p.filter) || strings.Contains(strings.ToLower(e.label), p.filter) {
			out = append(out, e)
		}
	}
	return out
}

// pickEntry adopts the entry's target, then continues as choose does.
func (p *cmdPopup) pickEntry(e cmdEntry) tea.Cmd {
	p.scope, p.target, p.label, p.replicantCode, p.star = e.cmd.Scope, e.target, e.label, e.replicantCode, e.star
	if e.prefill != nil {
		p.prefill = e.prefill
	}
	return p.choose(e.cmd)
}

// canCommand reports why commands are unavailable, or "" when they can be sent.
func (m *Model) canCommand() string {
	switch {
	case m.cfg.Source != localstate.SourceLocal:
		return "commands go through bobd in BOBD mode; switch to LOCAL on UPLINK"
	case m.token == "":
		return "add an API token on UPLINK to send commands"
	}
	return ""
}

func (m *Model) selectedDevice() (game.Device, bool) {
	r, ok := m.selected()
	if !ok || len(r.Devices) == 0 {
		return game.Device{}, false
	}
	return r.Devices[clamp(m.devSel, len(r.Devices))], true
}

// openCommands opens the menu for whatever is selected on FLEET: the replicant, or a device after drilling down.
func (m *Model) openCommands() {
	if why := m.canCommand(); why != "" {
		m.flash(fmt.Errorf("%s", why), "")
		return
	}
	r, ok := m.selected()
	if !ok {
		return
	}
	p := &cmdPopup{scope: commands.Replicant, target: r.Code, label: r.Name + " " + r.Code, replicantCode: r.Code, star: r.Star}
	cmds := commands.For(commands.Replicant, nil)
	if m.fleetDev {
		d, ok := m.selectedDevice()
		if !ok {
			return
		}
		p.scope, p.target, p.label, p.location = commands.Device, d.Code, d.Type+" "+d.Code, d.Location
		p.units, p.unitLabels = repairTargets(m.snap, r.Star, d.Code)
		for _, c := range p.units {
			if m.deviceLocation(c) == d.Location {
				p.here = append(p.here, c)
			}
		}
		cmds = commands.ForDevice(d.Type, d.Commands)
	}
	p.entries = p.sameTarget(cmds)
	m.cmdp = p
}

func (p *cmdPopup) choose(c commands.Command) tea.Cmd {
	p.cmd, p.stage, p.focus = c, stageForm, 0
	p.inputs, p.choice = make([]textinput.Model, len(c.Args)), make([]int, len(c.Args))
	for i, a := range c.Args {
		in := textinput.New()
		in.Placeholder = a.Hint
		in.SetWidth(40)
		in.SetValue(p.prefill[a.Name])
		p.inputs[i] = in
	}
	if len(c.Args) == 0 {
		p.stage = stageReview
		return nil
	}
	return p.focusArg()
}

func (p *cmdPopup) focusArg() tea.Cmd {
	var cmd tea.Cmd
	for i := range p.inputs {
		if i == p.focus && p.options(i) == nil && !p.rowsAt(i) && !p.checklistAt(i) && p.places[i] == nil {
			cmd = p.inputs[i].Focus()
		} else {
			p.inputs[i].Blur()
		}
	}
	return cmd
}

// options lists the values ←/→ cycle through for arg i; nil means the arg is typed.
func (p *cmdPopup) options(i int) []string {
	switch k := p.cmd.Args[i].Kind; {
	case k == commands.Resource:
		return commands.Resources
	case k == commands.Site && len(p.sites) > 0:
		return append([]string{""}, p.sites...)
	case k == commands.DeviceCode && p.cmd.Name == "attach":
		return p.here // nil when nothing else is here, so the code is typed
	case k == commands.DeviceCode && len(p.units) > 0:
		return p.units
	case len(p.cmd.Args[i].Choices) > 0:
		return p.cmd.Args[i].Choices
	}
	return nil
}

// stepLabel names a choice arg's stepper row, the way a place is drawn: "resource: ◂ carbon ▸".
func stepLabel(a commands.Arg) string {
	if a.Kind == commands.Site {
		return "site"
	}
	return cmp.Or(map[string]string{"resource_type": "resource", "replicant_code": "replicant", "device_type": "device"}[a.Name], strings.ReplaceAll(a.Name, "_", " "))
}

// workerTypes names the device types each controller kind runs.
var workerTypes = map[string][]string{"mining": {"mining"}, "transport": {"transport", "hauler", "freighter"}, "survey": {"survey"}}

// fleetChoices lists the devices in star that adopt or release on ctl can name. Adopt offers every other
// non-AMI device except host vessels, the ones the controller runs first and ticked when nothing manages them;
// release offers the devices digests say ctl manages, or every candidate, unticked, when no digest says.
func fleetChoices(snap game.Snapshot, star string, ctl game.Device, release bool) ([]game.Device, map[string]bool) {
	var workers []string
	for kind, types := range workerTypes {
		if strings.Contains(ctl.Type, kind) {
			workers = types
		}
	}
	runs := func(d game.Device) bool {
		return slices.ContainsFunc(workers, func(w string) bool { return strings.Contains(d.Type, w) })
	}
	var out []game.Device
	ticked := map[string]bool{}
	for _, r := range snap.Replicants {
		for _, d := range r.Devices {
			switch {
			case r.Star != star || d.Code == ctl.Code:
			case release && d.Manager == ctl.Code:
				out = append(out, d)
			case !release && !d.Host && !slices.Contains(d.Features, "ami") && !strings.Contains(d.Type, "controller") && d.Manager != ctl.Code:
				out = append(out, d)
				ticked[d.Code] = runs(d) && d.Manager == ""
			}
		}
	}
	if release && len(out) == 0 {
		// digests stop while a directive is inactive, so offer the candidates, all unticked
		out, _ = fleetChoices(snap, star, ctl, false)
		return out, map[string]bool{}
	}
	slices.SortStableFunc(out, func(a, b game.Device) int { return cmp.Compare(boolRank(!runs(a)), boolRank(!runs(b))) })
	return out, ticked
}

func boolRank(b bool) int {
	if b {
		return 1
	}
	return 0
}

// checklistAt reports whether arg i is picked from a device checklist instead of typed.
func (p *cmdPopup) checklistAt(i int) bool {
	return p.checks != nil && p.cmd.Args[i].Kind == commands.DeviceList
}

func (m *Model) setupChecklist() {
	p := m.cmdp
	if p == nil || p.scope != commands.Device || !slices.ContainsFunc(p.cmd.Args, func(a commands.Arg) bool { return a.Kind == commands.DeviceList }) {
		return
	}
	for _, r := range m.snap.Replicants {
		if i := slices.IndexFunc(r.Devices, func(d game.Device) bool { return d.Code == p.target }); i >= 0 {
			p.checks, p.ticked = fleetChoices(m.snap, r.Star, r.Devices[i], p.cmd.Name == "release")
			p.row = 0
			_ = p.focusArg()
			return
		}
	}
}

func (p *cmdPopup) updateChecklist(k string) bool {
	switch k {
	case "down", "j":
		p.row = min(p.row+1, len(p.checks)-1)
	case "up", "k":
		p.row = max(p.row-1, 0)
	case "space", "x":
		if len(p.checks) > 0 {
			c := p.checks[clamp(p.row, len(p.checks))].Code
			p.ticked[c] = !p.ticked[c]
		}
	default:
		return false
	}
	return true
}

func (p *cmdPopup) checkedCodes() string {
	var out []string
	for _, d := range p.checks {
		if p.ticked[d.Code] {
			out = append(out, d.Code)
		}
	}
	return strings.Join(out, ", ")
}

func (p *cmdPopup) checklistLines(label string, focused bool) []string {
	if len(p.checks) == 0 {
		return []string{label + sMuted.Render("no devices to choose here")}
	}
	var out []string
	for j, d := range p.checks {
		cursor := "  "
		if focused && j == clamp(p.row, len(p.checks)) {
			cursor = sSel.Render("▸ ")
		}
		box := sMuted.Render("[ ] ")
		if p.ticked[d.Code] {
			box = sGood.Render("[x] ")
		}
		note := string(d.Activity)
		if d.Manager != "" {
			note += " · ↳ " + d.Manager
		}
		out = append(out, label+cursor+box+sText.Render(d.Code+"  "+fmt.Sprintf("%-18s", d.Type))+sMuted.Render(note))
		label = strings.Repeat(" ", 16)
	}
	return out
}

func (m *Model) deviceLocation(code string) string {
	for _, r := range m.snap.Replicants {
		if i := slices.IndexFunc(r.Devices, func(d game.Device) bool { return d.Code == code }); i >= 0 {
			return r.Devices[i].Location
		}
	}
	return ""
}

// repairTargets lists the devices in star other than self, most damaged first (unknown condition last),
// with a "type · condition" label for each.
func repairTargets(snap game.Snapshot, star, self string) ([]string, map[string]string) {
	var ds []game.Device
	for _, r := range snap.Replicants {
		if r.Star == star {
			ds = append(ds, slices.DeleteFunc(slices.Clone(r.Devices), func(d game.Device) bool { return d.Code == self })...)
		}
	}
	rank := func(d game.Device) float64 {
		if d.Capacity < 0 {
			return 2 // unknown condition sorts after every known one
		}
		return d.Capacity
	}
	slices.SortStableFunc(ds, func(a, b game.Device) int { return cmp.Compare(rank(a), rank(b)) })
	codes, labels := make([]string, len(ds)), map[string]string{}
	for i, d := range ds {
		codes[i], labels[d.Code] = d.Code, d.Type
		if d.Capacity >= 0 {
			labels[d.Code] += fmt.Sprintf(" · %.0f%%", d.Capacity*100)
		}
	}
	return codes, labels
}

// rowsAt reports whether arg i is chosen as one amount per stocked resource instead of typed.
func (p *cmdPopup) rowsAt(i int) bool {
	return p.stock != nil && p.cmd.Args[i].Kind == commands.ResourceList
}

// stockRows lists the resources stocked here, in the usual order.
func stockRows(stock map[string]int) []string {
	return slices.DeleteFunc(resourceOrder(stock), func(r string) bool { return stock[r] <= 0 })
}

// maxFor is the most of r that can be loaded: what is stocked, and what still fits beside the other rows.
func (p *cmdPopup) maxFor(r string) int {
	limit := p.stock[r]
	if p.free >= 0 {
		used := 0
		for k, n := range p.load {
			if k != r {
				used += n
			}
		}
		limit = min(limit, p.free-used)
	}
	return max(limit, 0)
}

// setupStock gives collect_resources one row per resource stocked where the device stands, starting from the
// prefilled amounts (or everything) limited to what fits.
func (m *Model) setupStock() {
	p := m.cmdp
	if p == nil || p.cmd.Name != "collect_resources" {
		return
	}
	for _, r := range m.snap.Replicants {
		for _, d := range r.Devices {
			stock := m.snap.LocalInventory[d.Location]
			if d.Code != p.target || len(stockRows(stock)) == 0 {
				continue
			}
			want := stock
			if parsed, err := commands.ParseResources(p.prefill["resources"]); err == nil && len(parsed) > 0 {
				want = parsed
			}
			p.stock, p.load, p.free, p.row = stock, fitCargo(want, stock, d), -1, 0
			if d.CargoCap > 0 {
				p.free = d.CargoCap - d.CargoUsed
			}
			_ = p.focusArg()
			return
		}
	}
}

// updateRows handles a key on the resource rows; false when the key is not theirs.
func (p *cmdPopup) updateRows(k string) bool {
	rows := stockRows(p.stock)
	r := rows[clamp(p.row, len(rows))]
	switch {
	case k == "down" || k == "j":
		p.row, p.typed = min(p.row+1, len(rows)-1), false
	case k == "up" || k == "k":
		p.row, p.typed = max(p.row-1, 0), false
	case k == "left" || k == "h":
		p.load[r], p.typed = max(p.load[r]-10, 0), false
	case k == "right" || k == "l":
		p.load[r], p.typed = min(p.load[r]+10, p.maxFor(r)), false
	case len(k) == 1 && k[0] >= '0' && k[0] <= '9':
		n := int(k[0] - '0')
		if p.typed {
			n += p.load[r] * 10
		}
		p.load[r], p.typed = min(n, p.maxFor(r)), true
	case k == "backspace":
		p.load[r], p.typed = p.load[r]/10, true
	default:
		return false
	}
	return true
}

type cmdSitesMsg struct {
	location string
	sites    []string
}

// loadSites offers Site args the salvage sites the system lists at the device's location, then the location's
// resource sites; both reads go through the cache.
func (m *Model) loadSites() tea.Cmd {
	p := m.cmdp
	src, ok := m.feed.(SystemSource)
	has := func(k commands.ArgKind) bool {
		return slices.ContainsFunc(p.cmd.Args, func(a commands.Arg) bool { return a.Kind == k })
	}
	if !ok || p == nil || !has(commands.Site) || p.location == "" {
		return nil
	}
	star, loc := p.star, p.location
	p.loadingSites = true
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), accountTimeout)
		defer cancel()
		var sites []string
		sys, _ := src.System(ctx, star)
		if i := slices.IndexFunc(sys.Bodies, func(b game.Body) bool { return b.Designation == loc }); i >= 0 {
			sites = sys.Bodies[i].SalvageSites
		}
		if ls, ok := src.(LocationSource); ok {
			l, _ := ls.Location(ctx, loc)
			sites = slices.Clone(sites)
			for _, s := range l.Sites {
				sites = append(sites, s.Code)
			}
		}
		return cmdSitesMsg{location: loc, sites: sites}
	}
}

func (m *Model) sitesLoaded(msg cmdSitesMsg) {
	p := m.cmdp
	if p == nil {
		return
	}
	p.loadingSites = false
	if p.stage == stageForm && p.location == msg.location {
		p.sites = msg.sites
		_ = p.focusArg()
	}
}

// systemPlaces lists where a device can go in sys, outwards from the star, with a label for each, and which are
// planets, and each body's salvage sites as points on it ("SAL-1"). An entry point on a planet's Lagrange point is
// named on that planet instead of listed apart.
func systemPlaces(sys game.System, here string) ([]string, map[string]string, map[string]bool, map[string][]string) {
	var places []string
	labels, planets, sal := map[string]string{}, map[string]bool{}, map[string][]string{}
	add := func(code, label string) {
		if code != "" && !slices.Contains(places, code) {
			if code == here {
				label += " · here"
			}
			places, labels[code] = append(places, code), label
		}
	}
	entry, entryLag := splitPlace(sys.EntryPoint)
	if !slices.ContainsFunc(sys.Bodies, func(b game.Body) bool { return b.Designation == entry }) {
		add(sys.EntryPoint, "entry point")
	}
	for _, b := range sys.Bodies {
		label := cmp.Or(b.Type, string(b.Kind))
		if b.AU > 0 {
			label += fmt.Sprintf(" · %.2f AU", b.AU)
		}
		if b.Designation == entry {
			label += strings.TrimSuffix(" · entry point at "+entryLag, " at ")
		}
		add(b.Designation, label)
		planets[b.Designation] = b.Kind == game.Planet
		for _, site := range b.SalvageSites {
			if pt, ok := strings.CutPrefix(site, b.Designation+"-"); ok {
				sal[b.Designation] = append(sal[b.Designation], pt)
			}
		}
	}
	return places, labels, planets, sal
}

// placePick is a place arg as steppers: the system (galaxy args only), a location in it, and the Lagrange
// point or salvage site when the location is a planet or has salvage. The value sent is "LOCATION", "LOCATION-L4"
// or "LOCATION-SAL-1".
type placePick struct {
	galaxy, lagrange bool
	systems          []string
	system           string
	locations        []string
	planets          map[string]bool
	sal              map[string][]string // salvage sites per location, as points such as "SAL-1"
	loc, lag         string
	row              int // the focused stepper, an index into rows()
	loading          bool
}

// lagranges is the Lagrange stepper's order: L4 first, the planet itself last.
var lagranges = []string{"L4", "L5", "L1", "L2", "L3", ""}

// splitPlace splits "SOL-3-L4" into "SOL-3" and "L4" (and "SOL-4-SAL-1" into "SOL-4" and "SAL-1"); a place with no
// point keeps "".
func splitPlace(v string) (string, string) {
	if i := strings.LastIndex(v, "-SAL-"); i > 0 {
		return v[:i], v[i+1:]
	}
	if i := strings.LastIndex(v, "-L"); i > 0 && len(v) == i+3 && v[i+2] >= '1' && v[i+2] <= '5' {
		return v[:i], v[i+1:]
	}
	return v, ""
}

// step returns the item d steps from cur, wrapping around.
func step[T comparable](xs []T, cur T, d int) T {
	if len(xs) == 0 {
		return cur
	}
	return xs[((max(slices.Index(xs, cur), 0)+d)%len(xs)+len(xs))%len(xs)]
}

// isPlaceArg reports whether arg a is picked with steppers: a Place, or a galaxy-wide travel or ferry route.
func isPlaceArg(a commands.Arg) bool {
	return a.Kind == commands.Place || a.Kind == commands.Text && slices.Contains([]string{"destination", "collect", "deliver"}, a.Name)
}

// newPlacePick starts a place arg in star; rename names a body, so it never takes a Lagrange point.
func newPlacePick(a commands.Arg, star, prefill string) *placePick {
	pp := &placePick{galaxy: a.Kind != commands.Place, lagrange: a.Name != "designation", system: star}
	pp.loc, pp.lag = splitPlace(prefill)
	return pp
}

func (pp *placePick) onPlanet() bool {
	return pp.lagrange && (pp.planets[pp.loc] || len(pp.sal[pp.loc]) > 0)
}

// points is the lagrange stepper's values at the location: L4…L3, its salvage sites, then the body itself.
func (pp *placePick) points() []string {
	return slices.Concat(lagranges[:len(lagranges)-1], pp.sal[pp.loc], []string{""})
}

func (pp *placePick) value() string {
	if pp.onPlanet() && pp.lag != "" {
		return pp.loc + "-" + pp.lag
	}
	return pp.loc
}

// rows lists the steppers shown: "system" for galaxy args, "location", and "lagrange" on a planet.
func (pp *placePick) rows() []string {
	var out []string
	if pp.galaxy {
		out = append(out, "system")
	}
	out = append(out, "location")
	if pp.onPlanet() {
		out = append(out, "lagrange")
	}
	return out
}

// useLocations takes a system's locations, keeping a chosen location (such as one picked on SYSTEM) or else
// landing on the first one at L4.
func (pp *placePick) useLocations(places []string, planets map[string]bool, sal map[string][]string) {
	pp.loading, pp.planets, pp.sal = false, planets, sal
	if len(places) == 0 {
		places = []string{pp.system}
	}
	if pp.loc != "" && !slices.Contains(places, pp.loc) {
		places = append([]string{pp.loc}, places...)
	}
	pp.locations = places
	if pp.loc == "" {
		pp.loc, pp.lag = places[0], "L4"
	}
}

type cmdPlaceMsg struct {
	arg     int
	system  string
	places  []string
	labels  map[string]string
	planets map[string]bool
	sal     map[string][]string
}

// setupPlaces gives each place arg its steppers, starting in the current system (or a prefilled one's), and
// reads the systems' locations.
func (m *Model) setupPlaces() tea.Cmd {
	p := m.cmdp
	if p == nil {
		return nil
	}
	p.places = map[int]*placePick{}
	here := cmp.Or(m.destStar(game.Replicant{Destination: p.location}), p.star) // a device may stand in another system
	var cmds []tea.Cmd
	for i, a := range p.cmd.Args {
		if !isPlaceArg(a) {
			continue
		}
		pp := newPlacePick(a, here, p.prefill[a.Name])
		if pp.galaxy {
			if p.unitLabels == nil {
				p.unitLabels = map[string]string{}
			}
			for _, st := range starsFrom(m.snap.Stars, here) {
				pp.systems = append(pp.systems, st.Designation)
				p.unitLabels["star:"+st.Designation] = cmp.Or(map[bool]string{true: "here"}[st.Designation == here], fmt.Sprintf("%.1f ly", st.dist))
			}
			pp.system = cmp.Or(m.destStar(game.Replicant{Destination: pp.loc}), here, slices.Concat(pp.systems, []string{""})[0])
		}
		if pp.system == "" {
			continue // no star known: the arg stays typed
		}
		pp.systems = append([]string{here}, slices.DeleteFunc(pp.systems, func(st string) bool { return st == here || st == "" })...)
		if !slices.Contains(pp.systems, pp.system) {
			pp.systems = append(pp.systems, pp.system)
		}
		pp.systems = slices.DeleteFunc(pp.systems, func(st string) bool { return st == "" })
		p.places[i] = pp
		cmds = append(cmds, m.loadPlace(i))
	}
	_ = p.focusArg()
	return tea.Batch(cmds...)
}

// loadPlace reads the locations of place arg i's system through the cache.
func (m *Model) loadPlace(i int) tea.Cmd {
	p := m.cmdp
	pp := p.places[i]
	src, ok := m.feed.(SystemSource)
	if !ok {
		pp.useLocations(nil, nil, nil)
		return nil
	}
	pp.loading, p.loadingSites = true, true
	star, here := pp.system, p.location
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), accountTimeout)
		defer cancel()
		sys, _ := src.System(ctx, star)
		places, labels, planets, sal := systemPlaces(sys, here)
		return cmdPlaceMsg{arg: i, system: star, places: places, labels: labels, planets: planets, sal: sal}
	}
}

func (m *Model) placeLoaded(msg cmdPlaceMsg) {
	p := m.cmdp
	if p == nil {
		return
	}
	pp := p.places[msg.arg]
	if pp != nil && pp.system == msg.system {
		pp.loading = false
	}
	p.loadingSites = slices.ContainsFunc(slices.Collect(maps.Values(p.places)), func(x *placePick) bool { return x.loading })
	if pp == nil || pp.system != msg.system {
		return
	}
	if p.unitLabels == nil {
		p.unitLabels = map[string]string{}
	}
	maps.Copy(p.unitLabels, msg.labels)
	if len(msg.places) == 0 {
		p.unitLabels[msg.system] = "the star · not scanned"
	}
	pp.useLocations(msg.places, msg.planets, msg.sal)
}

// updatePlace handles a key on a place arg's steppers: ↑/↓ between them, ←/→ through the values. A new
// system reads its locations and lands on the first one at L4.
func (m *Model) updatePlace(pp *placePick, i int, k string) (bool, tea.Cmd) {
	rows := pp.rows()
	pp.row = clamp(pp.row, len(rows))
	d := map[string]int{"left": -1, "h": -1, "right": 1, "l": 1, "space": 1}[k]
	switch {
	case (k == "down" || k == "j") && pp.row < len(rows)-1:
		pp.row++
	case (k == "up" || k == "k") && pp.row > 0:
		pp.row--
	case d == 0 || pp.loading:
		return d != 0, nil
	case rows[pp.row] == "system":
		pp.system, pp.loc, pp.lag, pp.locations = step(pp.systems, pp.system, d), "", "", nil
		return true, m.loadPlace(i)
	case rows[pp.row] == "location":
		pp.loc = step(pp.locations, pp.loc, d)
		if pp.lag == "" {
			pp.lag = "L4"
		}
	default:
		pp.lag = step(pp.points(), pp.lag, d)
	}
	return true, nil
}

// placeLines draws a place arg's steppers, one per row.
func (p *cmdPopup) placeLines(label string, pp *placePick, focused bool) []string {
	if pp.loading {
		return []string{label + sInfo.Render("◐ reading locations…")}
	}
	notes := map[string]string{"L4": "stable, ahead of the planet", "L5": "stable, behind the planet", "L1": "towards the star",
		"L2": "behind the planet, in shade", "L3": "opposite side of the orbit", "": "the planet itself"}
	var out []string
	for j, r := range pp.rows() {
		v, note := pp.loc, p.unitLabels[pp.loc]
		switch r {
		case "system":
			v, note = pp.system, p.unitLabels["star:"+pp.system]
		case "lagrange":
			v, note = cmp.Or(pp.lag, "—"), cmp.Or(notes[pp.lag], "salvage site")
		}
		cursor := "  "
		if focused && j == clamp(pp.row, len(pp.rows())) {
			cursor = sSel.Render("▸ ")
		}
		out = append(out, label+cursor+sMuted.Render(fmt.Sprintf("%-10s◂ ", r+":"))+sText.Render(v)+sMuted.Render(strings.TrimRight(" ▸  "+note, " ")))
		label = strings.Repeat(" ", 16)
	}
	return out
}

func (p *cmdPopup) args() map[string]string {
	out := map[string]string{}
	for i, a := range p.cmd.Args {
		if pp := p.places[i]; pp != nil {
			out[a.Name] = pp.value()
		} else if opts := p.options(i); opts != nil {
			out[a.Name] = opts[p.choice[i]]
		} else if p.checklistAt(i) {
			out[a.Name] = p.checkedCodes()
		} else if p.rowsAt(i) {
			out[a.Name] = amounts(p.load)
		} else {
			out[a.Name] = p.inputs[i].Value()
		}
	}
	return out
}

func (m *Model) updateCommand(msg tea.KeyPressMsg) tea.Cmd {
	p, k := m.cmdp, msg.String()
	if k == "esc" || (p.stage == stageDone && k == "enter") {
		m.cmdp = nil
		return nil
	}
	if p.stage == stageDone && k == "v" && p.cmd.Name == "scan" && p.err == "" {
		m.cmdp = nil
		return m.openSystem(p.star)
	}
	if p.stage == stageDone || (p.stage == stageReview && p.cmd.Tier != commands.Irreversible) {
		if step := map[string]int{"j": 1, "down": 1, "k": -1, "up": -1, "pgdown": 10, "pgup": -10}[k]; step != 0 {
			p.offset = max(p.offset+step, 0)
			return nil
		}
	}
	if p.busy {
		return nil
	}
	switch p.stage {
	case stagePick:
		vis := p.visible()
		switch k {
		case "down", "ctrl+n":
			p.pick = clamp(p.pick+1, len(vis))
		case "up", "ctrl+p":
			p.pick = clamp(p.pick-1, len(vis))
		case "backspace":
			p.filter = strings.TrimSuffix(p.filter, p.filter[max(len(p.filter)-1, 0):])
			p.pick = 0
		case "enter":
			if len(vis) > 0 {
				cmd := p.pickEntry(vis[clamp(p.pick, len(vis))])
				m.setupStock()
				m.setupChecklist()
				return tea.Batch(cmd, m.loadSites(), m.setupPlaces())
			}
		default:
			k = strings.ToLower(k)
			if len(k) == 1 && (strings.ContainsRune("_-", rune(k[0])) || k[0] >= 'a' && k[0] <= 'z' || k[0] >= '0' && k[0] <= '9') {
				p.filter += k
				p.pick = 0
			}
		}
	case stageForm:
		if p.rowsAt(p.focus) && p.updateRows(k) || p.checklistAt(p.focus) && p.updateChecklist(k) {
			return nil
		}
		if pp := p.places[p.focus]; pp != nil {
			if ok, cmd := m.updatePlace(pp, p.focus, k); ok {
				return cmd
			}
		}
		opts := p.options(p.focus)
		switch {
		case k == "tab" || k == "down":
			p.focus = min(p.focus+1, len(p.inputs)-1)
			return p.focusArg()
		case k == "shift+tab" || k == "up":
			p.focus = max(p.focus-1, 0)
			return p.focusArg()
		case opts != nil && (k == "left" || k == "h"):
			p.choice[p.focus] = (p.choice[p.focus] + len(opts) - 1) % len(opts)
		case opts != nil && (k == "right" || k == "l" || k == "space"):
			p.choice[p.focus] = (p.choice[p.focus] + 1) % len(opts)
		case k == "enter" && p.focus < len(p.inputs)-1:
			p.focus++
			return p.focusArg()
		case k == "enter":
			if _, err := p.cmd.Build(p.target, p.args()); err != nil {
				p.err = err.Error()
				return nil
			}
			p.err, p.stage = "", stageReview
			return m.startReview()
		case opts == nil && !p.rowsAt(p.focus) && !p.checklistAt(p.focus) && p.places[p.focus] == nil:
			var cmd tea.Cmd
			p.inputs[p.focus], cmd = p.inputs[p.focus].Update(msg)
			return cmd
		}
	case stageReview:
		if p.cmd.Tier == commands.Irreversible {
			if k == "enter" && strings.TrimSpace(p.confirm.Value()) == p.target {
				return m.sendCommand()
			}
			var cmd tea.Cmd
			p.confirm, cmd = p.confirm.Update(msg)
			return cmd
		}
		if k == "y" || k == "enter" {
			return m.sendCommand()
		}
	}
	return nil
}

// startReview runs the API's dry run for costly commands that support it, before asking to confirm.
func (m *Model) startReview() tea.Cmd {
	p := m.cmdp
	if p.cmd.Tier == commands.Irreversible {
		p.confirm = textinput.New()
		p.confirm.Placeholder = p.target
		return p.confirm.Focus()
	}
	req, ok, err := p.cmd.BuildPreview(p.target, p.args())
	if !ok || err != nil {
		return nil
	}
	p.busy = true
	api, tok := m.api, m.token
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), accountTimeout)
		defer cancel()
		var out map[string]any
		err := api.Send(ctx, tok, req.Method, req.Path, req.Body, &out)
		return cmdPreviewMsg{out: out, err: err}
	}
}

func (m *Model) sendCommand() tea.Cmd {
	p := m.cmdp
	req, err := p.cmd.Build(p.target, p.args())
	if err != nil {
		p.err = err.Error()
		return nil
	}
	p.busy = true
	api, tok := m.api, m.token
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), accountTimeout)
		defer cancel()
		var out map[string]any
		err := api.Send(ctx, tok, req.Method, req.Path, req.Body, &out)
		return cmdSentMsg{out: out, err: err}
	}
}

func (m *Model) commandResult(msg tea.Msg) {
	p := m.cmdp
	if p == nil {
		return
	}
	p.busy = false
	switch msg := msg.(type) {
	case cmdPreviewMsg:
		if msg.err != nil {
			p.err = "preview failed: " + msg.err.Error()
			return
		}
		p.preview = pretty(msg.out)
	case cmdSentMsg:
		p.stage = stageDone
		if msg.err != nil {
			p.err = msg.err.Error()
			return
		}
		p.result = pretty(msg.out)
		if inv, ok := m.feed.(Invalidator); ok {
			keys := p.cmd.Invalidates(p.replicantCode)
			if p.cmd.Name == "scan" && p.star != "" {
				keys = append(keys, "systems/"+p.star)
			}
			if loc, _, ok := strings.Cut(p.target, "/"); ok && p.scope == commands.Event {
				keys = append(keys, "location-events/"+loc, "locations/"+loc)
			}
			inv.Invalidate(keys...)
		}
		switch {
		case p.cmd.Directive != "":
			if m.sentDirectives == nil {
				m.sentDirectives = map[string]string{}
			}
			m.sentDirectives[p.target] = p.cmd.Directive
		case p.cmd.Name == "clear_directive":
			delete(m.sentDirectives, p.target)
		}
		m.flash(nil, fmt.Sprintf("%s sent to %s", p.cmd.Title(), p.label))
	}
}

func pretty(v map[string]any) string {
	if len(v) == 0 {
		return "ok"
	}
	b, _ := json.MarshalIndent(v, "", "  ")
	return string(b)
}

func tierStyle(t commands.Tier) lipgloss.Style {
	switch t {
	case commands.Costly:
		return sWarn
	case commands.Irreversible:
		return sBad
	}
	return sGood
}

func (m *Model) commandOverlay(h int) string {
	p := m.cmdp
	w := min(m.w-8, 90)
	textW := w - 4
	head := sMuted.Render("Target  ") + sPrimary.Render(p.label)
	if p.heading != "" && p.stage == stagePick {
		head = p.heading
	}
	lines := []string{head, ""}
	title := "COMMAND"
	var hints string
	switch p.stage {
	case stagePick:
		title = "COMMANDS"
		lines = append(lines, sMuted.Render("Filter  ")+sText.Render(p.filter+"█"), "")
		vis := p.visible()
		if len(vis) == 0 {
			lines = append(lines, sMuted.Render("no commands available for this selection"))
		}
		nameW := 0
		for _, e := range vis {
			nameW = max(nameW, len(e.cmd.Title()))
		}
		for i, e := range vis {
			c := e.cmd
			row := fmt.Sprintf("%-*s %s %s", max(nameW, 14), c.Title(), tierStyle(c.Tier).Render(fmt.Sprintf("%-8s", c.Tier)), sMuted.Render(c.Summary))
			if p.heading != "" {
				row = fmt.Sprintf("%-*s %s %s", nameW, c.Title(), sText.Render(fmt.Sprintf("%-30s", e.label)), sMuted.Render(e.note))
			}
			if i == clamp(p.pick, len(vis)) {
				row = sSel.Render("▸ ") + row
			} else {
				row = "  " + row
			}
			lines = append(lines, row)
		}
		if p.heading != "" && len(vis) > 0 {
			if e := vis[clamp(p.pick, len(vis))]; e.note != "" {
				lines = append(lines, "", ansi.Wrap(sMuted.Render(e.label+": ")+e.note, textW, " "))
			}
		}
		hints = "type to filter · ↑/↓ choose · enter select · esc close"
	case stageForm:
		lines = append(lines, sBold.Render(p.cmd.Title())+"  "+sMuted.Render(p.cmd.Summary), "")
		hints = "tab next field · ←/→ choose · enter continue · esc close"
		for i, a := range p.cmd.Args {
			label := sMuted.Render(fmt.Sprintf("%-16s", a.Name))
			if i == p.focus {
				label = sPrimary.Render(fmt.Sprintf("%-16s", a.Name))
			}
			if p.options(i) != nil {
				stepped := stepLabel(a)
				cursor := "  "
				if i == p.focus {
					cursor = sSel.Render("▸ ")
				}
				label = cursor + sMuted.Render(fmt.Sprintf("%-10s", stepped+":"))
			}
			if p.checklistAt(i) {
				lines = append(lines, p.checklistLines(label, i == p.focus)...)
				hints = "↑/↓ device · space tick · enter continue · esc close"
				continue
			}
			if pp := p.places[i]; pp != nil {
				lines = append(lines, p.placeLines(label, pp, i == p.focus)...)
				if i == p.focus {
					hints = "↑/↓ row · ←/→ choose · tab next field · enter continue · esc close"
				}
				continue
			}
			if p.rowsAt(i) {
				lines = append(lines, p.rowLines(label, i == p.focus)...)
				hints = "↑/↓ resource · ←/→ 10 less/more · type an amount · enter continue · esc close"
				continue
			}
			if p.cmd.Name == "collect_resources" && p.stock == nil {
				lines = append(lines, strings.Repeat(" ", 17)+sWarn.Render("no stock known at "+cmp.Or(p.location, "this location")+" · type the amounts"))
			}
			value := p.inputs[i].View()
			if a.Kind == commands.Site && p.loadingSites {
				value = sInfo.Render("◐ reading locations…")
			}
			if opts := p.options(i); opts != nil {
				v := opts[p.choice[i]]
				value = sMuted.Render("◂ ") + sText.Render(cmp.Or(v, "any site")) + sMuted.Render(strings.TrimRight(" "+p.unitLabels[v], " ")+" ▸")
			}
			lines = append(lines, label+value)
		}
	case stageReview:
		req, _ := p.cmd.Build(p.target, p.args())
		lines = append(lines,
			sBold.Render(p.cmd.Title())+"  "+tierStyle(p.cmd.Tier).Render(p.cmd.Tier.String()),
			"",
			sMuted.Render("Request"),
			sText.Render(ansi.Wrap(req.String(), textW, " ,")),
		)
		if p.preview != "" {
			lines = append(lines, "", sMuted.Render("Dry run (nothing moved yet)"), sText.Render(ansi.Wrap(p.preview, textW, " ,")))
		}
		switch {
		case p.busy:
			lines = append(lines, "", sInfo.Render("◐ running the dry run…"))
			hints = "esc close"
		case p.cmd.Tier == commands.Irreversible:
			lines = append(lines, "", sBad.Render("This cannot be undone. Type "+p.target+" to confirm:"), p.confirm.View())
			hints = "enter send when the code matches · esc close"
		default:
			lines = append(lines, "", sPrimary.Render("Send it? ")+sMuted.Render("enter or y to send"))
			hints = "enter/y send · esc cancel"
		}
	case stageDone:
		hints = "enter or esc close"
		if p.err == "" {
			lines = append(lines, sGood.Render("✔ "+p.cmd.Title()+" sent"))
			if p.cmd.Name == "scan" {
				lines = append(lines, "", sPrimary.Render("v")+sMuted.Render(" view the system map"))
				hints = "v view system · enter or esc close"
			}
			lines = append(lines, "", sText.Render(ansi.Wrap(p.result, textW, " ,")))
		}
	}
	if p.busy && p.stage != stageReview {
		lines = append(lines, "", sInfo.Render("◐ sending…"))
	}
	if p.err != "" {
		lines = append(lines, "", sBad.Width(textW).Render("✘ "+p.err))
	}
	body := strings.Split(strings.Join(lines, "\n"), "\n")
	footer := []string{"", sMuted.Render(hints)}
	visible := h - 2 - len(footer)
	if total := len(body); total > visible {
		last := total - visible
		p.offset = min(p.offset, last)
		shown := fit(strings.Join(body[p.offset:p.offset+visible], "\n"), textW-2, visible)
		bar := scrollbar(len(body), visible, p.offset)
		for i := range shown {
			shown[i] += " " + bar[i]
		}
		body = shown
		footer[1] = sMuted.Render(fmt.Sprintf("%s · j/k scroll   %d–%d of %d", hints, p.offset+1, p.offset+visible, total))
	}
	body = append(body, footer...)
	return lipgloss.Place(m.w, h, lipgloss.Center, lipgloss.Center, panel(title, strings.Join(body, "\n"), w, len(body)+2, true))
}

// rowLines draws collect_resources as one row per stocked resource, then the total against the free cargo.
func (p *cmdPopup) rowLines(label string, focused bool) []string {
	var out []string
	total := 0
	rows := stockRows(p.stock)
	for j, r := range rows {
		cursor := "  "
		if focused && j == clamp(p.row, len(rows)) {
			cursor = sSel.Render("▸ ")
		}
		out = append(out, label+cursor+sText.Render(fmt.Sprintf("%-11s ", r))+sMuted.Render("◂ ")+sText.Render(fmt.Sprintf("%4d", p.load[r]))+
			sMuted.Render(fmt.Sprintf(" ▸  of %d here", p.stock[r])))
		label = strings.Repeat(" ", 16)
		total += p.load[r]
	}
	sum := fmt.Sprintf("total %d", total)
	if p.free >= 0 {
		sum += fmt.Sprintf(" · %d free", p.free)
	}
	return append(out, label+"  "+sMuted.Render(sum))
}
