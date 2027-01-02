package runner_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dowhaus/gofig/internal/runner"
	"github.com/dowhaus/gofig/internal/upgrade"
)

type fakeUpdater struct {
	checkRes        upgrade.Result
	checkErr        error
	applyRes        upgrade.Result
	applyErr        error
	applyVersionRes upgrade.Result
	applyVersionErr error
	gotTargetVer    string
}

func (f *fakeUpdater) Check(context.Context, string) (upgrade.Result, error) {
	return f.checkRes, f.checkErr
}

func (f *fakeUpdater) Apply(context.Context, string) (upgrade.Result, error) {
	return f.applyRes, f.applyErr
}

func (f *fakeUpdater) ApplyVersion(_ context.Context, _, targetVersion string) (upgrade.Result, error) {
	f.gotTargetVer = targetVersion
	return f.applyVersionRes, f.applyVersionErr
}

type fakeGit struct {
	fetchErr         error
	headErr          error
	upstreamErr      error
	dirtyErr         error
	diffErr          error
	extractErr       error
	resetErr         error
	cleanErr         error
	initRemoteErr    error
	remoteDefaultErr error
	checkoutTrackErr error
	generateKeyErr   error
	head             string
	upstream         string
	defaultBranch    string
	defaultHash      string
	pubKey           string
	dirty            bool
	diff             string
	resetRef         string
	initialized      bool
}

func (f *fakeGit) Fetch(context.Context, string, string) error { return f.fetchErr }
func (f *fakeGit) Head(context.Context, string, string) (string, error) {
	return f.head, f.headErr
}
func (f *fakeGit) Upstream(context.Context, string, string) (string, error) {
	return f.upstream, f.upstreamErr
}
func (f *fakeGit) Dirty(context.Context, string, string) (bool, error) {
	return f.dirty, f.dirtyErr
}
func (f *fakeGit) Diff(context.Context, string, string, string) (string, error) {
	return f.diff, f.diffErr
}
func (f *fakeGit) Extract(context.Context, string, string, string, string) error {
	return f.extractErr
}
func (f *fakeGit) ResetHard(_ context.Context, _, _, ref string) error {
	f.resetRef = ref
	return f.resetErr
}
func (f *fakeGit) Clean(context.Context, string, string) error { return f.cleanErr }
func (f *fakeGit) InitRemote(context.Context, string, string) error {
	f.initialized = true
	return f.initRemoteErr
}
func (f *fakeGit) RemoteDefault(context.Context, string, string) (string, string, error) {
	if f.remoteDefaultErr != nil {
		return "", "", f.remoteDefaultErr
	}
	return f.defaultBranch, f.defaultHash, nil
}
func (f *fakeGit) CheckoutTrack(context.Context, string, string, string) error {
	return f.checkoutTrackErr
}
func (f *fakeGit) GenerateKey(context.Context, string, string) (string, error) {
	return f.pubKey, f.generateKeyErr
}

func syncRunner(t *testing.T, g runner.Git, opts ...runner.Option) *runner.Runner {
	t.Helper()
	opts = append([]runner.Option{runner.WithGit(g)}, opts...)
	r, err := runner.New(t.TempDir(), filepath.Join(t.TempDir(), "bucket"), "", opts...)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestSyncMissingConfigRepo(t *testing.T) {
	r, err := runner.New(filepath.Join(t.TempDir(), "missing"), filepath.Join(t.TempDir(), "bucket"), "")
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Sync(context.Background(), runner.SyncOptions{}); err == nil {
		t.Fatal("expected an unavailable config error")
	}
}

func TestSyncFetchError(t *testing.T) {
	r := syncRunner(t, &fakeGit{fetchErr: errors.New("fetch")})
	if err := r.Sync(context.Background(), runner.SyncOptions{}); err == nil {
		t.Fatal("expected a fetch error")
	}
}

func TestSyncHeadError(t *testing.T) {
	r := syncRunner(t, &fakeGit{headErr: errors.New("head"), remoteDefaultErr: errors.New("no remote")})
	if err := r.Sync(context.Background(), runner.SyncOptions{}); err == nil {
		t.Fatal("expected a head error")
	}
}

func TestSyncUnbornErrors(t *testing.T) {
	r := syncRunner(t, &fakeGit{
		headErr:       errors.New("unborn"),
		defaultBranch: "main",
		defaultHash:   "aaaaaaaaaaaa",
		extractErr:    errors.New("extract"),
	})
	if err := r.Sync(context.Background(), runner.SyncOptions{Plan: true}); err == nil {
		t.Fatal("expected unborn plan error")
	}

	r = syncRunner(t, &fakeGit{
		headErr:          errors.New("unborn"),
		defaultBranch:    "main",
		defaultHash:      "aaaaaaaaaaaa",
		checkoutTrackErr: errors.New("checkout"),
	}, runner.WithUpdate(true))
	if err := r.Sync(context.Background(), runner.SyncOptions{}); err == nil {
		t.Fatal("expected unborn checkout error")
	}
}

func TestSyncUpstreamError(t *testing.T) {
	r := syncRunner(t, &fakeGit{upstreamErr: errors.New("upstream")})
	if err := r.Sync(context.Background(), runner.SyncOptions{}); err == nil {
		t.Fatal("expected an upstream error")
	}
}

func TestSyncDirtyError(t *testing.T) {
	r := syncRunner(t, &fakeGit{dirtyErr: errors.New("dirty")})
	if err := r.Sync(context.Background(), runner.SyncOptions{}); err == nil {
		t.Fatal("expected a dirty error")
	}
}

func TestSyncDiffError(t *testing.T) {
	r := syncRunner(t, &fakeGit{head: "aaa", upstream: "bbb", diffErr: errors.New("diff")})
	if err := r.Sync(context.Background(), runner.SyncOptions{Diff: true}); err == nil {
		t.Fatal("expected a diff error")
	}
}

func TestSyncPlanTempDirError(t *testing.T) {
	t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "missing"))
	r := syncRunner(t, &fakeGit{head: "aaa", upstream: "bbb"})
	if err := r.Sync(context.Background(), runner.SyncOptions{Plan: true}); err == nil {
		t.Fatal("expected a temp dir error")
	}
}

