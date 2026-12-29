package config

import (
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/dowhaus/gofig/internal/backup"
)

// BackupSpec declares backup settings and targets in gofig.yaml, hosts/*.yaml,
// or roles/<name>/role.yaml. String fields accept Go templates ({{.Host}},
// {{.Vars.*}}) evaluated with the layer's merged variables.
type BackupSpec struct {
	Dest            string         `yaml:"dest"`
	MountPoint      string         `yaml:"mount_point"`
	KeepDays        string         `yaml:"keep_days"`
	Schedule        string         `yaml:"schedule"`
	SQLiteTimeout   string         `yaml:"sqlite_timeout"`
	RetryAttempts   string         `yaml:"retry_attempts"`
	RetryDelay      string         `yaml:"retry_delay"`
	MountRetries    string         `yaml:"mount_retries"`
	MountRetryDelay string         `yaml:"mount_retry_delay"`
	Targets         []BackupTarget `yaml:"targets"`
}

// BackupTarget declares one backup target with optional when: filtering.
type BackupTarget struct {
	When           string                 `yaml:"when"`
	Name           string                 `yaml:"name"`
	Archive        string                 `yaml:"archive"`
	Optional       bool                   `yaml:"optional"`
	StopContainer  string                 `yaml:"stop_container"`
	Schedule       string                 `yaml:"schedule"`
	DelayIf        string                 `yaml:"delay_if"`
	MaxDelay       string                 `yaml:"max_delay"`
	DockerPostgres *backup.DockerPostgres `yaml:"docker_postgres"`
	Dir            string                 `yaml:"dir"`
	SQLite         []string               `yaml:"sqlite"`
	Files          []string               `yaml:"files"`
	Paths          []string               `yaml:"paths"`
	Excludes       []string               `yaml:"excludes"`
}

// LoadBackup reads gofig.yaml from repoDir and resolves the merged backup.Spec
// for the current host across defaults, roles (in declaration order), and host.
func LoadBackup(repoDir, identityPath string, opts ...Option) (backup.Spec, error) {
	cfg := loadOptions{hostname: os.Hostname}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	slog.Debug("loading backup config", "repo_dir", repoDir, "identity_path", identityPath)
	spec, roles, err := loadAll(repoDir)
	if err != nil {
		return backup.Spec{}, err
	}
	profile, host, err := resolveHost(spec, identityPath, cfg.hostname)
	if err != nil {
		return backup.Spec{}, err
	}
	roleNames := make([]string, len(host.Roles))
	for i, r := range host.Roles {
		roleNames[i] = r.Name
	}

	out := backup.Spec{Host: profile}
	for _, ref := range host.Roles {
		rs, ok := roles[ref.Name]
		if !ok {
			return backup.Spec{}, fmt.Errorf("role %q is not defined", ref.Name)
		}
		if rs.backup == nil {
			continue
		}
		roleVars := mergeVars(rs.vars, host.Vars, ref.Vars)
		roleHost := Host{Roles: host.Roles, Vars: roleVars}
		facts := Facts{Host: profile, Roles: roleNames, Vars: roleVars}
		if err := applyBackupLayer(&out, "role "+ref.Name, *rs.backup, roleHost, facts); err != nil {
			return backup.Spec{}, err
		}
	}
	if host.Backup != nil {
		hostFacts := Facts{Host: profile, Roles: roleNames, Vars: host.Vars}
		if err := applyBackupLayer(&out, "host "+profile, *host.Backup, host, hostFacts); err != nil {
			return backup.Spec{}, err
		}
	}
	if err := out.Validate(); err != nil {
		return backup.Spec{}, err
	}
	slog.Debug("loaded backup config", "host", profile, "dest", out.Dest, "targets", len(out.Targets))
	return out, nil
}

func mergeRawBackup(base, override *BackupSpec) *BackupSpec {
	if base == nil {
		return override
	}
	if override == nil {
		return base
	}
	merged := *base
	if override.Dest != "" {
		merged.Dest = override.Dest
	}
	if override.MountPoint != "" {
		merged.MountPoint = override.MountPoint
	}
	if override.KeepDays != "" {
		merged.KeepDays = override.KeepDays
	}
	if override.Schedule != "" {
		merged.Schedule = override.Schedule
	}
	if override.SQLiteTimeout != "" {
		merged.SQLiteTimeout = override.SQLiteTimeout
	}
	if override.RetryAttempts != "" {
		merged.RetryAttempts = override.RetryAttempts
	}
	if override.RetryDelay != "" {
		merged.RetryDelay = override.RetryDelay
	}
	if override.MountRetries != "" {
		merged.MountRetries = override.MountRetries
	}
	if override.MountRetryDelay != "" {
		merged.MountRetryDelay = override.MountRetryDelay
	}
	merged.Targets = make([]BackupTarget, 0, len(base.Targets)+len(override.Targets))
	merged.Targets = append(merged.Targets, base.Targets...)
	merged.Targets = append(merged.Targets, override.Targets...)
	return &merged
}

