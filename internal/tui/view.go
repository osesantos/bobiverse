package tui

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/osesantos/bobiverse/internal/game"
	"github.com/osesantos/bobiverse/internal/localstate"
	"github.com/osesantos/bobiverse/internal/secret"
)

func (m *Model) View() tea.View {
	var out string
	switch {
	case m.w == 0:
	case m.w < minWidth || m.h < minHeight:
		out = lipgloss.Place(m.w, m.h, lipgloss.Center, lipgloss.Center,
			sWarn.Render(fmt.Sprintf("⚠ viewport too small — need %d×%d, have %d×%d", minWidth, minHeight, m.w, m.h)))
	default:
		bodyH := m.h - 3
		out = strings.Join([]string{m.titlebar(), m.tabs(), m.body(bodyH), m.footer()}, "\n")
	}
	v := tea.NewView(out)
	v.AltScreen = true
	return v
}

func (m *Model) body(h int) string {
	switch m.tab {
	case tabFleet:
		return m.fleetView(h)
	case tabStarmap:
		return m.starmapView(h)
	case tabComms:
		return m.commsView(h)
	case tabUplink:
		return m.uplinkView(h)
	case tabBlueprints:
		return m.blueprintsView(h)
	}
	return m.bridgeView(h)
}

func (m *Model) blink() bool { return m.frame/2%2 == 0 }

func (m *Model) alerts() []string {
	var out []string
	for _, r := range m.snap.Replicants {
		if r.Hull < 0.35 {
			out = append(out, r.Name+" hull critical")
		}
		if r.Energy != game.Unknown && r.Energy < 0.25 {
			out = append(out, r.Name+" energy low")
		}
	}
	if len(m.snap.Events) > 0 && m.snap.Events[0].Name == "system.impact_warning" && m.now.Sub(m.snap.Events[0].CreatedAt).Seconds() < 30 {
		out = append(out, "impact warning")
	}
	return out
}

func (m *Model) titlebar() string {
	stardate := fmt.Sprintf(" stardate %d.%03d · %s ", m.now.Year(), m.now.YearDay(), m.now.Format("15:04:05"))
	left := sBrand.Render("⬢ BOB-NET COMMAND") + sBar.Render(stardate)

	s := m.snap.Sync
	link := sGood.Render("◉ LINK")
	if !s.Connected {
		link = sBad.Render("○ NO LINK")
	} else if !m.blink() {
		link = sAqua.Render("◎ LINK")
	}
	source := sMuted.Render(" " + strings.ToUpper(s.Source))
	budget := fmt.Sprintf("  API %s %d/%d", gauge(1-float64(s.RateUsed)/float64(max(s.RateLimit, 1)), 6), s.RateUsed, s.RateLimit)
	cache := fmt.Sprintf("  CACHE %s", levelStyle(s.HitRatio()).Render(pct(s.HitRatio())))
	right := sPanelBg.Render(link+source+sText.Render(budget+cache)) + sBar.Render(" ")
	if a := m.alerts(); len(a) > 0 && m.blink() {
		right = sAlert.Render(fmt.Sprintf("⚠ %d ALERT", len(a))) + right
	}
	pad := max(m.w-lipgloss.Width(left)-lipgloss.Width(right), 0)
	return left + sBar.Render(strings.Repeat(" ", pad)) + right
}

func (m *Model) tabs() string {
	var b strings.Builder
	for i, n := range tabNames {
		label := fmt.Sprintf("%d %s", i+1, n)
		if tab(i) == m.tab {
			b.WriteString(sTabOn.Render(label))
		} else {
			b.WriteString(sTabOff.Render(label))
		}
	}
	return b.String()
}

