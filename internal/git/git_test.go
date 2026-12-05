package git_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dowhaus/gofig/internal/git"
)

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=gofig",
		"GIT_AUTHOR_EMAIL=gofig@example.com",
		"GIT_COMMITTER_NAME=gofig",
		"GIT_COMMITTER_EMAIL=gofig@example.com",
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %s: %v: %s", strings.Join(args, " "), err, out)
	}
}

func initRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	runGit(t, dir, "init")
	if err := os.WriteFile(filepath.Join(dir, "gofig.yaml"), []byte("version: 1\n"), 0644); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "add", "gofig.yaml")
	runGit(t, dir, "commit", "-m", "initial")
	return dir
}

func TestCloneAndHead(t *testing.T) {
	src := initRepo(t)
	dir := filepath.Join(t.TempDir(), "clone")
	if err := git.Clone(context.Background(), src, dir, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "gofig.yaml")); err != nil {
		t.Fatal(err)
	}
	if _, err := git.Head(context.Background(), dir, ""); err != nil {
		t.Fatal(err)
	}
}

func TestCloneWithDeployKey(t *testing.T) {
	key := filepath.Join(t.TempDir(), "deploy_key")
	if err := os.WriteFile(key, []byte("key"), 0600); err != nil {
		t.Fatal(err)
	}
	src := initRepo(t)
	dir := filepath.Join(t.TempDir(), "clone")
	if err := git.Clone(context.Background(), src, dir, key); err != nil {
		t.Fatal(err)
	}
}

func TestCloneRefusesNonEmptyDirectory(t *testing.T) {
	src := initRepo(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "keep"), []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := git.Clone(context.Background(), src, dir, ""); err == nil {
		t.Fatal("expected a non-empty directory error")
	}
}

func TestCloneFailurePropagates(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "clone")
	if err := git.Clone(context.Background(), filepath.Join(t.TempDir(), "missing"), dir, ""); err == nil {
		t.Fatal("expected a clone failure")
	}
}

