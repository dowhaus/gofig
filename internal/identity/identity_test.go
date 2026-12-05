package identity_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/dowhaus/gofig/internal/identity"
)

func TestPath(t *testing.T) {
	got := identity.Path("/etc/gofig/config")
	want := filepath.Join("/etc/gofig", "identity")
	if got != want {
		t.Fatalf("Path = %q, want %q", got, want)
	}
}

func TestEnsureCreatesUUIDAndPreservesExisting(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "identity")
	if err := identity.Ensure(path); err != nil {
		t.Fatal(err)
	}
	first, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 37 || first[len(first)-1] != '\n' {
		t.Fatalf("unexpected identity %q", first)
	}
	if err := identity.Ensure(path); err != nil {
		t.Fatal(err)
	}
	second, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(second) != string(first) {
		t.Fatalf("identity was overwritten: %q != %q", second, first)
	}
}

func TestEnsureReportsWriteFailure(t *testing.T) {
	if err := identity.Ensure(filepath.Join(t.TempDir(), "missing", "identity")); err == nil {
		t.Fatal("expected an error")
	}
}
