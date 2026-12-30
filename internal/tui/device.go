package tui

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/osesantos/bobiverse/internal/commands"
	"github.com/osesantos/bobiverse/internal/game"
)

// DeviceLogSource is implemented by feeds that can read one device's log.
type DeviceLogSource interface {
	DeviceLogs(ctx context.Context, code string) ([]game.Event, error)
}

const (
	tabDetails = iota
	tabLogs
)

// devicePopup shows one device; it looks the device up by code on every frame, so details stay live.
type devicePopup struct {
	code    string
	tab     int
	logs    []game.Event
	loaded  bool
	loading bool
	err     string
	sel     int
	offset  int
}

type deviceLogsMsg struct {
	code string
	logs []game.Event
	err  error
}

func (m *Model) openDevice() {
	if d, ok := m.selectedDevice(); ok {
		m.devp = &devicePopup{code: d.Code}
	}
}

// popupDevice finds the open device in the latest snapshot; false when it has gone, such as after a decommission.
func (m *Model) popupDevice() (game.Device, bool) {
	for _, r := range m.snap.Replicants {
		for _, d := range r.Devices {
			if d.Code == m.devp.code {
				return d, true
			}
		}
	}
	return game.Device{}, false
}

func (m *Model) loadLogs() tea.Cmd {
	p := m.devp
	src, ok := m.feed.(DeviceLogSource)
	if !ok {
		p.loaded, p.err = true, "device logs are not available from this data source yet"
		return nil
	}
	p.loading = true
	code := p.code
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), accountTimeout)
		defer cancel()
		logs, err := src.DeviceLogs(ctx, code)
		return deviceLogsMsg{code: code, logs: logs, err: err}
	}
}

func (m *Model) logsLoaded(msg deviceLogsMsg) {
	p := m.devp
	if p == nil || p.code != msg.code {
		return
	}
	p.loading, p.loaded, p.logs, p.err = false, true, msg.logs, ""
	if msg.err != nil {
		p.err = msg.err.Error()
	}
	p.sel = clamp(p.sel, len(p.logs))
}

func (m *Model) updateDevice(k string) tea.Cmd {
	p := m.devp
	switch k {
	case "esc", "q":
		m.devp = nil
	case "tab", "shift+tab", "left", "right", "h", "l":
		p.tab = 1 - p.tab
		if p.tab == tabLogs && !p.loaded && !p.loading {
			return m.loadLogs()
		}
	case "j", "down":
		if p.tab == tabLogs {
			p.sel = clamp(p.sel+1, len(p.logs))
		} else {
			p.offset++
		}
	case "k", "up":
		if p.tab == tabLogs {
			p.sel = clamp(p.sel-1, len(p.logs))
		} else {
			p.offset = max(p.offset-1, 0)
		}
	case "enter":
		if p.tab == tabLogs && len(p.logs) > 0 {
			m.msg = &messageView{ev: p.logs[p.sel]}
		}
	case "r":
		if p.tab == tabLogs && !p.loading {
			if inv, ok := m.feed.(Invalidator); ok {
				inv.Invalidate("logs/" + p.code)
			}
			return m.loadLogs()
		}
	case "a":
		m.devp = nil
		m.openCommands()
	}
	return nil
}

func (m *Model) deviceDetails(d game.Device, textW int) []string {
	row := func(label, value string) string { return sMuted.Render(fmt.Sprintf("%-10s ", label)) + value }
	barW := min(24, textW-20)
	lines := []string{
		row("status", activityGlyph(string(d.Activity))+" "+sText.Render(cmp.Or(d.Status, string(d.Activity)))),
		row("location", sInfo.Render(d.Location)),
		row("condition", gaugeOrNA(d.Capacity, barW)),
	}
	if t := activeTask(d.Task, m.now); t != nil {
		p := t.Progress(m.now)
		lines = append(lines, row("task", sText.Render(t.Label)), row("", progress(p, barW, pal.Primary)+" "+pct(p)+"  "+sPrimary.Render("T-"+eta(t.EndsAt.Sub(m.now)))))
	}
	if d.Resource != "" {
		lines = append(lines, row("mining", sText.Render(d.Resource)+sMuted.Render(fmt.Sprintf("  %d mined this run", d.Mined))))
	}
	if d.CargoCap > 0 {
		lines = append(lines, row("cargo", progress(float64(d.CargoUsed)/float64(d.CargoCap), barW, pal.Aqua)+fmt.Sprintf(" %d/%d", d.CargoUsed, d.CargoCap)))
	}
	if d.StowCap > 0 {
		lines = append(lines, row("hold", progress(float64(d.StowUsed)/float64(d.StowCap), barW, pal.Aqua)+fmt.Sprintf(" %d/%d devices", d.StowUsed, d.StowCap)))
	}
	if d.Directive != "" {
		lines = append(lines, row("directive", sText.Render(d.Directive)))
	}
	plain := func(s string) string { return sText.Render(s) }
	lines = append(lines, listRows("features", d.Features, plain, textW)...)
	if d.Commands != nil {
		sendable := map[string]bool{}
		for _, c := range commands.ForDevice(d.Type, d.Commands) {
			sendable[c.Name] = true
		}
		lines = append(lines, listRows("commands", d.Commands, func(c string) string {
			if sendable[c] {
				return sText.Render(c)
			}
			return sMuted.Render(c)
		}, textW)...)
		lines = append(lines, row("", sMuted.Render("bright ones are in the a menu")))
	}
	lines = append(lines, listRows("tags", d.Tags, func(s string) string { return sPrimary.Render(s) }, textW)...)
	b, _ := m.blueprintFor(d.Type)
	lines = append(lines, listRows("directives", b.Directives, plain, textW)...)
	if b.Attach > 0 {
		lines = append(lines, row("attach", sText.Render(fmt.Sprintf("%d devices", b.Attach))))
	}
	if b.PrintTime > 0 {
		lines = append(lines, row("print time", sText.Render(game.Duration(b.PrintTime))))
	}
	if short := cmp.Or(d.Description, b.Short); short != "" {
		lines = append(lines, "", sText.Render(ansi.Wrap(short, textW, " ")))
	}
	if b.Description != "" {
		lines = append(lines, "", sMuted.Render(ansi.Wrap(b.Description, textW, " ")))
	}
	return lines
}

