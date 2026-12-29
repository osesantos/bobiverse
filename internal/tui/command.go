package tui

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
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
	units         []string          // your other devices in the system, most damaged first, for DeviceCode args
	unitLabels    map[string]string // device type and condition, by code
	prefill       map[string]string // arg values chosen elsewhere, such as a travel destination from the SYSTEM view
	hint          string            // shown under the form
	offset        int               // first visible line when the popup scrolls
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
	hint          string            // shown under the form, such as the stock where a transport stands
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
		if strings.Contains(e.cmd.Name, p.filter) || strings.Contains(strings.ToLower(e.label), p.filter) {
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
	p.hint = e.hint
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
		cmds = commands.For(commands.Device, d.Commands)
	}
	p.entries = p.sameTarget(cmds)
	if d, ok := m.selectedDevice(); ok && m.fleetDev {
		for i, e := range p.entries {
			if e.cmd.Name == "collect_resources" {
				stock := m.snap.LocalInventory[d.Location]
				p.entries[i].prefill = map[string]string{"resources": amounts(fitCargo(stock, stock, d))}
				p.entries[i].hint = "here " + cmp.Or(amounts(stock), "nothing stocked")
				if d.CargoCap > 0 {
					p.entries[i].hint += fmt.Sprintf(" · cargo %d/%d", d.CargoUsed, d.CargoCap)
				}
			}
		}
	}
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
		if i == p.focus && p.options(i) == nil {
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
	case k == commands.DeviceCode && len(p.units) > 0:
		return p.units
	}
	return nil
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

type cmdSitesMsg struct {
	location string
	sites    []string
}

// loadSites offers Site args the salvage sites the system lists at the device's location, then the location's
// resource sites; both reads go through the cache.
func (m *Model) loadSites() tea.Cmd {
	p := m.cmdp
	src, ok := m.feed.(SystemSource)
	if !ok || p == nil || p.location == "" || !slices.ContainsFunc(p.cmd.Args, func(a commands.Arg) bool { return a.Kind == commands.Site }) {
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

func (p *cmdPopup) args() map[string]string {
	out := map[string]string{}
	for i, a := range p.cmd.Args {
		if opts := p.options(i); opts != nil {
			out[a.Name] = opts[p.choice[i]]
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
				return tea.Batch(p.pickEntry(vis[clamp(p.pick, len(vis))]), m.loadSites())
			}
		default:
			k = strings.ToLower(k)
			if len(k) == 1 && (strings.ContainsRune("_-", rune(k[0])) || k[0] >= 'a' && k[0] <= 'z' || k[0] >= '0' && k[0] <= '9') {
				p.filter += k
				p.pick = 0
			}
		}
	case stageForm:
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
		case opts == nil:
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
		err := api.Post(ctx, tok, req.Path, req.Body, &out)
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
		err := api.Post(ctx, tok, req.Path, req.Body, &out)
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
		m.flash(nil, fmt.Sprintf("%s sent to %s", p.cmd.Name, p.label))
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
			nameW = max(nameW, len(e.cmd.Name))
		}
		for i, e := range vis {
			c := e.cmd
			row := fmt.Sprintf("%-14s %s %s", c.Name, tierStyle(c.Tier).Render(fmt.Sprintf("%-8s", c.Tier)), sMuted.Render(c.Summary))
			if p.heading != "" {
				row = fmt.Sprintf("%-*s %s %s", nameW, c.Name, sText.Render(fmt.Sprintf("%-30s", e.label)), sMuted.Render(e.note))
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
		lines = append(lines, sBold.Render(p.cmd.Name)+"  "+sMuted.Render(p.cmd.Summary), "")
		for i, a := range p.cmd.Args {
			label := sMuted.Render(fmt.Sprintf("%-16s", a.Name))
			if i == p.focus {
				label = sPrimary.Render(fmt.Sprintf("%-16s", a.Name))
			}
			value := p.inputs[i].View()
			if a.Kind == commands.Site && p.loadingSites {
				value = sInfo.Render("◐ reading sites…")
			}
			if opts := p.options(i); opts != nil {
				v := opts[p.choice[i]]
				value = sMuted.Render("◂ ") + sText.Render(cmp.Or(v, "any site")) + sMuted.Render(strings.TrimRight(" "+p.unitLabels[v], " ")+" ▸")
			}
			lines = append(lines, label+value)
		}
		if p.hint != "" {
			lines = append(lines, "", ansi.Wrap(sMuted.Render(p.hint), textW, " "))
		}
		hints = "tab next field · ←/→ choose · enter continue · esc close"
	case stageReview:
		req, _ := p.cmd.Build(p.target, p.args())
		lines = append(lines,
			sBold.Render(p.cmd.Name)+"  "+tierStyle(p.cmd.Tier).Render(p.cmd.Tier.String()),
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
			lines = append(lines, sGood.Render("✔ "+p.cmd.Name+" sent"))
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
