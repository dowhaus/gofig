package backup_test

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dowhaus/gofig/internal/backup"
)

type fakeTempFile struct {
	name     string
	writeErr error
	syncErr  error
	closeErr error
}

func (f *fakeTempFile) Name() string { return f.name }
func (f *fakeTempFile) Write(p []byte) (int, error) {
	if f.writeErr != nil {
		return 0, f.writeErr
	}
	return len(p), nil
}
func (f *fakeTempFile) Sync() error  { return f.syncErr }
func (f *fakeTempFile) Close() error { return f.closeErr }

type fakeFS struct {
	openFileFn   func(name string, flag int, perm fs.FileMode) (*os.File, error)
	createTempFn func(dir, pattern string) (backup.TempFile, error)
	renameFn     func(oldpath, newpath string) error
	removeAllFn  func(path string) error
	readlinkFn   func(name string) (string, error)
	lstatFn      func(name string) (fs.FileInfo, error)
}

func (f fakeFS) OpenFile(name string, flag int, perm fs.FileMode) (*os.File, error) {
	if f.openFileFn != nil {
		return f.openFileFn(name, flag, perm)
	}
	return os.OpenFile(name, flag, perm)
}

func (f fakeFS) CreateTemp(dir, pattern string) (backup.TempFile, error) {
	if f.createTempFn != nil {
		return f.createTempFn(dir, pattern)
	}
	return os.CreateTemp(dir, pattern)
}

func (f fakeFS) Rename(oldpath, newpath string) error {
	if f.renameFn != nil {
		return f.renameFn(oldpath, newpath)
	}
	return os.Rename(oldpath, newpath)
}

func (f fakeFS) RemoveAll(path string) error {
	if f.removeAllFn != nil {
		return f.removeAllFn(path)
	}
	return os.RemoveAll(path)
}

func (f fakeFS) Readlink(name string) (string, error) {
	if f.readlinkFn != nil {
		return f.readlinkFn(name)
	}
	return os.Readlink(name)
}

func (f fakeFS) Lstat(name string) (fs.FileInfo, error) {
	if f.lstatFn != nil {
		return f.lstatFn(name)
	}
	return os.Lstat(name)
}