func TestSyncPlanExtractError(t *testing.T) {
	r := syncRunner(t, &fakeGit{head: "aaa", upstream: "bbb", extractErr: errors.New("extract")})
	if err := r.Sync(context.Background(), runner.SyncOptions{Plan: true}); err == nil {
		t.Fatal("expected an extract error")
	}
}

func TestSyncPlanConfigError(t *testing.T) {
	r := syncRunner(t, &fakeGit{head: "aaa", upstream: "bbb"})
	if err := r.Sync(context.Background(), runner.SyncOptions{Plan: true}); err == nil {
		t.Fatal("expected a config load error for empty extracted dir")
	}
}

func TestSyncDryRunReportsPendingUpdate(t *testing.T) {
	s := newSummary()
	r := syncRunner(t, &fakeGit{head: "aaaaaaaaaaaa", upstream: "bbbbbbbbbbbb", diff: "-old\n+new"},
		runner.WithInput(strings.NewReader("")),
		runner.WithErrorOutput(io.Discard),
		runner.WithSummary(s))
	if err := r.Sync(context.Background(), runner.SyncOptions{Diff: true}); err != nil {
		t.Fatal(err)
	}
	if !s.has("config update available") || !s.has("-old") || !s.has("+new") {
		t.Fatalf("unexpected summary:\n%s", s.text())
	}
}

func TestSyncDryRunUpToDate(t *testing.T) {
	s := newSummary()
	r := syncRunner(t, &fakeGit{head: "aaa", upstream: "aaa"},
		runner.WithSummary(s))
	if err := r.Sync(context.Background(), runner.SyncOptions{Diff: true}); err != nil {
		t.Fatal(err)
	}
	if !s.has("config up to date") {
		t.Fatalf("unexpected summary:\n%s", s.text())
	}
}

func TestSyncDryRunWarnsAboutDirty(t *testing.T) {
	s := newSummary()
	r := syncRunner(t, &fakeGit{head: "aaa", upstream: "aaa", dirty: true},
		runner.WithSummary(s))
	if err := r.Sync(context.Background(), runner.SyncOptions{}); err != nil {
		t.Fatal(err)
	}
	if len(s.warnings) != 1 {
		t.Fatalf("warnings = %v", s.warnings)
	}
}

func TestSyncUpdateUpToDate(t *testing.T) {
	s := newSummary()
	r := syncRunner(t, &fakeGit{head: "aaa", upstream: "aaa"},
		runner.WithUpdate(true),
		runner.WithSummary(s))
	if err := r.Sync(context.Background(), runner.SyncOptions{}); err != nil {
		t.Fatal(err)
	}
	if !s.has("config up to date") {
		t.Fatalf("unexpected summary:\n%s", s.text())
	}
}

func TestSyncUpdateResetsDirty(t *testing.T) {
	g := &fakeGit{head: "aaa", upstream: "aaa", dirty: true}
	s := newSummary()
	r := syncRunner(t, g, runner.WithUpdate(true), runner.WithSummary(s))
	if err := r.Sync(context.Background(), runner.SyncOptions{}); err != nil {
		t.Fatal(err)
	}
	if !s.has("config reset to") {
		t.Fatalf("unexpected summary:\n%s", s.text())
	}
}

func TestSyncResetError(t *testing.T) {
	g := &fakeGit{head: "aaa", upstream: "bbb", resetErr: errors.New("reset")}
	r := syncRunner(t, g, runner.WithUpdate(true))
	if err := r.Sync(context.Background(), runner.SyncOptions{}); err == nil {
		t.Fatal("expected a reset error")
	}
}