func TestCloneReportsDirectoryReadError(t *testing.T) {
	parent := t.TempDir()
	dir := filepath.Join(parent, "not-a-dir")
	if err := os.WriteFile(dir, []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := git.Clone(context.Background(), "unused", dir, ""); err == nil {
		t.Fatal("expected an error")
	}
}

func TestVersion(t *testing.T) {
	got, err := git.Version(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(got, "git version ") {
		t.Fatalf("unexpected version %q", got)
	}
}

func cloneRepo(t *testing.T, src string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "clone")
	if err := git.Clone(context.Background(), src, dir, ""); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestFetchHeadUpstreamDirtyResetClean(t *testing.T) {
	src := initRepo(t)
	dir := cloneRepo(t, src)
	ctx := context.Background()

	if err := git.Fetch(ctx, dir, ""); err != nil {
		t.Fatal(err)
	}
	head, err := git.Head(ctx, dir, "")
	if err != nil {
		t.Fatal(err)
	}
	upstream, err := git.Upstream(ctx, dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if head == "" || upstream != head {
		t.Fatalf("head=%q upstream=%q", head, upstream)
	}
	dirty, err := git.Dirty(ctx, dir, "")
	if err != nil || dirty {
		t.Fatalf("dirty=%v, %v", dirty, err)
	}

	if err := os.WriteFile(filepath.Join(src, "gofig.yaml"), []byte("version: 2\n"), 0644); err != nil {
		t.Fatal(err)
	}
	runGit(t, src, "add", "gofig.yaml")
	runGit(t, src, "commit", "-m", "update")
	if err := git.Fetch(ctx, dir, ""); err != nil {
		t.Fatal(err)
	}
	upstream, err = git.Upstream(ctx, dir, "")
	if err != nil {
		t.Fatal(err)
	}
	if upstream == head {
		t.Fatal("upstream did not move")
	}
	diff, err := git.Diff(ctx, dir, "", upstream)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(diff, "-version: 1") || !strings.Contains(diff, "+version: 2") {
		t.Fatalf("unexpected upstream diff:\n%s", diff)
	}
	extracted := t.TempDir()
	if err := git.Extract(ctx, dir, "", upstream, extracted); err != nil {
		t.Fatal(err)
	}
	extractedRaw, err := os.ReadFile(filepath.Join(extracted, "gofig.yaml"))
	if err != nil || string(extractedRaw) != "version: 2\n" {
		t.Fatalf("extracted content = %q, %v", extractedRaw, err)
	}
	if err := git.ResetHard(ctx, dir, "", upstream); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "gofig.yaml"))
	if err != nil || string(got) != "version: 2\n" {
		t.Fatalf("reset content = %q, %v", got, err)
	}

	if err := os.WriteFile(filepath.Join(dir, "gofig.yaml"), []byte("local\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if dirty, err := git.Dirty(ctx, dir, ""); err != nil || !dirty {
		t.Fatalf("dirty=%v, %v", dirty, err)
	}
	if err := git.ResetHard(ctx, dir, "", "HEAD"); err != nil {
		t.Fatal(err)
	}

	stray := filepath.Join(dir, "stray")
	if err := os.WriteFile(stray, []byte("junk"), 0644); err != nil {
		t.Fatal(err)
	}
	if dirty, err := git.Dirty(ctx, dir, ""); err != nil || !dirty {
		t.Fatalf("dirty=%v, %v", dirty, err)
	}
	if err := git.Clean(ctx, dir, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stray); !os.IsNotExist(err) {
		t.Fatal("clean left an untracked file")
	}
	if dirty, err := git.Dirty(ctx, dir, ""); err != nil || dirty {
		t.Fatalf("dirty=%v, %v", dirty, err)
	}
}

func TestFetchFailure(t *testing.T) {
	if err := git.Fetch(context.Background(), filepath.Join(t.TempDir(), "missing"), ""); err == nil {
		t.Fatal("expected a fetch failure")
	}
}

func TestHeadFailure(t *testing.T) {
	if _, err := git.Head(context.Background(), filepath.Join(t.TempDir(), "missing"), ""); err == nil {
		t.Fatal("expected a head failure")
	}
}

func TestUpstreamFailure(t *testing.T) {
	if _, err := git.Upstream(context.Background(), initRepo(t), ""); err == nil {
		t.Fatal("expected an upstream failure")
	}
}

func TestDirtyFailure(t *testing.T) {
	if _, err := git.Dirty(context.Background(), filepath.Join(t.TempDir(), "missing"), ""); err == nil {
		t.Fatal("expected a status failure")
	}
}

func TestDiffFailure(t *testing.T) {
	if _, err := git.Diff(context.Background(), filepath.Join(t.TempDir(), "missing"), "", "HEAD"); err == nil {
		t.Fatal("expected a diff failure")
	}
}

func TestExtractFailure(t *testing.T) {
	dir := cloneRepo(t, initRepo(t))
	if err := git.Extract(context.Background(), dir, "", "no-such-ref", t.TempDir()); err == nil {
		t.Fatal("expected an archive failure")
	}
	if err := git.Extract(context.Background(), dir, "", "HEAD", filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("expected an extract destination failure")
	}
}

func TestResetHardFailure(t *testing.T) {
	dir := cloneRepo(t, initRepo(t))
	if err := git.ResetHard(context.Background(), dir, "", "no-such-ref"); err == nil {
		t.Fatal("expected a reset failure")
	}
}

func TestCleanFailure(t *testing.T) {
	if err := git.Clean(context.Background(), filepath.Join(t.TempDir(), "missing"), ""); err == nil {
		t.Fatal("expected a clean failure")
	}
}

func TestVersionFailure(t *testing.T) {
	t.Setenv("PATH", "")
	if _, err := git.Version(context.Background()); err == nil {
		t.Fatal("expected a missing git error")
	}
}

func TestCloneUnreadableDirectory(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root")
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0700) })
	if err := git.Clone(context.Background(), "unused", dir, ""); err == nil {
		t.Fatal("expected a read error")
	}
}