func TestArchiveAndRunnerErrorCoverage(t *testing.T) {
	root := t.TempDir()
	now := fixedClock(time.Date(2026, 12, 28, 4, 15, 0, 0, time.UTC))

	// 1. Default execCommandRunner.Stream via fake docker on PATH + noopSummary.AddWarning on retry.
	binDir := filepath.Join(root, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(root, "pg-attempt")
	dockerScript := "#!/bin/sh\n" +
		"if [ \"$1\" = \"ps\" ]; then echo cid123; exit 0; fi\n" +
		"if [ ! -f \"" + marker + "\" ]; then touch \"" + marker + "\"; echo transient >&2; exit 1; fi\n" +
		"echo '-- ok dump'\n"
	if err := os.WriteFile(filepath.Join(binDir, "docker"), []byte(dockerScript), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+":"+os.Getenv("PATH"))
	if _, err := backup.New(backup.WithUpdate(true), backup.WithClock(now), backup.WithSleep(noSleep)).Run(context.Background(), backup.Spec{
		Dest:          filepath.Join(root, "dest-stream"),
		RetryAttempts: 2,
		Targets:       []backup.Target{{Name: "pg", Archive: "pg.sql.gz", DockerPostgres: &backup.DockerPostgres{Container: "c"}}},
	}, ""); err != nil {
		t.Fatalf("default stream runner: %v", err)
	}

	// 2. Dry-run when dest does not exist yet (covers os.IsNotExist in findExpiredDirs).
	srcDir := filepath.Join(root, "src")
	if err := os.MkdirAll(filepath.Join(srcDir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "sub", "skip.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "sub", "nested.log"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Write > 1 MiB random data so formatBytes hits >= KiB and >= MiB loop iterations.
	bigBuf := make([]byte, 1200*1024)
	if _, err := rand.Read(bigBuf); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "big.bin"), bigBuf, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("big.bin", filepath.Join(srcDir, "big.link")); err != nil {
		t.Fatal(err)
	}

	if _, err := backup.New(backup.WithClock(now)).Run(context.Background(), backup.Spec{
		Dest:     filepath.Join(root, "not-yet-created"),
		KeepDays: 7,
		Targets:  []backup.Target{{Name: "s", Archive: "s.tar.gz", Dir: srcDir, Excludes: []string{"sub/*.txt", "*.log"}}},
	}, ""); err != nil {
		t.Fatalf("dry run missing dest: %v", err)
	}

	// 3. Full run with excludes matching relPath ("sub/*.txt"), base ("*.log"), >1 MiB archive, and RemoveAll warning.
	if _, err := backup.New(
		backup.WithUpdate(true),
		backup.WithClock(now),
		backup.WithFS(fakeFS{
			removeAllFn: func(string) error { return errors.New("rm fail") },
		}),
	).Run(context.Background(), backup.Spec{
		Dest:    filepath.Join(root, "dest-big"),
		Targets: []backup.Target{{Name: "big", Archive: "big.tar.gz", Dir: srcDir, Excludes: []string{"sub/*.txt", "*.log"}}},
	}, ""); err != nil {
		t.Fatalf("big archive: %v", err)
	}

	// 4. SQLite snapshot missing on disk after sqlite3 exits 0 -> covers addFileToTar error in snapshots loop.
	db := filepath.Join(root, "a.db")
	if err := os.WriteFile(db, []byte("db"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := backup.New(
		backup.WithUpdate(true),
		backup.WithClock(now),
		backup.WithCommandRunner(fakeCmd{runFn: func(context.Context, string, ...string) ([]byte, error) { return nil, nil }}),
	).Run(context.Background(), backup.Spec{
		Dest:    filepath.Join(root, "dest-snap-err"),
		Targets: []backup.Target{{Name: "sq", Archive: "sq.tar.gz", SQLite: []string{db}}},
	}, ""); err == nil {
		t.Fatal("expected missing snapshot error")
	}

	// 5. Unreadable subdir in dir & paths -> covers walkErr != nil, paths dir err, paths file err, files err.
	badSub := filepath.Join(root, "badwalk", "locked")
	if err := os.MkdirAll(badSub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(badSub, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(badSub, 0o755) })
	badFile := filepath.Join(root, "badfile")
	if err := os.WriteFile(badFile, []byte("x"), 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(badFile, 0o600) })

	if _, err := backup.New(backup.WithUpdate(true), backup.WithClock(now)).Run(context.Background(), backup.Spec{
		Dest: filepath.Join(root, "dest-walk-err"),
		Targets: []backup.Target{
			{Name: "walk-dir", Archive: "1.tar.gz", Dir: filepath.Join(root, "badwalk")},
			{Name: "walk-path-dir", Archive: "2.tar.gz", Paths: []string{filepath.Join(root, "badwalk")}},
			{Name: "walk-path-file", Archive: "3.tar.gz", Paths: []string{badFile}},
			{Name: "bad-file", Archive: "4.tar.gz", Files: []string{badFile}},
		},
	}, ""); err == nil {
		t.Fatal("expected walk/file errors")
	}

	// 6. FakeFS errors: OpenFile fail (buildTarGz, streamGzip, copyFileAtomic), Readlink fail, CreateTemp write/sync fail, Rename fail.
	smallDir := filepath.Join(root, "small")
	if err := os.MkdirAll(smallDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(smallDir, "f.txt"), []byte("hi"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("f.txt", filepath.Join(smallDir, "l.txt")); err != nil {
		t.Fatal(err)
	}

	// OpenFile fails on stage archive create (buildTarGz & streamGzip).
	if _, err := backup.New(
		backup.WithUpdate(true),
		backup.WithClock(now),
		backup.WithCommandRunner(fakeCmd{runFn: func(context.Context, string, ...string) ([]byte, error) { return []byte("cid\n"), nil }}),
		backup.WithFS(fakeFS{
			openFileFn: func(name string, flag int, perm fs.FileMode) (*os.File, error) {
				if flag&os.O_CREATE != 0 {
					return nil, errors.New("open create fail")
				}
				return os.OpenFile(name, flag, perm)
			},
		}),
	).Run(context.Background(), backup.Spec{
		Dest:          filepath.Join(root, "dest-fs1"),
		RetryAttempts: 1,
		Targets: []backup.Target{
			{Name: "tar", Archive: "t.tar.gz", Dir: smallDir},
			{Name: "pg", Archive: "p.sql.gz", DockerPostgres: &backup.DockerPostgres{Container: "c"}},
		},
	}, ""); err == nil {
		t.Fatal("expected OpenFile create errors")
	}

	// Readlink error.
	if _, err := backup.New(
		backup.WithUpdate(true),
		backup.WithClock(now),
		backup.WithFS(fakeFS{
			readlinkFn: func(string) (string, error) { return "", errors.New("readlink fail") },
		}),
	).Run(context.Background(), backup.Spec{
		Dest:    filepath.Join(root, "dest-fs2"),
		Targets: []backup.Target{{Name: "sym", Archive: "s.tar.gz", Dir: smallDir}},
	}, ""); err == nil {
		t.Fatal("expected Readlink error")
	}

	// Lstat error in paths loop and in addDirToTar.
	if _, err := backup.New(
		backup.WithUpdate(true),
		backup.WithClock(now),
		backup.WithFS(fakeFS{
			lstatFn: func(string) (fs.FileInfo, error) { return nil, errors.New("lstat fail") },
		}),
	).Run(context.Background(), backup.Spec{
		Dest: filepath.Join(root, "dest-fs2c"),
		Targets: []backup.Target{
			{Name: "lstat-dir", Archive: "a.tar.gz", Dir: smallDir},
			{Name: "lstat-path", Archive: "b.tar.gz", Paths: []string{filepath.Join(smallDir, "f.txt")}},
		},
	}, ""); err == nil {
		t.Fatal("expected Lstat errors")
	}

	// WriteHeader error on regular file (output tar.gz file closed so gzip flush fails on 2nd header).
	flushDir := filepath.Join(root, "flushdir")
	if err := os.MkdirAll(flushDir, 0o755); err != nil {
		t.Fatal(err)
	}
	randChunk := make([]byte, 80*1024)
	if _, err := rand.Read(randChunk); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(flushDir, "a.bin"), randChunk, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(flushDir, "b.bin"), []byte("second"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := backup.New(
		backup.WithUpdate(true),
		backup.WithClock(now),
		backup.WithFS(fakeFS{
			openFileFn: func(name string, flag int, perm fs.FileMode) (*os.File, error) {
				f, err := os.OpenFile(name, flag, perm)
				if err != nil {
					return nil, err
				}
				if flag&os.O_CREATE != 0 {
					_ = f.Close()
				}
				return f, nil
			},
		}),
	).Run(context.Background(), backup.Spec{
		Dest:    filepath.Join(root, "dest-fs2d"),
		Targets: []backup.Target{{Name: "flush", Archive: "f.tar.gz", Dir: flushDir}},
	}, ""); err == nil {
		t.Fatal("expected WriteHeader error")
	}

	// copyFileAtomic: OpenFile(src) error.
	if _, err := backup.New(
		backup.WithUpdate(true),
		backup.WithClock(now),
		backup.WithFS(fakeFS{
			openFileFn: func(name string, flag int, perm fs.FileMode) (*os.File, error) {
				if strings.HasSuffix(name, "open-src.tar.gz") && flag == os.O_RDONLY {
					return nil, errors.New("open src fail")
				}
				return os.OpenFile(name, flag, perm)
			},
		}),
	).Run(context.Background(), backup.Spec{
		Dest:    filepath.Join(root, "dest-fs3"),
		Targets: []backup.Target{{Name: "osrc", Archive: "open-src.tar.gz", Dir: smallDir}},
	}, ""); err == nil {
		t.Fatal("expected copyFileAtomic open src error")
	}

	// copyFileAtomic: write/sync error on temp file, and Rename error.
	tmpDummy := filepath.Join(root, "dummy-tmp")
	if _, err := backup.New(
		backup.WithUpdate(true),
		backup.WithClock(now),
		backup.WithFS(fakeFS{
			createTempFn: func(string, string) (backup.TempFile, error) {
				return &fakeTempFile{name: tmpDummy, writeErr: errors.New("disk full")}, nil
			},
		}),
	).Run(context.Background(), backup.Spec{
		Dest:    filepath.Join(root, "dest-fs4"),
		Targets: []backup.Target{{Name: "diskfull", Archive: "df.tar.gz", Dir: smallDir}},
	}, ""); err == nil {
		t.Fatal("expected copyFileAtomic write error")
	}

	if _, err := backup.New(
		backup.WithUpdate(true),
		backup.WithClock(now),
		backup.WithFS(fakeFS{
			renameFn: func(string, string) error { return errors.New("rename fail") },
		}),
	).Run(context.Background(), backup.Spec{
		Dest:    filepath.Join(root, "dest-fs5"),
		Targets: []backup.Target{{Name: "ren", Archive: "ren.tar.gz", Dir: smallDir}},
	}, ""); err == nil {
		t.Fatal("expected copyFileAtomic rename error")
	}

	// streamGzip: file close/stat error after Stream succeeds (return a closed *os.File from OpenFile).
	if _, err := backup.New(
		backup.WithUpdate(true),
		backup.WithClock(now),
		backup.WithCommandRunner(fakeCmd{
			runFn:    func(context.Context, string, ...string) ([]byte, error) { return []byte("cid\n"), nil },
			streamFn: func(context.Context, io.Writer, string, ...string) ([]byte, error) { return nil, nil },
		}),
		backup.WithFS(fakeFS{
			openFileFn: func(name string, flag int, perm fs.FileMode) (*os.File, error) {
				f, err := os.OpenFile(name, flag, perm)
				if err != nil {
					return nil, err
				}
				_ = f.Close()
				return f, nil
			},
		}),
	).Run(context.Background(), backup.Spec{
		Dest:          filepath.Join(root, "dest-fs6"),
		RetryAttempts: 1,
		Targets:       []backup.Target{{Name: "pg", Archive: "p.sql.gz", DockerPostgres: &backup.DockerPostgres{Container: "c"}}},
	}, ""); err == nil {
		t.Fatal("expected streamGzip close/stat error")
	}

	// maybePrune: findExpiredDirs error when dest becomes unreadable before prune (after a skipped-only run).
	unreadableDest := filepath.Join(root, "unreadable-dest")
	if err := os.MkdirAll(unreadableDest, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(unreadableDest, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(unreadableDest, 0o700) })
	sumPrune := newFakeSummary()
	if _, err := backup.New(backup.WithUpdate(true), backup.WithSummary(sumPrune), backup.WithClock(now)).Run(context.Background(), backup.Spec{
		Dest:     unreadableDest,
		KeepDays: 7,
		Targets:  []backup.Target{{Name: "skip", Archive: "s.tar.gz", Optional: true, Dir: filepath.Join(root, "nope")}},
	}, ""); err != nil {
		t.Fatalf("prune scan warning should not fail run: %v", err)
	}
	if len(sumPrune.warnings) == 0 {
		t.Fatal("expected prune scan warning")
	}
}
