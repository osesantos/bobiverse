package tui

import (
	"fmt"
	"image/color"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// Palette is the handful of colours the HUD is drawn with.
type Palette struct {
	Bg, Panel, Border, Fg, Muted, Primary, Green, Aqua, Blue, Orange, Red, Purple color.Color
}

// Gruvbox is the fallback, matching kb and Skipper; primary is the dimmed yellow from that learning.
var Gruvbox = Palette{
	Bg:      lipgloss.Color("#1D2021"),
	Panel:   lipgloss.Color("#32302F"),
	Border:  lipgloss.Color("#5A524C"),
	Fg:      lipgloss.Color("#D4BE98"),
	Muted:   lipgloss.Color("#928374"),
	Primary: lipgloss.Color("#CAA264"),
	Green:   lipgloss.Color("#A9B665"),
	Aqua:    lipgloss.Color("#89B482"),
	Blue:    lipgloss.Color("#7DAEA3"),
	Orange:  lipgloss.Color("#E78A4E"),
	Red:     lipgloss.Color("#EA6962"),
	Purple:  lipgloss.Color("#D3869B"),
}

func fg(c color.Color) lipgloss.Style { return lipgloss.NewStyle().Foreground(c) }

// Styles are package state rebuilt by usePalette; Bubble Tea calls Update and View on one goroutine.
var (
	pal                                                Palette
	sText, sMuted, sBold, sPrimary, sGood, sWarn, sBad lipgloss.Style
	sInfo, sAqua, sPurple, sSel, sBrand, sBar, sTabOn  lipgloss.Style
	sTabOff, sKey, sAlert, sBorder, sPanelBg           lipgloss.Style
)

func init() { usePalette(Gruvbox) }

func usePalette(p Palette) {
	pal = p
	sText, sMuted, sBold, sPrimary = fg(p.Fg), fg(p.Muted), fg(p.Fg).Bold(true), fg(p.Primary).Bold(true)
	sGood, sWarn, sBad, sInfo = fg(p.Green), fg(p.Orange), fg(p.Red).Bold(true), fg(p.Blue)
	sAqua, sPurple, sBorder = fg(p.Aqua), fg(p.Purple), fg(p.Border)
	sSel = lipgloss.NewStyle().Background(p.Panel).Foreground(p.Primary).Bold(true)
	sBrand = lipgloss.NewStyle().Background(p.Primary).Foreground(p.Bg).Bold(true).Padding(0, 1)
	sBar = lipgloss.NewStyle().Background(p.Panel).Foreground(p.Fg)
	sPanelBg = lipgloss.NewStyle().Background(p.Panel)
	sTabOn = lipgloss.NewStyle().Background(p.Primary).Foreground(p.Bg).Bold(true).Padding(0, 1)
	sTabOff = lipgloss.NewStyle().Foreground(p.Muted).Padding(0, 1)
	sKey = lipgloss.NewStyle().Background(p.Border).Foreground(p.Fg).Bold(true).Padding(0, 1)
	sAlert = lipgloss.NewStyle().Background(p.Red).Foreground(p.Bg).Bold(true).Padding(0, 1)
}

// fit clips or pads body to exactly w columns by h rows.
func fit(body string, w, h int) []string {
	lines := strings.Split(body, "\n")
	out := make([]string, h)
	for i := range out {
		l := ""
		if i < len(lines) {
			l = ansi.Truncate(lines[i], w, "…")
		}
		out[i] = l + strings.Repeat(" ", max(w-lipgloss.Width(l), 0))
	}
	return out
}

// panel draws a rounded frame of total size w×h with the title set into the top border.
func panel(title, body string, w, h int, focused bool) string {
	if w < 6 || h < 3 {
		return ""
	}
	b := sBorder
	if focused {
		b = fg(pal.Primary)
	}
	t := " " + ansi.Truncate(title, w-6, "…") + " "
	top := b.Render("╭─") + sPrimary.Render(t) + b.Render(strings.Repeat("─", max(w-3-lipgloss.Width(t), 0))+"╮")
	rows := []string{top}
	for _, l := range fit(body, w-4, h-2) {
		rows = append(rows, b.Render("│")+" "+l+" "+b.Render("│"))
	}
	return strings.Join(append(rows, b.Render("╰"+strings.Repeat("─", w-2)+"╯")), "\n")
}

// gauge renders a segmented bar whose colour shifts from green to red as frac drops.
func gauge(frac float64, width int) string {
	frac = min(max(frac, 0), 1)
	n := int(frac*float64(width) + 0.5)
	return levelStyle(frac).Render(strings.Repeat("▰", n)) + sMuted.Render(strings.Repeat("▱", width-n))
}

// progress renders a smooth bar used for timed tasks.
func progress(frac float64, width int, c color.Color) string {
	frac = min(max(frac, 0), 1)
	n := int(frac*float64(width) + 0.5)
	return fg(c).Render(strings.Repeat("█", n)) + sMuted.Render(strings.Repeat("░", width-n))
}

func levelStyle(frac float64) lipgloss.Style {
	switch {
	case frac < 0.3:
		return sBad
	case frac < 0.6:
		return sWarn
	}
	return sGood
}

func pct(f float64) string { return fmt.Sprintf("%3.0f%%", f*100) }

func eta(d time.Duration) string {
	if d <= 0 {
		return "now"
	}
	d = d.Round(time.Second)
	return fmt.Sprintf("%02d:%02d", int(d.Minutes()), int(d.Seconds())%60)
}

func ago(now, t time.Time) string {
	switch d := now.Sub(t); {
	case d < time.Minute:
		return fmt.Sprintf("%2ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%2dm", int(d.Minutes()))
	default:
		return fmt.Sprintf("%2dh", int(d.Hours()))
	}
}

// categoryStyle colours comms traffic by event category so scanning the log is fast.
func categoryStyle(cat string) lipgloss.Style {
	switch cat {
	case "system", "hub":
		return sBad
	case "travel", "teleport":
		return sInfo
	case "mining", "salvage", "transport":
		return sGood
	case "print", "experience", "blueprint":
		return sPrimary
	case "multiplayer", "message", "bobnet":
		return sPurple
	case "scan", "search", "prospect":
		return sAqua
	}
	return sMuted
}

func activityGlyph(a string) string {
	switch a {
	case "traveling":
		return sInfo.Render("➜")
	case "mining":
		return sGood.Render("⛏")
	case "printing":
		return sPrimary.Render("⚙")
	case "scanning":
		return sAqua.Render("◎")
	case "repairing":
		return sWarn.Render("⚒")
	}
	return sMuted.Render("·")
}
