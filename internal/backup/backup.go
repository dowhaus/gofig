package backup

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Summary is the subset of apprun's run summary used by backup runs.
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

// CommandRunner executes external tools (sqlite3, docker) used by backup targets.
type CommandRunner interface {
	Run(ctx context.Context, name string, args ...string) ([]byte, error)
	Stream(ctx context.Context, stdout io.Writer, name string, args ...string) ([]byte, error)
}

type execCommandRunner struct{}

func (execCommandRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, name, args...).CombinedOutput() //nolint:gosec // command and args are constructed from configured backup targets
}

func (execCommandRunner) Stream(ctx context.Context, stdout io.Writer, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...) //nolint:gosec // command and args are constructed from configured backup targets
	var stderr bytes.Buffer
	cmd.Stdout = stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stderr.Bytes(), err
}

// TargetResult reports the outcome of a single backup target.
type TargetResult struct {
	Name     string
	Archive  string
	Status   string // "ok", "skipped", "delayed", "failed", or "planned"
	Detail   string
	Bytes    int64
	Duration time.Duration
	Attempts int
	Err      error
}

// Result summarizes a full backup execution.
type Result struct {
	DestDir   string
	Targets   []TargetResult
	Succeeded int
	Failed    int
	Skipped   int
	Delayed   int
	Saved     int
	Pruned    int
}

// Option configures a Runner.
type Option func(*Runner)

// WithUpdate enables writes. Without it, Run performs a read-only dry run.
func WithUpdate(update bool) Option {
	return func(r *Runner) { r.update = update }
}

// WithSummary attaches a run summary for user-facing reporting and alerts.
func WithSummary(s Summary) Option {
	return func(r *Runner) {
		if s != nil {
			r.summary = s
		}
	}
}

// WithCommandRunner overrides command execution (sqlite3, docker).
func WithCommandRunner(c CommandRunner) Option {
	return func(r *Runner) {
		if c != nil {
			r.cmd = c
		}
	}
}

// WithMountChecker overrides mount-point verification.
func WithMountChecker(m MountChecker) Option {
	return func(r *Runner) {
		if m != nil {
			r.mount = m
		}
	}
}

// WithClock overrides the clock used for backup dates and durations.
func WithClock(now func() time.Time) Option {
	return func(r *Runner) {
		if now != nil {
			r.now = now
		}
	}
}

// WithSleep overrides retry sleep delays.
func WithSleep(sleep func(context.Context, time.Duration) error) Option {
	return func(r *Runner) {
		if sleep != nil {
			r.sleep = sleep
		}
	}
}

// WithFS overrides low-level filesystem operations.
func WithFS(fsys FileSystem) Option {
	return func(r *Runner) {
		if fsys != nil {
			r.fs = fsys
		}
	}
}

// Runner executes backup specs against the local host.
type Runner struct {
	update  bool
	summary Summary
	cmd     CommandRunner
	mount   MountChecker
	now     func() time.Time
	sleep   func(context.Context, time.Duration) error
	fs      FileSystem
}

// New constructs a Runner with default OS integrations.
func New(opts ...Option) *Runner {
	r := &Runner{
		summary: noopSummary{},
		cmd:     execCommandRunner{},
		mount:   NewProcMountChecker(""),
		now:     time.Now,
		sleep:   sleepWithContext,
		fs:      osFS{},
	}
	for _, opt := range opts {
		if opt != nil {
			opt(r)
		}
	}
	return r
}

