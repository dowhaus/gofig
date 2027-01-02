// Package runner coordinates config loading, planning, applying, and repo
// updates for gofig commands.
package runner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/dowhaus/gofig/internal/bucket"
	"github.com/dowhaus/gofig/internal/config"
	"github.com/dowhaus/gofig/internal/engine"
	"github.com/dowhaus/gofig/internal/git"
	"github.com/dowhaus/gofig/internal/identity"
	"github.com/dowhaus/gofig/internal/resource"
	"github.com/dowhaus/gofig/internal/secret"
	"github.com/dowhaus/gofig/internal/upgrade"
)

// Summary is the subset of apprun's run summary used by gofig.
type Summary interface {
	AddLine(string)
	AddLinef(string, ...any)
	AddWarning(string)
	SetCounter(string, int64)
	SetField(string, any)
}

type noopSummary struct{}

func (noopSummary) AddLine(string)           {}
func (noopSummary) AddLinef(string, ...any)  {}
func (noopSummary) AddWarning(string)        {}
func (noopSummary) SetCounter(string, int64) {}
func (noopSummary) SetField(string, any)     {}

// Git is the version-control operations Runner needs.
type Git interface {
	Fetch(ctx context.Context, dir, key string) error
	Head(ctx context.Context, dir, key string) (string, error)
	Upstream(ctx context.Context, dir, key string) (string, error)
	Dirty(ctx context.Context, dir, key string) (bool, error)
	Diff(ctx context.Context, dir, key, ref string) (string, error)
	Extract(ctx context.Context, dir, key, ref, dest string) error
	ResetHard(ctx context.Context, dir, key, ref string) error
	Clean(ctx context.Context, dir, key string) error
	InitRemote(ctx context.Context, url, dir string) error
	RemoteDefault(ctx context.Context, dir, key string) (string, string, error)
	CheckoutTrack(ctx context.Context, dir, key, branch string) error
	GenerateKey(ctx context.Context, path, comment string) (string, error)
}

type gitRepo struct{}

func (gitRepo) Fetch(ctx context.Context, dir, key string) error {
	return git.Fetch(ctx, dir, key)
}
func (gitRepo) Head(ctx context.Context, dir, key string) (string, error) {
	return git.Head(ctx, dir, key)
}
func (gitRepo) Upstream(ctx context.Context, dir, key string) (string, error) {
	return git.Upstream(ctx, dir, key)
}
func (gitRepo) Dirty(ctx context.Context, dir, key string) (bool, error) {
	return git.Dirty(ctx, dir, key)
}
func (gitRepo) Diff(ctx context.Context, dir, key, ref string) (string, error) {
	return git.Diff(ctx, dir, key, ref)
}
func (gitRepo) Extract(ctx context.Context, dir, key, ref, dest string) error {
	return git.Extract(ctx, dir, key, ref, dest)
}
func (gitRepo) ResetHard(ctx context.Context, dir, key, ref string) error {
	return git.ResetHard(ctx, dir, key, ref)
}
func (gitRepo) Clean(ctx context.Context, dir, key string) error {
	return git.Clean(ctx, dir, key)
}
func (gitRepo) InitRemote(ctx context.Context, url, dir string) error {
	return git.InitRemote(ctx, url, dir)
}
func (gitRepo) RemoteDefault(ctx context.Context, dir, key string) (string, string, error) {
	return git.RemoteDefault(ctx, dir, key)
}
func (gitRepo) CheckoutTrack(ctx context.Context, dir, key, branch string) error {
	return git.CheckoutTrack(ctx, dir, key, branch)
}
func (gitRepo) GenerateKey(ctx context.Context, path, comment string) (string, error) {
	return git.GenerateKey(ctx, path, comment)
}

// Updater checks for and installs newer gofig releases.
type Updater interface {
	Check(ctx context.Context, currentVersion string) (upgrade.Result, error)
	Apply(ctx context.Context, currentVersion string) (upgrade.Result, error)
	ApplyVersion(ctx context.Context, currentVersion, targetVersion string) (upgrade.Result, error)
}

const reexecEnvKey = "GOFIG_REEXEC"

// SyncOptions controls optional preview output during Sync.
type SyncOptions struct {
	Diff bool
	Plan bool
}

