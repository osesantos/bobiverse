package secret

import (
	"errors"
	"testing"

	"github.com/zalando/go-keyring"
)

func TestRoundTrip(t *testing.T) {
	keyring.MockInit()

	if _, err := Load(); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Load on empty store: got %v, want ErrNotFound", err)
	}
	if err := Save("  abc123secret \n"); err != nil {
		t.Fatal(err)
	}
	if got, _ := Load(); got != "abc123secret" {
		t.Fatalf("Load = %q, want trimmed token", got)
	}
	if err := Delete(); err != nil {
		t.Fatal(err)
	}
	if err := Delete(); err != nil {
		t.Fatalf("second Delete should be a no-op, got %v", err)
	}
}

func TestSaveRejectsEmpty(t *testing.T) {
	keyring.MockInit()
	if err := Save("   "); err == nil {
		t.Fatal("Save accepted a blank token")
	}
}

func TestMask(t *testing.T) {
	for in, want := range map[string]string{"": "••••", "abcd": "••••", "fake-token-wxyz": "••••••••wxyz"} {
		if got := Mask(in); got != want {
			t.Errorf("Mask(%q) = %q, want %q", in, got, want)
		}
	}
}