func (m *Model) footer() string {
	if m.status != "" && m.now.Before(m.statusUntil) {
		st := sGood
		if strings.HasPrefix(m.status, "✘") {
			st = sBad
		}
		return sBar.Width(m.w).Render(" " + st.Render(m.status))
	}
	hints := [][2]string{{"1-6", "station"}, {"tab", "next"}, {"j/k", "select"}}
	switch {
	case m.acct != nil:
		hints = [][2]string{{"tab", "next field"}, {"←/→", "create/rotate"}, {"enter", "send"}, {"esc", "close"}}
	case m.editing:
		hints = [][2]string{{"enter", "store in keyring"}, {"esc", "cancel"}}
	case m.confirmDelete:
		hints = [][2]string{{"y", "confirm delete"}, {"any", "cancel"}}
	case m.msg != nil:
		hints = [][2]string{{"j/k", "scroll"}, {"pgup/pgdn", "page"}, {"esc", "close"}}
	case m.cmdp != nil, m.devp != nil, m.evp != nil:
		hints = [][2]string{{"esc", "close"}}
	case m.tab == tabStarmap && m.sysv != nil:
		hints = [][2]string{{"←/→", "body"}, {"enter", "events here"}, {"a", "travel here"}, {"r", "refresh"}, {"esc", "back to starmap"}, {"1-6", "station"}}
	case m.tab == tabStarmap:
		hints = append(hints, [2]string{"enter", "open system"})
	case m.tab == tabBlueprints:
		hints = append(hints, [2]string{"a", "print"}, [2]string{"[ ]", "replicant"})
	case m.tab == tabFleet && m.fleetDev:
		hints = [][2]string{{"j/k", "device"}, {"enter", "details & logs"}, {"a", "device commands"}, {"esc", "back to replicants"}}
	case m.tab == tabFleet:
		hints = append(hints, [2]string{"enter", "devices"}, [2]string{"a", "replicant commands"})
	case m.tab == tabComms:
		hints = append(hints, [2]string{"enter", "read"}, [2]string{"f", "filter"})
	case m.tab == tabUplink:
		hints = append(hints, [2]string{"s", "local/bobd"}, [2]string{"r", "register/rotate"}, [2]string{"enter", "paste token"}, [2]string{"d", "delete token"})
	}
	if m.msg == nil && m.acct == nil && m.cmdp == nil && m.devp == nil && m.evp == nil && !m.editing {
		hints = append(hints, [2]string{"q", "quit"})
	}
	parts := make([]string, len(hints))
	for i, h := range hints {
		parts[i] = sKey.Render(h[0]) + sMuted.Render(" "+h[1])
	}
	return sBar.Width(m.w).Render(" " + strings.Join(parts, "  "))
}

// ── BRIDGE ────────────────────────────────────────────────────────────

func (m *Model) bridgeView(h int) string {
	commsH := min(10, h/3)
	topH := h - commsH
	fleetW := 34
	sideW := 36
	midW := m.w - fleetW - sideW
	cargoH := len(resourceOrder(m.snap.Inventory)) + 4
	side := lipgloss.JoinVertical(lipgloss.Left,
		panel("CARGO HOLD", m.cargo(sideW-4), sideW, cargoH, false),
		panel("OBJECTIVES", m.objectives(), sideW, topH-cargoH, false))
	top := lipgloss.JoinHorizontal(lipgloss.Top,
		panel(fmt.Sprintf("FLEET · %d", len(m.snap.Replicants)), m.fleetList(), fleetW, topH, true),
		panel(m.vesselTitle(), m.vessel(midW-4), midW, topH, false),
		side)
	return lipgloss.JoinVertical(lipgloss.Left, top, panel("COMMS · live", m.commsLines(m.snap.Events, commsH-2, -1), m.w, commsH, false))
}

func (m *Model) selected() (game.Replicant, bool) {
	if len(m.snap.Replicants) == 0 {
		return game.Replicant{}, false
	}
	return m.snap.Replicants[clamp(m.sel, len(m.snap.Replicants))], true
}

func (m *Model) fleetList() string {
	var rows []string
	for i, r := range m.snap.Replicants {
		row := fmt.Sprintf("%s %-7s %-16s %s", activityGlyph(string(r.Activity)), r.Name, r.Star, levelStyle(r.Hull).Render("♥"))
		if i == m.sel {
			rows = append(rows, sSel.Render("▸ "+row))
		} else {
			rows = append(rows, "  "+row)
		}
	}
	return strings.Join(rows, "\n")
}

func (m *Model) vesselTitle() string {
	r, ok := m.selected()
	if !ok {
		return "VESSEL"
	}
	return "VESSEL · " + strings.ToUpper(r.Name) + " · " + r.Code
}

