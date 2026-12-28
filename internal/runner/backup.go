package runner

import (
	"context"
	"fmt"
	"os"

	"github.com/dowhaus/gofig/internal/backup"
	"github.com/dowhaus/gofig/internal/config"
)

// BackupOptions controls a Backup execution.
type BackupOptions struct {
	BackupConfig string
	Target       string
}

// BackupRunner executes a resolved backup.Spec.
type BackupRunner interface {
	Run(ctx context.Context, spec backup.Spec, filterTarget string) (backup.Result, error)
}

// WithBackupRunner overrides the backup runner used by Backup.
func WithBackupRunner(b BackupRunner) Option {
	return func(r *Runner) {
		if b != nil {
			r.backupRunner = b
		}
	}
}

// Backup loads backup configuration (from opts.BackupConfig if set, otherwise
// from the local config repo) and runs or dry-runs configured backup targets.
func (r *Runner) Backup(ctx context.Context, opts BackupOptions) error {
	var (
		spec backup.Spec
		err  error
	)
	if opts.BackupConfig != "" {
		spec, err = backup.LoadFile(opts.BackupConfig)
	} else {
		if _, statErr := os.Stat(r.configDir); statErr != nil {
			return fmt.Errorf("config repo %s is unavailable; run `gofig init -u -r <repo>`: %w", r.configDir, statErr)
		}
		spec, err = config.LoadBackup(r.configDir, r.identityPath)
	}
	if err != nil {
		return err
	}

	br := r.backupRunner
	if br == nil {
		br = backup.New(
			backup.WithUpdate(r.update),
			backup.WithSummary(r.summary),
		)
	}
	_, err = br.Run(ctx, spec, opts.Target)
	return err
}
