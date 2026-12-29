package backup_test

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/dowhaus/gofig/internal/backup"
)

type fakeSummary struct {
	lines    []string
	warnings []string
	counters map[string]int64
	fields   map[string]any
}

func newFakeSummary() *fakeSummary {
	return &fakeSummary{
		counters: make(map[string]int64),
		fields:   make(map[string]any),
	}
}

func (s *fakeSummary) AddLine(line string) { s.lines = append(s.lines, line) }
func (s *fakeSummary) AddLinef(f string, args ...any) {
	s.lines = append(s.lines, fmt.Sprintf(f, args...))
}
func (s *fakeSummary) AddWarning(msg string)        { s.warnings = append(s.warnings, msg) }
func (s *fakeSummary) SetCounter(k string, v int64) { s.counters[k] = v }
func (s *fakeSummary) SetField(k string, v any)     { s.fields[k] = v }

type fakeCmd struct {
	runFn    func(ctx context.Context, name string, args ...string) ([]byte, error)
	streamFn func(ctx context.Context, stdout io.Writer, name string, args ...string) ([]byte, error)
}

func (f fakeCmd) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	if f.runFn != nil {
		return f.runFn(ctx, name, args...)
	}
	return nil, nil
}

func (f fakeCmd) Stream(ctx context.Context, stdout io.Writer, name string, args ...string) ([]byte, error) {
	if f.streamFn != nil {
		return f.streamFn(ctx, stdout, name, args...)
	}
	return nil, nil
}

type fakeMount struct {
	fn func(ctx context.Context, path string) (bool, error)
}

func (f fakeMount) IsMounted(ctx context.Context, path string) (bool, error) {
	return f.fn(ctx, path)
}

func noSleep(context.Context, time.Duration) error { return nil }

func fixedClock(t time.Time) func() time.Time {
	return func() time.Time { return t }
}

func readTarNames(t *testing.T, path string) map[string]string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatalf("gzip %s: %v", path, err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	out := make(map[string]string)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("tar %s: %v", path, err)
		}
		if hdr.Typeflag == tar.TypeSymlink {
			out[hdr.Name] = "->" + hdr.Linkname
			continue
		}
		if hdr.Typeflag == tar.TypeDir {
			out[hdr.Name] = "<dir>"
			continue
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			t.Fatalf("read tar entry %s: %v", hdr.Name, err)
		}
		out[hdr.Name] = string(data)
	}
	return out
}