func (m *Model) vessel(w int) string {
	r, ok := m.selected()
	if !ok {
		return sMuted.Render("no replicants online")
	}
	barW := min(max(w-20, 10), 24)
	lines := []string{
		sBold.Render(strings.ToUpper(string(r.Activity))) + "  " + activityGlyph(string(r.Activity)),
		"",
		sMuted.Render("Location ") + " " + sInfo.Render(r.Location),
		sMuted.Render("Hull     ") + " " + gauge(r.Hull, barW) + " " + pct(r.Hull),
		sMuted.Render("Energy   ") + " " + gaugeOrNA(r.Energy, barW),
		"",
	}
	if t := activeTask(r.Task, m.now); t != nil {
		p := t.Progress(m.now)
		lines = append(lines,
			sMuted.Render("Task     ")+" "+sText.Render(t.Label),
			"          "+progress(p, barW, pal.Primary)+" "+pct(p),
			"          "+sPrimary.Render("T-"+eta(t.EndsAt.Sub(m.now))),
			"")
	}
	lines = append(lines, sMuted.Render(fmt.Sprintf("Devices (%d)", len(r.Devices))))
	for _, d := range r.Devices {
		lines = append(lines, fmt.Sprintf("  %s %s %-14s %s", activityGlyph(string(d.Activity)), sText.Render(d.Code), d.Type, sMuted.Render(d.Resource)))
	}
	return strings.Join(lines, "\n")
}

func (m *Model) cargo(w int) string {
	peak := 1
	for _, v := range m.snap.Inventory {
		peak = max(peak, v)
	}
	barW := max(w-18, 4)
	var rows []string
	for _, res := range resourceOrder(m.snap.Inventory) {
		v := m.snap.Inventory[res]
		rows = append(rows, fmt.Sprintf("%-10s %s %5d", res, progress(float64(v)/float64(peak), barW, pal.Aqua), v))
	}
	return strings.Join(rows, "\n")
}

func (m *Model) objectives() string {
	var rows []string
	for _, o := range m.snap.Objectives {
		if o.Done {
			rows = append(rows, sGood.Render("✔ ")+sMuted.Render(o.Title))
		} else {
			rows = append(rows, sPrimary.Render("◇ ")+sText.Render(o.Title))
		}
	}
	if a := m.alerts(); len(a) > 0 {
		rows = append(rows, "", sBad.Render("ALERTS"))
		for _, s := range a {
			rows = append(rows, sWarn.Render("⚠ "+s))
		}
	}
	return strings.Join(rows, "\n")
}

func (m *Model) commsLines(events []game.Event, n, cursor int) string {
	start := max(0, cursor-n+1)
	var rows []string
	for i := start; i < len(events) && len(rows) < n; i++ {
		e := events[i]
		st := eventStyle(e)
		mark := " "
		if m.read[e.ID] {
			mark = sGood.Render("✓")
		}
		row := fmt.Sprintf("%s %s %s %s %s  %s", mark, sMuted.Render(ago(m.now, e.CreatedAt)), st.Render("●"), st.Render(fmt.Sprintf("%-30s", e.Name)), sMuted.Render(fmt.Sprintf("%-8s", e.DeviceCode)), sText.Render(e.Summary))
		switch {
		case i == cursor:
			row = sSel.Render("▸ ") + row
		case cursor >= 0:
			row = "  " + row
		}
		rows = append(rows, row)
	}
	if len(rows) == 0 {
		return sMuted.Render("radio silence")
	}
	return strings.Join(rows, "\n")
}

// ── FLEET ─────────────────────────────────────────────────────────────

