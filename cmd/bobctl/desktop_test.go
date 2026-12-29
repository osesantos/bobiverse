package main

import (
	"os"
	"strings"
	"testing"
)

// The Omarchy dock gives a terminal window to the first launcher whose Exec passes its --app-id,
// so a shared id such as TUI.tile lets another app (kb) claim bobctl's window.
func TestLauncherHasItsOwnAppID(t *testing.T) {
	b, err := os.ReadFile("../../assets/bobiverse.desktop")
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if !strings.Contains(s, "--app-id=TUI.bobctl ") || !strings.Contains(s, "StartupWMClass=TUI.bobctl") {
		t.Fatalf("the launcher must use its own app id TUI.bobctl:\n%s", s)
	}
}
