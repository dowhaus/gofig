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

// Compose ensures a Docker Compose stack is running (or stopped) and reacts to
// change notifications by reconciling, recreating, or restarting containers.
// It backs both the `docker_service` resource and its legacy `compose` alias.
type Compose struct {
	Meta         `yaml:"-"`
	IDField      string `yaml:"id"`
	File         string `yaml:"file"`
	EnvFile      string `yaml:"env_file"`
	Project      string `yaml:"project"`
	State        string `yaml:"state"`         // "running" (default) | "stopped"
	NotifyAction string `yaml:"notify_action"` // "up" (default) | "reload" | "recreate" | "restart"
	IDPrefix     string `yaml:"-"`             // defaults to "compose:" (or "docker_service:")

	LookPath func(string) (string, error)                                           `yaml:"-"`
	Run      func(ctx context.Context, name string, args ...string) ([]byte, error) `yaml:"-"`
}

func (c *Compose) ID() string {
	if c.IDField != "" {
		return c.IDField
	}
	prefix := c.IDPrefix
	if prefix == "" {
		prefix = "compose:"
	}
	return prefix + c.File
}

func (c *Compose) Phase() Phase { return PhaseServices }

func (c *Compose) state() string {
	if c.State == "" {
		return "running"
	}
	return c.State
}

func (c *Compose) Validate() error {
	if c.File == "" {
		return errors.New("compose: file required")
	}
	switch c.state() {
	case "running", "stopped":
	default:
		return fmt.Errorf("compose %s: invalid state %q (want running or stopped)", c.ID(), c.State)
	}
	return c.ValidateNotifyAction(c.NotifyAction)
}

// ValidateNotifyAction validates notification actions supported by Compose.
func (c *Compose) ValidateNotifyAction(action string) error {
	switch action {
	case "", "up", "reload", "recreate", "restart":
		return nil
	default:
		return fmt.Errorf("compose %s: unsupported notify action %q (want up, reload, recreate, or restart)", c.ID(), action)
	}
}

func (c *Compose) lookPath(name string) (string, error) {
	if c.LookPath != nil {
		return c.LookPath(name)
	}
	return exec.LookPath(name)
}

func (c *Compose) run(ctx context.Context, args ...string) ([]byte, error) {
	if c.Run != nil {
		return c.Run(ctx, "docker", args...)
	}
	return exec.CommandContext(ctx, "docker", args...).CombinedOutput() //nolint:gosec // compose file path is declared in managed config
}

func (c *Compose) baseArgs(extra ...string) []string {
	args := []string{"compose", "-f", c.File}
	if c.EnvFile != "" {
		args = append(args, "--env-file", c.EnvFile)
	}
	if c.Project != "" {
		args = append(args, "-p", c.Project)
	}
	return append(args, extra...)
}

func (c *Compose) prereqsReady() (bool, string, error) {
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
	return true, "", nil
}

func (c *Compose) Check(ctx context.Context) (bool, string, error) {
	ready, reason, err := c.prereqsReady()
	if err != nil || !ready {
		return false, reason, err
	}
	slog.Debug("checking compose stack", "file", c.File, "state", c.state())
	cfgOut, err := c.run(ctx, c.baseArgs("config", "--services")...)
	if err != nil {
		return false, "", fmt.Errorf("docker compose config %s: %w: %s", c.File, err, strings.TrimSpace(string(cfgOut)))
	}
	declared := strings.Fields(string(cfgOut))
	if len(declared) == 0 {
		return false, "", nil
	}
	out, err := c.run(ctx, c.baseArgs("ps", "--status", "running", "--services")...)
	if err != nil {
		return false, "", fmt.Errorf("docker compose ps %s: %w: %s", c.File, err, strings.TrimSpace(string(out)))
	}
	running := strings.Fields(string(out))
	if c.state() == "stopped" {
		if len(running) > 0 {
			slices.Sort(running)
			return true, "services running: " + strings.Join(running, ", "), nil
		}
		return false, "", nil
	}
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
	if c.state() == "stopped" {
		slog.Info("stopping compose stack", "file", c.File)
		out, err := c.run(ctx, c.baseArgs("down")...)
		if err != nil {
			return false, fmt.Errorf("docker compose down %s: %w: %s", c.File, err, strings.TrimSpace(string(out)))
		}
		return true, nil
	}
	slog.Info("starting compose stack", "file", c.File)
	out, err := c.run(ctx, c.baseArgs("up", "-d")...)
	if err != nil {
		return false, fmt.Errorf("docker compose up %s: %w: %s", c.File, err, strings.TrimSpace(string(out)))
	}
	return true, nil
}

// Notify reconciles, recreates, or restarts a running Docker Compose stack in
// response to a change notification.
func (c *Compose) Notify(ctx context.Context, action string) error {
	if c.state() == "stopped" {
		return nil
	}
	ready, reason, err := c.prereqsReady()
	if err != nil {
		return err
	}
	if !ready {
		slog.Debug("skipping compose notify", "file", c.File, "reason", reason)
		return nil
	}
	act := action
	if act == "" {
		act = c.NotifyAction
	}
	var cmdArgs []string
	switch act {
	case "", "up", "reload":
		cmdArgs = c.baseArgs("up", "-d")
	case "recreate":
		cmdArgs = c.baseArgs("up", "-d", "--force-recreate")
	case "restart":
		cmdArgs = c.baseArgs("restart")
	}
	slog.Info("notifying compose stack", "file", c.File, "action", act)
	if out, err := c.run(ctx, cmdArgs...); err != nil {
		return fmt.Errorf("docker compose %s %s: %w: %s", act, c.File, err, strings.TrimSpace(string(out)))
	}
	return nil
}
