// Package backup runs declarative host backups with SQLite lock timeouts and
// retries, isolated per-target execution, atomic archive writes, and safe
// retention pruning.
package backup

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

const (
	defaultSQLiteTimeout   = 30 * time.Second
	defaultRetryAttempts   = 3
	defaultRetryDelay      = 10 * time.Second
	defaultMountRetries    = 3
	defaultMountRetryDelay = 5 * time.Second
)

// Spec defines a host's backup destination, retry/retention settings, and targets.
type Spec struct {
	Host            string        `yaml:"host"`
	Dest            string        `yaml:"dest"`
	MountPoint      string        `yaml:"mount_point"`
	KeepDays        int           `yaml:"keep_days"`
	Schedule        string        `yaml:"schedule"`
	SQLiteTimeout   time.Duration `yaml:"sqlite_timeout"`
	RetryAttempts   int           `yaml:"retry_attempts"`
	RetryDelay      time.Duration `yaml:"retry_delay"`
	MountRetries    int           `yaml:"mount_retries"`
	MountRetryDelay time.Duration `yaml:"mount_retry_delay"`
	Targets         []Target      `yaml:"targets"`
}

// Target describes one independently executed backup archive.
type Target struct {
	Name           string          `yaml:"name"`
	Archive        string          `yaml:"archive"`
	Optional       bool            `yaml:"optional"`
	StopContainer  string          `yaml:"stop_container"`
	Schedule       string          `yaml:"schedule"`
	DelayIf        string          `yaml:"delay_if"`
	MaxDelay       time.Duration   `yaml:"max_delay"`
	DockerPostgres *DockerPostgres `yaml:"docker_postgres"`
	Dir            string          `yaml:"dir"`
	SQLite         []string        `yaml:"sqlite"`
	Files          []string        `yaml:"files"`
	Paths          []string        `yaml:"paths"`
	Excludes       []string        `yaml:"excludes"`
}

// DockerPostgres dumps a PostgreSQL database inside a running Docker container.
type DockerPostgres struct {
	Container string `yaml:"container"`
	User      string `yaml:"user"`
	Database  string `yaml:"database"`
}

// Validate checks Spec invariants before execution.
func (s Spec) Validate() error {
	_, err := s.validateAndParse()
	return err
}

func (s Spec) validateAndParse() (map[string]cronExpr, error) {
	if strings.TrimSpace(s.Dest) == "" {
		return nil, errors.New("backup: dest is required")
	}
	if s.KeepDays < 0 {
		return nil, fmt.Errorf("backup: keep_days must be >= 0 (got %d)", s.KeepDays)
	}
	if s.SQLiteTimeout < 0 {
		return nil, fmt.Errorf("backup: sqlite_timeout must be >= 0 (got %s)", s.SQLiteTimeout)
	}
	if s.RetryAttempts < 0 {
		return nil, fmt.Errorf("backup: retry_attempts must be >= 0 (got %d)", s.RetryAttempts)
	}
	if s.RetryDelay < 0 {
		return nil, fmt.Errorf("backup: retry_delay must be >= 0 (got %s)", s.RetryDelay)
	}
	if s.MountRetries < 0 {
		return nil, fmt.Errorf("backup: mount_retries must be >= 0 (got %d)", s.MountRetries)
	}
	if s.MountRetryDelay < 0 {
		return nil, fmt.Errorf("backup: mount_retry_delay must be >= 0 (got %s)", s.MountRetryDelay)
	}

	var seen []string
	schedules := make(map[string]cronExpr)
	for _, t := range s.Targets {
		c, hasCron, err := t.validate()
		if err != nil {
			return nil, err
		}
		if slices.Contains(seen, t.Name) {
			return nil, fmt.Errorf("backup: duplicate target %q", t.Name)
		}
		seen = append(seen, t.Name)
		if hasCron {
			schedules[t.Name] = c
		}
	}
	return schedules, nil
}

func (t Target) validate() (cronExpr, bool, error) {
	if strings.TrimSpace(t.Name) == "" {
		return cronExpr{}, false, errors.New("backup: target name is required")
	}
	if strings.TrimSpace(t.Archive) == "" {
		return cronExpr{}, false, fmt.Errorf("backup target %q: archive is required", t.Name)
	}
	if filepath.Base(t.Archive) != t.Archive || t.Archive == "." || t.Archive == ".." {
		return cronExpr{}, false, fmt.Errorf("backup target %q: archive %q must be a plain filename", t.Name, t.Archive)
	}
	if t.MaxDelay < 0 {
		return cronExpr{}, false, fmt.Errorf("backup target %q: max_delay must be >= 0 (got %s)", t.Name, t.MaxDelay)
	}
	var c cronExpr
	hasCron := false
	if strings.TrimSpace(t.Schedule) != "" {
		var err error
		c, err = parseCron(t.Schedule)
		if err != nil {
			return cronExpr{}, false, fmt.Errorf("backup target %q: invalid schedule %q: %w", t.Name, t.Schedule, err)
		}
		hasCron = true
	} else if t.MaxDelay > 0 {
		return cronExpr{}, false, fmt.Errorf("backup target %q: max_delay requires schedule", t.Name)
	}
	hasFS := t.Dir != "" || len(t.SQLite) > 0 || len(t.Files) > 0 || len(t.Paths) > 0
	if t.DockerPostgres != nil {
		if strings.TrimSpace(t.DockerPostgres.Container) == "" {
			return cronExpr{}, false, fmt.Errorf("backup target %q: docker_postgres.container is required", t.Name)
		}
		if strings.TrimSpace(t.StopContainer) != "" {
			return cronExpr{}, false, fmt.Errorf("backup target %q: stop_container cannot be combined with docker_postgres", t.Name)
		}
		if hasFS {
			return cronExpr{}, false, fmt.Errorf("backup target %q: docker_postgres cannot be combined with dir, sqlite, files, or paths", t.Name)
		}
		return c, hasCron, nil
	}
	if !hasFS {
		return cronExpr{}, false, fmt.Errorf("backup target %q: set docker_postgres or at least one of dir, sqlite, files, paths", t.Name)
	}
	return c, hasCron, nil
}

func (s Spec) withDefaults() Spec {
	if s.SQLiteTimeout == 0 {
		s.SQLiteTimeout = defaultSQLiteTimeout
	}
	if s.RetryAttempts == 0 {
		s.RetryAttempts = defaultRetryAttempts
	}
	if s.RetryDelay == 0 {
		s.RetryDelay = defaultRetryDelay
	}
	if s.MountRetries == 0 {
		s.MountRetries = defaultMountRetries
	}
	if s.MountRetryDelay == 0 {
		s.MountRetryDelay = defaultMountRetryDelay
	}
	return s
}

// LoadFile reads and validates a standalone YAML backup spec from path.
func LoadFile(path string) (Spec, error) {
	raw, err := os.ReadFile(path) //nolint:gosec // path is an explicit backup config file supplied by caller
	if err != nil {
		return Spec{}, fmt.Errorf("read backup config %s: %w", path, err)
	}
	var spec Spec
	if err := yaml.Unmarshal(raw, &spec); err != nil {
		return Spec{}, fmt.Errorf("parse backup config %s: %w", path, err)
	}
	if err := spec.Validate(); err != nil {
		return Spec{}, err
	}
	return spec, nil
}
