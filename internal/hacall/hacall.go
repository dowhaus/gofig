// Package hacall calls Home Assistant services from gofig hooks (for example
// reload: "gofig ha call -u --env-file ... --service automation.reload").
package hacall

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	hasyncconfig "github.com/dowhaus/gofig/internal/hasync/config"
	"github.com/dowhaus/gofig/internal/hasync/ha"
)

const defaultTimeout = 15 * time.Second

// Options configures Run.
type Options struct {
	// EnvFile supplies HASS_URL and HASS_TOKEN; the process environment wins.
	EnvFile string
	// Services are "domain.service" names, called in order.
	Services []string
	// Data holds key=value pairs sent with every call. Values that parse as
	// JSON are sent typed (numbers, booleans, objects); others as strings.
	Data []string
	// Update performs the calls; otherwise Run only logs what it would call.
	Update bool
	// Strict fails when HASS_URL or HASS_TOKEN is missing instead of skipping.
	Strict bool

	Getenv    func(string) string
	NewClient func(hassURL, hassToken string) (ha.Client, error)
}

type call struct {
	domain, service string
}

func parseServices(in []string) ([]call, error) {
	if len(in) == 0 {
		return nil, errors.New("at least one --service domain.service is required")
	}
	out := make([]call, 0, len(in))
	for _, s := range in {
		domain, service, ok := strings.Cut(strings.TrimSpace(s), ".")
		if !ok || domain == "" || service == "" {
			return nil, fmt.Errorf("invalid service %q: want domain.service", s)
		}
		out = append(out, call{domain: domain, service: service})
	}
	return out, nil
}

func parseData(in []string) (map[string]any, error) {
	if len(in) == 0 {
		return nil, nil
	}
	out := make(map[string]any, len(in))
	for _, kv := range in {
		k, v, ok := strings.Cut(kv, "=")
		if !ok || k == "" {
			return nil, fmt.Errorf("invalid data %q: want key=value", kv)
		}
		var typed any
		if err := json.Unmarshal([]byte(v), &typed); err == nil {
			out[k] = typed
		} else {
			out[k] = v
		}
	}
	return out, nil
}

// restartDropsConnection reports whether err is the expected connection drop
// when Home Assistant restarts or stops before answering the request.
func restartDropsConnection(c call, err error) bool {
	if c.domain != "homeassistant" || (c.service != "restart" && c.service != "stop") {
		return false
	}
	return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
}

// Run calls each configured service in order and stops at the first failure.
func Run(ctx context.Context, opts Options) error {
	calls, err := parseServices(opts.Services)
	if err != nil {
		return err
	}
	data, err := parseData(opts.Data)
	if err != nil {
		return err
	}
	if !opts.Update {
		for _, c := range calls {
			slog.Info("would call home assistant service", "service", c.domain+"."+c.service)
		}
		return nil
	}

	envMap := map[string]string{}
	if opts.EnvFile != "" {
		envMap, _, err = hasyncconfig.LoadEnvFile(opts.EnvFile)
		if err != nil {
			return fmt.Errorf("load env file %s: %w", opts.EnvFile, err)
		}
	}
	hassURL := hasyncconfig.LookupEnv("HASS_URL", envMap, opts.Getenv)
	hassToken := hasyncconfig.LookupEnv("HASS_TOKEN", envMap, opts.Getenv)
	if hassURL == "" || hassToken == "" {
		if opts.Strict {
			return fmt.Errorf("missing HASS_URL or HASS_TOKEN (checked environment and %q)", opts.EnvFile)
		}
		slog.Warn("HASS_URL or HASS_TOKEN not set; skipping home assistant service calls", "env_file", opts.EnvFile)
		return nil
	}

	newClient := opts.NewClient
	if newClient == nil {
		newClient = func(u, tok string) (ha.Client, error) {
			return ha.NewClient(u, tok, ha.WithHTTPClient(&http.Client{Timeout: defaultTimeout}))
		}
	}
	client, err := newClient(hassURL, hassToken)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := client.Close(); cerr != nil {
			slog.Debug("closing home assistant client", "err", cerr)
		}
	}()

	for _, c := range calls {
		name := c.domain + "." + c.service
		err := client.CallService(ctx, c.domain, c.service, data)
		if err != nil && !restartDropsConnection(c, err) {
			return fmt.Errorf("calling %s: %w", name, err)
		}
		slog.Info("called home assistant service", "service", name)
	}
	return nil
}
