package localstate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCommsLogAppendsEachEventOnceOldestFirst(t *testing.T) {
	dir := t.TempDir()
	type ev struct {
		ID string `json:"id"`
	}
	c := &CommsLog{Dir: dir}
	if err := c.Append([]any{ev{"b"}, ev{"a"}}); err != nil {
		t.Fatal(err)
	}
	if err := c.Append([]any{ev{"c"}, ev{"b"}, ev{"a"}}); err != nil {
		t.Fatal(err)
	}
	// a fresh log, as after a restart, still skips what is already on disk
	if err := (&CommsLog{Dir: dir}).Append([]any{ev{"d"}, ev{"c"}}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "comms.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"id":"a"}` + "\n" + `{"id":"b"}` + "\n" + `{"id":"c"}` + "\n" + `{"id":"d"}` + "\n"
	if string(b) != want {
		t.Fatalf("comms.jsonl =\n%s\nwant\n%s", b, want)
	}
	if fi, _ := os.Stat(filepath.Join(dir, "comms.jsonl")); fi.Mode().Perm() != 0o600 {
		t.Fatalf("perm = %v", fi.Mode().Perm())
	}
	if strings.Count(string(b), "\n") != 4 {
		t.Fatal("duplicate lines")
	}
}