// Runner holds the paths and output settings shared by gofig commands.
type Runner struct {
	configDir    string
	bucketRoot   string
	bucket       *bucket.Bucket
	keyPath      string
	identityPath string
	ageKeyPath   string
	version      string
	update       bool
	diff         bool
	errOut       io.Writer
	in           io.Reader
	summary      Summary
	git          Git
	updater      Updater
	backupRunner BackupRunner
	lookPath     func(string) (string, error)
	runCmd       func(context.Context, string, ...string) error
	setenv       func(string, string) error
	getenv       func(string) string
	environ      func() []string
	argv         []string
	reexec       func(argv0 string, argv, envv []string) error
}

// Option configures a Runner.
type Option func(*Runner)

// WithIdentityPath overrides the host identity file path.
func WithIdentityPath(path string) Option {
	return func(r *Runner) {
		if path != "" {
			r.identityPath = path
		}
	}
}

// WithAgeKeyPath overrides the host age identity file path used for decrypting secrets.
func WithAgeKeyPath(path string) Option {
	return func(r *Runner) {
		if path != "" {
			r.ageKeyPath = path
		}
	}
}

// WithUpdate enables write operations. Without it, commands run read-only.
func WithUpdate(update bool) Option {
	return func(r *Runner) { r.update = update }
}

// WithDiff includes resource content diffs when reporting planned drift.
func WithDiff(diff bool) Option {
	return func(r *Runner) { r.diff = diff }
}

// WithInput overrides standard input used for run confirmation.
func WithInput(in io.Reader) Option {
	return func(r *Runner) {
		if in != nil {
			r.in = in
		}
	}
}

// WithErrorOutput overrides the writer used for prompts.
func WithErrorOutput(out io.Writer) Option {
	return func(r *Runner) {
		if out != nil {
			r.errOut = out
		}
	}
}

// WithSummary sets the apprun run summary used for user-facing output.
func WithSummary(summary Summary) Option {
	return func(r *Runner) {
		if summary != nil {
			r.summary = summary
		}
	}
}

// WithGit overrides the version-control operations used to sync the config repo.
func WithGit(g Git) Option {
	return func(r *Runner) {
		if g != nil {
			r.git = g
		}
	}
}

// WithUpdater overrides the release updater used by SelfUpdate and Sync.
func WithUpdater(u Updater) Option {
	return func(r *Runner) {
		if u != nil {
			r.updater = u
		}
	}
}

// WithVersion sets the running gofig version used for update checks.
func WithVersion(version string) Option {
	return func(r *Runner) {
		if version != "" {
			r.version = version
		}
	}
}

// WithLookPath overrides exec.LookPath used by Init prerequisite checks.
func WithLookPath(fn func(string) (string, error)) Option {
	return func(r *Runner) {
		if fn != nil {
			r.lookPath = fn
		}
	}
}

// WithCommandRunner overrides command execution used to install base packages.
func WithCommandRunner(fn func(context.Context, string, ...string) error) Option {
	return func(r *Runner) {
		if fn != nil {
			r.runCmd = fn
		}
	}
}

// WithSetenv overrides os.Setenv used by bootstrap PATH setup.
func WithSetenv(fn func(key, value string) error) Option {
	return func(r *Runner) {
		if fn != nil {
			r.setenv = fn
		}
	}
}

// WithReexec overrides syscall.Exec used to re-execute gofig after a pre-run
// self-update.
func WithReexec(fn func(argv0 string, argv, envv []string) error) Option {
	return func(r *Runner) {
		if fn != nil {
			r.reexec = fn
		}
	}
}

// WithGetenv overrides os.Getenv used to detect a post-update re-exec.
func WithGetenv(fn func(string) string) Option {
	return func(r *Runner) {
		if fn != nil {
			r.getenv = fn
		}
	}
}

// New constructs a Runner. The config and bucket paths are required.
func New(configDir, bucketRoot, keyPath string, opts ...Option) (*Runner, error) {
	if configDir == "" {
		return nil, errors.New("config directory is required")
	}
	b, err := bucket.Open(bucketRoot)
	if err != nil {
		return nil, err
	}
	r := &Runner{
		configDir:    configDir,
		bucketRoot:   bucketRoot,
		bucket:       b,
		keyPath:      keyPath,
		identityPath: identity.Path(configDir),
		ageKeyPath:   secret.KeyPath(configDir),
		errOut:       os.Stderr,
		in:           os.Stdin,
		summary:      noopSummary{},
		git:          gitRepo{},
		updater:      upgrade.New(),
		lookPath:     exec.LookPath,
		runCmd:       defaultRunCmd,
		setenv:       os.Setenv,
		getenv:       os.Getenv,
		environ:      os.Environ,
		argv:         os.Args,
		reexec:       syscall.Exec,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(r)
		}
	}
	return r, nil
}