func sleepWithContext(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// Run executes (or dry-runs) all targets in spec, or only filterTarget if non-empty.
func (r *Runner) Run(ctx context.Context, spec Spec, filterTarget string) (Result, error) {
	schedules, err := spec.validateAndParse()
	if err != nil {
		return Result{}, err
	}
	spec = spec.withDefaults()

	targets, err := selectTargets(spec.Targets, filterTarget)
	if err != nil {
		return Result{}, err
	}

	now := r.now().UTC()
	stamp := now.Format("2006-01-02")
	destDir := filepath.Join(spec.Dest, stamp)
	res := Result{DestDir: destDir}

	if spec.Host != "" {
		r.summary.SetField("host", spec.Host)
	}
	r.summary.SetField("dest", destDir)
	if next := NextRunUTC(spec.Schedule, now); next != "" {
		r.summary.SetField("next_run", next)
	}

	if spec.MountPoint != "" {
		if err := r.ensureMounted(ctx, spec); err != nil {
			r.summary.AddLinef("[FAIL] mount: %s", err)
			return res, err
		}
	}

	if !r.update {
		return r.runDry(ctx, spec, targets, schedules, filterTarget, now, res)
	}

	stageDir, err := os.MkdirTemp("", "gofig-backup-*")
	if err != nil {
		return res, fmt.Errorf("create staging dir: %w", err)
	}
	defer func() {
		if rmErr := r.fs.RemoveAll(stageDir); rmErr != nil {
			slog.Debug("failed to clean up staging dir", "path", stageDir, "error", rmErr)
		}
	}()

	var failedNames []string
	for _, target := range targets {
		tr := r.runTarget(ctx, spec, target, schedules, stageDir, destDir, now)
		res.Targets = append(res.Targets, tr)
		switch tr.Status {
		case "ok":
			res.Succeeded++
			res.Saved++
			line := fmt.Sprintf("[OK]   %s (%s, %s, %s)", tr.Name, tr.Archive, formatBytes(tr.Bytes), tr.Duration.Round(time.Millisecond))
			if tr.Attempts > 1 {
				line = fmt.Sprintf("[OK]   %s (%s, %s, %s; recovered on attempt %d/%d)", tr.Name, tr.Archive, formatBytes(tr.Bytes), tr.Duration.Round(time.Millisecond), tr.Attempts, spec.RetryAttempts)
				r.summary.AddWarning(fmt.Sprintf("%s succeeded after %d attempts", tr.Name, tr.Attempts))
			}
			r.summary.AddLine(line)
			slog.Info("backup target succeeded", "target", tr.Name, "archive", tr.Archive, "bytes", tr.Bytes, "attempts", tr.Attempts)
		case "skipped":
			res.Skipped++
			slog.Debug("backup target skipped", "target", tr.Name, "reason", tr.Detail)
		case "delayed":
			res.Delayed++
			r.summary.AddLinef("[DELAY] %s (%s)", tr.Name, tr.Detail)
			slog.Info("backup target delayed", "target", tr.Name, "reason", tr.Detail)
		case "failed":
			res.Failed++
			failedNames = append(failedNames, tr.Name)
			r.summary.AddLinef("[FAIL] %s (%s): %s", tr.Name, tr.Duration.Round(time.Millisecond), tr.Err)
			slog.Error("backup target failed", "target", tr.Name, "error", tr.Err)
		}
	}

	pruneStatus := r.maybePrune(spec, filterTarget, now, &res)
	r.summary.SetField("prune", pruneStatus)
	r.summary.SetCounter("succeeded", int64(res.Succeeded))
	r.summary.SetCounter("failed", int64(res.Failed))
	r.summary.SetCounter("skipped", int64(res.Skipped))
	r.summary.SetCounter("delayed", int64(res.Delayed))
	r.summary.SetCounter("saved", int64(res.Saved))

	if res.Failed > 0 {
		return res, fmt.Errorf("backup failed: %d of %d target(s) failed (%s)", res.Failed, res.Succeeded+res.Failed, strings.Join(failedNames, ", "))
	}
	return res, nil
}

func (r *Runner) runDry(ctx context.Context, spec Spec, targets []Target, schedules map[string]cronExpr, filterTarget string, now time.Time, res Result) (Result, error) {
	planned := 0
	for _, target := range targets {
		runnable, reason, err := r.checkTarget(ctx, target)
		if err != nil {
			res.Failed++
			res.Targets = append(res.Targets, TargetResult{Name: target.Name, Archive: target.Archive, Status: "failed", Err: err})
			r.summary.AddLinef("[FAIL] %s: %s", target.Name, err)
			continue
		}
		if !runnable {
			res.Skipped++
			res.Targets = append(res.Targets, TargetResult{Name: target.Name, Archive: target.Archive, Status: "skipped", Detail: reason})
			r.summary.AddLinef("[SKIP] %s (%s)", target.Name, reason)
			continue
		}
		proceed, gateStatus, gateDetail, warning, err := r.evaluateScheduleAndDelay(ctx, spec, target, schedules, now)
		if err != nil {
			res.Failed++
			res.Targets = append(res.Targets, TargetResult{Name: target.Name, Archive: target.Archive, Status: "failed", Err: err})
			r.summary.AddLinef("[FAIL] %s: %s", target.Name, err)
			continue
		}
		if warning != "" {
			r.summary.AddWarning(warning)
		}
		if !proceed {
			if gateStatus == "delayed" {
				res.Delayed++
				r.summary.AddLinef("[DELAY] %s (%s)", target.Name, gateDetail)
			} else {
				res.Skipped++
				r.summary.AddLinef("[SKIP] %s (%s)", target.Name, gateDetail)
			}
			res.Targets = append(res.Targets, TargetResult{Name: target.Name, Archive: target.Archive, Status: gateStatus, Detail: gateDetail})
			continue
		}
		planned++
		res.Targets = append(res.Targets, TargetResult{Name: target.Name, Archive: target.Archive, Status: "planned", Detail: reason})
		r.summary.AddLinef("would back up %s -> %s", target.Name, filepath.Join(res.DestDir, target.Archive))
	}
	if filterTarget == "" && spec.KeepDays > 0 {
		oldDirs, err := findExpiredDirs(spec.Dest, spec.KeepDays, now)
		if err != nil {
			return res, err
		}
		r.summary.SetField("prune", fmt.Sprintf("dry run: would remove %d backup(s) older than %d days", len(oldDirs), spec.KeepDays))
	}
	r.summary.SetCounter("planned", int64(planned))
	r.summary.SetCounter("skipped", int64(res.Skipped))
	r.summary.SetCounter("delayed", int64(res.Delayed))
	r.summary.SetCounter("failed", int64(res.Failed))
	if res.Failed > 0 {
		return res, fmt.Errorf("backup dry run: %d target(s) failed preflight checks", res.Failed)
	}
	return res, nil
}

func selectTargets(targets []Target, filter string) ([]Target, error) {
	if filter == "" {
		return targets, nil
	}
	for _, t := range targets {
		if t.Name == filter {
			return []Target{t}, nil
		}
	}
	return nil, fmt.Errorf("backup target %q not found", filter)
}

func (r *Runner) ensureMounted(ctx context.Context, spec Spec) error {
	var lastErr error
	for attempt := 1; attempt <= spec.MountRetries; attempt++ {
		mounted, err := r.mount.IsMounted(ctx, spec.MountPoint)
		if err == nil && mounted {
			return nil
		}
		if err != nil {
			lastErr = err
		} else {
			lastErr = fmt.Errorf("backup destination %s is not mounted", spec.MountPoint)
		}
		if attempt < spec.MountRetries {
			slog.Warn("backup destination not mounted, retrying", "mount_point", spec.MountPoint, "attempt", attempt, "max_attempts", spec.MountRetries, "error", lastErr)
			if err := r.sleep(ctx, spec.MountRetryDelay); err != nil {
				return err
			}
		}
	}
	return fmt.Errorf("%w after %d attempts", lastErr, spec.MountRetries)
}

func (r *Runner) checkTarget(ctx context.Context, t Target) (bool, string, error) {
	if t.DockerPostgres != nil {
		running, err := r.containerRunning(ctx, t.DockerPostgres.Container)
		if err != nil {
			if t.Optional {
				return false, "docker unavailable", nil
			}
			return false, "", err
		}
		if !running {
			if t.Optional {
				return false, fmt.Sprintf("container %s not running", t.DockerPostgres.Container), nil
			}
			return false, "", fmt.Errorf("container %s is not running", t.DockerPostgres.Container)
		}
		return true, "", nil
	}
	_, _, _, _, ok, reason, err := resolveFilesystemInputs(t)
	return ok, reason, err
}

func (r *Runner) runTarget(ctx context.Context, spec Spec, t Target, schedules map[string]cronExpr, stageDir, destDir string, now time.Time) TargetResult {
	start := r.now()
	tr := TargetResult{Name: t.Name, Archive: t.Archive}
	proceed, gateStatus, gateDetail, warning, err := r.evaluateScheduleAndDelay(ctx, spec, t, schedules, now)
	if err != nil {
		tr.Status = "failed"
		tr.Err = err
		tr.Duration = r.now().Sub(start)
		return tr
	}
	if warning != "" {
		r.summary.AddWarning(warning)
		slog.Warn(warning, "target", t.Name)
	}
	if !proceed {
		tr.Status = gateStatus
		tr.Detail = gateDetail
		tr.Duration = r.now().Sub(start)
		return tr
	}
	stagedArchive := filepath.Join(stageDir, t.Archive)

	var (
		skipped  bool
		skipWhy  string
		attempts int
		size     int64
	)
	if t.DockerPostgres != nil {
		skipped, skipWhy, attempts, size, err = r.runDockerPostgres(ctx, spec, t, stagedArchive)
	} else {
		skipped, skipWhy, attempts, size, err = r.runFilesystemTarget(ctx, spec, t, stageDir, stagedArchive)
	}
	tr.Attempts = attempts
	if err != nil {
		tr.Status = "failed"
		tr.Err = err
		tr.Duration = r.now().Sub(start)
		return tr
	}
	if skipped {
		tr.Status = "skipped"
		tr.Detail = skipWhy
		tr.Duration = r.now().Sub(start)
		return tr
	}

	finalPath := filepath.Join(destDir, t.Archive)
	if err := r.copyFileAtomic(stagedArchive, finalPath); err != nil {
		tr.Status = "failed"
		tr.Err = fmt.Errorf("save archive to %s: %w", finalPath, err)
		tr.Duration = r.now().Sub(start)
		return tr
	}
	tr.Status = "ok"
	tr.Bytes = size
	tr.Duration = r.now().Sub(start)
	return tr
}

func (r *Runner) containerRunning(ctx context.Context, container string) (bool, error) {
	out, err := r.cmd.Run(ctx, "docker", "ps", "--filter", fmt.Sprintf("name=^%s$", container), "--filter", "status=running", "-q")
	if err != nil {
		return false, fmt.Errorf("check docker container %s: %w (%s)", container, err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)) != "", nil
}

func (r *Runner) runDockerPostgres(ctx context.Context, spec Spec, t Target, stagedArchive string) (bool, string, int, int64, error) {
	pg := t.DockerPostgres
	running, err := r.containerRunning(ctx, pg.Container)
	if err != nil {
		if t.Optional {
			return true, "docker unavailable", 0, 0, nil
		}
		return false, "", 0, 0, err
	}
	if !running {
		if t.Optional {
			return true, fmt.Sprintf("container %s not running", pg.Container), 0, 0, nil
		}
		return false, "", 0, 0, fmt.Errorf("container %s is not running", pg.Container)
	}

	var args []string
	if pg.Database != "" {
		if pg.User != "" {
			args = []string{"exec", pg.Container, "pg_dump", "--clean", "--if-exists", "-U", pg.User, pg.Database}
		} else {
			args = []string{"exec", pg.Container, "sh", "-c", `pg_dump --clean --if-exists -U "${POSTGRES_USER:-postgres}" "$1"`, "sh", pg.Database}
		}
	} else {
		if pg.User != "" {
			args = []string{"exec", pg.Container, "pg_dumpall", "--clean", "--if-exists", "-U", pg.User}
		} else {
			args = []string{"exec", pg.Container, "sh", "-c", `pg_dumpall --clean --if-exists -U "${POSTGRES_USER:-postgres}"`}
		}
	}

	var lastErr error
	for attempt := 1; attempt <= spec.RetryAttempts; attempt++ {
		if size, err := r.streamGzip(ctx, stagedArchive, "docker", args...); err == nil {
			return false, "", attempt, size, nil
		} else {
			lastErr = err
		}
		if attempt < spec.RetryAttempts {
			delay := time.Duration(attempt) * spec.RetryDelay
			slog.Warn("postgres backup attempt failed, retrying", "target", t.Name, "container", pg.Container, "attempt", attempt, "max_attempts", spec.RetryAttempts, "delay", delay, "error", lastErr)
			if err := r.sleep(ctx, delay); err != nil {
				return false, "", attempt, 0, err
			}
		}
	}
	return false, "", spec.RetryAttempts, 0, fmt.Errorf("docker postgres %s failed after %d attempts: %w", pg.Container, spec.RetryAttempts, lastErr)
}

func (r *Runner) streamGzip(ctx context.Context, destFile, name string, args ...string) (int64, error) {
	f, err := r.fs.OpenFile(destFile, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return 0, err
	}
	gw := gzip.NewWriter(f)
	stderr, cmdErr := r.cmd.Stream(ctx, gw, name, args...)
	gwErr := gw.Close()
	info, statErr := f.Stat()
	closeErr := f.Close()
	if cmdErr != nil {
		msg := strings.TrimSpace(string(stderr))
		if msg != "" {
			return 0, fmt.Errorf("%w: %s", cmdErr, msg)
		}
		return 0, cmdErr
	}
	if err := errors.Join(gwErr, statErr, closeErr); err != nil {
		return 0, err
	}
	return info.Size(), nil
}

func (r *Runner) runFilesystemTarget(ctx context.Context, spec Spec, t Target, stageDir, stagedArchive string) (skipped bool, reason string, attempts int, size int64, retErr error) {
	dir, dbs, files, paths, ok, reason, err := resolveFilesystemInputs(t)
	if err != nil {
		return false, "", 0, 0, err
	}
	if !ok {
		return true, reason, 0, 0, nil
	}

	if t.StopContainer != "" {
		running, err := r.containerRunning(ctx, t.StopContainer)
		if err != nil {
			return false, "", 0, 0, err
		}
		if running {
			if out, err := r.cmd.Run(ctx, "docker", "stop", t.StopContainer); err != nil {
				return false, "", 0, 0, fmt.Errorf("stop container %s: %w (%s)", t.StopContainer, err, strings.TrimSpace(string(out)))
			}
			slog.Info("stopped container for backup", "target", t.Name, "container", t.StopContainer)
			defer func() {
				if out, err := r.cmd.Run(context.WithoutCancel(ctx), "docker", "start", t.StopContainer); err != nil {
					slog.Error("failed to restart container after backup", "target", t.Name, "container", t.StopContainer, "error", err)
					retErr = errors.Join(retErr, fmt.Errorf("restart container %s: %w (%s)", t.StopContainer, err, strings.TrimSpace(string(out))))
					return
				}
				slog.Info("restarted container after backup", "target", t.Name, "container", t.StopContainer)
			}()
		}
	}

	var snapshots []archiveEntry
	maxAttempts := 1
	for i, dbPath := range dbs {
		snapFile, attempts, err := r.sqliteBackup(ctx, spec, t.Name, dbPath, stageDir, i)
		if err != nil {
			return false, "", attempts, 0, err
		}
		if attempts > maxAttempts {
			maxAttempts = attempts
		}
		arcPath := filepath.Base(dbPath)
		if dir != "" {
			if rel, relErr := filepath.Rel(dir, dbPath); relErr == nil && !strings.HasPrefix(rel, "..") {
				arcPath = filepath.ToSlash(rel)
			}
		}
		snapshots = append(snapshots, archiveEntry{archivePath: arcPath, diskPath: snapFile})
	}

	size, err = r.buildTarGz(stagedArchive, dir, snapshots, files, paths, t.Excludes)
	if err != nil {
		return false, "", maxAttempts, 0, fmt.Errorf("create archive %s: %w", t.Archive, err)
	}
	return false, "", maxAttempts, size, nil
}

func (r *Runner) sqliteBackup(ctx context.Context, spec Spec, targetName, src, stageDir string, idx int) (string, int, error) {
	timeoutMS := spec.SQLiteTimeout.Milliseconds()
	var lastErr error
	for attempt := 1; attempt <= spec.RetryAttempts; attempt++ {
		dst := filepath.Join(stageDir, fmt.Sprintf("sqlite-%s-%d-%d-%s", targetName, idx, attempt, filepath.Base(src)))
		out, err := r.cmd.Run(ctx, "sqlite3",
			"-cmd", fmt.Sprintf(".timeout %d", timeoutMS),
			src,
			fmt.Sprintf(".backup '%s'", dst),
		)
		if err == nil {
			return dst, attempt, nil
		}
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			lastErr = fmt.Errorf("%w: %s", err, msg)
		} else {
			lastErr = err
		}
		if attempt < spec.RetryAttempts {
			delay := time.Duration(attempt) * spec.RetryDelay
			slog.Warn("sqlite backup attempt failed, retrying", "target", targetName, "db", src, "attempt", attempt, "max_attempts", spec.RetryAttempts, "delay", delay, "error", lastErr)
			if err := r.sleep(ctx, delay); err != nil {
				return "", attempt, err
			}
		}
	}
	return "", spec.RetryAttempts, fmt.Errorf("sqlite3 .backup %s failed after %d attempts: %w", src, spec.RetryAttempts, lastErr)
}