// blueprintFor finds the blueprint of a device type, for the characteristics the device list does not carry.
func (m *Model) blueprintFor(deviceType string) (game.Blueprint, bool) {
	i := slices.IndexFunc(m.snap.Blueprints, func(b game.Blueprint) bool { return b.DeviceType == deviceType })
	if i < 0 {
		return game.Blueprint{}, false
	}
	return m.snap.Blueprints[i], true
}

// listRows lays out a labelled list across as many lines as it needs, continuation lines aligned under the first item.
func listRows(label string, items []string, style func(string) string, width int) []string {
	if len(items) == 0 {
		return nil
	}
	const indent = 11
	styled := make([]string, len(items))
	for i, it := range items {
		styled[i] = style(it)
	}
	wrapped := strings.Split(ansi.Wrap(strings.Join(styled, sMuted.Render("\u00a0· ")), max(width-indent, 10), " "), "\n")
	out := make([]string, len(wrapped))
	for i, l := range wrapped {
		prefix := strings.Repeat(" ", indent)
		if i == 0 {
			prefix = sMuted.Render(fmt.Sprintf("%-10s ", label))
		}
		out[i] = prefix + strings.TrimLeft(l, " ")
	}
	return out
}

func (m *Model) deviceLogLines() []string {
	p := m.devp
	switch {
	case p.loading:
		return []string{sInfo.Render("◐ reading the device log…")}
	case p.err != "":
		return []string{sBad.Render("✘ " + p.err)}
	case len(p.logs) == 0:
		return []string{sMuted.Render("no log entries")}
	}
	var out []string
	for i, e := range p.logs {
		row := fmt.Sprintf("%s  %s", sMuted.Render(ago(m.now, e.CreatedAt)), sText.Render(cmp.Or(e.Summary, e.Name)))
		if i == p.sel {
			row = sSel.Render("▸ ") + row
		} else {
			row = "  " + row
		}
		out = append(out, row)
	}
	return out
}

func (m *Model) deviceOverlay(h int) string {
	p := m.devp
	w := min(m.w-8, 100)
	textW := w - 4
	d, ok := m.popupDevice()
	title := "DEVICE · " + p.code
	if !ok {
		return lipgloss.Place(m.w, h, lipgloss.Center, lipgloss.Center,
			panel(title, sMuted.Render("this device is no longer in your fleet")+"\n\n"+sMuted.Render("esc close"), w, 5, true))
	}
	host := ""
	if d.Host {
		host = sPrimary.Render("  ⬢ host vessel")
	}
	tab := func(label string, on bool) string {
		if on {
			return sTabOn.Render(label)
		}
		return sTabOff.Render(label)
	}
	head := []string{
		sBold.Render(d.Type) + "  " + sMuted.Render(d.Code) + host,
		"",
		tab("DETAILS", p.tab == tabDetails) + " " + tab("LOGS", p.tab == tabLogs),
		"",
	}
	var body []string
	hints := "tab logs · j/k scroll · a commands · esc close"
	if p.tab == tabDetails {
		body = m.detailsWithModel(d, textW)
	} else {
		body = m.deviceLogLines()
		hints = "tab details · j/k select · enter read · r refresh · a commands · esc close"
	}
	visible := max(min(h-2-len(head)-2, 30), 3)
	if p.tab == tabDetails {
		p.offset = min(p.offset, max(len(body)-visible, 0))
		body = body[p.offset:min(p.offset+visible, len(body))]
	} else {
		start := max(0, p.sel-visible+1)
		body = body[start:min(start+visible, len(body))]
	}
	lines := append(head, body...)
	lines = append(lines, "", sMuted.Render(hints))
	return lipgloss.Place(m.w, h, lipgloss.Center, lipgloss.Center, panel(title, strings.Join(lines, "\n"), w, len(lines)+2, true))
}

const modelCols, modelRows = 34, 11

// detailsWithModel puts the facts on the left and the spinning wireframe on the right, when there is room.
func (m *Model) detailsWithModel(d game.Device, textW int) []string {
	if textW < 80 {
		return m.deviceDetails(d, textW)
	}
	leftW := textW - modelCols - 2
	facts := m.deviceDetails(d, leftW)
	model := strings.Split(renderMesh(deviceMesh(d), float64(m.frame)*0.12, modelCols, modelRows), "\n")
	rows := max(len(facts), len(model))
	left := fit(strings.Join(facts, "\n"), leftW, rows)
	out := make([]string, rows)
	for i := range out {
		right := ""
		if i < len(model) {
			right = sPrimary.Render(model[i])
		}
		out[i] = left[i] + "  " + right
	}
	return out
}
