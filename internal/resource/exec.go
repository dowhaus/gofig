package resource

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"strings"
)

// Exec runs a shell command when its guard condition (onlyif, unless, or creates) is met.
type Exec struct {
	Meta    `yaml:"-"`
	IDField string `yaml:"id"`
	Command string `yaml:"command"`
	OnlyIf  string `yaml:"onlyif"`  // run when this exits 0
	Unless  string `yaml:"unless"`  // run when this exits non-zero
	Creates string `yaml:"creates"` // run when this path is absent
}

func (e *Exec) ID() string {
	if e.IDField != "" {
		return e.IDField
	}
	return "exec:" + e.Command
}

func (e *Exec) Phase() Phase { return PhaseExec }

func (e *Exec) Validate() error {
	if strings.TrimSpace(e.Command) == "" {
		return fmt.Errorf("exec %s: command required", e.ID())
	}
	guards := 0
	if e.OnlyIf != "" {
		guards++
	}
	if e.Unless != "" {
		guards++
	}
	if e.Creates != "" {
		guards++
	}
	if guards == 0 {
		return fmt.Errorf("exec %s: unguarded; add onlyif, unless, or creates", e.ID())
	}
	if guards > 1 {
		return fmt.Errorf("exec %s: use exactly one guard", e.ID())
	}
	return nil
}

// conditionExit treats non-zero as a normal false. Missing binaries and
// signals are real errors and must not silently become "no drift".
func conditionExit(ctx context.Context, script string) (bool, error) {
	err := exec.CommandContext(ctx, "sh", "-c", script).Run() //nolint:gosec // guard command is declared in managed config
	if err == nil {
		return true, nil
	}
	if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
		slog.Debug("exec guard exited non-zero", "code", exitErr.ExitCode())
		return false, nil
	}
	return false, err
}

func (e *Exec) Check(ctx context.Context) (bool, string, error) {
	slog.Debug("checking exec", "id", e.ID())
	if e.Creates != "" {
		_, err := os.Stat(e.Creates)
		if err == nil {
			return false, "", nil
		}
		if !os.IsNotExist(err) {
			return false, "", err
		}
		return true, "creates path absent", nil
	}
	if e.OnlyIf != "" {
		ok, err := conditionExit(ctx, e.OnlyIf)
		if err != nil {
			return false, "", err
		}
		if ok {
			return true, "onlyif true", nil
		}
		return false, "", nil
	}
	ok, err := conditionExit(ctx, e.Unless)
	if err != nil {
		return false, "", err
	}
	if ok {
		return false, "", nil
	}
	return true, "unless false", nil
}

func (e *Exec) Apply(ctx context.Context) (bool, error) {
	slog.Info("running exec", "id", e.ID(), "command", e.Command)
	out, err := exec.CommandContext(ctx, "sh", "-c", e.Command).CombinedOutput() //nolint:gosec // exec command is declared in managed config
	if err != nil {
		return false, fmt.Errorf("exec %s failed: %w: %s",
			e.ID(), err, strings.TrimSpace(string(out)))
	}
	return true, nil
}

// ValidateNotifyAction validates notification actions supported by Exec.
func (e *Exec) ValidateNotifyAction(action string) error {
	if action != "" && action != "run" {
		return fmt.Errorf("exec %s: unsupported notify action %q (want empty or run)", e.ID(), action)
	}
	return nil
}

// Notify executes the command in response to a change notification.
func (e *Exec) Notify(ctx context.Context, _ string) error {
	_, err := e.Apply(ctx)
	return err
}
