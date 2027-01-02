package resource_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/dowhaus/gofig/internal/resource"
)

func TestComposeValidationAndMetadata(t *testing.T) {
	c := &resource.Compose{}
	if err := c.Validate(); err == nil {
		t.Fatal("expected validate error when file empty")
	}
	c.File = "/srv/mealie/docker-compose.yaml"
	if err := c.Validate(); err != nil {
		t.Fatalf("unexpected validate error: %v", err)
	}
	if c.ID() != "compose:/srv/mealie/docker-compose.yaml" {
		t.Fatalf("unexpected ID: %q", c.ID())
	}
	c.IDField = "mealie-up"
	if c.ID() != "mealie-up" {
		t.Fatalf("unexpected custom ID: %q", c.ID())
	}
	if c.Phase() != resource.PhaseServices {
		t.Fatalf("unexpected phase: %v", c.Phase())
	}
}

func TestComposeCheckAndApply(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	composeFile := filepath.Join(dir, "docker-compose.yaml")
	envFile := filepath.Join(dir, ".env")
	haveDocker := func(string) (string, error) { return "/usr/bin/docker", nil }

	// No docker binary -> clean skip.
	c := &resource.Compose{
		File:     composeFile,
		LookPath: func(string) (string, error) { return "", errors.New("missing") },
	}
	if drifted, _, err := c.Check(ctx); err != nil || drifted {
		t.Fatalf("expected clean skip without docker: drifted=%v err=%v", drifted, err)
	}

	// Missing compose file -> clean skip.
	c.LookPath = haveDocker
	if drifted, _, err := c.Check(ctx); err != nil || drifted {
		t.Fatalf("expected clean skip without compose file: drifted=%v err=%v", drifted, err)
	}
	if err := os.WriteFile(composeFile, []byte("services: {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Missing env file -> clean skip.
	c.EnvFile = envFile
	if drifted, _, err := c.Check(ctx); err != nil || drifted {
		t.Fatalf("expected clean skip without env file: drifted=%v err=%v", drifted, err)
	}
	if err := os.WriteFile(envFile, []byte("A=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Stat errors propagate.
	cBad := &resource.Compose{File: "/dev/null/compose.yaml", LookPath: haveDocker}
	if _, _, err := cBad.Check(ctx); err == nil {
		t.Fatal("expected file stat error")
	}
	cBadEnv := &resource.Compose{File: composeFile, EnvFile: "/dev/null/.env", LookPath: haveDocker}
	if _, _, err := cBadEnv.Check(ctx); err == nil {
		t.Fatal("expected env stat error")
	}

	// Not running -> drifted; partially running -> drifted; apply -> all running -> clean.
	var declared []byte
	var running []byte
	c.Run = func(_ context.Context, _ string, args ...string) ([]byte, error) {
		if slices.Contains(args, "config") {
			return declared, nil
		}
		if slices.Contains(args, "ps") {
			return running, nil
		}
		if slices.Contains(args, "up") {
			running = declared
		}
		return nil, nil
	}
	// Empty compose file (no declared services) -> clean.
	if drifted, _, err := c.Check(ctx); err != nil || drifted {
		t.Fatalf("expected clean with no declared services: drifted=%v err=%v", drifted, err)
	}
	declared = []byte("app\ndb\n")
	if drifted, reason, err := c.Check(ctx); err != nil || !drifted || reason != "not running" {
		t.Fatalf("expected drifted when not running: drifted=%v reason=%q err=%v", drifted, reason, err)
	}
	// Partial stack running -> still drifted with missing service name.
	running = []byte("db\n")
	if drifted, reason, err := c.Check(ctx); err != nil || !drifted || reason != "services not running: app" {
		t.Fatalf("expected drifted when partially running: drifted=%v reason=%q err=%v", drifted, reason, err)
	}
	if changed, err := c.Apply(ctx); err != nil || !changed {
		t.Fatalf("apply: changed=%v err=%v", changed, err)
	}
	if drifted, _, err := c.Check(ctx); err != nil || drifted {
		t.Fatalf("expected clean when all running: drifted=%v err=%v", drifted, err)
	}

	// Command errors propagate.
	c.Run = func(context.Context, string, ...string) ([]byte, error) {
		return []byte("boom"), errors.New("docker failed")
	}
	if _, _, err := c.Check(ctx); err == nil {
		t.Fatal("expected config error")
	}
	c.Run = func(_ context.Context, _ string, args ...string) ([]byte, error) {
		if slices.Contains(args, "config") {
			return declared, nil
		}
		return []byte("boom"), errors.New("docker failed")
	}
	if _, _, err := c.Check(ctx); err == nil {
		t.Fatal("expected ps error")
	}
	if _, err := c.Apply(ctx); err == nil {
		t.Fatal("expected up error")
	}

	// Exercise default LookPath/Run without failing test if docker is absent.
	_, _, _ = (&resource.Compose{File: composeFile}).Check(ctx)
	_, _ = (&resource.Compose{File: composeFile}).Apply(ctx)
}
