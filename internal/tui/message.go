package tui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/osesantos/bobiverse/internal/game"
	"github.com/osesantos/bobiverse/internal/localstate"
	"github.com/osesantos/bobiverse/internal/replicant"
)

// messageView is the full-text popup for one COMMS event; offset is the first visible line.
type messageView struct {
	ev     game.Event
	offset int
}

// readFlushDelay batches read marks so browsing several messages costs one action, not one each.
const readFlushDelay = 5 * time.Second

type flushReadsMsg struct{}

type markedReadMsg struct {
	ids []int64
	err error
}

// openMessage shows the selected event and marks it read: locally always, and in the game for inbox messages.
func (m *Model) openMessage() tea.Cmd {
	events := m.filteredEvents()
	if len(events) == 0 {
		return nil
	}
	ev := events[clamp(m.commsAt, len(events))]
	m.msg = &messageView{ev: ev}
	if m.read[ev.ID] {
		return nil
	}
	ids, err := m.local.Reads.Add(m.readIDs, ev.ID)
	if err != nil {
		m.flash(fmt.Errorf("could not save the read mark: %w", err), "")
	}
	m.readIDs, m.read[ev.ID] = ids, true
	return m.syncRead(ev)
}

// syncRead queues an inbox message to be marked read in the game; only the LOCAL source talks to the API itself.
func (m *Model) syncRead(ev game.Event) tea.Cmd {
	if ev.MessageID == 0 || m.token == "" || m.cfg.Source != localstate.SourceLocal {
		return nil
	}
	return m.queueRead(ev.MessageID)
}

// queueRead adds ids to the pending batch and schedules one flush for the whole batch.
func (m *Model) queueRead(ids ...int64) tea.Cmd {
	for _, id := range ids {
		if !slices.Contains(m.pendingRead, id) {
			m.pendingRead = append(m.pendingRead, id)
		}
	}
	if m.flushScheduled || len(m.pendingRead) == 0 {
		return nil
	}
	m.flushScheduled = true
	return tea.Tick(readFlushDelay, func(time.Time) tea.Msg { return flushReadsMsg{} })
}

// flushReads sends every pending mark in one POST /v1/messages/read.
func (m *Model) flushReads() tea.Cmd {
	m.flushScheduled = false
	if len(m.pendingRead) == 0 || m.token == "" {
		return nil
	}
	api, tok, ids := m.api, m.token, m.pendingRead
	m.pendingRead = nil
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), accountTimeout)
		defer cancel()
		return markedReadMsg{ids: ids, err: api.MarkRead(ctx, tok, ids)}
	}
}

// markedRead requeues a rate-limited batch, which is safe because marking read twice changes nothing;
// any other failure is shown and dropped, leaving the local marks in place.
func (m *Model) markedRead(msg markedReadMsg) tea.Cmd {
	switch {
	case replicant.IsStatus(msg.err, 429):
		return m.queueRead(msg.ids...)
	case msg.err != nil:
		m.flash(fmt.Errorf("could not mark messages read in the game: %w", msg.err), "")
	}
	return nil
}

// FlushReadsNow sends pending marks before quitting, waiting at most a few seconds.
func (m *Model) FlushReadsNow() {
	if cmd := m.flushReads(); cmd != nil {
		cmd()
	}
}

// messageBox returns the popup's outer size and the text width inside it.
func (m *Model) messageBox(h int) (w, boxH, textW int) {
	w = min(m.w-8, 100)
	boxH = max(h-2, 8)
	return w, boxH, w - 6
}

// messageLines is the wrapped body of the popup, one entry per screen line.
func (m *Model) messageLines(textW int) []string {
	e := m.msg.ev
	head := []string{categoryStyle(e.Category).Render(e.Name) + "  " + sMuted.Render(e.CreatedAt.Format("2006-01-02 15:04:05"))}
	head = append(head, headerFields(e, textW)...)
	head = append(head, "")
	body := e.Detail
	if body == "" && len(e.Fields) == 0 {
		body = e.Summary
	}
	if e.Mission != nil {
		head = append(head, missionCard(*e.Mission, textW, m.snap.LocalInventory)...)
	}
	head = strings.Split(strings.Join(head, "\n"), "\n") // wrapped field values span several screen lines
	var lines []string
	for _, l := range strings.Split(ansi.Wrap(body, textW, " -/"), "\n") {
		lines = append(lines, sText.Render(l))
	}
	return append(head, lines...)
}

// headerFields aligns id, device, category and the event's extra fields, skipping empty values.
func headerFields(e game.Event, textW int) []string {
	all := append([][2]string{{"id", e.ID}, {"device", e.DeviceCode}, {"category", e.Category}}, e.Fields...)
	var kept [][2]string
	labelW := 0
	for _, kv := range all {
		if strings.TrimSpace(kv[1]) != "" {
			kept = append(kept, kv)
			labelW = max(labelW, len(kv[0]))
		}
	}
	var out []string
	for _, kv := range kept {
		value := ansi.Wrap(kv[1], max(textW-labelW-1, 10), " -/")
		indent := "\n" + strings.Repeat(" ", labelW+1)
		out = append(out, sMuted.Render(fmt.Sprintf("%-*s ", labelW, kv[0]))+sText.Render(strings.ReplaceAll(value, "\n", indent)))
	}
	return out
}

func (m *Model) messageVisible(h int) int {
	_, boxH, _ := m.messageBox(h)
	return boxH - 4
}

