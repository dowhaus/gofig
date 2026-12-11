package resource

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os/exec"
	"strings"
)

// Service ensures a systemd unit is enabled and running on every run,
// not only when another resource changed.
type Service struct {
	IDField string `yaml:"id"`
	Name    string `yaml:"name"`

	// Run runs systemctl. It is nil in production; tests set it to observe
	// arguments without shelling out to a real init system.
	Run func(ctx context.Context, args ...string) ([]byte, error) `yaml:"-"`
}

func (s *Service) ID() string {
	if s.IDField != "" {
		return s.IDField
	}
	return "service:" + s.Name
}

func (s *Service) Phase() Phase { return PhaseServices }

func (s *Service) Validate() error {
	if s.Name == "" {
		return errors.New("service: name required")
	}
	return nil
}

func (s *Service) command(ctx context.Context, args ...string) ([]byte, error) {
	if s.Run != nil {
		return s.Run(ctx, args...)
	}
	return exec.CommandContext(ctx, "systemctl", args...).CombinedOutput() //nolint:gosec // service name is declared in managed config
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
	slog.Debug("checking service", "name", s.Name)
	active, err := systemctlStatus(s.command(ctx, "is-active", s.Name))
	if err != nil {
		return false, "", err
	}
	enabled, err := systemctlStatus(s.command(ctx, "is-enabled", s.Name))
	if err != nil {
		return false, "", err
	}
	if !active {
		return true, "not active", nil
	}
	if !enabled {
		return true, "not enabled", nil
	}
	return false, "", nil
}

func (s *Service) Apply(ctx context.Context) (bool, error) {
	slog.Info("enabling service", "name", s.Name)
	out, err := s.command(ctx, "enable", "--now", s.Name)
	if err != nil {
		return false, fmt.Errorf("enable %s failed: %w: %s",
			s.Name, err, strings.TrimSpace(string(out)))
	}
	return true, nil
}
