package config_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/dowhaus/gofig/internal/config"
)

func TestLoadHostnameError(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "gofig.yaml"), []byte("version: 1\n"), 0644); err != nil {
		t.Fatal(err)
	}
	_, err := config.Load(dir, filepath.Join(t.TempDir(), "missing"),
		nil,
		config.WithHostname(nil),
		config.WithHostname(func() (string, error) { return "", errors.New("hostname") }),
	)
	if err == nil {
		t.Fatal("expected a hostname error")
	}
}