func (m *Model) fleetView(h int) string {
	tableH := len(m.snap.Replicants) + 4
	var rows []string
	rows = append(rows, sMuted.Render(fmt.Sprintf("  %-9s %-8s %-11s %-22s %-13s %-13s %s", "CODE", "NAME", "STATE", "LOCATION", "HULL", "ENERGY", "TASK")))
	for i, r := range m.snap.Replicants {
		row := fmt.Sprintf("%-9s %-8s %s %-9s %-22s %s %s %s", r.Code, r.Name, activityGlyph(string(r.Activity)), r.Activity, r.Location, gaugeOrNA(r.Hull, 8), gaugeOrNA(r.Energy, 8), m.taskCell(r.Task))
		if i == m.sel {
			row = sSel.Render("▸ ") + row
		} else {
			row = "  " + row
		}
		rows = append(rows, row)
	}
	switch {
	case m.cmdp != nil:
		return m.commandOverlay(h)
	case m.msg != nil:
		return m.messageOverlay(h)
	case m.devp != nil:
		return m.deviceOverlay(h)
	}
	r, _ := m.selected()
	typeW := 16
	for _, d := range r.Devices {
		typeW = max(typeW, len(d.Type))
	}
	dev := []string{sMuted.Render(fmt.Sprintf("    %-9s %-*s %-6s  %-22s %-10s %-12s %-18s %s", "CODE", typeW, "TYPE", "", "LOCATION", "HULL", "RESOURCE", "DIRECTIVE", "TASK"))}
	for i, d := range r.Devices {
		host := "      "
		if d.Host {
			host = sPrimary.Render("⬢ host")
		}
		row := fmt.Sprintf("%s %-9s %-*s %s  %-22s %s %s %s %s", activityGlyph(string(d.Activity)), d.Code, typeW, d.Type, host, d.Location,
			gaugeOrNA(d.Capacity, 5), sMuted.Render(fmt.Sprintf("%-12s", d.Resource)), m.directiveCell(d), m.taskCell(d.Task))
		if m.fleetDev && i == clamp(m.devSel, len(r.Devices)) {
			row = sSel.Render("▸ ") + row
		} else {
			row = "  " + row
		}
		dev = append(dev, row)
	}
	if len(r.Devices) == 0 {
		dev = []string{sMuted.Render("no devices")}
	}
	title := "DEVICES · " + strings.ToUpper(r.Name)
	if !m.fleetDev {
		title += " · enter to select"
	}
	return lipgloss.JoinVertical(lipgloss.Left,
		panel("REPLICANTS", strings.Join(rows, "\n"), m.w, tableH, !m.fleetDev),
		panel(title, strings.Join(dev, "\n"), m.w, h-tableH, m.fleetDev))
}

// ── STARMAP ───────────────────────────────────────────────────────────

func (m *Model) starmapView(h int) string {
	if m.cmdp != nil {
		return m.commandOverlay(h)
	}
	if m.msg != nil {
		return m.messageOverlay(h)
	}
	if m.evp != nil {
		return m.eventsOverlay(h)
	}
	if m.sysv != nil {
		return m.systemScreen(h)
	}
	sideW := 46
	mapW := m.w - sideW
	stars := m.starList()
	var target string
	sel := clamp(m.starSel, len(stars))
	if len(stars) > 0 {
		target = stars[sel].Designation
	}
	explored := 0
	for _, s := range m.snap.Stars {
		if s.Explored {
			explored++
		}
	}
	side := []string{sMuted.Render(fmt.Sprintf("Known %d · Explored %d · nearest first", len(m.snap.Stars), explored)), ""}
	rows := max(h-8, 3)
	start := clamp(sel-rows/2, max(len(stars)-rows+1, 1))
	for i := start; i < min(start+rows, len(stars)); i++ {
		s := stars[i]
		glyph := sMuted.Render("· ")
		switch {
		case s.Visited:
			glyph = sPrimary.Render("◉ ")
		case s.Explored:
			glyph = sAqua.Render("✦ ")
		}
		var here []string
		for _, r := range m.snap.Replicants {
			switch {
			case r.Star == s.Designation:
				here = append(here, r.Name)
			case r.Star == "" && r.From == s.Designation:
				here = append(here, r.Name+" → "+cmp.Or(m.destStar(r), r.Destination))
			}
		}
		name := fmt.Sprintf("%-12s", ansi.Truncate(s.Designation, 12, "…"))
		if i == sel {
			name = sSel.Render(name)
		}
		line := glyph + name + sMuted.Render(fmt.Sprintf(" %5.1f ly", s.dist))
		if len(here) > 0 {
			line += sInfo.Render(" ▲ " + strings.Join(here, ", "))
		}
		side = append(side, line)
	}
	side = append(side, "", sMuted.Render("enter open system · a travel here"))
	side = append(side, "", sMuted.Render("◉ visited  ✦ explored  · uncharted  ▲ replicant"))
	return lipgloss.JoinHorizontal(lipgloss.Top,
		panel("GALACTIC MAP · local sector", m.starfield(mapW-4, h-2, target), mapW, h, true),
		panel("SYSTEMS", strings.Join(side, "\n"), sideW, h, false))
}

