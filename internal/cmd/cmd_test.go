package cmd_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dowhaus/apprun"
	"github.com/dowhaus/gofig/internal/bucket"
	"github.com/dowhaus/gofig/internal/cmd"
)

func runCLI(t *testing.T, args ...string) error {
	t.Helper()
	var out, errOut bytes.Buffer
	cli := apprun.NewCLI(cmd.RootCmd, "gofig", "test",
		apprun.WithArgs(args...),
		apprun.WithIO(strings.NewReader(""), &out, &errOut),
	)
	return cli.RunErr()
}

func TestBarePrintsHelp(t *testing.T) {
	var out bytes.Buffer
	cli := apprun.NewCLI(cmd.RootCmd, "gofig", "test",
		apprun.WithArgs("help"),
		apprun.WithIO(strings.NewReader(""), &out, &out),
	)
	if err := cli.RunErr(); err != nil {
		t.Fatalf("help: %v", err)
	}
	if !strings.Contains(out.String(), "Usage:") {
		t.Fatalf("unexpected help:\n%s", out.String())
	}
}

func TestRunMissingConfigDir(t *testing.T) {
	if err := runCLI(t, "run", "--config-dir", ""); err == nil {
		t.Fatal("expected a runner error for an empty config dir")
	}
}

func TestRunMissingConfigRepo(t *testing.T) {
	if err := runCLI(t, "run",
		"--config-dir", filepath.Join(t.TempDir(), "missing"),
		"--bucket", filepath.Join(t.TempDir(), "bucket"),
	); err == nil {
		t.Fatal("expected a run error for a missing config repo")
	}
}

func TestSyncMissingConfigDir(t *testing.T) {
	if err := runCLI(t, "sync", "--config-dir", ""); err == nil {
		t.Fatal("expected a runner error for an empty config dir")
	}
}

func TestSyncMissingConfigRepo(t *testing.T) {
	if err := runCLI(t, "sync", "--diff", "--plan",
		"--config-dir", filepath.Join(t.TempDir(), "missing"),
		"--bucket", filepath.Join(t.TempDir(), "bucket"),
	); err == nil {
		t.Fatal("expected a sync error for a missing config repo")
	}
}

func TestInitDryRun(t *testing.T) {
	if err := runCLI(t, "init", "-r", "git@example.com:acme/gofig-config.git",
		"--config-dir", filepath.Join(t.TempDir(), "config"),
		"--bucket", filepath.Join(t.TempDir(), "bucket"),
		"--key", filepath.Join(t.TempDir(), "deploy_key"),
	); err != nil {
		t.Fatalf("init: %v", err)
	}
}

func TestInitMissingConfigDirError(t *testing.T) {
	if err := runCLI(t, "init", "-r", "git@example.com:acme/gofig-config.git", "--config-dir", ""); err == nil {
		t.Fatal("expected a runner error for an empty config dir")
	}
}

func TestHistoryEmptyBucket(t *testing.T) {
	if err := runCLI(t, "history", "--bucket", filepath.Join(t.TempDir(), "bucket")); err != nil {
		t.Fatalf("history: %v", err)
	}
}

func TestHistoryListsEntry(t *testing.T) {
	root := t.TempDir()
	bucketRoot := filepath.Join(root, "bucket")
	b, err := bucket.New(bucketRoot)
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, "conf")
	if err := os.WriteFile(target, []byte("body"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := b.Save(target, "run-1"); err != nil {
		t.Fatal(err)
	}
	if err := runCLI(t, "history", "--bucket", bucketRoot); err != nil {
		t.Fatalf("history: %v", err)
	}
}

func TestHistoryBucketError(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := runCLI(t, "history", "--bucket", filepath.Join(file, "bucket")); err == nil {
		t.Fatal("expected a history error")
	}
}

func TestRevertDryRun(t *testing.T) {
	if err := runCLI(t, "revert", "--hash", "abcdef", "--target", "/tmp/target",
		"--bucket", filepath.Join(t.TempDir(), "bucket")); err != nil {
		t.Fatalf("revert: %v", err)
	}
}

func TestRevertMissingConfigDirError(t *testing.T) {
	if err := runCLI(t, "revert", "--hash", "abcdef", "--target", "/tmp/target", "--config-dir", ""); err == nil {
		t.Fatal("expected a runner error for an empty config dir")
	}
}

func TestGCReadOnly(t *testing.T) {
	if err := runCLI(t, "gc", "--bucket", filepath.Join(t.TempDir(), "bucket")); err != nil {
		t.Fatalf("gc: %v", err)
	}
}

func TestGCMissingBucketError(t *testing.T) {
	if err := runCLI(t, "gc", "--bucket", ""); err == nil {
		t.Fatal("expected a runner error for an empty bucket root")
	}
}

func TestHistoryMissingConfigDirError(t *testing.T) {
	if err := runCLI(t, "history", "--config-dir", ""); err == nil {
		t.Fatal("expected a runner error for an empty config dir")
	}
}

func TestGCUpdateError(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := runCLI(t, "gc", "-u", "--bucket", filepath.Join(file, "bucket")); err == nil {
		t.Fatal("expected a gc error")
	}
}

func TestDoctorRun(t *testing.T) {
	if err := runCLI(t, "doctor",
		"--config-dir", t.TempDir(),
		"--key", filepath.Join(t.TempDir(), "key"),
	); err != nil {
		t.Fatalf("doctor: %v", err)
	}
}

func TestSelfUpdateMissingConfigDirError(t *testing.T) {
	if err := runCLI(t, "self-update", "--config-dir", ""); err == nil {
		t.Fatal("expected a runner error for an empty config dir")
	}
}

func TestSelfUpdateCommandDispatch(t *testing.T) {
	_ = runCLI(t, "self-update",
		"--config-dir", t.TempDir(),
		"--bucket", filepath.Join(t.TempDir(), "bucket"),
	)
}

func TestRunWithSyncMissingRepo(t *testing.T) {
	if err := runCLI(t, "run", "--sync",
		"--config-dir", filepath.Join(t.TempDir(), "missing"),
		"--bucket", filepath.Join(t.TempDir(), "bucket"),
	); err == nil {
		t.Fatal("expected sync error for missing config repo")
	}
}

func TestBackupMissingConfigDirError(t *testing.T) {
	if err := runCLI(t, "backup", "--config-dir", ""); err == nil {
		t.Fatal("expected a runner error for an empty config dir")
	}
}

func TestBackupStandaloneDryRun(t *testing.T) {
	root := t.TempDir()
	srcDir := filepath.Join(root, "src")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(root, "backup.yaml")
	body := "dest: " + filepath.Join(root, "dest") + "\ntargets:\n  - name: app\n    archive: app.tar.gz\n    dir: " + srcDir + "\n"
	if err := os.WriteFile(cfgPath, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := runCLI(t, "backup",
		"--backup-config", cfgPath,
		"--target", "app",
		"--bucket", filepath.Join(root, "bucket"),
	); err != nil {
		t.Fatalf("backup dry run: %v", err)
	}
}
