package tui

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/osesantos/bobiverse/internal/commands"
	"github.com/osesantos/bobiverse/internal/game"
)

// shortfall lists what inv lacks to pay cost, by resource; empty means printable.
func shortfall(cost, inv map[string]int) map[string]int {
	out := map[string]int{}
	for res, need := range cost {
		if have := inv[res]; have < need {
			out[res] = need - have
		}
	}
	return out
}

func printDuration(d time.Duration) string {
	h, mnt, s := int(d.Hours()), int(d.Minutes())%60, int(d.Seconds())%60
	switch {
	case h > 0 && mnt > 0:
		return fmt.Sprintf("%dh %dm", h, mnt)
	case h > 0:
		return fmt.Sprintf("%dh", h)
	case mnt > 0 && s > 0:
		return fmt.Sprintf("%dm %ds", mnt, s)
	case mnt > 0:
		return fmt.Sprintf("%dm", mnt)
	}
	return fmt.Sprintf("%ds", s)
}

// printContext is the replicant whose printer is considered and the inventory at its location.
func (m *Model) printContext() (game.Replicant, map[string]int) {
	r, _ := m.selected()
	return r, m.snap.LocalInventory[r.Location]
}

func (m *Model) selectedBlueprint() (game.Blueprint, bool) {
	if len(m.snap.Blueprints) == 0 {
		return game.Blueprint{}, false
	}
	return m.snap.Blueprints[clamp(m.bpSel, len(m.snap.Blueprints))], true
}

// printBlueprint opens the print command for the selected replicant, with the device type filled in.
func (m *Model) printBlueprint() tea.Cmd {
	if why := m.canCommand(); why != "" {
		m.flash(fmt.Errorf("%s", why), "")
		return nil
	}
	r, ok := m.selected()
	b, okb := m.selectedBlueprint()
	if !ok || !okb {
		return nil
	}
	i := slices.IndexFunc(commands.Catalogue, func(c commands.Command) bool { return c.Name == "print" })
	m.cmdp = &cmdPopup{scope: commands.Replicant, target: r.Code, label: r.Name + " " + r.Code, replicantCode: r.Code, star: r.Star,
		prefill: map[string]string{"device_type": b.DeviceType}}
	m.cmdp.entries = m.cmdp.sameTarget([]commands.Command{commands.Catalogue[i]})
	return m.cmdp.choose(commands.Catalogue[i])
}

func (m *Model) blueprintsView(h int) string {
	if m.cmdp != nil {
		return m.commandOverlay(h)
	}
	r, inv := m.printContext()
	listW := 46
	var rows []string
	for i, b := range m.snap.Blueprints {
		mark := sGood.Render("✓")
		if len(shortfall(b.Cost, inv)) > 0 {
			mark = sMuted.Render("✘")
		}
		row := fmt.Sprintf("%-24s %8s  %s", b.DeviceType, printDuration(b.PrintTime), mark)
		if i == clamp(m.bpSel, len(m.snap.Blueprints)) {
			row = sSel.Render("▸ ") + row
		} else {
			row = "  " + row
		}
		rows = append(rows, row)
	}
	if len(rows) == 0 {
		rows = []string{sMuted.Render("no blueprints yet")}
	}
	title := fmt.Sprintf("BLUEPRINTS · %d known", len(m.snap.Blueprints))
	return lipgloss.JoinHorizontal(lipgloss.Top,
		panel(title, strings.Join(rows, "\n"), listW, h, true),
		panel(m.blueprintTitle(), m.blueprintDetail(r, inv, m.w-listW-4), m.w-listW, h, false))
}

func (m *Model) blueprintTitle() string {
	if b, ok := m.selectedBlueprint(); ok {
		return strings.ToUpper(b.DeviceType)
	}
	return "BLUEPRINT"
}

func (m *Model) blueprintDetail(r game.Replicant, inv map[string]int, textW int) string {
	b, ok := m.selectedBlueprint()
	if !ok {
		return sMuted.Render("Blueprints unlock through achievements and by decommissioning devices at an autofactory.")
	}
	var lines []string
	if b.Short != "" {
		lines = append(lines, sText.Render(b.Short), "")
	}
	lines = append(lines, sMuted.Render("print time ")+sPrimary.Render(printDuration(b.PrintTime)))
	if len(b.Features) > 0 {
		lines = append(lines, sMuted.Render("features   ")+sText.Render(strings.Join(b.Features, " · ")))
	}
	if len(b.Directives) > 0 {
		lines = append(lines, sMuted.Render("directives ")+sText.Render(strings.Join(b.Directives, " · ")))
	}
	for _, c := range []struct {
		label string
		n     int
	}{{"cargo      ", b.Cargo}, {"hold       ", b.Stow}, {"attach     ", b.Attach}} {
		if c.n > 0 {
			lines = append(lines, sMuted.Render(c.label)+sText.Render(fmt.Sprint(c.n)))
		}
	}

	where := cmp.Or(r.Location, "nowhere")
	lines = append(lines, "", sBold.Render("Cost at ")+sInfo.Render(where)+sMuted.Render(" · "+r.Name+"'s printer · [ ] other replicant"))
	short := shortfall(b.Cost, inv)
	for _, res := range resourceOrder(b.Cost) {
		need, ok := b.Cost[res]
		if !ok || need == 0 {
			continue
		}
		have := inv[res]
		status := sGood.Render("✓")
		if gap := short[res]; gap > 0 {
			status = sBad.Render(fmt.Sprintf("short %d", gap))
		}
		lines = append(lines, fmt.Sprintf("%-11s %s %5d / %-5d %s", res, progress(min(float64(have)/float64(need), 1), 12, pal.Aqua), have, need, status))
	}
	if len(short) == 0 {
		lines = append(lines, "", sGood.Render("✓ ready to print here")+sMuted.Render(" · a to print"))
	} else {
		lines = append(lines, "", sWarn.Render("✘ not enough resources at this location")+sMuted.Render(" · mine, or move resources here"))
	}
	if b.Description != "" {
		lines = append(lines, "", sMuted.Render(ansi.Wrap(b.Description, textW, " ")))
	}
	return strings.Join(lines, "\n")
}