func applyBackupLayer(out *backup.Spec, label string, raw BackupSpec, host Host, facts Facts) error {
	if err := renderFields(label+".backup", facts,
		&raw.Dest,
		&raw.MountPoint,
		&raw.KeepDays,
		&raw.Schedule,
		&raw.SQLiteTimeout,
		&raw.RetryAttempts,
		&raw.RetryDelay,
		&raw.MountRetries,
		&raw.MountRetryDelay,
	); err != nil {
		return err
	}
	if raw.Dest != "" {
		out.Dest = raw.Dest
	}
	if raw.MountPoint != "" {
		out.MountPoint = raw.MountPoint
	}
	if raw.Schedule != "" {
		out.Schedule = raw.Schedule
	}
	if err := parseOptionalInt(raw.KeepDays, label+".backup.keep_days", &out.KeepDays); err != nil {
		return err
	}
	if err := parseOptionalInt(raw.RetryAttempts, label+".backup.retry_attempts", &out.RetryAttempts); err != nil {
		return err
	}
	if err := parseOptionalInt(raw.MountRetries, label+".backup.mount_retries", &out.MountRetries); err != nil {
		return err
	}
	if err := parseOptionalDuration(raw.SQLiteTimeout, label+".backup.sqlite_timeout", &out.SQLiteTimeout); err != nil {
		return err
	}
	if err := parseOptionalDuration(raw.RetryDelay, label+".backup.retry_delay", &out.RetryDelay); err != nil {
		return err
	}
	if err := parseOptionalDuration(raw.MountRetryDelay, label+".backup.mount_retry_delay", &out.MountRetryDelay); err != nil {
		return err
	}

	for _, bt := range raw.Targets {
		include, err := included(bt.When, host)
		if err != nil {
			return fmt.Errorf("%s: %w", label, err)
		}
		if !include {
			continue
		}
		t, err := materializeBackupTarget(label, bt, facts)
		if err != nil {
			return err
		}
		out.Targets = append(out.Targets, t)
	}
	return nil
}

func materializeBackupTarget(label string, bt BackupTarget, facts Facts) (backup.Target, error) {
	t := backup.Target{
		Name:          bt.Name,
		Archive:       bt.Archive,
		Optional:      bt.Optional,
		StopContainer: bt.StopContainer,
		Schedule:      bt.Schedule,
		DelayIf:       bt.DelayIf,
		Dir:           bt.Dir,
		SQLite:        append([]string(nil), bt.SQLite...),
		Files:         append([]string(nil), bt.Files...),
		Paths:         append([]string(nil), bt.Paths...),
		Excludes:      append([]string(nil), bt.Excludes...),
	}
	maxDelay := bt.MaxDelay
	fields := []*string{&t.Name, &t.Archive, &t.StopContainer, &t.Schedule, &t.DelayIf, &maxDelay, &t.Dir}
	if bt.DockerPostgres != nil {
		pg := *bt.DockerPostgres
		t.DockerPostgres = &pg
		fields = append(fields, &t.DockerPostgres.Container, &t.DockerPostgres.User, &t.DockerPostgres.Database)
	}
	for i := range t.SQLite {
		fields = append(fields, &t.SQLite[i])
	}
	for i := range t.Files {
		fields = append(fields, &t.Files[i])
	}
	for i := range t.Paths {
		fields = append(fields, &t.Paths[i])
	}
	for i := range t.Excludes {
		fields = append(fields, &t.Excludes[i])
	}
	if err := renderFields(label+".backup.target("+bt.Name+")", facts, fields...); err != nil {
		return backup.Target{}, err
	}
	if err := parseOptionalDuration(maxDelay, label+".backup.target("+bt.Name+").max_delay", &t.MaxDelay); err != nil {
		return backup.Target{}, err
	}
	return t, nil
}

func parseOptionalInt(raw, field string, dst *int) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return fmt.Errorf("%s: invalid integer %q: %w", field, raw, err)
	}
	*dst = v
	return nil
}

func parseOptionalDuration(raw, field string, dst *time.Duration) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil {
		return fmt.Errorf("%s: invalid duration %q: %w", field, raw, err)
	}
	*dst = d
	return nil
}
