package tui

import (
	"cmp"
	"context"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/osesantos/bobiverse/internal/game"
)

// LocationEventSource is implemented by feeds that list the location events discovered at a body.
type LocationEventSource interface {
	LocationEvents(ctx context.Context, code string) ([]game.Mission, error)
}

// eventsPopup lists the missions found at one body; enter opens one as a mission card.
type eventsPopup struct {
	code    string
	list    []game.Mission
	loading bool
	err     string
	sel     int
}

type locationEventsMsg struct {
	code string
	list []game.Mission
	err  error
}

func (m *Model) openEvents() tea.Cmd {
	v := m.sysv
	if v == nil || len(v.sys.Bodies) == 0 {
		return nil
	}
	code := v.sys.Bodies[v.body].Designation
	m.evp = &eventsPopup{code: code, loading: true}
	src, ok := m.feed.(LocationEventSource)
	if !ok {
		m.evp.loading, m.evp.err = false, "location events are not available from this data source yet"
		return nil
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), accountTimeout)
		defer cancel()
		list, err := src.LocationEvents(ctx, code)
		return locationEventsMsg{code: code, list: list, err: err}
	}
}

func (m *Model) eventsLoaded(msg locationEventsMsg) {
	p := m.evp
	if p == nil || p.code != msg.code {
		return
	}
	p.loading, p.list, p.err = false, msg.list, ""
	if msg.err != nil {
		p.err = msg.err.Error()
	}
}

func (m *Model) updateEvents(k string) tea.Cmd {
	p := m.evp
	switch k {
	case "esc", "q":
		m.evp = nil
	case "j", "down":
		p.sel = clamp(p.sel+1, len(p.list))
	case "k", "up":
		p.sel = clamp(p.sel-1, len(p.list))
	case "a":
		if len(p.list) > 0 {
			m.missionActions(p.list[clamp(p.sel, len(p.list))])
		}
	case "enter":
		if len(p.list) > 0 {
			mi := p.list[clamp(p.sel, len(p.list))]
			m.msg = &messageView{ev: game.Event{ID: mi.Designation, Name: "location event", Category: "event",
				Location: p.code, Fields: [][2]string{{"location", p.code}}, Mission: &mi, CreatedAt: m.now}}
		}
	}
	return nil
}

func missionStatus(mi game.Mission) string {
	switch {
	case mi.Met:
		return sGood.Render("✓ ready")
	case mi.Status == "completed":
		return sMuted.Render("✓ done")
	}
	return sWarn.Render(cmp.Or(mi.Status, "open"))
}

func (m *Model) eventsOverlay(h int) string {
	p := m.evp
	w := min(m.w-8, 90)
	lines := []string{sMuted.Render("Location  ") + sPrimary.Render(p.code), ""}
	switch {
	case p.loading:
		lines = append(lines, sInfo.Render("◐ reading location events…"))
	case p.err != "":
		lines = append(lines, sBad.Width(w-4).Render("✘ "+p.err))
	case len(p.list) == 0:
		lines = append(lines, sMuted.Render("No events found here yet. Scan it with a survey drone to look for some."))
	}
	for i, mi := range p.list {
		row := fmt.Sprintf("%s %s %s  %s",
			sPrimary.Render("★"), sText.Render(fmt.Sprintf("%-30s", mi.Title)), sMuted.Render(fmt.Sprintf("tier %d", mi.Tier)), missionStatus(mi))
		if cat := strings.ReplaceAll(mi.Category, "_", " "); cat != "" {
			row += sMuted.Render("  · " + cat)
		}
		if i == clamp(p.sel, len(p.list)) {
			row = sSel.Render("▸ ") + row
		} else {
			row = "  " + row
		}
		lines = append(lines, row)
	}
	lines = append(lines, "", sMuted.Render("↑/↓ choose · enter open · a actions · esc close"))
	return lipgloss.Place(m.w, h, lipgloss.Center, lipgloss.Center, panel("EVENTS", strings.Join(lines, "\n"), w, len(lines)+2, true))
}
