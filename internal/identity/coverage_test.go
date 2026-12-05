package identity_test

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/dowhaus/gofig/internal/identity"
)

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, errors.New("random") }

func TestEnsureRandomError(t *testing.T) {
	if err := identity.EnsureWithReader(filepath.Join(t.TempDir(), "missing", "identity"), errReader{}); err == nil {
		t.Fatal("expected a random error")
	}
}
