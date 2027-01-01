package resource_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dowhaus/gofig/internal/engine"
	"github.com/dowhaus/gofig/internal/hasync/ha"
	"github.com/dowhaus/gofig/internal/resource"
)

type fakeHAClient struct {
	ha.Client
	entities      []ha.EntityEntry
	exposed       []string
	closeErr      error
	listEntityErr error
}

func (f *fakeHAClient) ListEntities(context.Context) ([]ha.EntityEntry, error) {
	if f.listEntityErr != nil {
		return nil, f.listEntityErr
	}
	return f.entities, nil
}

func (f *fakeHAClient) ExposeEntities(_ context.Context, _ []string, entityIDs []string, _ bool) error {
	f.exposed = append(f.exposed, entityIDs...)
	return nil
}

func (f *fakeHAClient) Close() error { return f.closeErr }

func writeTestHAConfig(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "hasync.yaml")
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func writeTestEnv(t *testing.T, name, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestHomeAssistantBasics(t *testing.T) {
	h := &resource.HomeAssistant{Config: "/config/hasync.yaml"}
	if h.ID() != "homeassistant:/config/hasync.yaml" {
		t.Fatalf("ID() = %q", h.ID())
	}
	h.IDField = "ha-reconcile"
	if h.ID() != "ha-reconcile" {
		t.Fatalf("ID() = %q", h.ID())
	}
	if h.Phase() != resource.PhaseExec {
		t.Fatalf("Phase() = %v, want PhaseExec", h.Phase())
	}
	if err := h.Validate(); err != nil {
		t.Fatalf("Validate() = %v", err)
	}
	if err := (&resource.HomeAssistant{}).Validate(); err == nil {
		t.Fatal("expected error for empty config")
	}
}

func TestHomeAssistantCheckDiffApply(t *testing.T) {
	cfgPath := writeTestHAConfig(t, `
expose:
  assistants: [conversation]
  entities:
    light.kitchen: true
`)
	envFile := writeTestEnv(t, "hass.env", "HASS_URL=http://ha.local:8123\nHASS_TOKEN=tok\n")
	extraEnv := writeTestEnv(t, "extra.env", "EXTRA_VAR=val\n")

	falseVal := false
	trueVal := true
	fake := &fakeHAClient{
		entities: []ha.EntityEntry{
			{EntityID: "light.kitchen", Options: &ha.EntityOptions{Conversation: &ha.ConversationOptions{ShouldExpose: &falseVal}}},
		},
		closeErr: errors.New("close err"),
	}
	h := &resource.HomeAssistant{
		Config:   cfgPath,
		EnvFile:  envFile,
		EnvFiles: []string{"", extraEnv},
		Getenv:   func(string) string { return "" },
		NewClient: func(u, tok string, _ time.Duration) (ha.Client, error) {
			if u != "http://ha.local:8123" || tok != "tok" {
				return nil, errors.New("unexpected creds")
			}
			return fake, nil
		},
	}

	drifted, detail, err := h.Check(context.Background())
	if err != nil || !drifted || detail == "" {
		t.Fatalf("Check() = (%v, %q, %v), want drifted", drifted, detail, err)
	}
	diff, err := h.Diff(context.Background())
	if err != nil || !strings.Contains(diff, "light.kitchen") {
		t.Fatalf("Diff() = (%q, %v), want light.kitchen", diff, err)
	}
	changed, err := h.Apply(context.Background())
	if err != nil || !changed {
		t.Fatalf("Apply() = (%v, %v), want true, nil", changed, err)
	}
	if len(fake.exposed) != 1 || fake.exposed[0] != "light.kitchen" {
		t.Fatalf("exposed = %v, want [light.kitchen]", fake.exposed)
	}

	// Now simulate clean state.
	fake.entities = []ha.EntityEntry{
		{EntityID: "light.kitchen", Options: &ha.EntityOptions{Conversation: &ha.ConversationOptions{ShouldExpose: &trueVal}}},
	}
	drifted, detail, err = h.Check(context.Background())
	if err != nil || drifted || detail != "" {
		t.Fatalf("Check(clean) = (%v, %q, %v), want clean", drifted, detail, err)
	}
}

func TestHomeAssistantEnvAndErrors(t *testing.T) {
	cfgPath := writeTestHAConfig(t, "url: http://ha.local:8123\n")
	missingEnv := writeTestEnv(t, "empty.env", "")

	// Default getenv path + skip when missing creds and not strict.
	h := &resource.HomeAssistant{Config: cfgPath, EnvFile: missingEnv}
	drifted, detail, err := h.Check(context.Background())
	if err != nil || drifted || !strings.Contains(detail, "skipped") {
		t.Fatalf("Check(skip) = (%v, %q, %v)", drifted, detail, err)
	}

	// Strict fails when creds missing.
	h.Strict = true
	h.Getenv = func(string) string { return "" }
	if _, _, err := h.Check(context.Background()); err == nil {
		t.Fatal("expected error for missing creds in strict mode")
	}

	// Invalid env file path (EnvFiles and EnvFile).
	dir := t.TempDir()
	hBadEnvFiles := &resource.HomeAssistant{Config: cfgPath, EnvFiles: []string{dir}}
	if _, _, err := hBadEnvFiles.Check(context.Background()); err == nil {
		t.Fatal("expected error for directory EnvFiles")
	}
	hBadEnvFile := &resource.HomeAssistant{Config: cfgPath, EnvFile: dir}
	if _, _, err := hBadEnvFile.Check(context.Background()); err == nil {
		t.Fatal("expected error for directory EnvFile")
	}

	// Missing config file defers cleanly in Check so PhaseFiles can write it,
	// while Apply still fails if the file is absent, and stat errors propagate.
	hMissingCfg := &resource.HomeAssistant{Config: filepath.Join(dir, "nope.yaml")}
	drifted, detail, err = hMissingCfg.Check(context.Background())
	if err != nil || drifted || detail != "waiting for config file" {
		t.Fatalf("Check(missing config) = (%v, %q, %v), want waiting for config file", drifted, detail, err)
	}
	if _, err := hMissingCfg.Apply(context.Background()); err == nil {
		t.Fatal("expected error for missing config in Apply")
	}
	hBadCfgPath := &resource.HomeAssistant{Config: "/dev/null/homeassistant.yaml"}
	if _, _, err := hBadCfgPath.Check(context.Background()); err == nil {
		t.Fatal("expected stat error for invalid config path")
	}

	// ExpandConfigEnv error (unresolved ${MISSING_VAR}).
	badVarCfg := writeTestHAConfig(t, "integrations:\n  - domain: test\n    data:\n      key: \"${MISSING_VAR}\"\n")
	hBadVar := &resource.HomeAssistant{Config: badVarCfg, Getenv: func(string) string { return "" }}
	if _, _, err := hBadVar.Check(context.Background()); err == nil {
		t.Fatal("expected error for unresolved env var")
	}

	// NewClient error and default NewClient error (invalid URL).
	envWithCreds := writeTestEnv(t, "creds.env", "HASS_TOKEN=tok\n")
	hClientErr := &resource.HomeAssistant{
		Config:  cfgPath,
		EnvFile: envWithCreds,
		Getenv:  func(string) string { return "" },
		NewClient: func(string, string, time.Duration) (ha.Client, error) {
			return nil, errors.New("dial boom")
		},
	}
	if _, err := hClientErr.Diff(context.Background()); err == nil {
		t.Fatal("expected Diff error")
	}
	hDefaultClient := &resource.HomeAssistant{
		Config:  writeTestHAConfig(t, "url: \"://bad\"\n"),
		EnvFile: envWithCreds,
		Getenv:  func(string) string { return "" },
	}
	if _, err := hDefaultClient.Apply(context.Background()); err == nil {
		t.Fatal("expected default NewClient error")
	}

	// NewClient returning nil client triggers syncer.New error.
	hNilClient := &resource.HomeAssistant{
		Config:  cfgPath,
		EnvFile: envWithCreds,
		Getenv:  func(string) string { return "" },
		NewClient: func(string, string, time.Duration) (ha.Client, error) {
			return nil, nil
		},
	}
	if _, _, err := hNilClient.Check(context.Background()); err == nil {
		t.Fatal("expected nil client error")
	}

	// Syncer Run error.
	exposeCfg := writeTestHAConfig(t, "expose:\n  entities:\n    light.a: true\n")
	hRunErr := &resource.HomeAssistant{
		Config:  exposeCfg,
		EnvFile: writeTestEnv(t, "ok.env", "HASS_URL=http://ha.local:8123\nHASS_TOKEN=tok\n"),
		Getenv:  func(string) string { return "" },
		NewClient: func(string, string, time.Duration) (ha.Client, error) {
			return &fakeHAClient{listEntityErr: errors.New("api boom")}, nil
		},
	}
	if _, _, err := hRunErr.Check(context.Background()); err == nil {
		t.Fatal("expected Run error")
	}
}

func TestHomeAssistantCreatedByFileResource(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "homeassistant.yaml")
	envFile := writeTestEnv(t, "hass.env", "HASS_URL=http://ha.local:8123\nHASS_TOKEN=tok\n")

	cfgBody := "expose:\n  assistants: [conversation]\n  entities:\n    light.kitchen: true\n"
	fileRes := &resource.File{
		IDField: "homeassistant-config",
		Path:    cfgPath,
		Content: cfgBody,
		Mode:    "0644",
	}
	fileRes.SetContent([]byte(cfgBody))

	falseVal := false
	fake := &fakeHAClient{
		entities: []ha.EntityEntry{
			{EntityID: "light.kitchen", Options: &ha.EntityOptions{Conversation: &ha.ConversationOptions{ShouldExpose: &falseVal}}},
		},
	}
	haRes := &resource.HomeAssistant{
		IDField: "homeassistant-reconcile",
		Config:  cfgPath,
		EnvFile: envFile,
		Getenv:  func(string) string { return "" },
		NewClient: func(string, string, time.Duration) (ha.Client, error) {
			return fake, nil
		},
	}

	eng := &engine.Engine{}
	rs := []resource.Resource{fileRes, haRes}
	changes, err := eng.Plan(context.Background(), rs)
	if err != nil {
		t.Fatalf("Plan() error = %v", err)
	}
	if len(changes) != 2 || changes[0].State != "drift" || changes[1].State != "ok" || changes[1].Detail != "waiting for config file" {
		t.Fatalf("unexpected plan changes: %+v", changes)
	}

	results, err := eng.Apply(context.Background(), rs, changes, "run-1", true)
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if len(results) != 2 || !results[0].Changed || !results[1].Changed {
		t.Fatalf("unexpected apply results: %+v", results)
	}
	if len(fake.exposed) != 1 || fake.exposed[0] != "light.kitchen" {
		t.Fatalf("exposed = %v, want [light.kitchen]", fake.exposed)
	}
}
