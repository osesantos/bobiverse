package tui

import (
	"errors"
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/osesantos/bobiverse/internal/mock"
)

type memKeys struct{ token string }

func (k *memKeys) Load() (string, error) {
	if k.token == "" {
		return "", errors.New("no api token stored")
	}
	return k.token, nil
}
func (k *memKeys) Save(t string) error { k.token = strings.TrimSpace(t); return nil }
func (k *memKeys) Delete() error       { k.token = ""; return nil }

var t0 = time.Date(2026, 12, 28, 22, 0, 0, 0, time.UTC)

func newModel(keys *memKeys) *Model {
	m := New(mock.New(1, t0), keys, func() time.Time { return t0 }, "")
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	return m
}

func press(m *Model, keys ...string) {
	for _, k := range keys {
		var msg tea.KeyPressMsg
		switch k {
		case "enter":
			msg = tea.KeyPressMsg{Code: tea.KeyEnter}
		case "esc":
			msg = tea.KeyPressMsg{Code: tea.KeyEscape}
		default:
			r := []rune(k)[0]
			msg = tea.KeyPressMsg{Code: r, Text: k}
		}
		m.Update(msg)
	}
}

func screen(m *Model) string { return ansi.Strip(m.View().Content) }

func TestEveryTabRendersInsideViewport(t *testing.T) {
	m := newModel(&memKeys{})
	for i, name := range tabNames {
		press(m, string(rune('1'+i)))
		out := screen(m)
		if !strings.Contains(out, name) {
			t.Errorf("tab %s: name missing", name)
		}
		lines := strings.Split(out, "\n")
		if len(lines) != 40 {
			t.Errorf("tab %s: %d lines, want 40", name, len(lines))
		}
		for n, l := range lines {
			if w := ansi.StringWidth(l); w > 140 {
				t.Errorf("tab %s line %d: width %d > 140", name, n, w)
			}
		}
	}
}

func TestStoreTokenNeverShowsIt(t *testing.T) {
	keys := &memKeys{}
	m := newModel(keys)
	press(m, "5", "enter")
	if !m.editing {
		t.Fatal("enter on UPLINK did not open the token input")
	}
	press(m, strings.Split("fake-token-for-test-9876", "")...)
	if strings.Contains(screen(m), "fake-token") {
		t.Fatal("token visible while typing")
	}
	press(m, "enter")
	if keys.token != "fake-token-for-test-9876" {
		t.Fatalf("keystore got %q", keys.token)
	}
	out := screen(m)
	if strings.Contains(out, "fake-token") || !strings.Contains(out, "9876") {
		t.Fatal("token should show masked, last 4 only")
	}
}

func TestDeleteTokenNeedsConfirmation(t *testing.T) {
	keys := &memKeys{token: "abcdefgh"}
	m := newModel(keys)
	press(m, "5", "d", "n")
	if keys.token == "" {
		t.Fatal("deleted without confirmation")
	}
	press(m, "d", "y")
	if keys.token != "" {
		t.Fatal("confirmed delete did not remove the token")
	}
}

func TestEscCancelsInputWithoutSaving(t *testing.T) {
	keys := &memKeys{}
	m := newModel(keys)
	press(m, "5", "enter", "x", "y", "esc")
	if keys.token != "" || m.editing {
		t.Fatal("esc should cancel without saving")
	}
}

func TestTooSmall(t *testing.T) {
	m := newModel(&memKeys{})
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 20})
	if !strings.Contains(screen(m), "too small") {
		t.Fatal("expected too-small notice")
	}
}

func omarchyFixture(t *testing.T, colors string) string {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "theme"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "theme", "colors.toml"), []byte(colors), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func hexOf(c color.Color) string {
	r, g, b, _ := c.RGBA()
	return fmt.Sprintf("#%02x%02x%02x", r>>8, g>>8, b>>8)
}

func TestOmarchyPaletteMapsColors(t *testing.T) {
	dir := omarchyFixture(t, `accent = "#ff9f0a"
background = "#1c1c1e"
foreground = "#f5f5f7"
red = "#ff5f4a"
`)
	p := ResolvePalette(dir)
	for name, got := range map[string]color.Color{"#ff9f0a": p.Primary, "#f5f5f7": p.Fg, "#ff5f4a": p.Red} {
		if hexOf(got) != name {
			t.Errorf("want %s, got %s", name, hexOf(got))
		}
	}
	if hexOf(p.Green) != "#ff9f0a" {
		t.Error("a missing colour should fall back to accent")
	}
}

func TestOmarchyPaletteFallsBackToGruvbox(t *testing.T) {
	if hexOf(ResolvePalette(t.TempDir()).Primary) != hexOf(Gruvbox.Primary) {
		t.Error("no colors.toml should give gruvbox")
	}
	bad := omarchyFixture(t, `accent = "orange"
background = "#000000"
foreground = "#ffffff"
`)
	if hexOf(ResolvePalette(bad).Primary) != hexOf(Gruvbox.Primary) {
		t.Error("an invalid accent should give gruvbox")
	}
}

func TestThemeSwitchRepaints(t *testing.T) {
	dir := omarchyFixture(t, `accent = "#111111"
background = "#000000"
foreground = "#ffffff"
`)
	m := New(mock.New(1, t0), &memKeys{}, func() time.Time { return t0 }, dir)
	if hexOf(pal.Primary) != "#111111" {
		t.Fatal("startup palette not taken from Omarchy")
	}
	_ = os.WriteFile(filepath.Join(dir, "theme", "colors.toml"), []byte(`accent = "#222222"
background = "#000000"
foreground = "#ffffff"
`), 0o644)
	m.Update(themeMsg{})
	if hexOf(pal.Primary) != "#222222" {
		t.Fatal("theme switch did not repaint")
	}
	usePalette(Gruvbox)
}