func resolveFilesystemInputs(t Target) (dir string, dbs, files, paths []string, ok bool, reason string, err error) {
	if t.Dir != "" {
		info, statErr := os.Stat(t.Dir)
		if statErr != nil {
			if os.IsNotExist(statErr) && t.Optional {
				return "", nil, nil, nil, false, fmt.Sprintf("directory %s not found", t.Dir), nil
			}
			return "", nil, nil, nil, false, "", fmt.Errorf("stat dir %s: %w", t.Dir, statErr)
		}
		if !info.IsDir() {
			return "", nil, nil, nil, false, "", fmt.Errorf("path %s is not a directory", t.Dir)
		}
		dir = filepath.Clean(t.Dir)
	}

	for _, pattern := range t.SQLite {
		matches, globErr := filepath.Glob(pattern)
		if globErr != nil {
			return "", nil, nil, nil, false, "", fmt.Errorf("sqlite glob %q: %w", pattern, globErr)
		}
		slices.Sort(matches)
		matchedFiles := 0
		for _, m := range matches {
			info, statErr := os.Stat(m)
			if statErr != nil {
				return "", nil, nil, nil, false, "", fmt.Errorf("stat sqlite %s: %w", m, statErr)
			}
			if !info.IsDir() {
				dbs = append(dbs, filepath.Clean(m))
				matchedFiles++
			}
		}
		if matchedFiles == 0 && !t.Optional {
			return "", nil, nil, nil, false, "", fmt.Errorf("sqlite path %q matched no files", pattern)
		}
	}

	for _, f := range t.Files {
		info, statErr := os.Stat(f)
		if statErr != nil {
			if os.IsNotExist(statErr) && t.Optional {
				continue
			}
			return "", nil, nil, nil, false, "", fmt.Errorf("stat file %s: %w", f, statErr)
		}
		if info.IsDir() {
			return "", nil, nil, nil, false, "", fmt.Errorf("file %s is a directory", f)
		}
		files = append(files, filepath.Clean(f))
	}

	for _, p := range t.Paths {
		if _, statErr := os.Lstat(p); statErr != nil {
			if os.IsNotExist(statErr) && t.Optional {
				continue
			}
			return "", nil, nil, nil, false, "", fmt.Errorf("stat path %s: %w", p, statErr)
		}
		paths = append(paths, filepath.Clean(p))
	}

	if dir == "" && len(dbs) == 0 && len(files) == 0 && len(paths) == 0 {
		return "", nil, nil, nil, false, "no source paths present", nil
	}
	return dir, dbs, files, paths, true, "", nil
}