func (m *Model) bodyHeight() int { return m.h - 3 }

func (m *Model) scrollMessage(k string) {
	_, _, textW := m.messageBox(m.bodyHeight())
	total, page := len(m.messageLines(textW)), m.messageVisible(m.bodyHeight())
	last := max(total-page, 0)
	switch k {
	case "j", "down":
		m.msg.offset++
	case "k", "up":
		m.msg.offset--
	case "pgdown", "space", "ctrl+d":
		m.msg.offset += page
	case "pgup", "ctrl+u":
		m.msg.offset -= page
	case "g", "home":
		m.msg.offset = 0
	case "G", "end":
		m.msg.offset = last
	}
	m.msg.offset = min(max(m.msg.offset, 0), last)
}

// scrollbar draws a track the height of the view with a thumb sized to the visible share of the text.
func scrollbar(total, visible, offset int) []string {
	bar := make([]string, visible)
	if total <= visible {
		for i := range bar {
			bar[i] = " "
		}
		return bar
	}
	thumb := max(1, visible*visible/total)
	pos := offset * (visible - thumb) / max(total-visible, 1)
	for i := range bar {
		if i >= pos && i < pos+thumb {
			bar[i] = sPrimary.Render("┃")
		} else {
			bar[i] = sMuted.Render("│")
		}
	}
	return bar
}

func (m *Model) messageOverlay(h int) string {
	w, boxH, textW := m.messageBox(h)
	all := m.messageLines(textW)
	visible := m.messageVisible(h)
	end := min(m.msg.offset+visible, len(all))
	shown := fit(strings.Join(all[m.msg.offset:end], "\n"), textW, visible)
	bar := scrollbar(len(all), visible, m.msg.offset)
	rows := make([]string, visible)
	for i := range rows {
		rows[i] = shown[i] + " " + bar[i]
	}
	act := ""
	if m.msg.ev.Mission != nil {
		act = "a actions · "
	}
	footer := sMuted.Render(act + "esc close")
	if len(all) > visible {
		footer = sMuted.Render(fmt.Sprintf("j/k scroll · pgup/pgdn page · g/G top/bottom · %sesc close   %d–%d of %d", act, m.msg.offset+1, end, len(all)))
	}
	rows = append(rows, "", footer)
	return lipgloss.Place(m.w, h, lipgloss.Center, lipgloss.Center, panel("TRANSMISSION", strings.Join(rows, "\n"), w, boxH, true))
}

// missionCard shows a location event as a quest: who is asking, what they need, where your stock of it is, what it pays.
// Resources count only at the mission's location, so stock elsewhere is pointed at rather than counted.
func missionCard(m game.Mission, textW int, inv map[string]map[string]int) []string {
	state := sWarn.Render("open")
	if m.Met {
		state = sGood.Render("✓ requirements met")
	}
	title := sPrimary.Render("★ MISSION  "+m.Title) + sMuted.Render(fmt.Sprintf("  tier %d · ", m.Tier)) + state
	lines := []string{title, ""}
	if m.Broadcast != "" {
		lines = append(lines, sInfo.Render(ansi.Wrap("“"+m.Broadcast+"”", textW, " ")), "")
	}
	if m.Description != "" {
		lines = append(lines, sText.Render(ansi.Wrap(m.Description, textW, " ")), "")
	}
	if len(m.Needs) > 0 {
		lines = append(lines, sBold.Render("Needs at "+m.Location))
		mustMove := false
		for _, n := range m.Needs {
			have := max(n.Have, inv[m.Location][n.Resource])
			note := ""
			switch where, most := richest(inv, n.Resource, m.Location); {
			case have >= n.Required:
				note = sGood.Render(fmt.Sprintf("✓ %d here", have))
			case most > 0:
				note, mustMove = sWarn.Render(fmt.Sprintf("· %d at %s", most, where)), true
			default:
				note = sMuted.Render("· none in your fleet, mine some")
			}
			lines = append(lines, fmt.Sprintf("%-11s %s %5d / %-5d %s", n.Resource, progress(float64(have)/float64(max(n.Required, 1)), 12, pal.Aqua), have, n.Required, note))
		}
		if mustMove {
			lines = append(lines, sMuted.Render("→ move them to "+m.Location+" (a transport drone collects and deposits)"))
		}
		lines = append(lines, "")
	}
	var rewards []string
	if m.RewardXP > 0 {
		rewards = append(rewards, fmt.Sprintf("+%d XP", m.RewardXP))
	}
	for _, res := range resourceOrder(m.RewardResources) {
		if n := m.RewardResources[res]; n > 0 {
			rewards = append(rewards, fmt.Sprintf("%d %s", n, res))
		}
	}
	rewards = append(rewards, m.RewardItems...)
	for _, kv := range m.RewardOther {
		rewards = append(rewards, kv[0]+" "+kv[1])
	}
	lines = append(lines, listRows("rewards", rewards, func(s string) string { return sGood.Render(s) }, textW)...)
	return append(lines, "", sPrimary.Render("a")+sMuted.Render(" actions: resolve, collect, deposit"), "")
}

// richest finds the location, other than skip, holding the most of a resource.
func richest(inv map[string]map[string]int, resource, skip string) (string, int) {
	where, most := "", 0
	for loc, stock := range inv {
		if n := stock[resource]; loc != skip && (n > most || n == most && n > 0 && loc < where) {
			where, most = loc, n
		}
	}
	return where, most
}