// starfield projects star X/Y into a character grid; uncharted stars twinkle with the frame counter.
func (m *Model) starfield(w, h int, target string) string {
	grid := make([][]string, h)
	for y := range grid {
		grid[y] = slices.Repeat([]string{" "}, w)
	}
	cell := func(s game.Star) (int, int) { return int(s.X * float64(w-1)), int(s.Y * float64(h-1)) }
	byName := map[string]game.Star{}
	for _, s := range m.snap.Stars {
		byName[s.Designation] = s
	}
	occupied := map[string]bool{}
	var ships [][2]int
	for _, r := range m.snap.Replicants {
		from, okFrom := byName[cmp.Or(r.Star, r.From)]
		to, okTo := byName[m.destStar(r)]
		if r.Task == nil || !okFrom || !okTo || from.Designation == to.Designation {
			occupied[r.Star] = true
			continue
		}
		x1, y1 := cell(from)
		x2, y2 := cell(to)
		path, at := routeCells(x1, y1, x2, y2, r.Task.Progress(m.now))
		for i, c := range path {
			if i%2 == 0 {
				grid[c[1]][c[0]] = sMuted.Render("∙")
			}
		}
		ships = append(ships, at)
	}

	for i, s := range m.snap.Stars {
		x, y := int(s.X*float64(w-1)), int(s.Y*float64(h-1))
		glyph := sMuted.Render("·")
		switch {
		case s.Visited:
			glyph = sPrimary.Render("◉")
		case s.Explored:
			glyph = sAqua.Render("✦")
		case (m.frame/3+i)%7 == 0:
			glyph = sText.Render("✧")
		}
		grid[y][x] = glyph
		if occupied[s.Designation] && x+1 < w {
			grid[y][x+1] = sInfo.Render("▲")
		}
		if !s.Visited && !s.Explored && s.Designation != target {
			continue
		}
		label := sMuted
		if s.Designation == target {
			label = sPrimary
			if x > 0 && m.blink() {
				grid[y][x-1] = sPrimary.Render("[")
			}
		}
		for j, c := range s.Designation {
			if x+2+j < w {
				grid[y][x+2+j] = label.Render(string(c))
			}
		}
		if end := x + 2 + len([]rune(s.Designation)); s.Designation == target && end < w && m.blink() {
			grid[y][end] = sPrimary.Render("]")
		}
	}
	for _, c := range ships {
		grid[c[1]][c[0]] = sInfo.Render("▲")
	}
	rows := make([]string, h)
	for y, r := range grid {
		rows[y] = strings.Join(r, "")
	}
	return strings.Join(rows, "\n")
}

// ── COMMS ─────────────────────────────────────────────────────────────

func (m *Model) commsView(h int) string {
	if m.cmdp != nil {
		return m.commandOverlay(h)
	}
	if m.msg != nil {
		return m.messageOverlay(h)
	}
	events := m.filteredEvents()
	detailH := 7
	title := fmt.Sprintf("COMMS LOG · filter: %s · %d events", commsFilters[m.commsScope], len(events))
	detail := sMuted.Render("no event selected")
	if len(events) > 0 {
		e := events[clamp(m.commsAt, len(events))]
		detail = strings.Join([]string{
			categoryStyle(e.Category).Render(e.Name) + "  " + sMuted.Render(e.CreatedAt.Format("2006-01-02 15:04:05")),
			sMuted.Render("id       ") + e.ID,
			sMuted.Render("device   ") + e.DeviceCode,
			sMuted.Render("category ") + e.Category,
			sText.Render(e.Summary),
		}, "\n")
	}
	return lipgloss.JoinVertical(lipgloss.Left,
		panel(title, m.commsLines(events, h-detailH-2, clamp(m.commsAt, len(events))), m.w, h-detailH, true),
		panel("TRANSMISSION", detail, m.w, detailH, false))
}

// ── UPLINK ────────────────────────────────────────────────────────────

