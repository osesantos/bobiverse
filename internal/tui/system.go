package tui

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/osesantos/bobiverse/internal/commands"
	"github.com/osesantos/bobiverse/internal/game"
)

// SystemSource is implemented by feeds that can describe a star system.
type SystemSource interface {
	System(ctx context.Context, star string) (game.System, error)
}

// systemView is the SYSTEM drill-down from STARMAP; body indexes sys.Bodies.
type systemView struct {
	star    string
	sys     game.System
	loading bool
	err     string
	body    int

	locs     map[string]game.Location // body details already read, by designation
	locErr   map[string]string
	fetching map[string]bool // designations being read
}

// LocationSource is implemented by feeds that can describe one body.
type LocationSource interface {
	Location(ctx context.Context, code string) (game.Location, error)
}

type locationLoadedMsg struct {
	code string
	loc  game.Location
	err  error
}

// readLocations queues every body's details as soon as the system is known, closest first, so switching
// bodies never waits. Each read is cached for 10 minutes and spaced by the shared Budget.
func (m *Model) readLocations() tea.Cmd {
	v := m.sysv
	src, ok := m.feed.(LocationSource)
	if v == nil || !ok {
		return nil
	}
	var cmds []tea.Cmd
	for _, b := range v.sys.Bodies {
		code := b.Designation
		if _, done := v.locs[code]; done || v.fetching[code] || v.locErr[code] != "" {
			continue
		}
		v.fetching[code] = true
		cmds = append(cmds, func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), accountTimeout)
			defer cancel()
			loc, err := src.Location(ctx, code)
			return locationLoadedMsg{code: code, loc: loc, err: err}
		})
	}
	return tea.Batch(cmds...)
}

func (m *Model) locationLoaded(msg locationLoadedMsg) {
	v := m.sysv
	if v == nil {
		return
	}
	delete(v.fetching, msg.code)
	if msg.err != nil {
		v.locErr[msg.code] = msg.err.Error()
		return
	}
	v.locs[msg.code] = msg.loc
}

type systemLoadedMsg struct {
	star string
	sys  game.System
	err  error
}

// systemReloadEvery is how often an open SYSTEM view re-reads its system: a free cache hit, until an event
// such as scan.completed drops the cached entry and the next read fetches the new data.
const systemReloadEvery = 60 // ticks, 15 s

func (m *Model) openSystem(star string) tea.Cmd {
	m.tab, m.sysv = tabStarmap, &systemView{star: star, loading: true, locs: map[string]game.Location{}, locErr: map[string]string{}, fetching: map[string]bool{}}
	return m.readSystem()
}

// readSystem loads the open system without resetting the view, so the selected body stays.
func (m *Model) readSystem() tea.Cmd {
	src, ok := m.feed.(SystemSource)
	if !ok {
		m.sysv.loading, m.sysv.err = false, "system details are not available from this data source yet"
		return nil
	}
	star := m.sysv.star
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), accountTimeout)
		defer cancel()
		sys, err := src.System(ctx, star)
		return systemLoadedMsg{star: star, sys: sys, err: err}
	}
}

func (m *Model) systemLoaded(msg systemLoadedMsg) tea.Cmd {
	v := m.sysv
	if v == nil || v.star != msg.star {
		return nil
	}
	v.loading = false
	switch {
	case msg.err != nil && len(v.sys.Bodies) > 0:
		return nil // a failed re-read keeps the last good map on screen
	case msg.err != nil:
		v.err = msg.err.Error()
	default:
		v.sys, v.err = msg.sys, ""
	}
	v.body = clamp(v.body, len(v.sys.Bodies))
	return m.readLocations()
}

func (m *Model) updateSystem(k string) tea.Cmd {
	v := m.sysv
	switch k {
	case "esc":
		m.sysv = nil
	case "left", "h", "k", "up":
		v.body = clamp(v.body-1, len(v.sys.Bodies))
	case "right", "l", "j", "down":
		v.body = clamp(v.body+1, len(v.sys.Bodies))
	case "enter":
		return m.openEvents()
	case "r":
		keys := []string{"systems/" + v.star}
		if len(v.sys.Bodies) > 0 {
			keys = append(keys, "locations/"+v.sys.Bodies[v.body].Designation)
		}
		if inv, ok := m.feed.(Invalidator); ok {
			inv.Invalidate(keys...)
		}
		v.locs, v.locErr = map[string]game.Location{}, map[string]string{}
		return m.readSystem()
	case "a":
		return m.systemCommands()
	case "tab", "shift+tab", "q", "ctrl+c":
		return m.updateKeys(k)
	}
	return nil
}

