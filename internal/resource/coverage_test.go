package resource_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/dowhaus/gofig/internal/resource"
)

func TestFileCheckBadMode(t *testing.T) {
	f := &resource.File{Path: filepath.Join(t.TempDir(), "x"), Content: "x", Mode: "bad"}
	f.SetContent([]byte("x"))
	if _, _, err := f.Check(context.Background()); err == nil {
		t.Fatal("expected a mode error")
	}
}

func TestFileCheckContentDiffers(t *testing.T) {
	path := filepath.Join(t.TempDir(), "conf")
	if err := os.WriteFile(path, []byte("other"), 0644); err != nil {
		t.Fatal(err)
	}
	f := &resource.File{Path: path, Content: "x", Mode: "0644"}
	f.SetContent([]byte("x"))
	drift, detail, err := f.Check(context.Background())
	if err != nil || !drift {
		t.Fatalf("drift=%v detail=%q err=%v", drift, detail, err)
	}
	if detail != path+": content differs" {
		t.Fatalf("detail = %q", detail)
	}
}

func TestFileApplyCheckError(t *testing.T) {
	f := &resource.File{Path: "/dev/null/nope", Content: "x"}
	f.SetContent([]byte("x"))
	if changed, err := f.Apply(context.Background()); err == nil || changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
}

func TestFileApplyGroupSuccess(t *testing.T) {
	ug, err := user.LookupGroupId(strconv.Itoa(os.Getgid()))
	if err != nil {
		t.Skip(err)
	}
	g := &resource.File{Path: filepath.Join(t.TempDir(), "y"), Content: "y", Group: ug.Name}
	g.SetContent([]byte("y"))
	if changed, err := g.Apply(context.Background()); err != nil || !changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
}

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

type fakeFileFS struct {
	createTempFn func(string, string) (resource.TempFile, error)
	renameFn     func(string, string) error
}

func (f fakeFileFS) CreateTemp(dir, pattern string) (resource.TempFile, error) {
	if f.createTempFn != nil {
		return f.createTempFn(dir, pattern)
	}
	return os.CreateTemp(dir, pattern)
}

func (f fakeFileFS) Rename(oldpath, newpath string) error {
	if f.renameFn != nil {
		return f.renameFn(oldpath, newpath)
	}
	return os.Rename(oldpath, newpath)
}

func TestFileApplyRenameError(t *testing.T) {
	dir := t.TempDir()
	f := &resource.File{
		Path:    filepath.Join(dir, "x"),
		Content: "x",
		Mode:    "0644",
		FS:      fakeFileFS{renameFn: func(string, string) error { return errors.New("rename") }},
	}
	f.SetContent([]byte("x"))
	if changed, err := f.Apply(context.Background()); err == nil || changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
}

func TestFileApplyTempChmodError(t *testing.T) {
	dir := t.TempDir()
	f := &resource.File{
		Path:    filepath.Join(dir, "x"),
		Content: "x",
		Mode:    "0644",
		FS: fakeFileFS{createTempFn: func(string, string) (resource.TempFile, error) {
			return &fakeTemp{name: "tmp", chmodErr: errors.New("chmod")}, nil
		}},
	}
	f.SetContent([]byte("x"))
	if changed, err := f.Apply(context.Background()); err == nil || changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
}

func TestFileApplyTempWriteError(t *testing.T) {
	dir := t.TempDir()
	f := &resource.File{
		Path:    filepath.Join(dir, "x"),
		Content: "x",
		Mode:    "0644",
		FS: fakeFileFS{createTempFn: func(string, string) (resource.TempFile, error) {
			return &fakeTemp{name: "tmp", writeErr: errors.New("write")}, nil
		}},
	}
	f.SetContent([]byte("x"))
	if changed, err := f.Apply(context.Background()); err == nil || changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
}

func TestFileApplyTempSyncError(t *testing.T) {
	dir := t.TempDir()
	f := &resource.File{
		Path:    filepath.Join(dir, "x"),
		Content: "x",
		Mode:    "0644",
		FS: fakeFileFS{createTempFn: func(string, string) (resource.TempFile, error) {
			return &fakeTemp{name: "tmp", syncErr: errors.New("sync")}, nil
		}},
	}
	f.SetContent([]byte("x"))
	if changed, err := f.Apply(context.Background()); err == nil || changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
}

func TestFileApplyTempCloseError(t *testing.T) {
	dir := t.TempDir()
	f := &resource.File{
		Path:    filepath.Join(dir, "x"),
		Content: "x",
		Mode:    "0644",
		FS: fakeFileFS{createTempFn: func(string, string) (resource.TempFile, error) {
			return &fakeTemp{name: "tmp", closeErr: errors.New("close")}, nil
		}},
	}
	f.SetContent([]byte("x"))
	if changed, err := f.Apply(context.Background()); err == nil || changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
}