// Run plans drift against the local config directory and applies it when update
// mode is enabled. It never touches git or the network.
func (r *Runner) Run(ctx context.Context, assumeYes bool) error {
	slog.Debug("starting run", "config_dir", r.configDir, "update", r.update)
	if _, err := os.Stat(r.configDir); err != nil {
		return fmt.Errorf("config repo %s is unavailable; run `gofig init -u -r <repo>`: %w", r.configDir, err)
	}
	rs, changes, err := r.planDir(ctx, r.configDir)
	if err != nil {
		return err
	}
	slog.Debug("plan complete", "resources", len(rs), "drift", countDrift(changes))
	r.reportPlan(changes, r.diff)
	if !engine.HasDrift(changes) {
		r.summary.AddLine("no changes needed")
		return nil
	}
	if !r.update {
		r.summary.AddLinef("dry run: %d resource(s) would change; pass --update (-u) to apply", countDrift(changes))
		return nil
	}
	if !assumeYes {
		r.writePlanPreview(changes)
	}
	results, err := r.apply(ctx, rs, changes, assumeYes)
	if err != nil {
		return err
	}
	changed := 0
	for _, result := range results {
		if result.Changed {
			changed++
			r.summary.AddLinef("changed %s", result.ID)
		}
	}
	r.summary.SetCounter("changed", int64(changed))
	return nil
}

// SyncAndRun syncs the config repo, upgrades and re-execs gofig before loading
// roles when update mode is enabled and a newer (or pinned) release is
// available, then runs convergence. Re-exec'd invocations skip the redundant
// sync/update step and proceed directly to Run.
func (r *Runner) SyncAndRun(ctx context.Context, opts SyncOptions, assumeYes bool) error {
	if r.getenv(reexecEnvKey) == "" {
		if err := r.syncRepo(ctx, opts); err != nil {
			return err
		}
		if r.update {
			reexeced, err := r.selfUpdateAndReexec(ctx)
			if err != nil || reexeced {
				return err
			}
		} else {
			r.checkSelfUpdate(ctx)
		}
	}
	return r.Run(ctx, assumeYes)
}

func (r *Runner) selfUpdateAndReexec(ctx context.Context) (bool, error) {
	if r.version == "" || r.version == "dev" {
		return false, nil
	}
	pinned := config.PinnedGofigVersion(r.configDir)
	var (
		res upgrade.Result
		err error
	)
	if pinned != "" {
		res, err = r.updater.ApplyVersion(ctx, r.version, pinned)
	} else {
		res, err = r.updater.Apply(ctx, r.version)
	}
	if err != nil {
		slog.Warn("pre-run self-update failed; continuing with current binary", "version", r.version, "pinned", pinned, "err", err)
		r.summary.AddWarning(fmt.Sprintf("gofig self-update failed (%v); continuing with %s", err, r.version))
		return false, nil
	}
	if !res.Updated {
		return false, nil
	}
	slog.Info("updated gofig before run; re-executing", "from", res.Current, "to", res.Latest, "target", res.Target)
	env := append(r.environ(), reexecEnvKey+"=1")
	if err := r.reexec(res.Target, r.argv, env); err != nil {
		return false, fmt.Errorf("re-exec updated gofig (%s): %w", res.Target, err)
	}
	return true, nil
}

// Sync fetches the upstream config hash and brings the checkout up to date in
// update mode. It hard-resets local modifications because the config repo is a
// managed mirror, not a development checkout. When opts.Diff is true, the
// unified diff against upstream is included in the summary. When opts.Plan is
// true, upstream is extracted to a temporary directory and planned before any
// checkout reset. On released binaries, Sync also performs a best-effort check
// for newer gofig releases without failing sync.
func (r *Runner) Sync(ctx context.Context, opts SyncOptions) error {
	if err := r.syncRepo(ctx, opts); err != nil {
		return err
	}
	r.checkSelfUpdate(ctx)
	return nil
}