// systemCommands offers travel to the selected body for every unit that can travel, units already in this
// system first, plus a scan by a replicant here when the system is unscanned.
func (m *Model) systemCommands() tea.Cmd {
	v := m.sysv
	if why := m.canCommand(); why != "" {
		m.flash(fmt.Errorf("%s", why), "")
		return nil
	}
	if len(v.sys.Bodies) == 0 {
		return nil
	}
	dest := v.sys.Bodies[v.body].Designation
	m.travelMenu(dest, v.star, "")
	if !v.sys.Scanned {
		for _, r := range m.snap.Replicants {
			if i := slices.IndexFunc(commands.Catalogue, func(c commands.Command) bool { return c.Name == "scan" && c.Scope == commands.Replicant }); i >= 0 && r.Star == v.star {
				m.cmdp.entries = append(m.cmdp.entries, cmdEntry{cmd: commands.Catalogue[i], target: r.Code, label: r.Name + " (system not scanned)", replicantCode: r.Code, star: r.Star})
			}
		}
	}
	return nil
}

// travelMenu offers travel to dest for every unit that can get there, units already in destStar first.
// Between systems only replicants and surge-capable devices can go.
func (m *Model) travelMenu(dest, destStar, note string) tea.Cmd {
	if why := m.canCommand(); why != "" {
		m.flash(fmt.Errorf("%s", why), "")
		return nil
	}
	travel := map[commands.Scope]commands.Command{}
	for _, c := range commands.Catalogue {
		if c.Name == "travel" {
			travel[c.Scope] = c
		}
	}
	var here, away []cmdEntry
	add := func(e cmdEntry, star string) {
		if star == destStar {
			here = append(here, e)
		} else {
			away = append(away, e)
		}
	}
	for _, r := range m.snap.Replicants {
		vessel := "vessel"
		for _, d := range r.Devices {
			if d.Host {
				vessel = strings.ReplaceAll(d.Type, "_", " ")
			}
		}
		add(cmdEntry{cmd: travel[commands.Replicant], target: r.Code, label: r.Name + " · " + vessel, replicantCode: r.Code, star: r.Star, note: r.Location}, r.Star)
		for _, d := range r.Devices {
			canGo := r.Star == destStar || slices.Contains(d.Features, "surge")
			if !d.Host && canGo && (d.Commands == nil || slices.Contains(d.Commands, "travel")) {
				add(cmdEntry{cmd: travel[commands.Device], target: d.Code, label: d.Type + " " + d.Code, replicantCode: r.Code, star: r.Star, note: d.Location}, r.Star)
			}
		}
	}
	heading := sMuted.Render("Destination  ") + sPrimary.Render(dest)
	if note != "" {
		heading += sMuted.Render(" · " + note)
	}
	m.cmdp = &cmdPopup{heading: heading, entries: append(here, away...), prefill: map[string]string{"destination": dest}}
	return nil
}

