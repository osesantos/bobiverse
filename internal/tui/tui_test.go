package tui

import (
	"errors"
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
	m := New(mock.New(1, t0), keys, func() time.Time { return t0 })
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
