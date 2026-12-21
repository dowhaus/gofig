package resource

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"slices"
	"strings"
)

// Compose ensures a docker compose stack is running.
type Compose struct {
	IDField string `yaml:"id"`
	File    string `yaml:"file"`
	EnvFile string `yaml:"env_file"`

	LookPath func(string) (string, error)                                           `yaml:"-"`
	Run      func(ctx context.Context, name string, args ...string) ([]byte, error) `yaml:"-"`
}

func (c *Compose) ID() string {
	if c.IDField != "" {
		return c.IDField
	}
	return "compose:" + c.File
}

func (c *Compose) Phase() Phase { return PhaseExec }

func (c *Compose) Validate() error {
	if c.File == "" {
		return errors.New("compose: file required")
	}
	return nil
}

func (c *Compose) lookPath(name string) (string, error) {
	if c.LookPath != nil {
		return c.LookPath(name)
	}
	return exec.LookPath(name)
}

func (c *Compose) run(ctx context.Context, name string, args ...string) ([]byte, error) {
	if c.Run != nil {
		return c.Run(ctx, name, args...)
	}
	return exec.CommandContext(ctx, name, args...).CombinedOutput() //nolint:gosec // compose file path is declared in managed config
}

func (c *Compose) Check(ctx context.Context) (bool, string, error) {
	if _, err := c.lookPath("docker"); err != nil {
		return false, "docker not installed", nil //nolint:nilerr // docker is not installed yet during early dry-run
	}
	if _, err := os.Stat(c.File); err != nil {
		if os.IsNotExist(err) {
			return false, "missing compose file", nil
		}
		return false, "", err
	}
	if c.EnvFile != "" {
		if _, err := os.Stat(c.EnvFile); err != nil {
			if os.IsNotExist(err) {
				return false, "waiting for env_file", nil
			}
			return false, "", err
		}
	}
	slog.Debug("checking compose stack", "file", c.File)
	cfgOut, err := c.run(ctx, "docker", "compose", "-f", c.File, "config", "--services")
	if err != nil {
		return false, "", fmt.Errorf("docker compose config %s: %w: %s", c.File, err, strings.TrimSpace(string(cfgOut)))
	}
	declared := strings.Fields(string(cfgOut))
	if len(declared) == 0 {
		return false, "", nil
	}
	out, err := c.run(ctx, "docker", "compose", "-f", c.File, "ps", "--status", "running", "--services")
	if err != nil {
		return false, "", fmt.Errorf("docker compose ps %s: %w: %s", c.File, err, strings.TrimSpace(string(out)))
	}
	running := strings.Fields(string(out))
	if len(running) == 0 {
		return true, "not running", nil
	}
	var missing []string
	for _, svc := range declared {
		if !slices.Contains(running, svc) {
			missing = append(missing, svc)
		}
	}
	if len(missing) > 0 {
		slices.Sort(missing)
		return true, "services not running: " + strings.Join(missing, ", "), nil
	}
	return false, "", nil
}

func (c *Compose) Apply(ctx context.Context) (bool, error) {
	slog.Info("starting compose stack", "file", c.File)
	out, err := c.run(ctx, "docker", "compose", "-f", c.File, "up", "-d")
	if err != nil {
		return false, fmt.Errorf("docker compose up %s: %w: %s", c.File, err, strings.TrimSpace(string(out)))
	}
	return true, nil
}
