package bucket_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/dowhaus/gofig/internal/bucket"
)

type fakeTemp struct {
	name     string
	chmodErr error
	writeErr error
	syncErr  error
	closeErr error
}

func (f *fakeTemp) Name() string            { return f.name }
func (f *fakeTemp) Chmod(fs.FileMode) error { return f.chmodErr }
func (f *fakeTemp) Write(p []byte) (int, error) {
	if f.writeErr != nil {
		return 0, f.writeErr
	}
	return len(p), nil
}
func (f *fakeTemp) Sync() error  { return f.syncErr }
func (f *fakeTemp) Close() error { return f.closeErr }

type fakeFS struct {
	statFn       func(string) (os.FileInfo, error)
	mkdirAllFn   func(string, fs.FileMode) error
	writeFileFn  func(string, []byte, fs.FileMode) error
	renameFn     func(string, string) error
	createTempFn func(string, string) (bucket.TempFile, error)
}

func (f fakeFS) Stat(name string) (os.FileInfo, error) {
	if f.statFn != nil {
		return f.statFn(name)
	}
	return os.Stat(name)
}

func (f fakeFS) MkdirAll(path string, perm fs.FileMode) error {
	if f.mkdirAllFn != nil {
		return f.mkdirAllFn(path, perm)
	}
	return os.MkdirAll(path, perm)
}

func (f fakeFS) WriteFile(name string, data []byte, perm fs.FileMode) error {
	if f.writeFileFn != nil {
		return f.writeFileFn(name, data, perm)
	}
	return os.WriteFile(name, data, perm)
}

func (f fakeFS) Rename(oldpath, newpath string) error {
	if f.renameFn != nil {
		return f.renameFn(oldpath, newpath)
	}
	return os.Rename(oldpath, newpath)
}

func (f fakeFS) CreateTemp(dir, pattern string) (bucket.TempFile, error) {
	if f.createTempFn != nil {
		return f.createTempFn(dir, pattern)
	}
	return os.CreateTemp(dir, pattern)
}

func seedEntry(t *testing.T, opts ...bucket.Option) (*bucket.Bucket, string) {
	t.Helper()
	dir := t.TempDir()
	target := filepath.Join(dir, "conf")
	if err := os.WriteFile(target, []byte("body"), 0644); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(dir, "bucket")
	b, err := bucket.New(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Save(target, "run"); err != nil {
		t.Fatal(err)
	}
	entries, err := b.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("entries = %d", len(entries))
	}
	b, err = bucket.Open(root, opts...)
	if err != nil {
		t.Fatal(err)
	}
	return b, entries[0].Hash
}

func TestSaveStatError(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "conf")
	if err := os.WriteFile(path, []byte("body"), 0644); err != nil {
		t.Fatal(err)
	}
	b, err := bucket.New(filepath.Join(dir, "bucket"),
		bucket.WithFS(fakeFS{statFn: func(string) (os.FileInfo, error) { return nil, errors.New("stat") }}),
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Save(path, "run"); err == nil {
		t.Fatal("expected a stat error")
	}
}

func TestSaveMkdirError(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "conf")
	if err := os.WriteFile(path, []byte("body"), 0644); err != nil {
		t.Fatal(err)
	}
	b, err := bucket.New(filepath.Join(dir, "bucket"),
		bucket.WithFS(fakeFS{mkdirAllFn: func(string, fs.FileMode) error { return errors.New("mkdir") }}),
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Save(path, "run"); err == nil {
		t.Fatal("expected a mkdir error")
	}
}

func TestSaveContentWriteError(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "conf")
	if err := os.WriteFile(path, []byte("body"), 0644); err != nil {
		t.Fatal(err)
	}
	b, err := bucket.New(filepath.Join(dir, "bucket"),
		bucket.WithFS(fakeFS{writeFileFn: func(string, []byte, fs.FileMode) error { return errors.New("write") }}),
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Save(path, "run"); err == nil {
		t.Fatal("expected a write error")
	}
}

func TestSaveMarshalError(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "conf")
	if err := os.WriteFile(path, []byte("body"), 0644); err != nil {
		t.Fatal(err)
	}
	b, err := bucket.New(filepath.Join(dir, "bucket"),
		nil,
		bucket.WithFS(nil),
		bucket.WithMarshal(nil),
		bucket.WithMarshal(func(any, string, string) ([]byte, error) { return nil, errors.New("marshal") }),
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Save(path, "run"); err == nil {
		t.Fatal("expected a marshal error")
	}
}

func restoreWithTemp(t *testing.T, tmp *fakeTemp) error {
	t.Helper()
	b, hash := seedEntry(t, bucket.WithFS(fakeFS{
		createTempFn: func(string, string) (bucket.TempFile, error) { return tmp, nil },
	}))
	return b.Restore(hash, filepath.Join(t.TempDir(), "target"))
}

func TestRestoreCreateTempError(t *testing.T) {
	b, hash := seedEntry(t, bucket.WithFS(fakeFS{
		createTempFn: func(string, string) (bucket.TempFile, error) { return nil, errors.New("temp") },
	}))
	if err := b.Restore(hash, filepath.Join(t.TempDir(), "target")); err == nil {
		t.Fatal("expected a create error")
	}
}

func TestRestoreChmodError(t *testing.T) {
	if err := restoreWithTemp(t, &fakeTemp{name: "tmp", chmodErr: errors.New("chmod")}); err == nil {
		t.Fatal("expected a chmod error")
	}
}

func TestRestoreWriteError(t *testing.T) {
	if err := restoreWithTemp(t, &fakeTemp{name: "tmp", writeErr: errors.New("write")}); err == nil {
		t.Fatal("expected a write error")
	}
}

func TestRestoreSyncError(t *testing.T) {
	if err := restoreWithTemp(t, &fakeTemp{name: "tmp", syncErr: errors.New("sync")}); err == nil {
		t.Fatal("expected a sync error")
	}
}

func TestRestoreCloseError(t *testing.T) {
	if err := restoreWithTemp(t, &fakeTemp{name: "tmp", closeErr: errors.New("close")}); err == nil {
		t.Fatal("expected a close error")
	}
}

func TestListReadError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root")
	}
	root := t.TempDir()
	meta := filepath.Join(root, "meta")
	if err := os.MkdirAll(filepath.Join(meta, "aa"), 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(meta, "aa", "bad.json")
	if err := os.WriteFile(path, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0600) })
	b, err := bucket.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.List(); err == nil {
		t.Fatal("expected a read error")
	}
}