func (r *Runner) evaluateScheduleAndDelay(ctx context.Context, spec Spec, t Target, schedules map[string]cronExpr, now time.Time) (proceed bool, status, detail, warning string, err error) {
	var dueAt time.Time
	if c, hasCron := schedules[t.Name]; hasCron {
		var found bool
		dueAt, found = c.lastScheduledUTC(now)
		if !found {
			return false, "skipped", fmt.Sprintf("no scheduled run found for %q", t.Schedule), "", nil
		}
		latestMod, hasArchive, statErr := latestArchiveModTime(spec.Dest, t.Archive)
		if statErr != nil {
			return false, "", "", "", statErr
		}
		if hasArchive && !latestMod.Before(dueAt) {
			return false, "skipped", fmt.Sprintf("not due yet (last backup %s, due %s)", latestMod.UTC().Format("2006-01-02 15:04 UTC"), dueAt.Format("2006-01-02 15:04 UTC")), "", nil
		}
	}

	if strings.TrimSpace(t.DelayIf) != "" {
		if _, cmdErr := r.cmd.Run(ctx, "sh", "-c", t.DelayIf); cmdErr == nil {
			if t.MaxDelay > 0 && !dueAt.IsZero() && now.Sub(dueAt) >= t.MaxDelay {
				return true, "", "", fmt.Sprintf("%s exceeded max_delay (%s); forcing backup", t.Name, t.MaxDelay), nil
			}
			return false, "delayed", "delayed by delay_if", "", nil
		}
	}
	return true, "", "", "", nil
}

