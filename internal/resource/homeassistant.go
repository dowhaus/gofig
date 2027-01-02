package resource

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"strings"
	"time"

	hasyncconfig "github.com/dowhaus/gofig/internal/hasync/config"
	"github.com/dowhaus/gofig/internal/hasync/ha"
	"github.com/dowhaus/gofig/internal/hasync/syncer"
)

// HomeAssistant declaratively reconciles Home Assistant settings via its live
// WebSocket and REST APIs (application credentials, integrations, discovery
// ignores, subentries, Assist pipelines, conversation exposures, aliases,
// areas, and opt-in entity cleanup).
type HomeAssistant struct {
	Meta     `yaml:"-"`
	IDField  string   `yaml:"id"`
	Config   string   `yaml:"config"`
	EnvFile  string   `yaml:"env_file"`
	EnvFiles []string `yaml:"env_files"`
	Prune    bool     `yaml:"prune"`
	Strict   bool     `yaml:"strict"`

	// NewClient overrides ha.NewClient in tests.
	NewClient func(hassURL, hassToken string, timeout time.Duration) (ha.Client, error) `yaml:"-"`
	// Getenv overrides os.Getenv in tests.
	Getenv func(string) string `yaml:"-"`
}

func (h *HomeAssistant) ID() string {
	if h.IDField != "" {
		return h.IDField
	}
	return "homeassistant:" + h.Config
}

func (h *HomeAssistant) Phase() Phase { return PhaseExec }

func (h *HomeAssistant) Validate() error {
	if strings.TrimSpace(h.Config) == "" {
		return errors.New("homeassistant: config is required")
	}
	return nil
}

func (h *HomeAssistant) getenv(key string) string {
	if h.Getenv != nil {
		return h.Getenv(key)
	}
	return os.Getenv(key)
}

func (h *HomeAssistant) newClient(hassURL, hassToken string, timeout time.Duration) (ha.Client, error) {
	if h.NewClient != nil {
		return h.NewClient(hassURL, hassToken, timeout)
	}
	return ha.NewClient(hassURL, hassToken, ha.WithHTTPClient(&http.Client{Timeout: timeout}))
}

func (h *HomeAssistant) loadEnv() (map[string]string, error) {
	merged := make(map[string]string)
	for _, p := range h.EnvFiles {
		if strings.TrimSpace(p) == "" {
			continue
		}
		m, _, err := hasyncconfig.LoadEnvFile(p)
		if err != nil {
			return nil, fmt.Errorf("load env file %s: %w", p, err)
		}
		maps.Copy(merged, m)
	}
	if strings.TrimSpace(h.EnvFile) != "" {
		m, _, err := hasyncconfig.LoadEnvFile(h.EnvFile)
		if err != nil {
			return nil, fmt.Errorf("load env file %s: %w", h.EnvFile, err)
		}
		maps.Copy(merged, m)
	}
	return merged, nil
}

func (h *HomeAssistant) runSync(ctx context.Context, update, diff bool, out io.Writer) (drifted bool, changed int, skipped bool, err error) {
	envMap, err := h.loadEnv()
	if err != nil {
		return false, 0, false, err
	}
	cfg, err := hasyncconfig.LoadFile(h.Config)
	if err != nil {
		return false, 0, false, err
	}
	if err := hasyncconfig.ExpandConfigEnv(cfg, envMap, h.getenv); err != nil {
		return false, 0, false, err
	}

	hassURL := hasyncconfig.LookupEnv("HASS_URL", envMap, h.getenv)
	if hassURL == "" {
		hassURL = cfg.URL
	}
	hassToken := hasyncconfig.LookupEnv("HASS_TOKEN", envMap, h.getenv)
	if hassURL == "" || hassToken == "" {
		if h.Strict {
			return false, 0, false, fmt.Errorf("homeassistant: missing HASS_URL or HASS_TOKEN (checked environment and %s)", h.EnvFile)
		}
		slog.Warn("HASS_URL or HASS_TOKEN not set; skipping homeassistant sync", "env_file", h.EnvFile)
		return false, 0, true, nil
	}

	client, err := h.newClient(hassURL, hassToken, time.Duration(cfg.TimeoutSeconds)*time.Second)
	if err != nil {
		return false, 0, false, err
	}
	defer func() {
		if client == nil {
			return
		}
		if cerr := client.Close(); cerr != nil {
			slog.Debug("closing home assistant client", "err", cerr)
		}
	}()

	s, err := syncer.New(
		client,
		cfg,
		syncer.WithUpdate(update),
		syncer.WithDiff(diff),
		syncer.WithPrune(h.Prune),
		syncer.WithStrict(h.Strict),
		syncer.WithOutput(out),
	)
	if err != nil {
		return false, 0, false, err
	}
	if err := s.Run(ctx); err != nil {
		return false, 0, false, err
	}

	changed = s.Counter("created") + s.Counter("updated") + s.Counter("deleted")
	drift := s.Counter("drift") + changed
	return drift > 0, changed, false, nil
}

// Check runs the Home Assistant reconciler in dry-run mode (read-only).
// A missing config file defers cleanly so a file resource in PhaseFiles can
// create it before Apply re-checks this resource in PhaseExec.
func (h *HomeAssistant) Check(ctx context.Context) (bool, string, error) {
	if _, err := os.Stat(h.Config); err != nil {
		if os.IsNotExist(err) {
			return false, "waiting for config file", nil
		}
		return false, "", err
	}
	drifted, _, skipped, err := h.runSync(ctx, false, false, io.Discard)
	if err != nil {
		return false, "", err
	}
	if skipped {
		return false, "skipped: missing HASS_URL or HASS_TOKEN", nil
	}
	if drifted {
		return true, "pending home assistant changes", nil
	}
	return false, "", nil
}

// Diff returns the dry-run diff output from the Home Assistant reconciler.
func (h *HomeAssistant) Diff(ctx context.Context) (string, error) {
	var buf bytes.Buffer
	if _, _, _, err := h.runSync(ctx, false, true, &buf); err != nil {
		return "", err
	}
	return buf.String(), nil
}

// Apply reconciles Home Assistant settings and reports whether anything changed.
func (h *HomeAssistant) Apply(ctx context.Context) (bool, error) {
	_, changed, _, err := h.runSync(ctx, true, false, io.Discard)
	if err != nil {
		return false, err
	}
	return changed > 0, nil
}