// orrery draws the system on one log-scaled line: habitable zone, orbit, labels, then replicants and moons.
func (m *Model) orrery(w int) string {
	v := m.sysv
	s := v.sys
	if len(s.Bodies) == 0 {
		return sMuted.Render("no bodies reported for this system")
	}
	lo := s.Bodies[0].AU
	if s.HabInner > 0 {
		lo = min(lo, s.HabInner)
	}
	hi := s.Bodies[len(s.Bodies)-1].AU
	lo, hi = math.Log10(max(lo*0.6, 1e-3)), math.Log10(hi*1.15)
	col := func(au float64) int {
		return min(4+int((math.Log10(max(au, 1e-3))-lo)/(hi-lo)*float64(w-6)), w-1)
	}

	rows := make([][]string, 4)
	for i := range rows {
		rows[i] = make([]string, w)
		for x := range rows[i] {
			rows[i][x] = " "
		}
	}
	for x := 2; x < w; x++ {
		rows[1][x] = sMuted.Render("━")
	}
	rows[1][0] = sPrimary.Render("✹")
	if s.HabOuter > s.HabInner {
		for x := col(s.HabInner); x <= col(s.HabOuter); x++ {
			rows[0][x] = sGood.Render("░")
		}
	}

	taken := map[int]bool{}
	place := func(x int) int {
		for x < w-1 && taken[x] {
			x++
		}
		taken[x] = true
		return x
	}
	starPrefix := s.Star + "-"
	for i, b := range s.Bodies {
		selected := i == v.body
		style := bodyStyle(b)
		if selected {
			style = sSel
		}
		x := place(col(b.AU))
		switch b.Kind {
		case game.Belt:
			end := max(col(b.AUOuter), x+2)
			for c := x; c <= min(end, w-1); c++ {
				rows[1][c] = style.Render("⁘")
				taken[c] = true
			}
		case game.Oort:
			for c := x; c < w; c++ {
				rows[1][c] = style.Render("⋯")
			}
		default:
			rows[1][x] = style.Render(bodyGlyph(b))
		}
		label := strings.TrimPrefix(b.Designation, starPrefix)
		if selected && m.blink() {
			label = "[" + label + "]"
		}
		if fits(rows[2], x, len(label)) || selected {
			for j, ch := range label {
				if x+j < w {
					rows[2][x+j] = map[bool]lipgloss.Style{true: sPrimary, false: sMuted}[selected].Render(string(ch))
				}
			}
		}
		here := m.replicantsAt(b.Designation)
		switch {
		case len(here) > 0:
			rows[3][x] = sInfo.Render("▲")
		case b.Moons > 0:
			for j := range min(b.Moons, 3) {
				if x+j < w {
					rows[3][x+j] = sMuted.Render("·")
				}
			}
		}
	}
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = strings.Join(r, "")
	}
	return strings.Join(out, "\n")
}

func fits(row []string, x, n int) bool {
	if x+n > len(row) {
		return false
	}
	for j := max(x-1, 0); j < min(x+n+1, len(row)); j++ {
		if row[j] != " " {
			return false
		}
	}
	return true
}

func bodyGlyph(b game.Body) string {
	switch {
	case b.Kind == game.Kuiper:
		return "┊"
	case strings.Contains(b.Type, "gas"):
		return "◍"
	case strings.Contains(b.Type, "ice"):
		return "○"
	case strings.Contains(b.Type, "ocean"):
		return "◉"
	}
	return "●"
}

func bodyStyle(b game.Body) lipgloss.Style {
	switch {
	case b.Habitable:
		return sGood
	case b.Kind == game.Belt:
		return sWarn
	case b.Kind == game.Kuiper || b.Kind == game.Oort:
		return sInfo
	case !b.Scanned:
		return sMuted
	}
	return sText
}

// replicantsAt names the replicants whose location is the body or a point on it, such as a Lagrange point.
func (m *Model) replicantsAt(designation string) []string {
	var out []string
	for _, r := range m.snap.Replicants {
		if r.Location == designation || strings.HasPrefix(r.Location, designation+"-") {
			out = append(out, r.Name)
		}
	}
	return out
}

// levelBars turns a resource level word, or a number from a belt scan, into a short gauge.
func levelBars(level string) string {
	n, known := map[string]int{"none": 0, "trace": 1, "low": 1, "moderate": 2, "medium": 2, "high": 3, "abundant": 4, "very_high": 4}[level]
	if _, err := strconv.ParseFloat(level, 64); err == nil {
		return sText.Render(level)
	}
	if !known {
		return sMuted.Render(level)
	}
	return levelStyle(float64(n)/4).Render(strings.Repeat("▰", n)) + sMuted.Render(strings.Repeat("▱", 4-n)) + " " + sMuted.Render(level)
}

