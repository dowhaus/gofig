package config_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dowhaus/gofig/internal/config"
)

func writeRepoFile(t *testing.T, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLoadBackupMergesDefaultsRolesAndHost(t *testing.T) {
	t.Parallel()
	repo := t.TempDir()

	writeRepoFile(t, repo, "gofig.yaml", `version: 1
defaults:
  vars:
    backup_dir: /mnt/nas/default
  backup:
    dest: "{{.Vars.backup_dir}}/{{.Host}}"
    mount_point: "{{.Vars.backup_dir}}"
    keep_days: 7
    schedule: "0 3 * * *"
    sqlite_timeout: 15s
    retry_attempts: 2
    retry_delay: 5s
    mount_retries: 2
    mount_retry_delay: 2s
    targets:
      - name: base
        archive: base.tar.gz
        paths:
          - /etc/gofig
`)

	writeRepoFile(t, repo, "roles/empty/role.yaml", `resources: []
`)

	writeRepoFile(t, repo, "roles/app/role.yaml", `vars:
  app_dir: /srv/app
  enable_extra: true
backup:
  targets:
    - name: app-db
      archive: "{{.Host}}-app.tar.gz"
      optional: true
      stop_container: "{{.Host}}-app"
      schedule: "15 11 * * *"
      delay_if: "test -f /tmp/busy"
      max_delay: 6h
      dir: "{{.Vars.app_dir}}"
      sqlite:
        - "{{.Vars.app_dir}}/app.db"
      files:
        - "{{.Vars.app_dir}}/prefs.xml"
      paths:
        - /etc/app
      excludes:
        - cache
    - name: skipped-target
      when: "!var:enable_extra"
      archive: skip.tar.gz
      dir: /srv/skip
    - name: pg
      when: "role:app"
      archive: pg.sql.gz
      docker_postgres:
        container: "{{.Host}}-pg"
        user: postgres
        database: app
`)

	writeRepoFile(t, repo, "hosts/mini-server.yaml", `vars:
  backup_dir: /mnt/nas/server_backups
roles:
  - empty
  - app:
      vars:
        app_dir: /srv/custom
backup:
  dest: "{{.Vars.backup_dir}}/{{.Host}}"
  mount_point: "{{.Vars.backup_dir}}"
  keep_days: 14
  schedule: "15 4 * * *"
  sqlite_timeout: 30s
  retry_attempts: 3
  retry_delay: 10s
  mount_retries: 3
  mount_retry_delay: 5s
  targets:
    - name: host-only
      archive: host.tar.gz
      dir: /srv/host
`)

	spec, err := config.LoadBackup(repo, filepath.Join(repo, "no-id"), config.WithHostname(func() (string, error) {
		return "mini-server", nil
	}))
	if err != nil {
		t.Fatalf("LoadBackup: %v", err)
	}
	if spec.Host != "mini-server" || spec.Dest != "/mnt/nas/server_backups/mini-server" || spec.MountPoint != "/mnt/nas/server_backups" {
		t.Fatalf("unexpected header: %+v", spec)
	}
	if spec.KeepDays != 14 || spec.Schedule != "15 4 * * *" || spec.SQLiteTimeout != 30*time.Second || spec.RetryAttempts != 3 || spec.RetryDelay != 10*time.Second || spec.MountRetries != 3 || spec.MountRetryDelay != 5*time.Second {
		t.Fatalf("unexpected settings: %+v", spec)
	}
	if len(spec.Targets) != 4 {
		t.Fatalf("expected 4 targets (app-db, pg, base, host-only), got %d: %+v", len(spec.Targets), spec.Targets)
	}
	if spec.Targets[0].Dir != "/srv/custom" || spec.Targets[0].Archive != "mini-server-app.tar.gz" || spec.Targets[0].StopContainer != "mini-server-app" || spec.Targets[0].Schedule != "15 11 * * *" || spec.Targets[0].DelayIf != "test -f /tmp/busy" || spec.Targets[0].MaxDelay != 6*time.Hour {
		t.Fatalf("unexpected app target: %+v", spec.Targets[0])
	}
	if spec.Targets[1].DockerPostgres == nil || spec.Targets[1].DockerPostgres.Container != "mini-server-pg" {
		t.Fatalf("unexpected pg target: %+v", spec.Targets[1])
	}
}

func TestLoadBackupDefaultsOnlyAndErrorPaths(t *testing.T) {
	t.Parallel()

	// Missing repo errors.
	if _, err := config.LoadBackup(filepath.Join(t.TempDir(), "missing"), ""); err == nil {
		t.Fatal("expected loadAll error")
	}

	// Hostname error propagates.
	repo := t.TempDir()
	writeRepoFile(t, repo, "gofig.yaml", "version: 1\n")
	if _, err := config.LoadBackup(repo, filepath.Join(repo, "no-id"), config.WithHostname(func() (string, error) {
		return "", errors.New("hostname failed")
	})); err == nil {
		t.Fatal("expected resolveHost error")
	}

	// Undefined role error.
	repoUndef := t.TempDir()
	writeRepoFile(t, repoUndef, "gofig.yaml", "version: 1\nhosts:\n  h1:\n    roles: [missing]\n")
	if _, err := config.LoadBackup(repoUndef, filepath.Join(repoUndef, "no-id"), config.WithHostname(func() (string, error) {
		return "h1", nil
	})); err == nil || !strings.Contains(err.Error(), "not defined") {
		t.Fatalf("expected undefined role error, got %v", err)
	}

	// Defaults backup with nil host backup covers mergeRawBackup(base, nil).
	repoDefOnly := t.TempDir()
	writeRepoFile(t, repoDefOnly, "gofig.yaml", `version: 1
defaults:
  backup:
    dest: /mnt/nas/{{.Host}}
hosts:
  h1: {}
`)
	spec, err := config.LoadBackup(repoDefOnly, filepath.Join(repoDefOnly, "no-id"), config.WithHostname(func() (string, error) {
		return "h1", nil
	}))
	if err != nil || spec.Dest != "/mnt/nas/h1" {
		t.Fatalf("defaults-only backup: spec=%+v err=%v", spec, err)
	}

	// Role/host layer parse & template error cases.
	badCases := []struct {
		name string
		yaml string
		want string
	}{
		{
			name: "role template error",
			yaml: "version: 1\nroles: {}\nhosts:\n  h1:\n    backup:\n      dest: \"{{.Vars.missing}}\"\n",
			want: "render",
		},
		{
			name: "invalid keep_days",
			yaml: "version: 1\nhosts:\n  h1:\n    backup:\n      dest: /d\n      keep_days: abc\n",
			want: "keep_days",
		},
		{
			name: "invalid retry_attempts",
			yaml: "version: 1\nhosts:\n  h1:\n    backup:\n      dest: /d\n      retry_attempts: nope\n",
			want: "retry_attempts",
		},
		{
			name: "invalid mount_retries",
			yaml: "version: 1\nhosts:\n  h1:\n    backup:\n      dest: /d\n      mount_retries: nope\n",
			want: "mount_retries",
		},
		{
			name: "invalid sqlite_timeout",
			yaml: "version: 1\nhosts:\n  h1:\n    backup:\n      dest: /d\n      sqlite_timeout: bad\n",
			want: "sqlite_timeout",
		},
		{
			name: "invalid retry_delay",
			yaml: "version: 1\nhosts:\n  h1:\n    backup:\n      dest: /d\n      retry_delay: bad\n",
			want: "retry_delay",
		},
		{
			name: "invalid mount_retry_delay",
			yaml: "version: 1\nhosts:\n  h1:\n    backup:\n      dest: /d\n      mount_retry_delay: bad\n",
			want: "mount_retry_delay",
		},
		{
			name: "invalid when expression",
			yaml: "version: 1\nhosts:\n  h1:\n    backup:\n      dest: /d\n      targets:\n        - name: a\n          when: bogus:x\n          archive: a.tar.gz\n          dir: /x\n",
			want: "invalid when",
		},
		{
			name: "target template error",
			yaml: "version: 1\nhosts:\n  h1:\n    backup:\n      dest: /d\n      targets:\n        - name: a\n          archive: \"{{.Vars.nope}}\"\n          dir: /x\n",
			want: "render",
		},
		{
			name: "validation error (missing dest)",
			yaml: "version: 1\nhosts:\n  h1:\n    backup:\n      keep_days: 7\n",
			want: "dest is required",
		},
	}

	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			d := t.TempDir()
			writeRepoFile(t, d, "gofig.yaml", tc.yaml)
			_, err := config.LoadBackup(d, filepath.Join(d, "no-id"), config.WithHostname(func() (string, error) {
				return "h1", nil
			}))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want substring %q", err, tc.want)
			}
		})
	}

	// Error inside a role's backup block propagates.
	repoRoleErr := t.TempDir()
	writeRepoFile(t, repoRoleErr, "gofig.yaml", "version: 1\nhosts:\n  h1:\n    roles: [bad]\n")
	writeRepoFile(t, repoRoleErr, "roles/bad/role.yaml", "backup:\n  keep_days: notanint\n")
	if _, err := config.LoadBackup(repoRoleErr, filepath.Join(repoRoleErr, "no-id"), config.WithHostname(func() (string, error) {
		return "h1", nil
	})); err == nil || !strings.Contains(err.Error(), "role bad") {
		t.Fatalf("expected role error, got %v", err)
	}

	// Invalid target max_delay duration errors.
	repoMaxDelayErr := t.TempDir()
	writeRepoFile(t, repoMaxDelayErr, "gofig.yaml", "version: 1\ndefaults:\n  backup:\n    dest: /mnt/nas\n    targets:\n      - name: t1\n        archive: t1.tar.gz\n        dir: /srv/t1\n        schedule: \"15 11 * * *\"\n        max_delay: notaduration\n")
	if _, err := config.LoadBackup(repoMaxDelayErr, filepath.Join(repoMaxDelayErr, "no-id"), config.WithHostname(func() (string, error) {
		return "h1", nil
	})); err == nil || !strings.Contains(err.Error(), "max_delay") {
		t.Fatalf("expected max_delay error, got %v", err)
	}
}