func latestArchiveModTime(destRoot, archive string) (time.Time, bool, error) {
	entries, err := os.ReadDir(destRoot)
	if err != nil {
		if os.IsNotExist(err) {
			return time.Time{}, false, nil
		}
		return time.Time{}, false, err
	}
	var latest time.Time
	found := false
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if _, parseErr := time.Parse("2006-01-02", e.Name()); parseErr != nil {
			continue
		}
		info, statErr := os.Stat(filepath.Join(destRoot, e.Name(), archive))
		if statErr != nil {
			if os.IsNotExist(statErr) {
				continue
			}
			return time.Time{}, false, statErr
		}
		if !found || info.ModTime().After(latest) {
			latest = info.ModTime()
			found = true
		}
	}
	return latest, found, nil
}

func (r *Runner) maybePrune(spec Spec, filterTarget string, now time.Time, res *Result) string {
	if res.Failed > 0 {
		return "skipped due to failed target(s)"
	}
	if res.Delayed > 0 {
		return "skipped due to delayed target(s)"
	}
	if filterTarget != "" {
		return "skipped due to --target filter"
	}
	if spec.KeepDays == 0 {
		return "disabled"
	}
	oldDirs, err := findExpiredDirs(spec.Dest, spec.KeepDays, now)
	if err != nil {
		r.summary.AddWarning(fmt.Sprintf("prune scan failed: %s", err))
		return fmt.Sprintf("error: %s", err)
	}
	for _, dir := range oldDirs {
		if err := os.RemoveAll(dir); err != nil {
			r.summary.AddWarning(fmt.Sprintf("prune remove %s failed: %s", dir, err))
			continue
		}
		res.Pruned++
	}
	return fmt.Sprintf("removed %d backup(s) older than %d days", res.Pruned, spec.KeepDays)
}

func findExpiredDirs(destRoot string, keepDays int, now time.Time) ([]string, error) {
	entries, err := os.ReadDir(destRoot)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	cutoff := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, -keepDays)
	var expired []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		day, err := time.Parse("2006-01-02", e.Name())
		if err != nil {
			continue
		}
		if day.Before(cutoff) {
			expired = append(expired, filepath.Join(destRoot, e.Name()))
		}
	}
	slices.Sort(expired)
	return expired, nil
}