func (m *Model) bodyDetail() string {
	v := m.sysv
	if len(v.sys.Bodies) == 0 {
		return ""
	}
	b := v.sys.Bodies[v.body]
	title := b.Designation
	if b.Name != "" {
		title += "  " + b.Name
	}
	where := fmt.Sprintf("%.2f AU", b.AU)
	if b.Kind == game.Belt {
		where = fmt.Sprintf("%.2f–%.2f AU", b.AU, b.AUOuter)
	}
	yes := func(ok bool, y, n string) string {
		if ok {
			return sGood.Render(y)
		}
		return sMuted.Render(n)
	}
	lines := []string{
		sPrimary.Render(title),
		sMuted.Render("type      ") + sText.Render(strings.ReplaceAll(b.Type, "_", " ")) + sMuted.Render(" · "+where),
	}
	if b.Kind == game.Planet {
		lines = append(lines,
			sMuted.Render("habitable ")+yes(b.Habitable, "✓ in the habitable zone", "no"),
			sMuted.Render("scanned   ")+yes(b.Scanned, "✓", "not yet — survey it with a drone"),
		)
		if len(m.sysv.locs[b.Designation].Moons) == 0 {
			lines = append(lines, sMuted.Render("moons     ")+sText.Render(fmt.Sprint(b.Moons)))
		}
		if b.Salvage > 0 {
			lines = append(lines, sMuted.Render("salvage   ")+sWarn.Render(fmt.Sprintf("%d site(s)", b.Salvage)))
		}
	}
	if b.Density != "" {
		lines = append(lines, sMuted.Render("density   ")+sText.Render(b.Density))
	}
	// One resource list: the location's scarcity once read, the system scan's levels until then, in the same place.
	if l, ok := m.sysv.locs[b.Designation]; ok && len(l.Scarcity) > 0 {
		lines = append(lines, "", sMuted.Render("resources · scarce → rich"))
		for _, r := range l.Scarcity {
			lines = append(lines, fmt.Sprintf("%-11s %s", r[0], scarcityBars(r[1])))
		}
	} else if len(b.Resources) > 0 {
		lines = append(lines, "", sMuted.Render("resources"))
		for _, r := range b.Resources {
			lines = append(lines, fmt.Sprintf("%-11s %s", r[0], levelBars(r[1])))
		}
	}
	if here := m.replicantsAt(b.Designation); len(here) > 0 {
		lines = append(lines, "", sInfo.Render("▲ "+strings.Join(here, ", ")+" here"))
	}
	return strings.Join(append(lines, m.locationLines(b)...), "\n")
}

func (m *Model) systemSummary() string {
	s := m.sysv.sys
	planets, scanned := 0, 0
	for _, b := range s.Bodies {
		if b.Kind == game.Planet {
			planets++
			if b.Scanned {
				scanned++
			}
		}
	}
	scan := sGood.Render("✓ scanned")
	if !s.Scanned {
		scan = sWarn.Render("not scanned — a replicant here can scan it (a)")
	}
	life := sMuted.Render("none detected")
	if s.Life {
		life = sGood.Render("✓ life detected")
	}
	lines := []string{
		sMuted.Render("star        ") + sText.Render(fmt.Sprintf("%s-type · %d K", s.Spectral, s.TempK)),
		sMuted.Render("habitable   ") + sText.Render(fmt.Sprintf("%.2f–%.2f AU", s.HabInner, s.HabOuter)),
		sMuted.Render("system      ") + scan,
		sMuted.Render("planets     ") + sText.Render(fmt.Sprintf("%d (%d surveyed)", planets, scanned)),
		sMuted.Render("entry point ") + sText.Render(s.EntryPoint),
		sMuted.Render("life        ") + life,
		sMuted.Render("mining      ") + sText.Render(fmt.Sprintf("+%.0f%% bonus", s.MiningBonus)),
	}
	for _, row := range []struct {
		label string
		xs    []string
	}{{"stations    ", s.Stations}, {"shops       ", s.Shops}, {"events      ", s.Events}} {
		if len(row.xs) > 0 {
			lines = append(lines, sMuted.Render(row.label)+sText.Render(strings.Join(row.xs, ", ")))
		}
	}
	return strings.Join(lines, "\n")
}

func (m *Model) systemScreen(h int) string {
	v := m.sysv
	title := "SYSTEM · " + v.star
	switch {
	case v.loading:
		return panel(title, sInfo.Render("◐ reading system data…"), m.w, h, true)
	case v.err != "" && len(v.sys.Bodies) == 0:
		return panel(title, sBad.Width(m.w-6).Render("✘ "+v.err), m.w, h, true)
	}
	orreryH := 6
	map_ := panel(title+" · "+v.sys.Spectral+"-type", m.orrery(m.w-4), m.w, orreryH, true)
	half := m.w / 2
	body := "BODY"
	if len(v.sys.Bodies) > 0 {
		body = strings.ToUpper(string(v.sys.Bodies[v.body].Kind))
	}
	return lipgloss.JoinVertical(lipgloss.Left, map_, lipgloss.JoinHorizontal(lipgloss.Top,
		panel(body, m.bodyDetail(), half, h-orreryH, false),
		panel("SYSTEM", m.systemSummary(), m.w-half, h-orreryH, false)))
}

