package identity_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/dowhaus/gofig/internal/identity"
)

func TestEnsureStatError(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0644); err != nil {
		t.Fatal(err)
	}
	if err := identity.Ensure(filepath.Join(file, "identity")); err == nil {
		t.Fatal("expected a stat error")
	}
}