func TestSpecValidateAndLoadFile(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		spec backup.Spec
		want string
	}{
		{name: "missing dest", spec: backup.Spec{}, want: "dest is required"},
		{name: "negative keep_days", spec: backup.Spec{Dest: "/d", KeepDays: -1}, want: "keep_days"},
		{name: "negative sqlite_timeout", spec: backup.Spec{Dest: "/d", SQLiteTimeout: -time.Second}, want: "sqlite_timeout"},
		{name: "negative retry_attempts", spec: backup.Spec{Dest: "/d", RetryAttempts: -1}, want: "retry_attempts"},
		{name: "negative retry_delay", spec: backup.Spec{Dest: "/d", RetryDelay: -time.Second}, want: "retry_delay"},
		{name: "negative mount_retries", spec: backup.Spec{Dest: "/d", MountRetries: -1}, want: "mount_retries"},
		{name: "negative mount_retry_delay", spec: backup.Spec{Dest: "/d", MountRetryDelay: -time.Second}, want: "mount_retry_delay"},
		{name: "empty target name", spec: backup.Spec{Dest: "/d", Targets: []backup.Target{{Archive: "a.tar.gz", Dir: "/x"}}}, want: "target name is required"},
		{name: "empty archive", spec: backup.Spec{Dest: "/d", Targets: []backup.Target{{Name: "a", Dir: "/x"}}}, want: "archive is required"},
		{name: "nested archive", spec: backup.Spec{Dest: "/d", Targets: []backup.Target{{Name: "a", Archive: "sub/a.tar.gz", Dir: "/x"}}}, want: "plain filename"},
		{name: "dot archive", spec: backup.Spec{Dest: "/d", Targets: []backup.Target{{Name: "a", Archive: ".", Dir: "/x"}}}, want: "plain filename"},
		{name: "docker missing container", spec: backup.Spec{Dest: "/d", Targets: []backup.Target{{Name: "pg", Archive: "pg.sql.gz", DockerPostgres: &backup.DockerPostgres{}}}}, want: "container is required"},
		{name: "docker mixed with dir", spec: backup.Spec{Dest: "/d", Targets: []backup.Target{{Name: "pg", Archive: "pg.sql.gz", Dir: "/x", DockerPostgres: &backup.DockerPostgres{Container: "c"}}}}, want: "cannot be combined"},
		{name: "docker mixed with stop_container", spec: backup.Spec{Dest: "/d", Targets: []backup.Target{{Name: "pg", Archive: "pg.sql.gz", StopContainer: "c", DockerPostgres: &backup.DockerPostgres{Container: "c"}}}}, want: "stop_container cannot be combined"},
		{name: "no sources", spec: backup.Spec{Dest: "/d", Targets: []backup.Target{{Name: "a", Archive: "a.tar.gz"}}}, want: "at least one"},
		{name: "duplicate target", spec: backup.Spec{Dest: "/d", Targets: []backup.Target{
			{Name: "a", Archive: "a.tar.gz", Dir: "/x"},
			{Name: "a", Archive: "b.tar.gz", Dir: "/y"},
		}}, want: "duplicate target"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := tc.spec.Validate()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want substring %q", err, tc.want)
			}
		})
	}

	dir := t.TempDir()
	if _, err := backup.LoadFile(filepath.Join(dir, "missing.yaml")); err == nil {
		t.Fatal("expected missing file error")
	}
	badYAML := filepath.Join(dir, "bad.yaml")
	if err := os.WriteFile(badYAML, []byte("dest: [\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := backup.LoadFile(badYAML); err == nil {
		t.Fatal("expected yaml parse error")
	}
	invalidSpec := filepath.Join(dir, "invalid.yaml")
	if err := os.WriteFile(invalidSpec, []byte("keep_days: 7\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := backup.LoadFile(invalidSpec); err == nil {
		t.Fatal("expected validation error")
	}
	goodSpec := filepath.Join(dir, "good.yaml")
	if err := os.WriteFile(goodSpec, []byte("dest: /mnt/nas/host\nkeep_days: 14\ntargets:\n  - name: app\n    archive: app.tar.gz\n    dir: /srv/app\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := backup.LoadFile(goodSpec)
	if err != nil {
		t.Fatalf("LoadFile: %v", err)
	}
	if loaded.Dest != "/mnt/nas/host" || loaded.KeepDays != 14 || len(loaded.Targets) != 1 {
		t.Fatalf("unexpected spec: %+v", loaded)
	}
}

func TestNextRunUTC(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 28, 3, 0, 0, 0, time.UTC)
	if got := backup.NextRunUTC("", now); got != "" {
		t.Fatalf("empty schedule: got %q", got)
	}
	if got := backup.NextRunUTC("15 4 * * *", now); got != "2026-12-28 04:15 UTC (cron: 15 4 * * *)" {
		t.Fatalf("before run: got %q", got)
	}
	after := time.Date(2026, 12, 28, 4, 15, 0, 0, time.UTC)
	if got := backup.NextRunUTC("15 04 * * *", after); got != "2026-12-29 04:15 UTC (cron: 15 04 * * *)" {
		t.Fatalf("at/after run: got %q", got)
	}
	if got := backup.NextRunUTC("*/30 * * * *", now); got != "cron: */30 * * * * (UTC)" {
		t.Fatalf("non-daily: got %q", got)
	}
}

func TestProcMountChecker(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	mountInfo := filepath.Join(dir, "mountinfo")
	content := "22 1 0:21 / /mnt/nas/server_backups rw,relatime - nfs4 nas:/server_backups rw\n" +
		"23 1 0:22 / /mnt/with\\040space rw - ext4 /dev/sda1 rw\n"
	if err := os.WriteFile(mountInfo, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	checker := backup.NewProcMountChecker(mountInfo)
	ok, err := checker.IsMounted(context.Background(), "/mnt/nas/server_backups/")
	if err != nil || !ok {
		t.Fatalf("expected mounted, got ok=%v err=%v", ok, err)
	}
	ok, err = checker.IsMounted(context.Background(), "/mnt/with space")
	if err != nil || !ok {
		t.Fatalf("expected escaped mount, got ok=%v err=%v", ok, err)
	}
	ok, err = checker.IsMounted(context.Background(), "/mnt/not-mounted")
	if err != nil || ok {
		t.Fatalf("expected unmounted, got ok=%v err=%v", ok, err)
	}

	missing := backup.NewProcMountChecker(filepath.Join(dir, "missing"))
	if _, err := missing.IsMounted(context.Background(), dir); err == nil {
		t.Fatal("expected error for missing mountinfo")
	}

	// Default mountinfo path should succeed on Linux for "/".
	def := backup.NewProcMountChecker("")
	if ok, err := def.IsMounted(context.Background(), "/"); err != nil || !ok {
		t.Fatalf("expected / mounted on Linux, got ok=%v err=%v", ok, err)
	}
}

func TestRunFilesystemSQLiteDockerAndPruning(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	dest := filepath.Join(root, "nas", "mini-server")

	// Set up realistic service directories, symlinks, special FIFO, and files.
	appDir := filepath.Join(root, "srv", "app")
	if err := os.MkdirAll(filepath.Join(appDir, "cache"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(appDir, "app.db"), []byte("raw-unlocked-db"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(appDir, "app.db-wal"), []byte("wal"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(appDir, "config.yaml"), []byte("key: val\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(appDir, "cache", "tmp.bin"), []byte("skipme"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("config.yaml", filepath.Join(appDir, "link.yaml")); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(appDir, "pipe.fifo"), 0o600); err != nil {
		t.Fatal(err)
	}

	extraFile := filepath.Join(root, "Preferences.xml")
	if err := os.WriteFile(extraFile, []byte("<prefs/>"), 0o600); err != nil {
		t.Fatal(err)
	}
	stateDir := filepath.Join(root, "etc", "gofig")
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stateDir, "id"), []byte("uuid-1"), 0o600); err != nil {
		t.Fatal(err)
	}
	stateFile := filepath.Join(root, "srv", "immich.env")
	if err := os.WriteFile(stateFile, []byte("SECRET=1"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Pre-populate old backup dirs + a non-date file and non-date dir to test pruning.
	oldDir := filepath.Join(dest, "2026-12-01")
	keepDir := filepath.Join(dest, "2026-12-20")
	otherDir := filepath.Join(dest, "notes")
	for _, d := range []string{oldDir, keepDir, otherDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dest, ".DS_Store"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	sqliteCalls := 0
	pgCalls := 0
	cmd := fakeCmd{
		runFn: func(_ context.Context, name string, args ...string) ([]byte, error) {
			if name == "docker" && len(args) > 0 && args[0] == "ps" {
				if slices.Contains(args, "name=^immich-postgres$") {
					return []byte("abc123\n"), nil
				}
				return nil, nil
			}
			if name == "sqlite3" {
				sqliteCalls++
				if sqliteCalls == 1 {
					return []byte("Error: database is locked\n"), errors.New("exit status 1")
				}
				// Extract dst from ".backup '<dst>'"
				backupArg := args[len(args)-1]
				dst := strings.TrimSuffix(strings.TrimPrefix(backupArg, ".backup '"), "'")
				if err := os.WriteFile(dst, []byte("consistent-snapshot"), 0o600); err != nil {
					return nil, err
				}
				return nil, nil
			}
			return nil, fmt.Errorf("unexpected cmd %s %v", name, args)
		},
		streamFn: func(_ context.Context, stdout io.Writer, name string, args ...string) ([]byte, error) {
			pgCalls++
			if pgCalls == 1 {
				return []byte("pg_dumpall: connection reset"), errors.New("exit status 1")
			}
			_, err := stdout.Write([]byte("-- sql dump " + strings.Repeat("x", 2048)))
			return nil, err
		},
	}

	spec := backup.Spec{
		Host:       "mini-server",
		Dest:       dest,
		MountPoint: "/mnt/nas",
		KeepDays:   14,
		Schedule:   "15 4 * * *",
		Targets: []backup.Target{
			{Name: "immich", Archive: "immich-db.sql.gz", Optional: true, DockerPostgres: &backup.DockerPostgres{Container: "immich-postgres"}},
			{Name: "stopped-pg", Archive: "stopped.sql.gz", Optional: true, DockerPostgres: &backup.DockerPostgres{Container: "stopped"}},
			{Name: "app", Archive: "app-data.tar.gz", Dir: appDir, SQLite: []string{filepath.Join(appDir, "*.db")}, Excludes: []string{"", "cache", "*.tmp"}},
			{Name: "prefs", Archive: "prefs.tar.gz", Files: []string{extraFile, filepath.Join(root, "missing.xml")}, Optional: true},
			{Name: "state", Archive: "host-state.tar.gz", Paths: []string{stateDir, stateFile, filepath.Join(root, "missing-path")}, Optional: true},
			{Name: "missing-opt", Archive: "missing.tar.gz", Dir: filepath.Join(root, "nope"), Optional: true},
		},
	}

	now := time.Date(2026, 12, 28, 4, 15, 0, 0, time.UTC)
	sum := newFakeSummary()
	r := backup.New(
		backup.WithUpdate(true),
		backup.WithSummary(sum),
		backup.WithCommandRunner(cmd),
		backup.WithMountChecker(fakeMount{fn: func(context.Context, string) (bool, error) { return true, nil }}),
		backup.WithClock(fixedClock(now)),
		backup.WithSleep(noSleep),
	)

	res, err := r.Run(context.Background(), spec, "")
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Succeeded != 4 || res.Skipped != 2 || res.Failed != 0 || res.Saved != 4 || res.Pruned != 1 {
		t.Fatalf("unexpected result: %+v", res)
	}
	if len(sum.warnings) != 2 {
		t.Fatalf("expected 2 retry recovery warnings, got %v", sum.warnings)
	}

	// Verify oldDir pruned, keepDir & otherDir preserved.
	if _, err := os.Stat(oldDir); !os.IsNotExist(err) {
		t.Fatalf("expected %s pruned", oldDir)
	}
	for _, kept := range []string{keepDir, otherDir} {
		if _, err := os.Stat(kept); err != nil {
			t.Fatalf("expected %s kept: %v", kept, err)
		}
	}

	// Verify tar contents of app-data.tar.gz: consistent snapshot, no -wal, no cache, symlink preserved, fifo skipped.
	entries := readTarNames(t, filepath.Join(res.DestDir, "app-data.tar.gz"))
	if entries["app.db"] != "consistent-snapshot" {
		t.Fatalf("expected consistent sqlite snapshot, got %q", entries["app.db"])
	}
	if _, hasWal := entries["app.db-wal"]; hasWal {
		t.Fatal("raw -wal should have been auto-excluded")
	}
	if _, hasCache := entries["cache/tmp.bin"]; hasCache {
		t.Fatal("cache should have been excluded")
	}
	if entries["link.yaml"] != "->config.yaml" {
		t.Fatalf("symlink not preserved: %+v", entries)
	}
	if _, hasFifo := entries["pipe.fifo"]; hasFifo {
		t.Fatal("fifo should have been skipped")
	}

	// Verify host-state.tar.gz preserved relative paths from /.
	stateEntries := readTarNames(t, filepath.Join(res.DestDir, "host-state.tar.gz"))
	wantIDKey := strings.TrimPrefix(filepath.ToSlash(filepath.Join(stateDir, "id")), "/")
	if stateEntries[wantIDKey] != "uuid-1" {
		t.Fatalf("missing %s in %+v", wantIDKey, stateEntries)
	}
}

func TestPartialFailureSavesSucceededAndSkipsPrune(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	dest := filepath.Join(root, "dest")
	oldDir := filepath.Join(dest, "2020-01-01")
	if err := os.MkdirAll(oldDir, 0o700); err != nil {
		t.Fatal(err)
	}

	goodDir := filepath.Join(root, "good")
	if err := os.MkdirAll(goodDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(goodDir, "a.txt"), []byte("ok"), 0o600); err != nil {
		t.Fatal(err)
	}
	lockedDB := filepath.Join(root, "locked.db")
	if err := os.WriteFile(lockedDB, []byte("db"), 0o600); err != nil {
		t.Fatal(err)
	}

	cmd := fakeCmd{
		runFn: func(context.Context, string, ...string) ([]byte, error) {
			return []byte("Error: database is locked"), errors.New("exit status 1")
		},
	}

	spec := backup.Spec{
		Dest:          dest,
		KeepDays:      14,
		RetryAttempts: 2,
		Targets: []backup.Target{
			{Name: "locked", Archive: "locked.tar.gz", SQLite: []string{lockedDB}},
			{Name: "good", Archive: "good.tar.gz", Dir: goodDir},
		},
	}

	sum := newFakeSummary()
	r := backup.New(
		backup.WithUpdate(true),
		backup.WithSummary(sum),
		backup.WithCommandRunner(cmd),
		backup.WithClock(fixedClock(time.Date(2026, 12, 28, 4, 15, 0, 0, time.UTC))),
		backup.WithSleep(noSleep),
	)

	res, err := r.Run(context.Background(), spec, "")
	if err == nil || !strings.Contains(err.Error(), "1 of 2 target(s) failed (locked)") {
		t.Fatalf("unexpected err: %v", err)
	}
	if res.Succeeded != 1 || res.Failed != 1 || res.Saved != 1 || res.Pruned != 0 {
		t.Fatalf("unexpected result: %+v", res)
	}
	if _, err := os.Stat(filepath.Join(res.DestDir, "good.tar.gz")); err != nil {
		t.Fatalf("expected good.tar.gz saved: %v", err)
	}
	if _, err := os.Stat(oldDir); err != nil {
		t.Fatalf("old backup must not be pruned on partial failure: %v", err)
	}
	if sum.fields["prune"] != "skipped due to failed target(s)" {
		t.Fatalf("unexpected prune field: %v", sum.fields["prune"])
	}
}

func TestDryRunAndTargetFilter(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	dest := filepath.Join(root, "dest")
	if err := os.MkdirAll(filepath.Join(dest, "2020-01-01"), 0o700); err != nil {
		t.Fatal(err)
	}
	srcDir := filepath.Join(root, "src")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}

	cmd := fakeCmd{
		runFn: func(_ context.Context, _ string, args ...string) ([]byte, error) {
			if slices.Contains(args, "name=^up$") {
				return []byte("cid\n"), nil
			}
			if slices.Contains(args, "name=^err$") {
				return []byte("daemon down"), errors.New("exit 1")
			}
			return nil, nil
		},
	}

	spec := backup.Spec{
		Dest:     dest,
		KeepDays: 14,
		Targets: []backup.Target{
			{Name: "pg-up", Archive: "up.sql.gz", DockerPostgres: &backup.DockerPostgres{Container: "up"}},
			{Name: "pg-opt-down", Archive: "down.sql.gz", Optional: true, DockerPostgres: &backup.DockerPostgres{Container: "down"}},
			{Name: "pg-opt-err", Archive: "err.sql.gz", Optional: true, DockerPostgres: &backup.DockerPostgres{Container: "err"}},
			{Name: "dir-ok", Archive: "dir.tar.gz", Dir: srcDir},
		},
	}

	sum := newFakeSummary()
	r := backup.New(
		backup.WithSummary(sum),
		backup.WithCommandRunner(cmd),
		backup.WithClock(fixedClock(time.Date(2026, 12, 28, 4, 15, 0, 0, time.UTC))),
	)
	res, err := r.Run(context.Background(), spec, "")
	if err != nil {
		t.Fatalf("dry run: %v", err)
	}
	if res.Skipped != 2 || sum.counters["planned"] != 2 {
		t.Fatalf("unexpected dry run: res=%+v counters=%+v", res, sum.counters)
	}
	if _, err := os.Stat(res.DestDir); !os.IsNotExist(err) {
		t.Fatal("dry run must not create destination directory")
	}

	// Unknown filter target errors.
	if _, err := r.Run(context.Background(), spec, "nonexistent"); err == nil {
		t.Fatal("expected unknown target error")
	}

	// Filtered update skips pruning.
	rUp := backup.New(
		backup.WithUpdate(true),
		backup.WithSummary(newFakeSummary()),
		backup.WithCommandRunner(cmd),
		backup.WithClock(fixedClock(time.Date(2026, 12, 28, 4, 15, 0, 0, time.UTC))),
	)
	if _, err := rUp.Run(context.Background(), spec, "dir-ok"); err != nil {
		t.Fatalf("filtered run: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dest, "2020-01-01")); err != nil {
		t.Fatal("filtered run should not prune old backups")
	}

	// Dry run preflight failure (required container down + required docker error).
	badSpec := backup.Spec{
		Dest: dest,
		Targets: []backup.Target{
			{Name: "req-down", Archive: "a.sql.gz", DockerPostgres: &backup.DockerPostgres{Container: "down"}},
			{Name: "req-err", Archive: "b.sql.gz", DockerPostgres: &backup.DockerPostgres{Container: "err"}},
		},
	}
	if _, err := r.Run(context.Background(), badSpec, ""); err == nil {
		t.Fatal("expected dry run preflight failure")
	}
}

func TestMountRetriesAndContextCancel(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	spec := backup.Spec{
		Dest:         filepath.Join(root, "dest"),
		MountPoint:   "/mnt/nas",
		MountRetries: 3,
		Targets:      []backup.Target{{Name: "a", Archive: "a.tar.gz", Optional: true, Dir: filepath.Join(root, "missing")}},
	}

	// Mount succeeds on attempt 2.
	calls := 0
	r := backup.New(
		backup.WithMountChecker(fakeMount{fn: func(context.Context, string) (bool, error) {
			calls++
			if calls == 1 {
				return false, nil
			}
			return true, nil
		}}),
		backup.WithSleep(noSleep),
	)
	if _, err := r.Run(context.Background(), spec, ""); err != nil {
		t.Fatalf("expected mount retry success: %v", err)
	}

	// Mount checker error exhausted.
	rFail := backup.New(
		backup.WithMountChecker(fakeMount{fn: func(context.Context, string) (bool, error) {
			return false, errors.New("proc error")
		}}),
		backup.WithSleep(noSleep),
	)
	if _, err := rFail.Run(context.Background(), spec, ""); err == nil || !strings.Contains(err.Error(), "after 3 attempts") {
		t.Fatalf("expected mount error, got %v", err)
	}

	// Context canceled during default sleep.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	rCancel := backup.New(
		backup.WithMountChecker(fakeMount{fn: func(context.Context, string) (bool, error) { return false, nil }}),
	)
	if _, err := rCancel.Run(ctx, spec, ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}

	// Default sleep completes when duration is tiny.
	shortSpec := spec
	shortSpec.MountRetries = 2
	shortSpec.MountRetryDelay = time.Millisecond
	calls = 0
	rShort := backup.New(
		backup.WithMountChecker(fakeMount{fn: func(context.Context, string) (bool, error) {
			calls++
			return calls > 1, nil
		}}),
	)
	if _, err := rShort.Run(context.Background(), shortSpec, ""); err != nil {
		t.Fatalf("expected short sleep success: %v", err)
	}
}

func TestEdgeCasesAndErrorPaths(t *testing.T) {
	root := t.TempDir()
	dest := filepath.Join(root, "dest")
	now := fixedClock(time.Date(2026, 12, 28, 4, 15, 0, 0, time.UTC))

	// Invalid spec fails immediately in Run.
	if _, err := backup.New().Run(context.Background(), backup.Spec{}, ""); err == nil {
		t.Fatal("expected invalid spec error")
	}

	// DockerPostgres argument variants (user/database combinations) + failures + cancel.
	var gotArgs [][]string
	pgCmd := fakeCmd{
		runFn: func(context.Context, string, ...string) ([]byte, error) { return []byte("cid\n"), nil },
		streamFn: func(_ context.Context, stdout io.Writer, _ string, args ...string) ([]byte, error) {
			gotArgs = append(gotArgs, args)
			_, err := stdout.Write([]byte("sql"))
			return nil, err
		},
	}
	pgSpec := backup.Spec{
		Dest: dest,
		Targets: []backup.Target{
			{Name: "pg1", Archive: "pg1.sql.gz", DockerPostgres: &backup.DockerPostgres{Container: "c", User: "u", Database: "db"}},
			{Name: "pg2", Archive: "pg2.sql.gz", DockerPostgres: &backup.DockerPostgres{Container: "c", Database: "db"}},
			{Name: "pg3", Archive: "pg3.sql.gz", DockerPostgres: &backup.DockerPostgres{Container: "c", User: "u"}},
		},
	}
	rPG := backup.New(backup.WithUpdate(true), backup.WithCommandRunner(pgCmd), backup.WithClock(now), backup.WithSleep(noSleep))
	if _, err := rPG.Run(context.Background(), pgSpec, ""); err != nil {
		t.Fatalf("pg variants: %v", err)
	}
	if len(gotArgs) != 3 {
		t.Fatalf("expected 3 pg dumps, got %d", len(gotArgs))
	}

	// DockerPostgres required error + optional docker error + exhausted retries + sleep error.
	pgErrCmd := fakeCmd{
		runFn: func(_ context.Context, _ string, args ...string) ([]byte, error) {
			if slices.Contains(args, "name=^err$") {
				return []byte("no docker"), errors.New("exit 1")
			}
			if slices.Contains(args, "name=^down$") {
				return nil, nil
			}
			return []byte("cid\n"), nil
		},
		streamFn: func(context.Context, io.Writer, string, ...string) ([]byte, error) {
			return nil, errors.New("boom")
		},
	}
	rPGErr := backup.New(
		backup.WithUpdate(true),
		backup.WithCommandRunner(pgErrCmd),
		backup.WithClock(now),
		backup.WithSleep(noSleep),
	)
	_, err := rPGErr.Run(context.Background(), backup.Spec{
		Dest:          dest,
		RetryAttempts: 2,
		Targets: []backup.Target{
			{Name: "opt-err", Archive: "a.sql.gz", Optional: true, DockerPostgres: &backup.DockerPostgres{Container: "err"}},
			{Name: "req-err", Archive: "b.sql.gz", DockerPostgres: &backup.DockerPostgres{Container: "err"}},
			{Name: "req-down", Archive: "c.sql.gz", DockerPostgres: &backup.DockerPostgres{Container: "down"}},
			{Name: "dump-fail", Archive: "d.sql.gz", DockerPostgres: &backup.DockerPostgres{Container: "up"}},
		},
	}, "")
	if err == nil {
		t.Fatal("expected pg errors")
	}

	// Sleep error during pg retry & sqlite retry.
	sleepFail := func(context.Context, time.Duration) error { return errors.New("canceled") }
	dbFile := filepath.Join(root, "x.db")
	if err := os.WriteFile(dbFile, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	rSleepFail := backup.New(
		backup.WithUpdate(true),
		backup.WithCommandRunner(fakeCmd{
			runFn: func(_ context.Context, name string, _ ...string) ([]byte, error) {
				if name == "docker" {
					return []byte("cid\n"), nil
				}
				return nil, errors.New("locked")
			},
			streamFn: func(context.Context, io.Writer, string, ...string) ([]byte, error) {
				return nil, errors.New("dump err")
			},
		}),
		backup.WithClock(now),
		backup.WithSleep(sleepFail),
	)
	if _, err := rSleepFail.Run(context.Background(), backup.Spec{
		Dest:          dest,
		RetryAttempts: 2,
		Targets: []backup.Target{
			{Name: "pg", Archive: "pg.sql.gz", DockerPostgres: &backup.DockerPostgres{Container: "up"}},
			{Name: "sq", Archive: "sq.tar.gz", SQLite: []string{dbFile}},
		},
	}, ""); err == nil {
		t.Fatal("expected retry sleep errors")
	}

	// Filesystem resolution error paths.
	notDir := filepath.Join(root, "notdir")
	if err := os.WriteFile(notDir, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	subDir := filepath.Join(root, "subdir")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	dangling := filepath.Join(root, "dangling.db")
	if err := os.Symlink(filepath.Join(root, "does-not-exist"), dangling); err != nil {
		t.Fatal(err)
	}
	fsBadTargets := []backup.Target{
		{Name: "t1", Archive: "t1.tar.gz", Dir: filepath.Join(root, "missing")},
		{Name: "t2", Archive: "t2.tar.gz", Dir: notDir},
		{Name: "t3", Archive: "t3.tar.gz", SQLite: []string{"[bad-glob"}},
		{Name: "t4", Archive: "t4.tar.gz", SQLite: []string{dangling}},
		{Name: "t5", Archive: "t5.tar.gz", SQLite: []string{filepath.Join(root, "no*.db")}},
		{Name: "t6", Archive: "t6.tar.gz", Files: []string{filepath.Join(root, "missing")}},
		{Name: "t7", Archive: "t7.tar.gz", Files: []string{subDir}},
		{Name: "t8", Archive: "t8.tar.gz", Paths: []string{filepath.Join(root, "missing")}},
		{Name: "t9", Archive: "t9.tar.gz", Optional: true, Files: []string{filepath.Join(root, "missing")}},
	}
	if _, err := backup.New(backup.WithUpdate(true), backup.WithClock(now)).Run(context.Background(), backup.Spec{
		Dest:    dest,
		Targets: fsBadTargets,
	}, ""); err == nil {
		t.Fatal("expected fs resolution errors")
	}

	// Save archive failure (dest is a regular file so MkdirAll fails).
	destFile := filepath.Join(root, "dest-is-file")
	if err := os.WriteFile(destFile, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := backup.New(backup.WithUpdate(true), backup.WithClock(now)).Run(context.Background(), backup.Spec{
		Dest:    destFile,
		Targets: []backup.Target{{Name: "ok", Archive: "ok.tar.gz", Dir: subDir}},
	}, ""); err == nil {
		t.Fatal("expected save failure when dest is a file")
	}
	// Dry-run findExpiredDirs error when dest is a regular file.
	if _, err := backup.New(backup.WithClock(now)).Run(context.Background(), backup.Spec{
		Dest:     destFile,
		KeepDays: 7,
		Targets:  []backup.Target{{Name: "ok", Archive: "ok.tar.gz", Dir: subDir}},
	}, ""); err == nil {
		t.Fatal("expected dry-run prune scan error")
	}

	// Staging dir creation failure via invalid TMPDIR.
	t.Setenv("TMPDIR", filepath.Join(root, "no-such-tmp"))
	if _, err := backup.New(backup.WithUpdate(true), backup.WithClock(now)).Run(context.Background(), backup.Spec{
		Dest:    dest,
		Targets: []backup.Target{{Name: "ok", Archive: "ok.tar.gz", Dir: subDir}},
	}, ""); err == nil {
		t.Fatal("expected staging dir error")
	}
}

func TestDefaultCommandRunnerAndPruneWarnings(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	dest := filepath.Join(root, "dest")
	now := fixedClock(time.Date(2026, 12, 28, 4, 15, 0, 0, time.UTC))

	// Exercise default execCommandRunner.Run and Stream by pointing to a nonexistent docker/sqlite3 failure or real command.
	// Calling docker ps on a non-existent container exercises execCommandRunner.Run cleanly.
	rDef := backup.New(backup.WithUpdate(true), backup.WithClock(now), backup.WithSleep(noSleep))
	_, _ = rDef.Run(context.Background(), backup.Spec{
		Dest:          dest,
		RetryAttempts: 1,
		Targets: []backup.Target{
			{Name: "pg", Archive: "pg.sql.gz", Optional: true, DockerPostgres: &backup.DockerPostgres{Container: "gofig-nonexistent-container-test"}},
		},
	}, "")

	// Exercise unreadable file in archive walk and read-only dest dir for CreateTemp/prune error.
	unreadableDir := filepath.Join(root, "unreadable")
	if err := os.MkdirAll(unreadableDir, 0o755); err != nil {
		t.Fatal(err)
	}
	secretFile := filepath.Join(unreadableDir, "secret.txt")
	if err := os.WriteFile(secretFile, []byte("nope"), 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(secretFile, 0o600) })
	if _, err := backup.New(backup.WithUpdate(true), backup.WithClock(now)).Run(context.Background(), backup.Spec{
		Dest:    dest,
		Targets: []backup.Target{{Name: "unreadable", Archive: "u.tar.gz", Dir: unreadableDir}},
	}, ""); err == nil {
		t.Fatal("expected error reading 0000 file")
	}

	// Read-only dest/2026-12-28 dir triggers CreateTemp error in copyFileAtomic.
	roDest := filepath.Join(root, "rodest")
	roDay := filepath.Join(roDest, "2026-12-28")
	if err := os.MkdirAll(roDay, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(roDay, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(roDay, 0o700) })
	goodDir := filepath.Join(root, "good")
	if err := os.MkdirAll(goodDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := backup.New(backup.WithUpdate(true), backup.WithClock(now)).Run(context.Background(), backup.Spec{
		Dest:    roDest,
		Targets: []backup.Target{{Name: "good", Archive: "g.tar.gz", Dir: goodDir}},
	}, ""); err == nil {
		t.Fatal("expected copyFileAtomic error on read-only dir")
	}

	// Read-only expired subdir triggers prune warning.
	pruneDest := filepath.Join(root, "prunedest")
	lockedOld := filepath.Join(pruneDest, "2020-01-01")
	if err := os.MkdirAll(filepath.Join(lockedOld, "sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(lockedOld, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(lockedOld, 0o700) })
	sum := newFakeSummary()
	if _, err := backup.New(backup.WithUpdate(true), backup.WithSummary(sum), backup.WithClock(now)).Run(context.Background(), backup.Spec{
		Dest:     pruneDest,
		KeepDays: 7,
		Targets:  []backup.Target{{Name: "good", Archive: "g.tar.gz", Dir: goodDir}},
	}, ""); err != nil {
		t.Fatalf("prune warning should not fail backup: %v", err)
	}
	if len(sum.warnings) == 0 {
		t.Fatal("expected prune removal warning")
	}
}

func TestStopContainerLifecycle(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	dataDir := filepath.Join(root, "data")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "settings.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	now := fixedClock(time.Date(2026, 12, 29, 4, 15, 0, 0, time.UTC))

	runCase := func(t *testing.T, name string, cmdFn func(ctx context.Context, bin string, args ...string) ([]byte, error), wantErr string, wantCalls []string) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var calls []string
			cmd := fakeCmd{runFn: func(ctx context.Context, bin string, args ...string) ([]byte, error) {
				calls = append(calls, bin+" "+strings.Join(args, " "))
				return cmdFn(ctx, bin, args...)
			}}
			res, err := backup.New(
				backup.WithUpdate(true),
				backup.WithCommandRunner(cmd),
				backup.WithClock(now),
				backup.WithSleep(noSleep),
			).Run(context.Background(), backup.Spec{
				Dest: filepath.Join(root, "dest-"+strings.ReplaceAll(name, " ", "-")),
				Targets: []backup.Target{{
					Name:          "music-assistant",
					Archive:       "ma.tar.gz",
					StopContainer: "music-assistant",
					Dir:           dataDir,
				}},
			}, "")
			if wantErr == "" && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if wantErr != "" {
				if err == nil || len(res.Targets) != 1 || res.Targets[0].Err == nil || !strings.Contains(res.Targets[0].Err.Error(), wantErr) {
					t.Fatalf("got runErr=%v targets=%+v, want target error substring %q", err, res.Targets, wantErr)
				}
			}
			if !slices.Equal(calls, wantCalls) {
				t.Fatalf("calls = %v, want %v", calls, wantCalls)
			}
		})
	}

	psCmd := "docker ps --filter name=^music-assistant$ --filter status=running -q"
	stopCmd := "docker stop music-assistant"
	startCmd := "docker start music-assistant"

	runCase(t, "stops and restarts running container", func(_ context.Context, _ string, args ...string) ([]byte, error) {
		if args[0] == "ps" {
			return []byte("cid123\n"), nil
		}
		return nil, nil
	}, "", []string{psCmd, stopCmd, startCmd})

	runCase(t, "does not stop or start stopped container", func(_ context.Context, _ string, args ...string) ([]byte, error) {
		return nil, nil
	}, "", []string{psCmd})

	runCase(t, "check running error", func(_ context.Context, _ string, args ...string) ([]byte, error) {
		return []byte("daemon down"), errors.New("exit 1")
	}, "check docker container music-assistant", []string{psCmd})

	runCase(t, "stop error does not start", func(_ context.Context, _ string, args ...string) ([]byte, error) {
		if args[0] == "ps" {
			return []byte("cid123\n"), nil
		}
		return []byte("busy"), errors.New("exit 1")
	}, "stop container music-assistant", []string{psCmd, stopCmd})

	runCase(t, "restart error fails target", func(_ context.Context, _ string, args ...string) ([]byte, error) {
		if args[0] == "ps" {
			return []byte("cid123\n"), nil
		}
		if args[0] == "start" {
			return []byte("boom"), errors.New("exit 1")
		}
		return nil, nil
	}, "restart container music-assistant", []string{psCmd, stopCmd, startCmd})
}