// locationLines adds what GET /v1/locations/{body} knows: facts, life, scarcity, moons, sites, mission, devices and stock.
func (m *Model) locationLines(b game.Body) []string {
	v := m.sysv
	code := b.Designation
	l, ok := v.locs[code]
	switch {
	case v.locErr[code] != "":
		return []string{"", sMuted.Render("details unavailable: " + v.locErr[code])}
	case !ok && v.fetching[code] && len(b.Resources) > 0:
		return nil // the system levels already fill this space; no loading line, so the panel does not jump
	case !ok && v.fetching[code]:
		return []string{"", sInfo.Render("◐ reading details…")}
	case !ok:
		return nil
	}
	w := m.w/2 - 6
	row := func(label, value string) string { return sMuted.Render(fmt.Sprintf("%-10s ", label)) + value }
	lines := []string{""}
	for _, f := range l.Facts {
		if f[0] == "kind" && f[1] == strings.ReplaceAll(b.Type, "_", " ") {
			continue // already on the type row
		}
		lines = append(lines, row(f[0], sText.Render(f[1])))
	}
	if l.LifeStage != "" {
		life := sMuted.Render(l.LifeStage)
		if l.LifeStage != "none" {
			life = sGood.Render(l.LifeStage)
		}
		lines = append(lines, row("life", life))
	}
	lines = append(lines, listRows("tags", l.Tags, func(s string) string { return sText.Render(s) }, w)...)
	moons := make([]string, len(l.Moons))
	for i, mn := range l.Moons {
		moons[i] = mn.Designation + " " + mn.Type
	}
	lines = append(lines, listRows("moons", moons, func(s string) string { return sText.Render(s) }, w)...)
	if len(l.Sites) > 0 {
		lines = append(lines, "", sMuted.Render("sites · left"))
	}
	for _, s := range l.Sites {
		head := sText.Render(s.Code)
		if s.Kind != "" {
			head += sMuted.Render(" · " + s.Kind)
		}
		lines = append(lines, head)
		for _, r := range s.Resources {
			lines = append(lines, fmt.Sprintf("%-11s %s", r.Resource, leftBars(r.Left, r.Amount)))
		}
	}
	if mi := l.Mission; mi != nil {
		lines = append(lines, "", sPrimary.Render("★ "+mi.Title)+sMuted.Render(fmt.Sprintf("  tier %d · enter for events here", mi.Tier)))
	}
	if len(l.Devices) > 0 {
		lines = append(lines, "")
		for i, d := range l.Devices {
			label := ""
			if i == 0 {
				label = "here"
			}
			lines = append(lines, row(label, sText.Render(d.Type+" "+d.Code)+sMuted.Render(" · "+d.Status)))
		}
	}
	var stock []string
	for _, res := range resourceOrder(l.Stock) {
		if n := l.Stock[res]; n > 0 {
			stock = append(stock, fmt.Sprintf("%s %d", res, n))
		}
	}
	return append(lines, listRows("stock", stock, func(s string) string { return sText.Render(s) }, w)...)
}

// scarcityBars draws the belt scarcity scale, scarce → rich, like resource levels.
func scarcityBars(level string) string {
	n, known := map[string]int{"scarce": 1, "low": 2, "moderate": 3, "high": 4, "rich": 5}[level]
	if !known {
		return sMuted.Render(level)
	}
	return leftBars(float64(n)/5, level)
}

// leftBars draws how much is left on the same five-step scale, any bit left showing at least one step.
func leftBars(left float64, label string) string {
	if left < 0 {
		return sMuted.Render(label)
	}
	n := min(int(math.Ceil(left*5)), 5)
	return levelStyle(left).Render(strings.Repeat("▰", n)) + sMuted.Render(strings.Repeat("▱", 5-n)+" "+label)
}