func (r *Runner) syncRepo(ctx context.Context, opts SyncOptions) error {
	slog.Debug("syncing config repo", "config_dir", r.configDir, "update", r.update)
	if _, err := os.Stat(r.configDir); err != nil {
		return fmt.Errorf("config repo %s is unavailable; run `gofig init -u -r <repo>`: %w", r.configDir, err)
	}
	if err := r.git.Fetch(ctx, r.configDir, r.keyPath); err != nil {
		return fmt.Errorf("fetch config repo: %w", err)
	}
	local, err := r.git.Head(ctx, r.configDir, r.keyPath)
	if err != nil {
		return r.syncUnborn(ctx, opts, err)
	}
	remote, err := r.git.Upstream(ctx, r.configDir, r.keyPath)
	if err != nil {
		return fmt.Errorf("read config upstream: %w", err)
	}
	dirty, err := r.git.Dirty(ctx, r.configDir, r.keyPath)
	if err != nil {
		return fmt.Errorf("read config status: %w", err)
	}
	slog.Debug("checked repo sync state", "local", short(local), "remote", short(remote), "dirty", dirty)
	if opts.Diff && (local != remote || dirty) {
		diff, err := r.git.Diff(ctx, r.configDir, r.keyPath, remote)
		if err != nil {
			return fmt.Errorf("diff config repo: %w", err)
		}
		if diff != "" {
			for line := range strings.SplitSeq(diff, "\n") {
				r.summary.AddLine(line)
			}
		}
	}
	if opts.Plan {
		if err := r.planRef(ctx, remote, opts.Diff || r.diff); err != nil {
			return err
		}
	}
	if !r.update {
		if dirty {
			r.summary.AddWarning("config checkout has local modifications; --update (-u) will reset them")
		}
		if local != remote {
			r.summary.AddLinef("config update available: %s -> %s; pass -u to pull", short(local), short(remote))
		} else if !dirty {
			r.summary.AddLine("config up to date at " + short(local))
		}
		return nil
	}
	if local == remote && !dirty {
		r.summary.AddLine("config up to date at " + short(local))
		return nil
	}
	if err := r.git.ResetHard(ctx, r.configDir, r.keyPath, remote); err != nil {
		return fmt.Errorf("sync config repo: %w", err)
	}
	if err := r.git.Clean(ctx, r.configDir, r.keyPath); err != nil {
		return fmt.Errorf("clean config repo: %w", err)
	}
	r.summary.AddLinef("config reset to %s", short(remote))
	return nil
}

func (r *Runner) syncUnborn(ctx context.Context, opts SyncOptions, headErr error) error {
	branch, remote, err := r.git.RemoteDefault(ctx, r.configDir, r.keyPath)
	if err != nil {
		return fmt.Errorf("read config HEAD: %w", headErr)
	}
	if opts.Plan {
		if err := r.planRef(ctx, remote, opts.Diff || r.diff); err != nil {
			return err
		}
	}
	if !r.update {
		r.summary.AddLinef("config update available: (uninitialized) -> %s; pass -u to pull", short(remote))
		return nil
	}
	if err := r.git.CheckoutTrack(ctx, r.configDir, r.keyPath, branch); err != nil {
		return fmt.Errorf("checkout config repo: %w", err)
	}
	r.summary.AddLinef("config initialized at %s (%s)", short(remote), branch)
	return nil
}

func (r *Runner) planRef(ctx context.Context, ref string, showDiff bool) error {
	tmp, err := os.MkdirTemp("", "gofig-plan-*")
	if err != nil {
		return fmt.Errorf("create temp dir for upstream plan: %w", err)
	}
	defer os.RemoveAll(tmp)
	if err := r.git.Extract(ctx, r.configDir, r.keyPath, ref, tmp); err != nil {
		return fmt.Errorf("extract config repo: %w", err)
	}
	_, changes, err := r.planDir(ctx, tmp)
	if err != nil {
		return err
	}
	r.reportPlan(changes, showDiff)
	r.summary.AddLinef("upstream plan (%s): %d resource(s) would change", short(ref), countDrift(changes))
	return nil
}

