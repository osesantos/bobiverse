package tui

import (
	"image/color"
	"os"
	"path/filepath"
	"regexp"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/BurntSushi/toml"
	"github.com/fsnotify/fsnotify"
)

// OmarchyDir is where Omarchy swaps the active theme in; it honours $XDG_STATE_HOME.
func OmarchyDir() string {
	base := os.Getenv("XDG_STATE_HOME")
	if base == "" {
		h, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		base = filepath.Join(h, ".local", "state")
	}
	return filepath.Join(base, "omarchy", "current")
}

var hexColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// OmarchyPalette maps dir/theme/colors.toml onto a Palette; false when absent or missing the core colours.
func OmarchyPalette(dir string) (Palette, bool) {
	var raw map[string]string
	if dir == "" {
		return Palette{}, false
	}
	if _, err := toml.DecodeFile(filepath.Join(dir, "theme", "colors.toml"), &raw); err != nil {
		return Palette{}, false
	}
	pick := func(keys ...string) color.Color {
		for _, k := range keys {
			if hexColor.MatchString(raw[k]) {
				return lipgloss.Color(raw[k])
			}
		}
		return nil
	}
	bg, fgc, accent := pick("background"), pick("foreground"), pick("accent", "blue")
	if bg == nil || fgc == nil || accent == nil {
		return Palette{}, false
	}
	or := func(c, def color.Color) color.Color {
		if c == nil {
			return def
		}
		return c
	}
	return Palette{
		Bg:      bg,
		Panel:   or(pick("lighter_background", "selection"), bg),
		Border:  or(pick("selection", "lighter_background"), fgc),
		Fg:      fgc,
		Muted:   or(pick("muted", "dark_foreground"), fgc),
		Primary: accent,
		Green:   or(pick("green"), accent),
		Aqua:    or(pick("cyan"), accent),
		Blue:    or(pick("blue"), accent),
		Orange:  or(pick("orange", "yellow"), accent),
		Red:     or(pick("red"), accent),
		Purple:  or(pick("magenta"), accent),
	}, true
}

// ResolvePalette follows Omarchy when it is present and falls back to gruvbox.
func ResolvePalette(dir string) Palette {
	if p, ok := OmarchyPalette(dir); ok {
		return p
	}
	return Gruvbox
}

type themeMsg struct{}

// watchTheme signals each Omarchy theme switch; nil when dir cannot be watched.
// It watches the parent because omarchy theme set replaces the theme directory wholesale.
func watchTheme(dir string) <-chan struct{} {
	if dir == "" {
		return nil
	}
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return nil
	}
	if w.Add(dir) != nil {
		_ = w.Close()
		return nil
	}
	ch := make(chan struct{}, 1)
	go func() {
		var t *time.Timer
		for ev := range w.Events {
			if b := filepath.Base(ev.Name); b != "theme" && b != "theme.name" {
				continue
			}
			if t != nil {
				t.Stop()
			}
			t = time.AfterFunc(200*time.Millisecond, func() {
				select {
				case ch <- struct{}{}:
				default:
				}
			})
		}
	}()
	return ch
}

func waitTheme(ch <-chan struct{}) tea.Cmd {
	if ch == nil {
		return nil
	}
	return func() tea.Msg { <-ch; return themeMsg{} }
}