func TestSyncCleanError(t *testing.T) {
	g := &fakeGit{head: "aaa", upstream: "bbb", cleanErr: errors.New("clean")}
	r := syncRunner(t, g, runner.WithUpdate(true))
	if err := r.Sync(context.Background(), runner.SyncOptions{}); err == nil {
		t.Fatal("expected a clean error")
	}
}

func TestSyncWithoutSummaryUsesNoop(t *testing.T) {
	for _, g := range []*fakeGit{
		{head: "aaa", upstream: "aaa"},
		{head: "aaa", upstream: "bbb"},
		{head: "aaa", upstream: "aaa", dirty: true},
	} {
		r := syncRunner(t, g)
		if err := r.Sync(context.Background(), runner.SyncOptions{}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestInitUsesGitDependency(t *testing.T) {
	g := &fakeGit{}
	r := syncRunner(t, g, runner.WithUpdate(true), runner.WithLookPath(allBasePresent))
	if err := r.Init(context.Background(), "git@example.com:config.git"); err != nil {
		t.Fatal(err)
	}
	if !g.initialized {
		t.Fatal("init remote was not called")
	}
}

func TestInitPropagatesInitRemoteError(t *testing.T) {
	g := &fakeGit{initRemoteErr: errors.New("init")}
	r := syncRunner(t, g, runner.WithUpdate(true))
	if err := r.Init(context.Background(), "git@example.com:config.git"); err == nil {
		t.Fatal("expected an init error")
	}
}

func TestSyncChecksSelfUpdateBestEffort(t *testing.T) {
	ctx := context.Background()

	// Outdated release adds notice to sync summary.
	s := newSummary()
	r := syncRunner(t, &fakeGit{head: "aaa", upstream: "aaa"},
		runner.WithVersion("v0.1.2"),
		runner.WithUpdater(&fakeUpdater{checkRes: upgrade.Result{Current: "v0.1.2", Latest: "v0.2.0", Outdated: true}}),
		runner.WithSummary(s))
	if err := r.Sync(ctx, runner.SyncOptions{}); err != nil {
		t.Fatal(err)
	}
	if !s.has("gofig update available: v0.1.2 -> v0.2.0") {
		t.Fatalf("missing update notice:\n%s", s.text())
	}

	// Update check error is non-fatal during sync.
	s = newSummary()
	r = syncRunner(t, &fakeGit{head: "aaa", upstream: "aaa"},
		runner.WithVersion("v0.1.2"),
		runner.WithUpdater(&fakeUpdater{checkErr: errors.New("offline")}),
		runner.WithSummary(s))
	if err := r.Sync(ctx, runner.SyncOptions{}); err != nil {
		t.Fatalf("sync should ignore self-update check errors: %v", err)
	}
	if s.has("gofig update available") {
		t.Fatalf("unexpected update notice:\n%s", s.text())
	}

	// Dev builds skip self-update check.
	r = syncRunner(t, &fakeGit{head: "aaa", upstream: "aaa"},
		runner.WithVersion("dev"),
		runner.WithUpdater(&fakeUpdater{checkRes: upgrade.Result{Current: "dev", Latest: "v0.2.0", Outdated: true}}),
		runner.WithSummary(s))
	if err := r.Sync(ctx, runner.SyncOptions{}); err != nil {
		t.Fatal(err)
	}
	if s.has("gofig update available") {
		t.Fatalf("dev build should skip notice:\n%s", s.text())
	}

	// Pinned gofig_version in gofig.yaml reports drift offline without calling updater.Check.
	pinnedDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(pinnedDir, "gofig.yaml"), []byte("version: 1\ndefaults:\n  vars:\n    gofig_version: v0.25.0\n"), 0o644)
	s = newSummary()
	rPinned, err := runner.New(pinnedDir, t.TempDir(), "",
		runner.WithGit(&fakeGit{head: "aaa", upstream: "aaa"}),
		runner.WithVersion("v0.24.0"),
		runner.WithUpdater(&fakeUpdater{checkErr: errors.New("should not be called")}),
		runner.WithSummary(s))
	if err != nil {
		t.Fatal(err)
	}
	if err := rPinned.Sync(ctx, runner.SyncOptions{}); err != nil {
		t.Fatal(err)
	}
	if !s.has("gofig update available: v0.24.0 -> v0.25.0") {
		t.Fatalf("missing pinned update notice:\n%s", s.text())
	}
}

func TestSyncAndRunSelfUpdatesAndReexecsBeforeLoad(t *testing.T) {
	ctx := context.Background()

	// Config with an unknown future resource type + pinned gofig_version:
	// pre-run self-update + re-exec must happen BEFORE config.Load() parses roles!
	repoDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(repoDir, "gofig.yaml"), []byte("version: 1\ngofig_version: v0.25.0\ndefaults:\n  roles: [future]\nroles:\n  future:\n    - id: x\n      future_resource:\n        foo: bar\n"), 0o644)

	var execTarget string
	var execEnv []string
	upd := &fakeUpdater{
		applyVersionRes: upgrade.Result{Current: "v0.24.0", Latest: "v0.25.0", Target: "/usr/local/bin/gofig", Outdated: true, Updated: true},
	}
	r, err := runner.New(repoDir, t.TempDir(), "",
		runner.WithGit(&fakeGit{head: "aaa", upstream: "aaa"}),
		runner.WithUpdate(true),
		runner.WithVersion("v0.24.0"),
		runner.WithUpdater(upd),
		runner.WithReexec(func(argv0 string, _ []string, envv []string) error {
			execTarget = argv0
			execEnv = envv
			return nil
		}),
		runner.WithGetenv(func(string) string { return "" }),
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.SyncAndRun(ctx, runner.SyncOptions{}, true); err != nil {
		t.Fatalf("SyncAndRun pinned reexec: %v", err)
	}
	if upd.gotTargetVer != "v0.25.0" || execTarget != "/usr/local/bin/gofig" || !strings.Contains(strings.Join(execEnv, "\n"), "GOFIG_REEXEC=1") {
		t.Fatalf("targetVer=%q execTarget=%q env=%v", upd.gotTargetVer, execTarget, execEnv)
	}

	// Re-exec failure propagates error.
	rReexecErr, err := runner.New(repoDir, t.TempDir(), "",
		runner.WithGit(&fakeGit{head: "aaa", upstream: "aaa"}),
		runner.WithUpdate(true),
		runner.WithVersion("v0.24.0"),
		runner.WithUpdater(upd),
		runner.WithReexec(func(string, []string, []string) error { return errors.New("exec failed") }),
		runner.WithGetenv(func(string) string { return "" }),
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := rReexecErr.SyncAndRun(ctx, runner.SyncOptions{}, true); err == nil || !strings.Contains(err.Error(), "re-exec") {
		t.Fatalf("expected re-exec error, got %v", err)
	}

	// Valid simple repo for remaining paths.
	okRepo := t.TempDir()
	_ = os.WriteFile(filepath.Join(okRepo, "gofig.yaml"), []byte("version: 1\n"), 0o644)

	// Unpinned update mode calls Apply (not ApplyVersion), already up to date -> proceeds to Run.
	rUnpinned, err := runner.New(okRepo, t.TempDir(), "",
		runner.WithGit(&fakeGit{head: "aaa", upstream: "aaa"}),
		runner.WithUpdate(true),
		runner.WithVersion("v0.24.0"),
		runner.WithUpdater(&fakeUpdater{applyRes: upgrade.Result{Current: "v0.24.0", Latest: "v0.24.0"}}),
		runner.WithGetenv(func(string) string { return "" }),
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := rUnpinned.SyncAndRun(ctx, runner.SyncOptions{}, true); err != nil {
		t.Fatalf("unpinned up-to-date SyncAndRun: %v", err)
	}

	// Self-update failure warns and continues to Run.
	s := newSummary()
	rWarn, err := runner.New(okRepo, t.TempDir(), "",
		runner.WithGit(&fakeGit{head: "aaa", upstream: "aaa"}),
		runner.WithUpdate(true),
		runner.WithVersion("v0.24.0"),
		runner.WithUpdater(&fakeUpdater{applyErr: errors.New("offline")}),
		runner.WithSummary(s),
		runner.WithGetenv(func(string) string { return "" }),
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := rWarn.SyncAndRun(ctx, runner.SyncOptions{}, true); err != nil {
		t.Fatalf("self-update warning should not fail SyncAndRun: %v", err)
	}
	if !strings.Contains(strings.Join(s.warnings, "\n"), "gofig self-update failed") {
		t.Fatalf("expected self-update warning in summary: %v", s.warnings)
	}

	// Dev build skips self-update and runs directly.
	rDev, err := runner.New(okRepo, t.TempDir(), "",
		runner.WithGit(&fakeGit{head: "aaa", upstream: "aaa"}),
		runner.WithUpdate(true),
		runner.WithVersion("dev"),
		runner.WithGetenv(func(string) string { return "" }),
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := rDev.SyncAndRun(ctx, runner.SyncOptions{}, true); err != nil {
		t.Fatalf("dev SyncAndRun: %v", err)
	}

	// Dry-run SyncAndRun checks self-update without applying and runs plan.
	rDry, err := runner.New(okRepo, t.TempDir(), "",
		runner.WithGit(&fakeGit{head: "aaa", upstream: "aaa"}),
		runner.WithVersion("v0.24.0"),
		runner.WithUpdater(&fakeUpdater{checkRes: upgrade.Result{Current: "v0.24.0", Latest: "v0.25.0", Outdated: true}}),
		runner.WithGetenv(func(string) string { return "" }),
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := rDry.SyncAndRun(ctx, runner.SyncOptions{}, true); err != nil {
		t.Fatalf("dry-run SyncAndRun: %v", err)
	}

	// Sync error propagates immediately.
	rSyncErr, err := runner.New(okRepo, t.TempDir(), "",
		runner.WithGit(&fakeGit{fetchErr: errors.New("fetch failed")}),
		runner.WithGetenv(func(string) string { return "" }),
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := rSyncErr.SyncAndRun(ctx, runner.SyncOptions{}, true); err == nil {
		t.Fatal("expected sync error")
	}

	// GOFIG_REEXEC=1 skips sync/self-update and goes straight to Run.
	rReexeced, err := runner.New(okRepo, t.TempDir(), "",
		runner.WithGit(&fakeGit{fetchErr: errors.New("should not fetch on reexec")}),
		runner.WithUpdate(true),
		runner.WithVersion("v0.25.0"),
		runner.WithGetenv(func(k string) string {
			if k == "GOFIG_REEXEC" {
				return "1"
			}
			return ""
		}),
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := rReexeced.SyncAndRun(ctx, runner.SyncOptions{}, true); err != nil {
		t.Fatalf("reexeced SyncAndRun: %v", err)
	}
}

func TestSelfUpdateDryRunAndApply(t *testing.T) {
	ctx := context.Background()

	// Dry-run check error.
	r := syncRunner(t, &fakeGit{}, runner.WithUpdater(&fakeUpdater{checkErr: errors.New("net")}))
	if err := r.SelfUpdate(ctx); err == nil {
		t.Fatal("expected check error")
	}

	// Dry-run up to date.
	s := newSummary()
	r = syncRunner(t, &fakeGit{},
		runner.WithVersion("v0.2.0"),
		runner.WithUpdater(&fakeUpdater{checkRes: upgrade.Result{Current: "v0.2.0", Latest: "v0.2.0"}}),
		runner.WithSummary(s))
	if err := r.SelfUpdate(ctx); err != nil {
		t.Fatal(err)
	}
	if !s.has("gofig up to date (v0.2.0)") {
		t.Fatalf("unexpected summary:\n%s", s.text())
	}

	// Dry-run update available.
	s = newSummary()
	r = syncRunner(t, &fakeGit{},
		runner.WithVersion("v0.1.2"),
		runner.WithUpdater(&fakeUpdater{checkRes: upgrade.Result{Current: "v0.1.2", Latest: "v0.2.0", Outdated: true}}),
		runner.WithSummary(s))
	if err := r.SelfUpdate(ctx); err != nil {
		t.Fatal(err)
	}
	if !s.has("gofig update available: v0.1.2 -> v0.2.0; pass -u to install") {
		t.Fatalf("unexpected summary:\n%s", s.text())
	}

	// Apply error.
	r = syncRunner(t, &fakeGit{},
		runner.WithUpdate(true),
		runner.WithUpdater(&fakeUpdater{applyErr: errors.New("checksum")}))
	if err := r.SelfUpdate(ctx); err == nil {
		t.Fatal("expected apply error")
	}

	// Apply already up to date.
	s = newSummary()
	r = syncRunner(t, &fakeGit{},
		runner.WithUpdate(true),
		runner.WithUpdater(&fakeUpdater{applyRes: upgrade.Result{Current: "v0.2.0", Latest: "v0.2.0"}}),
		runner.WithSummary(s))
	if err := r.SelfUpdate(ctx); err != nil {
		t.Fatal(err)
	}
	if !s.has("gofig up to date (v0.2.0)") {
		t.Fatalf("unexpected summary:\n%s", s.text())
	}

	// Apply installs update.
	s = newSummary()
	r = syncRunner(t, &fakeGit{},
		runner.WithUpdate(true),
		runner.WithUpdater(&fakeUpdater{applyRes: upgrade.Result{
			Current: "v0.1.2", Latest: "v0.2.0", Target: "/usr/local/bin/gofig", Outdated: true, Updated: true,
		}}),
		runner.WithSummary(s))
	if err := r.SelfUpdate(ctx); err != nil {
		t.Fatal(err)
	}
	if !s.has("updated gofig: v0.1.2 -> v0.2.0 (/usr/local/bin/gofig)") {
		t.Fatalf("unexpected summary:\n%s", s.text())
	}
}

func TestNewIgnoresNilDependencies(t *testing.T) {
	r, err := runner.New(t.TempDir(), t.TempDir(), "", nil, runner.WithGit(nil), runner.WithSummary(nil), runner.WithUpdater(nil), runner.WithVersion(""), runner.WithReexec(nil), runner.WithGetenv(nil))
	if err != nil || r == nil {
		t.Fatalf("New = %v, %v", r, err)
	}
}

func TestRunMissingConfigRepo(t *testing.T) {
	r, err := runner.New(filepath.Join(t.TempDir(), "missing"), filepath.Join(t.TempDir(), "bucket"), "")
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Run(context.Background(), false); err == nil {
		t.Fatal("expected an unavailable config error")
	}
}

func TestSyncFailsWithoutUpstream(t *testing.T) {
	repo := t.TempDir()
	runGit(t, repo, "init", "-b", "main")
	commitSpec(t, repo, filepath.Join(t.TempDir(), "target"), "after\n")
	r, err := runner.New(repo, filepath.Join(t.TempDir(), "bucket"), "")
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Sync(context.Background(), runner.SyncOptions{}); err == nil {
		t.Fatal("expected an upstream error")
	}
}

func TestRunReportsConfigLoadError(t *testing.T) {
	upstream := t.TempDir()
	runGit(t, upstream, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(upstream, "other.yaml"), []byte("version: 1\n"), 0644); err != nil {
		t.Fatal(err)
	}
	runGit(t, upstream, "add", "other.yaml")
	runGit(t, upstream, "commit", "-m", "other")
	repo := clone(t, upstream)
	r, err := runner.New(repo, filepath.Join(t.TempDir(), "bucket"), "",
		runner.WithUpdate(true))
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Run(context.Background(), true); err == nil {
		t.Fatal("expected a config load error")
	}
}

func TestRunReportsPlanError(t *testing.T) {
	upstream := t.TempDir()
	runGit(t, upstream, "init", "-b", "main")
	spec := `version: 1
identity:
  host-1: host
hosts:
  host:
    roles: [test]
roles:
  test:
    - id: bad
      file:
        path: relative
        content: "x"
        mode: "0644"
`
	if err := os.WriteFile(filepath.Join(upstream, "gofig.yaml"), []byte(spec), 0644); err != nil {
		t.Fatal(err)
	}
	runGit(t, upstream, "add", "gofig.yaml")
	runGit(t, upstream, "commit", "-m", "spec")
	repo := clone(t, upstream)
	r, err := runner.New(repo, filepath.Join(t.TempDir(), "bucket"), "",
		runner.WithIdentityPath(writeIdentity(t)))
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Run(context.Background(), false); err == nil {
		t.Fatal("expected a plan error")
	}
}

func TestRunBucketError(t *testing.T) {
	upstream, _ := newUpstream(t, "after\n")
	repo := clone(t, upstream)
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0644); err != nil {
		t.Fatal(err)
	}
	r, err := runner.New(repo, filepath.Join(file, "bucket"), "",
		runner.WithIdentityPath(writeIdentity(t)),
		runner.WithUpdate(true))
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Run(context.Background(), true); err == nil {
		t.Fatal("expected a bucket error")
	}
}

func TestRestoreMissingEntry(t *testing.T) {
	dir := t.TempDir()
	r, err := runner.New(dir, filepath.Join(dir, "bucket"), "",
		runner.WithUpdate(true))
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Restore("abcdef", filepath.Join(dir, "target")); err == nil {
		t.Fatal("expected a missing entry error")
	}
}

func TestGCBucketError(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0644); err != nil {
		t.Fatal(err)
	}
	r, err := runner.New(t.TempDir(), filepath.Join(file, "bucket"), "",
		runner.WithUpdate(true))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.GC(0, 0); err == nil {
		t.Fatal("expected a bucket error")
	}
}

func TestInitWithUpdateReportsNonEmptyDirError(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "keep"), nil, 0644); err != nil {
		t.Fatal(err)
	}
	r, err := runner.New(dir, filepath.Join(t.TempDir(), "bucket"), "",
		runner.WithUpdate(true))
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Init(context.Background(), "unused"); err == nil {
		t.Fatal("expected a non-empty directory error")
	}
}

func TestInitWithKeyGenGithubURLAndErrors(t *testing.T) {
	ctx := context.Background()
	base := t.TempDir()
	missingKey := filepath.Join(base, "deploy_key")

	// GitHub deploy keys URL derivation.
	s := newSummary()
	r, err := runner.New(filepath.Join(base, "cfg1"), filepath.Join(base, "bucket"), missingKey,
		runner.WithGit(&fakeGit{pubKey: "ssh-ed25519 AAAA test"}),
		runner.WithUpdate(true),
		runner.WithSummary(s),
		runner.WithLookPath(allBasePresent))
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Init(ctx, "git@github.com:dowhaus/gofig-dowhaus.git"); err != nil {
		t.Fatal(err)
	}
	if !s.has("https://github.com/dowhaus/gofig-dowhaus/settings/keys") {
		t.Fatalf("missing github deploy keys URL:\n%s", s.text())
	}

	// Non-NotExist stat error on keyPath.
	r, err = runner.New(filepath.Join(base, "cfg2"), filepath.Join(base, "bucket"), "/dev/null/key")
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Init(ctx, "git@github.com:dowhaus/gofig-dowhaus.git"); err == nil {
		t.Fatal("expected key stat error")
	}

	// GenerateKey error.
	r, err = runner.New(filepath.Join(base, "cfg3"), filepath.Join(base, "bucket"), missingKey,
		runner.WithGit(&fakeGit{generateKeyErr: errors.New("keygen")}),
		runner.WithUpdate(true))
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Init(ctx, "git@github.com:dowhaus/gofig-dowhaus.git"); err == nil {
		t.Fatal("expected keygen error")
	}

	// InitRemote error.
	r, err = runner.New(filepath.Join(base, "cfg4"), filepath.Join(base, "bucket"), missingKey,
		runner.WithGit(&fakeGit{pubKey: "ssh-ed25519 AAAA", initRemoteErr: errors.New("init")}),
		runner.WithUpdate(true))
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Init(ctx, "git@github.com:dowhaus/gofig-dowhaus.git"); err == nil {
		t.Fatal("expected initRemote error")
	}

	// Missing .pub file when deploy key already exists.
	existingKey := filepath.Join(base, "existing_key")
	if err := os.WriteFile(existingKey, []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	r, err = runner.New(filepath.Join(base, "cfg4b"), filepath.Join(base, "bucket"), existingKey,
		runner.WithGit(&fakeGit{}),
		runner.WithUpdate(true))
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Init(ctx, "git@github.com:dowhaus/gofig-dowhaus.git"); err == nil {
		t.Fatal("expected missing .pub file error")
	}

	// Identity Ensure error when identity dir is read-only.
	if os.Geteuid() != 0 {
		roDir := filepath.Join(base, "ro")
		if err := os.MkdirAll(roDir, 0500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(roDir, 0700) })
		r, err = runner.New(filepath.Join(base, "cfg5"), filepath.Join(base, "bucket"), "",
			runner.WithIdentityPath(filepath.Join(roDir, "identity")),
			runner.WithGit(&fakeGit{}),
			runner.WithUpdate(true))
		if err != nil {
			t.Fatal(err)
		}
		if err := r.Init(ctx, "git@github.com:dowhaus/gofig-dowhaus.git"); err == nil {
			t.Fatal("expected identity ensure error")
		}
	}

	// Identity read error when identity path is a directory.
	idDir := filepath.Join(base, "id-dir")
	if err := os.MkdirAll(idDir, 0700); err != nil {
		t.Fatal(err)
	}
	r, err = runner.New(filepath.Join(base, "cfg6"), filepath.Join(base, "bucket"), "",
		runner.WithIdentityPath(idDir),
		runner.WithGit(&fakeGit{}),
		runner.WithUpdate(true))
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Init(ctx, "git@github.com:dowhaus/gofig-dowhaus.git"); err == nil {
		t.Fatal("expected identity read error")
	}
}

func TestInitReportsIdentityError(t *testing.T) {
	upstream, _ := newUpstream(t, "after\n")
	base := t.TempDir()
	r, err := runner.New(filepath.Join(base, "config"), filepath.Join(base, "bucket"), "",
		runner.WithIdentityPath("/dev/null/identity"),
		runner.WithUpdate(true))
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Init(context.Background(), upstream); err == nil {
		t.Fatal("expected an identity error")
	}
}

func TestRunReportsPlanCheckError(t *testing.T) {
	repo := t.TempDir()
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	spec := "version: 1\nidentity:\n  host-1: host\nhosts:\n  host:\n    roles: [test]\nroles:\n  test:\n    - id: bad\n      file:\n        path: " + filepath.ToSlash(filepath.Join(blocker, "target")) + "\n        content: \"x\"\n        mode: \"0644\"\n"
	if err := os.WriteFile(filepath.Join(repo, "gofig.yaml"), []byte(spec), 0644); err != nil {
		t.Fatal(err)
	}
	r, err := runner.New(repo, filepath.Join(t.TempDir(), "bucket"), "",
		runner.WithIdentityPath(writeIdentity(t)))
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Run(context.Background(), false); err == nil {
		t.Fatal("expected a plan check error")
	}
}

func TestSyncWhenOnlyDirty(t *testing.T) {
	upstream, _ := newUpstream(t, "after\n")
	repo := clone(t, upstream)
	if err := os.WriteFile(filepath.Join(repo, "gofig.yaml"), []byte("not yaml"), 0644); err != nil {
		t.Fatal(err)
	}
	s := newSummary()
	r, err := runner.New(repo, filepath.Join(t.TempDir(), "bucket"), "",
		runner.WithIdentityPath(writeIdentity(t)),
		runner.WithUpdate(true),
		runner.WithSummary(s))
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Sync(context.Background(), runner.SyncOptions{}); err != nil {
		t.Fatal(err)
	}
	if !s.has("config reset to") {
		t.Fatalf("expected a reset line:\n%s", s.text())
	}
}

func TestRunWithDiffPrintsFileDiff(t *testing.T) {
	upstream, target := newUpstream(t, "hello\n")
	repo := clone(t, upstream)
	s := newSummary()
	r, err := runner.New(repo, filepath.Join(t.TempDir(), "bucket"), "",
		runner.WithIdentityPath(writeIdentity(t)),
		runner.WithDiff(true),
		runner.WithSummary(s))
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Run(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{target + ": missing", "--- /dev/null", "+++ " + target, "+hello"} {
		if !s.has(want) {
			t.Fatalf("missing %q in summary:\n%s", want, s.text())
		}
	}
}

func TestRunWithDiffTruncatesLongSummaryDiff(t *testing.T) {
	var body strings.Builder
	for i := 1; i <= 40; i++ {
		fmt.Fprintf(&body, "line %d\n", i)
	}
	upstream, _ := newUpstream(t, body.String())
	repo := clone(t, upstream)
	s := newSummary()
	r, err := runner.New(repo, filepath.Join(t.TempDir(), "bucket"), "",
		runner.WithIdentityPath(writeIdentity(t)),
		runner.WithDiff(true),
		runner.WithSummary(s))
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Run(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if !s.has("more diff lines)") {
		t.Fatalf("expected truncated diff notice in summary:\n%s", s.text())
	}
	if s.has("+line 40") {
		t.Fatalf("expected trailing diff lines to be truncated:\n%s", s.text())
	}
}

func TestRunInteractivePrintsPlanBeforeConfirmPrompt(t *testing.T) {
	dir := t.TempDir()
	clean := filepath.Join(dir, "clean")
	drifted := filepath.Join(dir, "drifted")
	if err := os.WriteFile(clean, []byte("ok\n"), 0644); err != nil {
		t.Fatal(err)
	}
	repo := t.TempDir()
	spec := "version: 1\nidentity:\n  host-1: host\nhosts:\n  host:\n    roles: [test]\nroles:\n  test:\n" +
		"    - id: clean\n      file:\n        path: " + filepath.ToSlash(clean) + "\n        content: \"ok\\n\"\n        mode: \"0644\"\n" +
		"    - id: drifted\n      file:\n        path: " + filepath.ToSlash(drifted) + "\n        content: \"new\\n\"\n        mode: \"0644\"\n"
	if err := os.WriteFile(filepath.Join(repo, "gofig.yaml"), []byte(spec), 0644); err != nil {
		t.Fatal(err)
	}

	var errBuf strings.Builder
	s := newSummary()
	r, err := runner.New(repo, filepath.Join(t.TempDir(), "bucket"), "",
		runner.WithIdentityPath(writeIdentity(t)),
		runner.WithUpdate(true),
		runner.WithDiff(true),
		runner.WithInput(strings.NewReader("n\n")),
		runner.WithErrorOutput(&errBuf),
		runner.WithSummary(s))
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Run(context.Background(), false); err == nil {
		t.Fatal("expected abort error")
	}
	got := errBuf.String()
	driftIdx := strings.Index(got, "drift drifted ("+drifted+": missing)")
	diffIdx := strings.Index(got, "+new")
	promptIdx := strings.Index(got, "Apply these changes? [y/N]")
	if driftIdx < 0 || diffIdx < driftIdx || promptIdx < diffIdx {
		t.Fatalf("expected drift and diff before prompt, got:\n%s", got)
	}
	if strings.Contains(got, "ok    clean") {
		t.Fatalf("prompt preview should omit clean resources:\n%s", got)
	}
	if s.has("ok    clean") {
		t.Fatalf("summary should omit clean ok resources:\n%s", s.text())
	}
}

func TestInitWithAgeKeyPathOverrideAndError(t *testing.T) {
	ctx := context.Background()
	base := t.TempDir()
	ageKey := filepath.Join(base, "custom", "age.key")
	s := newSummary()
	r, err := runner.New(filepath.Join(base, "cfg"), filepath.Join(base, "bucket"), "",
		runner.WithAgeKeyPath(ageKey),
		runner.WithGit(&fakeGit{}),
		runner.WithUpdate(true),
		runner.WithSummary(s),
		runner.WithLookPath(allBasePresent))
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Init(ctx, "git@example.com:org/cfg.git"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(ageKey); err != nil {
		t.Fatalf("custom age key not created: %v", err)
	}
	if !s.has("age public key: age1") {
		t.Fatalf("missing age public key line:\n%s", s.text())
	}

	rBad, err := runner.New(filepath.Join(base, "cfg2"), filepath.Join(base, "bucket"), "",
		runner.WithAgeKeyPath("/dev/null/age.key"),
		runner.WithGit(&fakeGit{}),
		runner.WithUpdate(true))
	if err != nil {
		t.Fatal(err)
	}
	if err := rBad.Init(ctx, "git@example.com:org/cfg.git"); err == nil {
		t.Fatal("expected age key error")
	}
}
