package tui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/osesantos/bobiverse/internal/commands"
	"github.com/osesantos/bobiverse/internal/game"
)

// missingAt lists what a mission still needs at its location, by resource.
func missingAt(mi game.Mission, inv map[string]map[string]int) map[string]int {
	out := map[string]int{}
	for _, n := range mi.Needs {
		if gap := n.Required - max(n.Have, inv[mi.Location][n.Resource]); gap > 0 {
			out[n.Resource] = gap
		}
	}
	return out
}

// amounts writes resources the way the form reads them: "250 conductive, 100 silicates".
func amounts(m map[string]int) string {
	var parts []string
	for _, r := range resourceOrder(m) {
		if n := m[r]; n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, r))
		}
	}
	return strings.Join(parts, ", ")
}

// fitCargo limits want to the stock and to the device's free cargo, filling in resource order.
func fitCargo(want, stock map[string]int, d game.Device) map[string]int {
	load := map[string]int{}
	free := d.CargoCap - d.CargoUsed
	for _, res := range resourceOrder(want) {
		n := min(want[res], stock[res])
		if d.CargoCap > 0 {
			n = min(n, free)
			free -= n
		}
		if n > 0 {
			load[res] = n
		}
	}
	return load
}

// replicantAt reports a replicant at the location or one of its points, such as a Lagrange point.
func (m *Model) replicantAt(loc string) bool {
	return slices.ContainsFunc(m.snap.Replicants, func(r game.Replicant) bool {
		return r.Location == loc || strings.HasPrefix(r.Location, loc+"-L")
	})
}

func command(scope commands.Scope, name string) commands.Command {
	i := slices.IndexFunc(commands.Catalogue, func(c commands.Command) bool { return c.Scope == scope && c.Name == name })
	return commands.Catalogue[i]
}

// missionActions offers what moves a mission forward: resolve it, and collect or deposit with every transport you own.
// Collect is prefilled with what is still missing, limited to the stock where the transport is and its free cargo.
func (m *Model) missionActions(mi game.Mission) {
	if why := m.canCommand(); why != "" {
		m.flash(fmt.Errorf("%s", why), "")
		return
	}
	inv := m.snap.LocalInventory
	missing := missingAt(mi, inv)
	var why []string
	if len(missing) > 0 {
		why = append(why, "missing "+amounts(missing))
	}
	if !m.replicantAt(mi.Location) {
		why = append(why, "no replicant at "+mi.Location)
	}
	note := sGood.Render("ready")
	if len(why) > 0 {
		note = sWarn.Render(strings.Join(why, " · "))
	}
	entries := []cmdEntry{{cmd: command(commands.Event, "resolve"), target: mi.Location + "/" + mi.Designation, label: mi.Title, note: note}}
	for _, r := range m.snap.Replicants {
		for _, d := range r.Devices {
			hold := fmt.Sprintf(" · cargo %d/%d", d.CargoUsed, d.CargoCap)
			if slices.Contains(d.Commands, "collect_resources") {
				load := fitCargo(missing, inv[d.Location], d)
				entries = append(entries, cmdEntry{cmd: command(commands.Device, "collect_resources"), target: d.Code, label: d.Type + " " + d.Code,
					replicantCode: r.Code, star: r.Star, note: "at " + d.Location + hold, prefill: map[string]string{"resources": amounts(load)}})
			}
			if slices.Contains(d.Commands, "deposit_resources") && d.CargoUsed > 0 {
				entries = append(entries, cmdEntry{cmd: command(commands.Device, "deposit_resources"), target: d.Code, label: d.Type + " " + d.Code,
					replicantCode: r.Code, star: r.Star, note: "at " + d.Location + hold, prefill: map[string]string{}})
			}
		}
	}
	m.cmdp = &cmdPopup{heading: sMuted.Render("Mission  ") + sPrimary.Render("★ "+mi.Title) + sMuted.Render(" · "+mi.Location), entries: entries}
}