// Init prepares the host for gofig when update mode is enabled. Init never
// clones or contacts the network: it initializes (or updates) the git remote,
// ensures the host identity, generates the deploy and age keypairs if missing
// (or reuses existing keys), and prints next steps so
// `gofig sync -u` performs the initial fetch and checkout.
func (r *Runner) Init(ctx context.Context, repoURL string) error {
	if repoURL == "" {
		return errors.New("repo URL is required")
	}
	if err := r.ensureBasePackages(ctx); err != nil {
		return err
	}
	needKey := false
	if r.keyPath != "" {
		_, err := os.Stat(r.keyPath)
		if err != nil {
			if !os.IsNotExist(err) {
				return err
			}
			needKey = true
		}
	}
	if !r.update {
		if r.keyPath != "" {
			if needKey {
				r.summary.AddLinef("would generate deploy key at %s", r.keyPath)
			} else {
				r.summary.AddLinef("would reuse deploy key at %s", r.keyPath)
			}
		}
		r.summary.AddLinef("would initialize %s with remote %s", r.configDir, repoURL)
		r.summary.AddLinef("would ensure host identity at %s", r.identityPath)
		r.summary.AddLinef("would ensure age key at %s", r.ageKeyPath)
		return nil
	}
	if err := r.git.InitRemote(ctx, repoURL, r.configDir); err != nil {
		return fmt.Errorf("initialize config repo (is git installed?): %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(r.identityPath), 0700); err != nil {
		return err
	}
	if err := identity.Ensure(r.identityPath); err != nil {
		return err
	}
	hostID, err := readTrimmed(r.identityPath)
	if err != nil {
		return err
	}
	agePub, ageCreated, err := secret.EnsureKey(r.ageKeyPath)
	if err != nil {
		return fmt.Errorf("ensure age key: %w", err)
	}
	if ageCreated {
		r.summary.AddLinef("created age key at %s", r.ageKeyPath)
	}
	if r.keyPath != "" {
		var pub string
		if needKey {
			pub, err = r.git.GenerateKey(ctx, r.keyPath, keyComment())
			if err != nil {
				return fmt.Errorf("generate deploy key: %w", err)
			}
			r.summary.AddLinef("created deploy key at %s", r.keyPath)
		} else {
			pub, err = readTrimmed(r.keyPath + ".pub")
			if err != nil {
				return fmt.Errorf("read deploy public key: %w", err)
			}
			r.summary.AddLinef("using existing deploy key at %s", r.keyPath)
		}
		r.summary.AddLinef("host identity: %s (%s)", hostID, r.identityPath)
		r.summary.AddLinef("age public key: %s (%s)", agePub, r.ageKeyPath)
		r.summary.AddLinef("initialized config repo at %s -> %s", r.configDir, repoURL)
		if keysURL := deployKeysURL(repoURL); keysURL != "" {
			r.summary.AddLinef("add this read-only deploy key at %s:", keysURL)
		} else {
			r.summary.AddLinef("add this read-only deploy key to %s:", repoURL)
		}
		r.summary.AddLine(pub)
		r.summary.AddLine("then run: gofig sync -u")
		return nil
	}
	r.summary.AddLinef("initialized config repo at %s -> %s", r.configDir, repoURL)
	r.summary.AddLinef("host identity: %s (%s)", hostID, r.identityPath)
	r.summary.AddLinef("age public key: %s (%s)", agePub, r.ageKeyPath)
	r.summary.AddLine("then run: gofig sync -u")
	return nil
}

func readTrimmed(path string) (string, error) {
	raw, err := os.ReadFile(path) //nolint:gosec // path is a configured gofig identity or public key file
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(raw)), nil
}

func keyComment() string {
	comment := "gofig"
	if host, err := os.Hostname(); err == nil && host != "" {
		comment = "gofig@" + host
	}
	return comment
}

func deployKeysURL(repoURL string) string {
	for _, prefix := range []string{"git@github.com:", "https://github.com/"} {
		if slug, ok := strings.CutPrefix(repoURL, prefix); ok {
			slug = strings.TrimSuffix(slug, ".git")
			if slug != "" {
				return "https://github.com/" + slug + "/settings/keys"
			}
		}
	}
	return ""
}

// SelfUpdate checks for a newer gofig release and installs it when update mode
// is enabled.
func (r *Runner) SelfUpdate(ctx context.Context) error {
	if !r.update {
		res, err := r.updater.Check(ctx, r.version)
		if err != nil {
			return err
		}
		if !res.Outdated {
			r.summary.AddLinef("gofig up to date (%s)", res.Latest)
			return nil
		}
		r.summary.AddLinef("gofig update available: %s -> %s; pass -u to install", res.Current, res.Latest)
		return nil
	}
	res, err := r.updater.Apply(ctx, r.version)
	if err != nil {
		return err
	}
	if !res.Updated {
		r.summary.AddLinef("gofig up to date (%s)", res.Latest)
		return nil
	}
	r.summary.AddLinef("updated gofig: %s -> %s (%s)", res.Current, res.Latest, res.Target)
	return nil
}

