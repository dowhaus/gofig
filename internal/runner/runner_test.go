package runner_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dowhaus/gofig/internal/bucket"
	"github.com/dowhaus/gofig/internal/runner"
)

type summary struct {
	lines    []string
	warnings []string
	counters map[string]int64
	fields   map[string]any
}

func newSummary() *summary {
	return &summary{counters: map[string]int64{}, fields: map[string]any{}}
}

func (s *summary) AddLine(line string)             { s.lines = append(s.lines, line) }
func (s *summary) AddLinef(f string, args ...any)  { s.AddLine(fmt.Sprintf(f, args...)) }
func (s *summary) AddWarning(line string)          { s.warnings = append(s.warnings, line) }
func (s *summary) SetCounter(name string, v int64) { s.counters[name] = v }
func (s *summary) SetField(name string, v any)     { s.fields[name] = v }

func (s *summary) text() string { return strings.Join(s.lines, "\n") }

func (s *summary) has(sub string) bool {
	return strings.Contains(s.text(), sub)
}

func TestRunDryRunDoesNotWrite(t *testing.T) {
	upstream, target := newUpstream(t, "after\n")
	repo := clone(t, upstream)
	identity := writeIdentity(t)
	s := newSummary()
	r, err := runner.New(repo, filepath.Join(t.TempDir(), "bucket"), "",
		runner.WithIdentityPath(identity),
		runner.WithSummary(s),
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Run(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if !s.has("drift config") || !s.has("dry run: 1 resource(s) would change") {
		t.Fatalf("unexpected summary:\n%s", s.text())
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatal("dry run wrote the target")
	}
}

func TestRunUpdateWritesAndBuckets(t *testing.T) {
	upstream, target := newUpstream(t, "after\n")
	repo := clone(t, upstream)
	if err := os.WriteFile(target, []byte("before\n"), 0644); err != nil {
		t.Fatal(err)
	}
	bucketRoot := filepath.Join(t.TempDir(), "bucket")
	s := newSummary()
	r, err := runner.New(repo, bucketRoot, "",
		runner.WithIdentityPath(writeIdentity(t)),
		runner.WithUpdate(true),
		runner.WithSummary(s),
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Run(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(target)
	if err != nil || string(got) != "after\n" {
		t.Fatalf("target = %q, %v", got, err)
	}
	if s.counters["changed"] != 1 {
		t.Fatalf("changed = %d", s.counters["changed"])
	}
	entries, err := r.History()
	if err != nil || len(entries) != 1 {
		t.Fatalf("history = %+v, %v", entries, err)
	}
	if entries[0].Path != target {
		t.Fatalf("bucket saved %q, want %q", entries[0].Path, target)
	}
}

func TestSyncUpdateResetsDirtyCheckout(t *testing.T) {
	upstream, target := newUpstream(t, "after\n")
	repo := clone(t, upstream)
	if err := os.WriteFile(filepath.Join(repo, "gofig.yaml"), []byte("not yaml"), 0644); err != nil {
		t.Fatal(err)
	}
	stray := filepath.Join(repo, "stray")
	if err := os.WriteFile(stray, []byte("junk"), 0644); err != nil {
		t.Fatal(err)
	}
	s := newSummary()
	r, err := runner.New(repo, filepath.Join(t.TempDir(), "bucket"), "",
		runner.WithIdentityPath(writeIdentity(t)),
		runner.WithUpdate(true),
		runner.WithSummary(s),
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Sync(context.Background(), runner.SyncOptions{}); err != nil {
		t.Fatal(err)
	}
	if !s.has("config reset to") {
		t.Fatalf("expected a reset line:\n%s", s.text())
	}
	if _, err := os.Stat(stray); !os.IsNotExist(err) {
		t.Fatal("untracked file survived the reset")
	}
	if err := r.Run(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatalf("target was not written: %v", err)
	}
}

func TestSyncDryRunReportsPendingConfigUpdateDiffAndPlan(t *testing.T) {
	upstream, target := newUpstream(t, "one\n")
	repo := clone(t, upstream)
	if err := os.WriteFile(target, []byte("one\n"), 0644); err != nil {
		t.Fatal(err)
	}
	commitSpec(t, upstream, target, "two\n")

	s := newSummary()
	r, err := runner.New(repo, filepath.Join(t.TempDir(), "bucket"), "",
		runner.WithIdentityPath(writeIdentity(t)),
		runner.WithSummary(s),
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Sync(context.Background(), runner.SyncOptions{Diff: true, Plan: true}); err != nil {
		t.Fatal(err)
	}
	if !s.has("config update available") || !s.has("-        content: \"one\\n\"") || !s.has("+        content: \"two\\n\"") {
		t.Fatalf("missing update notice or diff:\n%s", s.text())
	}
	if !s.has("drift config") || !s.has("upstream plan (") || !s.has("1 resource(s) would change") {
		t.Fatalf("missing upstream plan:\n%s", s.text())
	}
	got, err := os.ReadFile(target)
	if err != nil || string(got) != "one\n" {
		t.Fatalf("dry run modified target = %q, %v", got, err)
	}

	r, err = runner.New(repo, filepath.Join(t.TempDir(), "bucket"), "",
		runner.WithIdentityPath(writeIdentity(t)),
		runner.WithUpdate(true),
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Sync(context.Background(), runner.SyncOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := r.Run(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	got, err = os.ReadFile(target)
	if err != nil || string(got) != "two\n" {
		t.Fatalf("target = %q, %v", got, err)
	}
}

func TestRunUpdateWithNoDriftOffline(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(t.TempDir(), "target")
	spec := fmt.Sprintf(`version: 1
identity:
  host-1: host
hosts:
  host:
    roles: [test]
roles:
  test:
    - id: config
      file:
        path: %s
        content: "same\n"
        mode: "0644"
`, target)
	if err := os.WriteFile(filepath.Join(dir, "gofig.yaml"), []byte(spec), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("same\n"), 0644); err != nil {
		t.Fatal(err)
	}
	s := newSummary()
	r, err := runner.New(dir, filepath.Join(t.TempDir(), "bucket"), "",
		runner.WithIdentityPath(writeIdentity(t)),
		runner.WithUpdate(true),
		runner.WithSummary(s),
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Run(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	if !s.has("no changes needed") {
		t.Fatalf("unexpected summary:\n%s", s.text())
	}

	// Dry run with no drift also reports "no changes needed" without suggesting --update.
	sDry := newSummary()
	rDry, err := runner.New(dir, filepath.Join(t.TempDir(), "bucket"), "",
		runner.WithIdentityPath(writeIdentity(t)),
		runner.WithSummary(sDry),
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := rDry.Run(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if !sDry.has("no changes needed") || sDry.has("pass --update") {
		t.Fatalf("unexpected dry-run summary:\n%s", sDry.text())
	}
}

func TestRunWithoutSummary(t *testing.T) {
	upstream, target := newUpstream(t, "same\n")
	repo := clone(t, upstream)
	if err := os.WriteFile(target, []byte("same\n"), 0644); err != nil {
		t.Fatal(err)
	}
	r, err := runner.New(repo, filepath.Join(t.TempDir(), "bucket"), "",
		runner.WithIdentityPath(writeIdentity(t)),
		runner.WithUpdate(true),
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Run(context.Background(), true); err != nil {
		t.Fatal(err)
	}
}

func TestSyncDryRunWarnsAboutDirtyCheckout(t *testing.T) {
	upstream, _ := newUpstream(t, "after\n")
	repo := clone(t, upstream)
	spec := filepath.Join(repo, "gofig.yaml")
	raw, err := os.ReadFile(spec)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(spec, append(raw, []byte("# dirty\n")...), 0644); err != nil {
		t.Fatal(err)
	}
	s := newSummary()
	r, err := runner.New(repo, filepath.Join(t.TempDir(), "bucket"), "",
		runner.WithIdentityPath(writeIdentity(t)),
		runner.WithSummary(s),
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Sync(context.Background(), runner.SyncOptions{}); err != nil {
		t.Fatal(err)
	}
	if len(s.warnings) != 1 || !strings.Contains(s.warnings[0], "local modifications") {
		t.Fatalf("warnings = %v", s.warnings)
	}
}

func TestDryRunMaintenanceAndInit(t *testing.T) {
	upstream, target := newUpstream(t, "after\n")
	repo := clone(t, upstream)
	s := newSummary()
	r, err := runner.New(repo, filepath.Join(t.TempDir(), "bucket"), "",
		runner.WithIdentityPath(writeIdentity(t)),
		runner.WithSummary(s),
	)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := r.Init(ctx, "git@example.com:config.git"); err != nil {
		t.Fatal(err)
	}
	if err := r.Init(ctx, ""); err == nil {
		t.Fatal("expected an empty repo URL error")
	}
	if err := r.Restore("abcdef", target); err != nil {
		t.Fatal(err)
	}
	if removed, err := r.GC(time.Hour, 1); err != nil || removed != 0 {
		t.Fatalf("gc = %d, %v", removed, err)
	}
	if !s.has("would initialize") || !s.has("would restore") || !s.has("would prune") {
		t.Fatalf("unexpected summary:\n%s", s.text())
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatal("dry-run maintenance wrote the target")
	}
}

func TestInitWithUpdateInitializesRemoteAndCreatesIdentity(t *testing.T) {
	upstream, _ := newUpstream(t, "after\n")
	base := t.TempDir()
	repo := filepath.Join(base, "config")
	identity := filepath.Join(base, "identity")
	s := newSummary()
	r, err := runner.New(repo, filepath.Join(base, "bucket"), "",
		runner.WithIdentityPath(identity),
		runner.WithUpdate(true),
		runner.WithSummary(s),
		runner.WithLookPath(allBasePresent),
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Init(context.Background(), upstream); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(repo, ".git")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(repo, "gofig.yaml")); !os.IsNotExist(err) {
		t.Fatal("init should not clone/checkout before sync")
	}
	if _, err := os.Stat(identity); err != nil {
		t.Fatal(err)
	}
	if !s.has("then run: gofig sync -u") {
		t.Fatalf("unexpected summary:\n%s", s.text())
	}
}

func TestInitGeneratesKeyAndBootstrapsSyncAndRun(t *testing.T) {
	upstream, target := newUpstream(t, "hello\n")
	base := t.TempDir()
	gofigDir := filepath.Join(base, "etc", "gofig")
	repo := filepath.Join(gofigDir, "config")
	keyPath := filepath.Join(gofigDir, "deploy_key")
	bucketRoot := filepath.Join(base, "bucket")
	ctx := context.Background()

	// Dry-run init reports that it would generate the deploy key and init the remote.
	drySum := newSummary()
	r, err := runner.New(repo, bucketRoot, keyPath, runner.WithSummary(drySum))
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Init(ctx, "git@github.com:dowhaus/gofig-dowhaus.git"); err != nil {
		t.Fatal(err)
	}
	if !drySum.has("would generate deploy key") || !drySum.has("would initialize") {
		t.Fatalf("unexpected dry-run summary:\n%s", drySum.text())
	}

	// Update init creates /etc/gofig (0700), generates deploy_key + .pub, creates identity, and configures origin.
	initSum := newSummary()
	r, err = runner.New(repo, bucketRoot, keyPath,
		runner.WithUpdate(true),
		runner.WithSummary(initSum),
		runner.WithLookPath(allBasePresent),
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Init(ctx, upstream); err != nil {
		t.Fatal(err)
	}
	if !initSum.has("created deploy key") || !initSum.has("ssh-ed25519 ") ||
		!initSum.has("created age key") || !initSum.has("age public key: age1") ||
		!initSum.has("then run: gofig sync -u") {
		t.Fatalf("unexpected init summary:\n%s", initSum.text())
	}
	if _, err := os.Stat(keyPath); err != nil {
		t.Fatalf("deploy key not created: %v", err)
	}
	ageKeyPath := filepath.Join(gofigDir, "age.key")
	ageStat, err := os.Stat(ageKeyPath)
	if err != nil {
		t.Fatalf("age key not created: %v", err)
	}
	if ageStat.Mode().Perm() != 0600 {
		t.Fatalf("age key mode = %v, want 0600", ageStat.Mode().Perm())
	}

	// Re-running init (dry-run and update) is idempotent and reuses the existing key.
	reDrySum := newSummary()
	r, err = runner.New(repo, bucketRoot, keyPath, runner.WithSummary(reDrySum))
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Init(ctx, upstream); err != nil {
		t.Fatal(err)
	}
	if !reDrySum.has("would reuse deploy key") {
		t.Fatalf("unexpected reuse dry-run summary:\n%s", reDrySum.text())
	}

	reInitSum := newSummary()
	r, err = runner.New(repo, bucketRoot, keyPath,
		runner.WithUpdate(true),
		runner.WithSummary(reInitSum),
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Init(ctx, upstream); err != nil {
		t.Fatal(err)
	}
	if !reInitSum.has("using existing deploy key") || !reInitSum.has("ssh-ed25519 ") {
		t.Fatalf("unexpected reuse init summary:\n%s", reInitSum.text())
	}

	// Write a matching identity for upstream's gofig.yaml and verify sync --plan and sync -u work on the unborn repo.
	idPath := filepath.Join(gofigDir, "identity")
	if err := os.WriteFile(idPath, []byte("host-1\n"), 0600); err != nil {
		t.Fatal(err)
	}

	planSum := newSummary()
	r, err = runner.New(repo, bucketRoot, "", runner.WithIdentityPath(idPath), runner.WithSummary(planSum))
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Sync(ctx, runner.SyncOptions{Plan: true}); err != nil {
		t.Fatal(err)
	}
	if !planSum.has("drift config") || !planSum.has("(uninitialized)") {
		t.Fatalf("unexpected unborn plan summary:\n%s", planSum.text())
	}

	syncSum := newSummary()
	r, err = runner.New(repo, bucketRoot, "",
		runner.WithIdentityPath(idPath),
		runner.WithUpdate(true),
		runner.WithSummary(syncSum),
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Sync(ctx, runner.SyncOptions{}); err != nil {
		t.Fatal(err)
	}
	if !syncSum.has("config initialized at") {
		t.Fatalf("unexpected sync summary:\n%s", syncSum.text())
	}
	if err := r.Run(ctx, true); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(target)
	if err != nil || string(got) != "hello\n" {
		t.Fatalf("target = %q, %v", got, err)
	}
}

func TestRestoreAndGCWithUpdate(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	if err := os.WriteFile(target, []byte("before\n"), 0644); err != nil {
		t.Fatal(err)
	}
	bucketRoot := filepath.Join(dir, "bucket")
	b, err := bucket.New(bucketRoot)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Save(target, "run-1"); err != nil {
		t.Fatal(err)
	}
	entries, err := b.List()
	if err != nil || len(entries) != 1 {
		t.Fatalf("entries = %+v, %v", entries, err)
	}
	if err := os.WriteFile(target, []byte("after\n"), 0644); err != nil {
		t.Fatal(err)
	}

	s := newSummary()
	r, err := runner.New(filepath.Join(dir, "config"), bucketRoot, "",
		runner.WithUpdate(true),
		runner.WithSummary(s),
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Restore(entries[0].Hash, target); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(target)
	if err != nil || string(got) != "before\n" {
		t.Fatalf("restore = %q, %v", got, err)
	}
	removed, err := r.GC(time.Nanosecond, 0)
	if err != nil || removed != 1 {
		t.Fatalf("gc = %d, %v", removed, err)
	}
	if s.counters["removed"] != 1 || !s.has("pruned 1") {
		t.Fatalf("unexpected summary:\n%s", s.text())
	}
}

func TestNewValidatesRequiredPaths(t *testing.T) {
	if _, err := runner.New("", "/bucket", ""); err == nil {
		t.Fatal("expected config dir error")
	}
	if _, err := runner.New("/config", "", ""); err == nil {
		t.Fatal("expected bucket root error")
	}
}

func TestNewIgnoresNilOption(t *testing.T) {
	r, err := runner.New("/config", "/bucket", "", nil)
	if err != nil || r == nil {
		t.Fatalf("New = %v, %v", r, err)
	}
}

func TestHistoryListsEntries(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	if err := os.WriteFile(target, []byte("body"), 0644); err != nil {
		t.Fatal(err)
	}
	bucketRoot := filepath.Join(dir, "bucket")
	b, err := bucket.New(bucketRoot)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Save(target, "run-1"); err != nil {
		t.Fatal(err)
	}
	r, err := runner.New(filepath.Join(dir, "config"), bucketRoot, "")
	if err != nil {
		t.Fatal(err)
	}
	entries, err := r.History()
	if err != nil || len(entries) != 1 {
		t.Fatalf("entries = %+v, %v", entries, err)
	}
}

func newUpstream(t *testing.T, content string) (upstream, target string) {
	t.Helper()
	upstream = t.TempDir()
	target = filepath.Join(t.TempDir(), "target")
	runGit(t, upstream, "init", "-b", "main")
	commitSpec(t, upstream, target, content)
	return upstream, target
}

func commitSpec(t *testing.T, repo, target, content string) {
	t.Helper()
	spec := fmt.Sprintf(`version: 1
identity:
  host-1: host
hosts:
  host:
    roles: [test]
roles:
  test:
    - id: config
      file:
        path: %s
        content: %q
        mode: "0644"
`, target, content)
	if err := os.WriteFile(filepath.Join(repo, "gofig.yaml"), []byte(spec), 0644); err != nil {
		t.Fatal(err)
	}
	runGit(t, repo, "add", "gofig.yaml")
	runGit(t, repo, "commit", "-m", "spec")
}

func clone(t *testing.T, upstream string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "config")
	runGit(t, "", "clone", upstream, dir)
	return dir
}

func writeIdentity(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "identity")
	if err := os.WriteFile(path, []byte("host-1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	if dir != "" {
		cmd.Dir = dir
	}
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

func allBasePresent(string) (string, error) {
	return "/usr/bin/ok", nil
}

func TestInitBasePackages(t *testing.T) {
	upstream, _ := newUpstream(t, "after\n")
	base := t.TempDir()
	missingBin := func(avail ...string) func(string) (string, error) {
		return func(name string) (string, error) {
			if slices.Contains(avail, name) {
				return "/usr/bin/" + name, nil
			}
			return "", errors.New("not found")
		}
	}

	// 1. Dry-run with apt-get reports would install.
	s := newSummary()
	r, err := runner.New(filepath.Join(base, "cfg1"), filepath.Join(base, "b1"), "",
		runner.WithSummary(s),
		runner.WithLookPath(missingBin("apt-get")),
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Init(context.Background(), upstream); err != nil {
		t.Fatal(err)
	}
	if !s.has("would install base packages via apt-get") {
		t.Fatalf("expected dry-run base package line, got:\n%s", s.text())
	}

	// 2. Dry-run with no supported package manager warns without failing.
	s = newSummary()
	r, err = runner.New(filepath.Join(base, "cfg2"), filepath.Join(base, "b2"), "",
		runner.WithSummary(s),
		runner.WithLookPath(missingBin()),
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Init(context.Background(), upstream); err != nil {
		t.Fatal(err)
	}
	if !s.has("missing base commands") {
		t.Fatalf("expected missing base commands line, got:\n%s", s.text())
	}

	// 3. Update mode with no supported package manager fails.
	r, err = runner.New(filepath.Join(base, "cfg3"), filepath.Join(base, "b3"), "",
		runner.WithUpdate(true),
		runner.WithLookPath(missingBin()),
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Init(context.Background(), upstream); err == nil {
		t.Fatal("expected error when no package manager is available")
	}

	// 4. Update mode runs apt-get update + install.
	var calls []string
	s = newSummary()
	r, err = runner.New(filepath.Join(base, "cfg4"), filepath.Join(base, "b4"), "",
		runner.WithUpdate(true),
		runner.WithSummary(s),
		runner.WithLookPath(missingBin("apt-get")),
		runner.WithCommandRunner(func(_ context.Context, name string, args ...string) error {
			calls = append(calls, name+" "+strings.Join(args, " "))
			return nil
		}),
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Init(context.Background(), upstream); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 || calls[0] != "apt-get update" || !strings.HasPrefix(calls[1], "apt-get install -y ") {
		t.Fatalf("unexpected apt-get calls: %v", calls)
	}
	if !s.has("installed base packages via apt-get") {
		t.Fatalf("expected installed line, got:\n%s", s.text())
	}

	// 5. Update mode propagates update error and install error.
	r, err = runner.New(filepath.Join(base, "cfg5"), filepath.Join(base, "b5"), "",
		runner.WithUpdate(true),
		runner.WithLookPath(missingBin("apt-get")),
		runner.WithCommandRunner(func(context.Context, string, ...string) error {
			return errors.New("apt update failed")
		}),
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Init(context.Background(), upstream); err == nil {
		t.Fatal("expected update error")
	}

	r, err = runner.New(filepath.Join(base, "cfg6"), filepath.Join(base, "b6"), "",
		runner.WithUpdate(true),
		runner.WithLookPath(missingBin("apk")),
		runner.WithCommandRunner(func(context.Context, string, ...string) error {
			return errors.New("apk failed")
		}),
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Init(context.Background(), upstream); err == nil {
		t.Fatal("expected install error")
	}

	// 6. Default command runner executes detected package manager on PATH.
	binDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(binDir, "apk"), []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir)
	r, err = runner.New(filepath.Join(base, "cfg7"), filepath.Join(base, "b7"), "",
		runner.WithUpdate(true),
		runner.WithGit(&fakeGit{}),
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Init(context.Background(), upstream); err != nil {
		t.Fatalf("expected default command runner to succeed: %v", err)
	}

	// 7. synopkg installs Git and adds Synology's Git bin dir to PATH (empty and non-empty PATH).
	for i, startPath := range []string{"", "/usr/bin"} {
		t.Setenv("PATH", startPath)
		var synoCalls []string
		s = newSummary()
		r, err = runner.New(filepath.Join(base, fmt.Sprintf("cfg8_%d", i)), filepath.Join(base, fmt.Sprintf("b8_%d", i)), "",
			runner.WithUpdate(true),
			runner.WithSummary(s),
			runner.WithGit(&fakeGit{}),
			runner.WithLookPath(missingBin("synopkg")),
			runner.WithCommandRunner(func(_ context.Context, name string, args ...string) error {
				synoCalls = append(synoCalls, name+" "+strings.Join(args, " "))
				return nil
			}),
		)
		if err != nil {
			t.Fatal(err)
		}
		if err := r.Init(context.Background(), upstream); err != nil {
			t.Fatalf("expected synopkg init to succeed: %v", err)
		}
		if len(synoCalls) != 1 || synoCalls[0] != "synopkg install_from_server Git" {
			t.Fatalf("unexpected synopkg calls: %v", synoCalls)
		}
		if !strings.HasPrefix(os.Getenv("PATH"), "/var/packages/Git/target/bin") {
			t.Fatalf("expected synology git bin prepended to PATH, got %q", os.Getenv("PATH"))
		}
	}

	// 8. Setenv failure during synopkg PATH prepend is logged without aborting bootstrap.
	s = newSummary()
	r, err = runner.New(filepath.Join(base, "cfg8_setenv"), filepath.Join(base, "b8_setenv"), "",
		runner.WithUpdate(true),
		runner.WithSummary(s),
		runner.WithGit(&fakeGit{}),
		runner.WithLookPath(missingBin("synopkg")),
		runner.WithCommandRunner(func(_ context.Context, _ string, _ ...string) error { return nil }),
		runner.WithSetenv(func(string, string) error { return errors.New("setenv failed") }),
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Init(context.Background(), upstream); err != nil {
		t.Fatalf("expected synopkg init with failing setenv to succeed: %v", err)
	}
}
