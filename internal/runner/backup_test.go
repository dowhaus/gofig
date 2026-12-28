package runner_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/dowhaus/gofig/internal/backup"
	"github.com/dowhaus/gofig/internal/runner"
)

type fakeBackupRunner struct {
	gotSpec   backup.Spec
	gotFilter string
	err       error
}

func (f *fakeBackupRunner) Run(_ context.Context, spec backup.Spec, filterTarget string) (backup.Result, error) {
	f.gotSpec = spec
	f.gotFilter = filterTarget
	return backup.Result{}, f.err
}

func TestRunnerBackupStandaloneAndRepo(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	bucketRoot := filepath.Join(root, "bucket")
	srcDir := filepath.Join(root, "src")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// 1. Standalone --backup-config with default backup.New (dry run).
	cfgPath := filepath.Join(root, "backup.yaml")
	cfgYAML := "dest: " + filepath.Join(root, "dest") + "\ntargets:\n  - name: app\n    archive: app.tar.gz\n    dir: " + srcDir + "\n"
	if err := os.WriteFile(cfgPath, []byte(cfgYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := runner.New(filepath.Join(root, "unused-repo"), bucketRoot, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Backup(context.Background(), runner.BackupOptions{BackupConfig: cfgPath}); err != nil {
		t.Fatalf("Backup standalone: %v", err)
	}

	// 2. Missing standalone file errors.
	if err := r.Backup(context.Background(), runner.BackupOptions{BackupConfig: filepath.Join(root, "missing.yaml")}); err == nil {
		t.Fatal("expected error for missing backup config")
	}

	// 3. Missing config repo errors when BackupConfig is empty.
	if err := r.Backup(context.Background(), runner.BackupOptions{}); err == nil {
		t.Fatal("expected error for missing config repo")
	}

	// 4. Config repo mode with WithBackupRunner override.
	repoDir := filepath.Join(root, "repo")
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	repoYAML := "version: 1\ndefaults:\n  backup:\n    dest: " + filepath.Join(root, "dest") + "\n    targets:\n      - name: app\n        archive: app.tar.gz\n        dir: " + srcDir + "\n"
	if err := os.WriteFile(filepath.Join(repoDir, "gofig.yaml"), []byte(repoYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	fb := &fakeBackupRunner{}
	r2, err := runner.New(repoDir, bucketRoot, "", runner.WithBackupRunner(fb))
	if err != nil {
		t.Fatal(err)
	}
	if err := r2.Backup(context.Background(), runner.BackupOptions{Target: "app"}); err != nil {
		t.Fatalf("Backup from repo: %v", err)
	}
	if fb.gotFilter != "app" || len(fb.gotSpec.Targets) != 1 {
		t.Fatalf("unexpected delegated call: filter=%q spec=%+v", fb.gotFilter, fb.gotSpec)
	}
}
