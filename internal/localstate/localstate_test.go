package localstate

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestDirsHonourXDG(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "/tmp/xdg-config")
	if d, _ := ConfigDir(); d != "/tmp/xdg-config/bobctl" {
		t.Fatalf("ConfigDir = %q", d)
	}
	t.Setenv("XDG_STATE_HOME", "/tmp/xdg-state")
	t.Setenv("XDG_CACHE_HOME", "/tmp/xdg-cache")
	if d, _ := StateDir(); d != "/tmp/xdg-state/bobctl" {
		t.Fatalf("StateDir = %q", d)
	}
	if d, _ := CacheDir(); d != "/tmp/xdg-cache/bobctl" {
		t.Fatalf("CacheDir = %q", d)
	}
}

func TestStateDirDefaultsToLocalState(t *testing.T) {
	t.Setenv("HOME", "/tmp/home-test")
	for _, v := range []string{"", "relative/path"} {
		t.Setenv("XDG_STATE_HOME", v)
		if d, _ := StateDir(); d != "/tmp/home-test/.local/state/bobctl" {
			t.Fatalf("XDG_STATE_HOME=%q: StateDir = %q", v, d)
		}
	}
}

func TestProfileRoundTrip(t *testing.T) {
	p := Profiles{Dir: t.TempDir()}
	if got, err := p.Load(); err != nil || got != (Profile{}) {
		t.Fatalf("empty Load = %+v, %v", got, err)
	}
	want := Profile{Email: "bob@example.com", Name: "Bob", ReplicantCode: "C2AF4A82"}
	if err := p.Save(want); err != nil {
		t.Fatal(err)
	}
	if got, _ := p.Load(); got != want {
		t.Fatalf("Load = %+v", got)
	}
	fi, _ := os.Stat(filepath.Join(p.Dir, "profile.json"))
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("profile perms %v, want 0600", fi.Mode().Perm())
	}
}

func TestCacheFreshStaleAndStats(t *testing.T) {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	c := NewCache(t.TempDir(), func() time.Time { return now })

	var got map[string]int
	if _, ok, _ := c.Get("inventory", &got); ok {
		t.Fatal("empty cache returned a value")
	}
	if err := c.Put("replicants/57F0F6C8", map[string]int{"hull": 92}, time.Minute); err != nil {
		t.Fatal(err)
	}
	e, ok, err := c.Get("replicants/57F0F6C8", &got)
	if err != nil || !ok || !e.Fresh || got["hull"] != 92 {
		t.Fatalf("fresh Get = %+v %v %v %v", e, ok, err, got)
	}
	now = now.Add(2 * time.Minute)
	e, ok, _ = c.Get("replicants/57F0F6C8", &got)
	if !ok || e.Fresh {
		t.Fatal("expired entry should come back stale")
	}
	s := c.Stats()
	if s.Entries != 1 || s.Hits != 1 || s.Misses != 2 || s.Bytes == 0 {
		t.Fatalf("stats = %+v", s)
	}
	if err := c.Delete("replicants/57F0F6C8"); err != nil || c.Stats().Entries != 0 {
		t.Fatal("delete failed")
	}
}

func TestCacheRejectsPathTricks(t *testing.T) {
	c := NewCache(t.TempDir(), time.Now)
	for _, k := range []string{"", "../escape", "a/../b", "/abs", "a b", "a//b"} {
		if err := c.Put(k, 1, time.Minute); err == nil {
			t.Errorf("key %q accepted", k)
		}
	}
}

func TestConfigDefaultsAndRoundTrip(t *testing.T) {
	c := Configs{Dir: t.TempDir()}
	if got, err := c.Load(); err != nil || got != DefaultConfig {
		t.Fatalf("default = %+v, %v", got, err)
	}
	if err := c.Save(Config{Source: SourceBobd, BobdURL: "http://bobd.lab:8080"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := c.Load(); got.Source != SourceBobd || got.BobdURL != "http://bobd.lab:8080" {
		t.Fatalf("loaded = %+v", got)
	}
	_ = os.WriteFile(filepath.Join(c.Dir, "config.json"), []byte(`{"source":"weird"}`), 0o600)
	if got, _ := c.Load(); got != DefaultConfig {
		t.Fatalf("unknown source should fall back to defaults, got %+v", got)
	}
}

func TestReadMarks(t *testing.T) {
	r := ReadMarks{Dir: t.TempDir()}
	ids, err := r.Load()
	if err != nil || len(ids) != 0 {
		t.Fatalf("empty = %v, %v", ids, err)
	}
	ids, _ = r.Add(ids, "1-0")
	ids, _ = r.Add(ids, "1-0")
	ids, _ = r.Add(ids, "2-0")
	if got, _ := r.Load(); len(got) != 2 || got[1] != "2-0" || len(ids) != 2 {
		t.Fatalf("loaded = %v", got)
	}
	maxReadMarks = 10
	t.Cleanup(func() { maxReadMarks = 5000 })
	for i := range maxReadMarks {
		ids, _ = r.Add(ids, fmt.Sprint("x", i))
	}
	if len(ids) != maxReadMarks || ids[0] == "1-0" {
		t.Fatal("the oldest marks should drop past the cap")
	}
}

func TestKnownStarsGrowAndRemember(t *testing.T) {
	k := KnownStars{Dir: t.TempDir()}
	got, err := k.Merge([]KnownStar{{Designation: "SOL", X: 1, Y: 2}, {Designation: "KENUEL", X: 3, Y: 4}})
	if err != nil || len(got) != 2 {
		t.Fatalf("first merge = %v %v", got, err)
	}
	got, _ = k.Merge([]KnownStar{{Designation: "TAPELEX", X: 9, Y: 9}, {Designation: "KENUEL", X: 3, Y: 4, Explored: true}})
	if len(got) != 3 {
		t.Fatalf("stars from earlier refreshes should stay, got %v", got)
	}
	again, _ := KnownStars{Dir: k.Dir}.Merge(nil)
	i := slices.IndexFunc(again, func(s KnownStar) bool { return s.Designation == "KENUEL" })
	if len(again) != 3 || i < 0 || !again[i].Explored {
		t.Fatalf("stars should survive a restart, with explored kept: %v", again)
	}
}