func (r *Runner) checkSelfUpdate(ctx context.Context) {
	if r.version == "" || r.version == "dev" {
		return
	}
	if pinned := config.PinnedGofigVersion(r.configDir); pinned != "" {
		cur := "v" + strings.TrimPrefix(strings.TrimSpace(r.version), "v")
		want := "v" + strings.TrimPrefix(strings.TrimSpace(pinned), "v")
		if cur != want {
			r.summary.AddLinef("gofig update available: %s -> %s; run `gofig self-update -u`", cur, want)
		}
		return
	}
	checkCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	res, err := r.updater.Check(checkCtx, r.version)
	if err != nil || !res.Outdated {
		return
	}
	r.summary.AddLinef("gofig update available: %s -> %s; run `gofig self-update -u`", res.Current, res.Latest)
}

// History lists filebucket entries without creating the bucket root.
func (r *Runner) History() ([]bucket.Entry, error) {
	return r.bucket.List()
}

// Restore writes a filebucket entry back to target when update mode is enabled.
func (r *Runner) Restore(hash, target string) error {
	if !r.update {
		r.summary.AddLinef("would restore %s to %s", short(hash), target)
		return nil
	}
	if err := r.bucket.Restore(hash, target); err != nil {
		return err
	}
	r.summary.AddLinef("restored %s to %s", short(hash), target)
	return nil
}

// GC prunes old filebucket entries when update mode is enabled.
func (r *Runner) GC(maxAge time.Duration, keep int) (int, error) {
	if !r.update {
		r.summary.AddLinef("would prune filebucket (max-age=%s keep=%d)", maxAge, keep)
		return 0, nil
	}
	removed, err := r.bucket.GC(maxAge, keep)
	if err != nil {
		return 0, err
	}
	r.summary.SetCounter("removed", int64(removed))
	r.summary.AddLinef("pruned %d filebucket entr(ies)", removed)
	return removed, nil
}

func (r *Runner) planDir(ctx context.Context, dir string) ([]resource.Resource, []engine.Change, error) {
	rs, err := config.Load(dir, r.identityPath, config.WithAgeKeyPath(r.ageKeyPath))
	if err != nil {
		return nil, nil, err
	}
	changes, err := r.engine(nil).Plan(ctx, rs)
	if err != nil {
		return nil, nil, err
	}
	return rs, changes, nil
}

func (r *Runner) apply(ctx context.Context, rs []resource.Resource, changes []engine.Change, assumeYes bool) ([]engine.Result, error) {
	b, err := bucket.New(r.bucketRoot)
	if err != nil {
		return nil, err
	}
	return r.engine(b).Apply(ctx, rs, changes, runID(), assumeYes)
}

func (r *Runner) engine(b *bucket.Bucket) *engine.Engine {
	return &engine.Engine{
		Bucket: b,
		Input:  r.in,
		Err:    r.errOut,
	}
}

func formatChange(change engine.Change) string {
	return fmt.Sprintf("%-5s %s (%s)", change.State, change.ID, change.Detail)
}

func (r *Runner) writePlanPreview(changes []engine.Change) {
	for _, change := range changes {
		if change.State != "drift" {
			continue
		}
		fmt.Fprintln(r.errOut, formatChange(change))
		if r.diff && change.Diff != "" {
			fmt.Fprintln(r.errOut, change.Diff)
		}
	}
}

const maxSummaryDiffLines = 30

func (r *Runner) reportPlan(changes []engine.Change, showDiff bool) {
	drift := 0
	for _, change := range changes {
		if change.State != "drift" {
			continue
		}
		drift++
		r.summary.AddLine(formatChange(change))
		if showDiff && change.Diff != "" {
			lines := strings.Split(change.Diff, "\n")
			if len(lines) > maxSummaryDiffLines {
				for _, line := range lines[:maxSummaryDiffLines] {
					r.summary.AddLine(line)
				}
				r.summary.AddLinef("... (+%d more diff lines)", len(lines)-maxSummaryDiffLines)
			} else {
				for _, line := range lines {
					r.summary.AddLine(line)
				}
			}
		}
	}
	r.summary.SetCounter("drift", int64(drift))
	r.summary.SetCounter("ok", int64(len(changes)-drift))
	r.summary.SetField("resources", len(changes))
}

func countDrift(changes []engine.Change) int {
	n := 0
	for _, change := range changes {
		if change.State == "drift" {
			n++
		}
	}
	return n
}

func runID() string {
	return time.Now().UTC().Format("20060102T150405Z")
}

func short(hash string) string {
	if len(hash) > 12 {
		return hash[:12]
	}
	return hash
}