func (m *Model) uplinkView(h int) string {
	if m.acct != nil {
		return m.accountOverlay(h)
	}
	s := m.snap.Sync
	tokenLine := sBad.Render("✘ not set") + sMuted.Render("  — press r to register, or enter to paste one")
	if m.token != "" {
		tokenLine = sGood.Render("✔ stored in OS keyring  ") + sMuted.Render(secret.Mask(m.token))
	}
	if m.keyErr != "" && m.token == "" && !strings.Contains(m.keyErr, "no api token") {
		tokenLine = sBad.Render("✘ keyring unavailable: " + m.keyErr)
	}
	lines := []string{
		sBold.Render("REPLICANT SPACE UPLINK"),
		"",
		sMuted.Render("API token   ") + tokenLine,
		sMuted.Render("Vault       ") + sText.Render("Secret Service keyring · service \"bobctl\""),
		sMuted.Render("Account     ") + m.accountLine(),
		sMuted.Render("State       ") + sText.Render(m.local.StateDir),
		sMuted.Render("Cache       ") + sText.Render(m.local.CacheDir) + sMuted.Render(m.cacheLine()),
		sMuted.Render("Endpoint    ") + sText.Render("https://api.replicant.space/v1"),
		sMuted.Render("Data source ") + m.sourceToggle(),
		sMuted.Render("            ") + m.sourceNote(),
		sMuted.Render("Rate budget ") + m.budgetLine(),
		"",
	}
	switch {
	case m.editing:
		lines = append(lines, sPrimary.Render("Enter token ▸ ")+m.input.View(), "", sMuted.Render("The token is written to the keyring only. It never touches disk or git."))
	case m.confirmDelete:
		lines = append(lines, sBad.Render("Delete the stored token? [y/N]"))
	default:
		lines = append(lines, sKey.Render("r")+sMuted.Render(" register or rotate   ")+sKey.Render("enter")+sMuted.Render(" paste a token   ")+sKey.Render("d")+sMuted.Render(" delete   ")+sKey.Render("s")+sMuted.Render(" switch source"))
	}
	lines = append(lines, "", "",
		sBold.Render("SYNC TELEMETRY"),
		"",
		sMuted.Render("Last sync     ")+sText.Render(ago(m.now, s.LastSync)+" ago"),
		sMuted.Render("API calls     ")+sText.Render(fmt.Sprint(s.APICalls)),
		sMuted.Render("Cache hits    ")+sText.Render(fmt.Sprintf("%d / %d  (%s)", s.CacheHits, s.CacheHits+s.CacheMisses, pct(s.HitRatio()))),
		sMuted.Render("Events seen   ")+sText.Render(fmt.Sprint(s.EventsSeen)),
		sMuted.Render("Stream cursor ")+sText.Render(s.StreamCursor),
	)
	if s.LastError != "" {
		lines = append(lines, sMuted.Render("Last error    ")+sBad.Render(s.LastError))
	}
	w := min(m.w, 90)
	return lipgloss.PlaceHorizontal(m.w, lipgloss.Center, panel("UPLINK", strings.Join(lines, "\n"), w, h, true))
}

func (m *Model) accountLine() string {
	p := m.profile
	switch {
	case p.ReplicantCode != "":
		return sText.Render(p.Email) + sMuted.Render(" · ") + sPrimary.Render(p.ReplicantName+" "+p.ReplicantCode)
	case p.Email != "":
		return sText.Render(p.Email) + sWarn.Render(" · waiting for verification")
	}
	return sMuted.Render("unknown — register or rotate with r")
}

func (m *Model) cacheLine() string {
	s := m.local.Cache.Stats()
	return fmt.Sprintf("  · %d entries, %.1f KB", s.Entries, float64(s.Bytes)/1024)
}

func (m *Model) sourceToggle() string {
	tab := func(label, src string) string {
		if m.cfg.Source == src {
			return sTabOn.Render(label)
		}
		return sTabOff.Render(label)
	}
	return tab("LOCAL", localstate.SourceLocal) + " " + tab("BOBD", localstate.SourceBobd)
}

func (m *Model) sourceNote() string {
	switch {
	case m.cfg.Source == localstate.SourceBobd:
		return sMuted.Render("via bobd at " + m.cfg.BobdURL)
	case m.token == "":
		return sWarn.Render("MOCK data") + sMuted.Render(" · add a token to read your real fleet")
	}
	return sMuted.Render("direct to the API · cached in " + m.local.CacheDir)
}

