package resource

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os/exec"
	"strings"
)

// Service ensures a systemd unit has the desired running and enabled state,
// and reacts to change notifications with optional config validation.
type Service struct {
	Meta         `yaml:"-"`
	IDField      string `yaml:"id"`
	Name         string `yaml:"name"`
	State        string `yaml:"state"`         // "running" (default) | "stopped"
	Enabled      *bool  `yaml:"enabled"`       // defaults to true when running, false when stopped
	DaemonReload bool   `yaml:"daemon_reload"` // run systemctl daemon-reload before apply/notify
	ValidateCmd  string `yaml:"validate"`      // optional shell validation command before reload/restart
	NotifyAction string `yaml:"notify_action"` // default notify action: "restart" (default) | "reload" | "reload-or-restart"

	// Run runs systemctl. It is nil in production; tests set it to observe
	// arguments without shelling out to a real init system.
	Run func(ctx context.Context, args ...string) ([]byte, error) `yaml:"-"`
	// RunShell runs ValidateCmd. Nil uses sh -c.
	RunShell func(ctx context.Context, script string) ([]byte, error) `yaml:"-"`
}

func (s *Service) ID() string {
	if s.IDField != "" {
		return s.IDField
	}
	return "service:" + s.Name
}

func (s *Service) Phase() Phase { return PhaseServices }

func (s *Service) state() string {
	if s.State == "" {
		return "running"
	}
	return s.State
}

func (s *Service) wantEnabled() bool {
	if s.Enabled != nil {
		return *s.Enabled
	}
	return s.state() == "running"
}

func (s *Service) Validate() error {
	if s.Name == "" {
		return errors.New("service: name required")
	}
	switch s.state() {
	case "running", "stopped":
	default:
		return fmt.Errorf("service %s: invalid state %q (want running or stopped)", s.ID(), s.State)
	}
	return s.ValidateNotifyAction(s.NotifyAction)
}

// ValidateNotifyAction validates notification actions supported by Service.
func (s *Service) ValidateNotifyAction(action string) error {
	switch action {
	case "", "reload", "restart", "reload-or-restart":
		return nil
	default:
		return fmt.Errorf("service %s: unsupported notify action %q (want reload, restart, or reload-or-restart)", s.ID(), action)
	}
}

func (s *Service) command(ctx context.Context, args ...string) ([]byte, error) {
	if s.Run != nil {
		return s.Run(ctx, args...)
	}
	return exec.CommandContext(ctx, "systemctl", args...).CombinedOutput() //nolint:gosec // service name is declared in managed config
}

func (s *Service) runShell(ctx context.Context, script string) ([]byte, error) {
	if s.RunShell != nil {
		return s.RunShell(ctx, script)
	}
	return exec.CommandContext(ctx, "sh", "-c", script).CombinedOutput() //nolint:gosec // validation command is declared in managed config
}

// systemctlStatus treats a non-zero exit as "not active/enabled" rather than
// an error; a missing binary or signal is a real error.
func systemctlStatus(_ []byte, err error) (bool, error) {
	if err == nil {
		return true, nil
	}
	if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
		slog.Debug("systemctl status exited non-zero", "code", exitErr.ExitCode())
		return false, nil
	}
	return false, err
}

func (s *Service) Check(ctx context.Context) (bool, string, error) {
	slog.Debug("checking service", "name", s.Name, "state", s.state(), "enabled", s.wantEnabled())
	active, err := systemctlStatus(s.command(ctx, "is-active", s.Name))
	if err != nil {
		return false, "", err
	}
	enabled, err := systemctlStatus(s.command(ctx, "is-enabled", s.Name))
	if err != nil {
		return false, "", err
	}
	wantActive := s.state() == "running"
	wantEnabled := s.wantEnabled()
	if wantActive && !active {
		return true, "not active", nil
	}
	if !wantActive && active {
		return true, "active", nil
	}
	if wantEnabled && !enabled {
		return true, "not enabled", nil
	}
	if !wantEnabled && enabled {
		return true, "enabled", nil
	}
	return false, "", nil
}

func (s *Service) Apply(ctx context.Context) (bool, error) {
	if s.DaemonReload {
		if out, err := s.command(ctx, "daemon-reload"); err != nil {
			return false, fmt.Errorf("daemon-reload failed for %s: %w: %s",
				s.Name, err, strings.TrimSpace(string(out)))
		}
	}
	wantActive := s.state() == "running"
	wantEnabled := s.wantEnabled()

	switch {
	case wantActive && wantEnabled:
		slog.Info("enabling service", "name", s.Name)
		if out, err := s.command(ctx, "enable", "--now", s.Name); err != nil {
			return false, fmt.Errorf("enable %s failed: %w: %s",
				s.Name, err, strings.TrimSpace(string(out)))
		}
	case !wantActive && !wantEnabled:
		slog.Info("disabling service", "name", s.Name)
		if out, err := s.command(ctx, "disable", "--now", s.Name); err != nil {
			return false, fmt.Errorf("disable %s failed: %w: %s",
				s.Name, err, strings.TrimSpace(string(out)))
		}
	case wantActive:
		slog.Info("starting service", "name", s.Name)
		if out, err := s.command(ctx, "disable", s.Name); err != nil {
			return false, fmt.Errorf("disable %s failed: %w: %s",
				s.Name, err, strings.TrimSpace(string(out)))
		}
		if out, err := s.command(ctx, "start", s.Name); err != nil {
			return false, fmt.Errorf("start %s failed: %w: %s",
				s.Name, err, strings.TrimSpace(string(out)))
		}
	default:
		slog.Info("stopping service", "name", s.Name)
		if out, err := s.command(ctx, "enable", s.Name); err != nil {
			return false, fmt.Errorf("enable %s failed: %w: %s",
				s.Name, err, strings.TrimSpace(string(out)))
		}
		if out, err := s.command(ctx, "stop", s.Name); err != nil {
			return false, fmt.Errorf("stop %s failed: %w: %s",
				s.Name, err, strings.TrimSpace(string(out)))
		}
	}
	return true, nil
}

// Notify reloads or restarts an active service in response to a change
// notification, running ValidateCmd and daemon-reload first when configured.
func (s *Service) Notify(ctx context.Context, action string) error {
	if s.state() == "stopped" {
		return nil
	}
	active, err := systemctlStatus(s.command(ctx, "is-active", s.Name))
	if err != nil {
		return err
	}
	if !active {
		slog.Debug("skipping notify for inactive service", "name", s.Name)
		return nil
	}
	if s.ValidateCmd != "" {
		slog.Debug("validating service config before notify", "name", s.Name, "validate", s.ValidateCmd)
		if out, err := s.runShell(ctx, s.ValidateCmd); err != nil {
			return fmt.Errorf("validate %s failed: %w: %s",
				s.Name, err, strings.TrimSpace(string(out)))
		}
	}
	if s.DaemonReload {
		if out, err := s.command(ctx, "daemon-reload"); err != nil {
			return fmt.Errorf("daemon-reload failed for %s: %w: %s",
				s.Name, err, strings.TrimSpace(string(out)))
		}
	}
	act := action
	if act == "" {
		act = s.NotifyAction
	}
	if act == "" {
		act = "restart"
	}
	slog.Info("notifying service", "name", s.Name, "action", act)
	if out, err := s.command(ctx, act, s.Name); err != nil {
		return fmt.Errorf("%s %s failed: %w: %s",
			act, s.Name, err, strings.TrimSpace(string(out)))
	}
	return nil
}