// gaugeOrNA draws a gauge, or a dash when the source has no value for it.
func gaugeOrNA(v float64, width int) string {
	if v == game.Unknown {
		return sMuted.Render(strings.Repeat("·", width) + "    —")
	}
	return gauge(v, width) + " " + pct(v)
}

// resourceOrder lists the known resources first, then any new type the API reports, alphabetically.
func resourceOrder(inv map[string]int) []string {
	out := slices.Clone(game.Resources)
	var extra []string
	for k := range inv {
		if !slices.Contains(out, k) {
			extra = append(extra, k)
		}
	}
	slices.Sort(extra)
	return append(out, extra...)
}

// budgetLine shows this minute's use of both per-token buckets when the source reports it.
func (m *Model) budgetLine() string {
	s := m.snap.Sync
	if s.ActionLimit == 0 {
		return sText.Render("120 reads/min · 60 actions/min per token")
	}
	return fmt.Sprintf("reads %s %d/%d · actions %s %d/%d  %s",
		gauge(1-float64(s.RateUsed)/float64(s.RateLimit), 6), s.RateUsed, s.RateLimit,
		gauge(1-float64(s.ActionsUsed)/float64(s.ActionLimit), 6), s.ActionsUsed, s.ActionLimit,
		sMuted.Render("this minute"))
}

// eventStyle colours an event by category, but warns when something ran out, since a drone has then stopped producing.
func eventStyle(e game.Event) lipgloss.Style {
	if strings.HasSuffix(e.Name, "depleted") {
		return sWarn
	}
	return categoryStyle(e.Category)
}

// taskCell is the TASK column shared by the replicant and device tables: progress and countdown, or a dash.
func (m *Model) taskCell(t *game.Task) string {
	if t = activeTask(t, m.now); t == nil {
		return sMuted.Render("—")
	}
	return progress(t.Progress(m.now), 10, pal.Primary) + " T-" + eta(t.EndsAt.Sub(m.now))
}

// activeTask hides a task whose end has passed: the data keeps it until the next refresh, but it is done.
func activeTask(t *game.Task, now time.Time) *game.Task {
	if t == nil || !now.Before(t.EndsAt) {
		return nil
	}
	return t
}

// directiveCell names what runs a device: its own directive (from digests, or what bobctl just set), the
// controller that adopted it, or only the API's status word when nothing names it.
func (m *Model) directiveCell(d game.Device) string {
	cell := func(st lipgloss.Style, v string) string {
		return st.Render(fmt.Sprintf("%-18s", ansi.Truncate(v, 18, "…")))
	}
	switch name := cmp.Or(d.DirectiveName, m.sentDirectives[d.Code]); {
	case name != "" && d.Directive != "" && d.Directive != "active":
		return cell(sMuted, name+" · "+d.Directive)
	case name != "":
		return cell(sGood, name)
	case d.Manager != "":
		return cell(sInfo, "↳ "+d.Manager)
	case d.Directive != "":
		return cell(sMuted, d.Directive)
	}
	return cell(sMuted, "—")
}

// destStar names the star a travelling replicant is heading to: the destination itself when it is a star,
// else the known star its location code starts with, such as FAR for FAR-5-L4.
func (m *Model) destStar(r game.Replicant) string {
	best := ""
	for _, s := range m.snap.Stars {
		if d := s.Designation; (r.Destination == d || strings.HasPrefix(r.Destination, d+"-")) && len(d) > len(best) {
			best = d
		}
	}
	return best
}

// routeCells lists the grid cells strictly between two stars and the one a ship at progress p (0..1) sits on.
func routeCells(x1, y1, x2, y2 int, p float64) ([][2]int, [2]int) {
	n := max(abs(x2-x1), abs(y2-y1))
	if n < 2 {
		return nil, [2]int{x1, y1}
	}
	at := func(i int) [2]int {
		f := float64(i) / float64(n)
		return [2]int{x1 + int(math.Round(float64(x2-x1)*f)), y1 + int(math.Round(float64(y2-y1)*f))}
	}
	cells := make([][2]int, 0, n-1)
	for i := 1; i < n; i++ {
		cells = append(cells, at(i))
	}
	return cells, at(min(max(int(math.Round(p*float64(n))), 1), n-1))
}
