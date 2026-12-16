package resource_test

import (
	"context"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dowhaus/gofig/internal/bucket"
	"github.com/dowhaus/gofig/internal/resource"
)

func TestExecRequiresGuard(t *testing.T) {
	e := &resource.Exec{Command: "true"}
	if err := e.Validate(); err == nil {
		t.Fatal("unguarded exec must be rejected")
	}
}

func TestExecOnlyIfAndCreates(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "marker")
	e := &resource.Exec{Command: "touch " + marker, OnlyIf: "test ! -e " + marker}
	if err := e.Validate(); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if drift, _, err := e.Check(ctx); err != nil || !drift {
		t.Fatalf("check: drift=%v err=%v", drift, err)
	}
	if changed, err := e.Apply(ctx); err != nil || !changed {
		t.Fatalf("apply: changed=%v err=%v", changed, err)
	}
	if drift, _, err := e.Check(ctx); err != nil || drift {
		t.Fatalf("second check: drift=%v err=%v", drift, err)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatal(err)
	}

	c := &resource.Exec{Command: "true", Creates: marker}
	if drift, _, err := c.Check(ctx); err != nil || drift {
		t.Fatalf("creates guard: drift=%v err=%v", drift, err)
	}
}

func TestFileCheckApplyIsIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "00-gofig.conf")
	f := &resource.File{Path: path, Content: "Port 22\n", Mode: "0600"}
	f.SetContent([]byte("Port 22\n"))
	ctx := context.Background()
	if err := f.Validate(); err != nil {
		t.Fatal(err)
	}
	if drift, _, err := f.Check(ctx); err != nil || !drift {
		t.Fatalf("initial check: drift=%v err=%v", drift, err)
	}
	if changed, err := f.Apply(ctx); err != nil || !changed {
		t.Fatalf("apply: changed=%v err=%v", changed, err)
	}
	if drift, _, err := f.Check(ctx); err != nil || drift {
		t.Fatalf("second check should be clean: drift=%v err=%v", drift, err)
	}
	if changed, err := f.Apply(ctx); err != nil || changed {
		t.Fatalf("second apply should be a no-op: changed=%v err=%v", changed, err)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0600 {
		t.Fatalf("mode is %04o", st.Mode().Perm())
	}
	body, err := os.ReadFile(path)
	if err != nil || string(body) != "Port 22\n" {
		t.Fatalf("body %q err %v", body, err)
	}
}

func TestFileRejectsRelativePath(t *testing.T) {
	f := &resource.File{Path: "etc/ssh/config", Content: "x"}
	if err := f.Validate(); err == nil {
		t.Fatal("expected an error")
	}
}

func TestFileReloadOnlyOnChange(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "conf")
	marker := filepath.Join(dir, "reloaded")
	f := &resource.File{
		Path: path, Content: "a", Mode: "0644",
		Reload: "touch " + marker,
	}
	f.SetContent([]byte("a"))
	if err := f.Validate(); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Apply(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatal("reload did not run")
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	if changed, err := f.Apply(context.Background()); err != nil || changed {
		t.Fatalf("second apply should not reload: changed=%v err=%v", changed, err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("reload ran on a clean resource")
	}
}

func TestFileID(t *testing.T) {
	f := &resource.File{Path: "/etc/x"}
	if f.ID() != "file:/etc/x" {
		t.Fatalf("ID = %q", f.ID())
	}
	f.IDField = "custom"
	if f.ID() != "custom" {
		t.Fatalf("ID = %q", f.ID())
	}
	if f.Phase() != resource.PhaseFiles {
		t.Fatalf("Phase = %v", f.Phase())
	}
}

func TestFileValidateBranches(t *testing.T) {
	if err := (&resource.File{Path: "/x", Source: "s", Content: "c"}).Validate(); err == nil {
		t.Fatal("expected a source/content conflict")
	}
	if err := (&resource.File{Path: "/x"}).Validate(); err == nil {
		t.Fatal("expected a missing content error")
	}
	if err := (&resource.File{Path: "/x", Source: "s"}).Validate(); err == nil {
		t.Fatal("expected an empty content error")
	}
	if err := (&resource.File{Path: "/x", Content: "c", Mode: "999"}).Validate(); err == nil {
		t.Fatal("expected a mode error")
	}
	f := &resource.File{Path: "/x", Content: "c"}
	if err := f.Validate(); err != nil {
		t.Fatal(err)
	}
	if string(f.Body()) != "c" {
		t.Fatalf("body = %q", f.Body())
	}
}

func TestFileCheckModeDrift(t *testing.T) {
	path := filepath.Join(t.TempDir(), "conf")
	if err := os.WriteFile(path, []byte("same"), 0644); err != nil {
		t.Fatal(err)
	}
	f := &resource.File{Path: path, Content: "same", Mode: "0600"}
	f.SetContent([]byte("same"))
	drift, detail, err := f.Check(context.Background())
	if err != nil || !drift {
		t.Fatalf("drift=%v detail=%q err=%v", drift, detail, err)
	}
	if !strings.HasPrefix(detail, path+": mode ") {
		t.Fatalf("detail = %q", detail)
	}
}

func TestFileCheckErrors(t *testing.T) {
	f := &resource.File{Path: "/dev/null/nope", Content: "x"}
	f.SetContent([]byte("x"))
	if _, _, err := f.Check(context.Background()); err == nil {
		t.Fatal("expected a stat error")
	}

	dir := t.TempDir()
	g := &resource.File{Path: dir, Content: "x"}
	g.SetContent([]byte("x"))
	if _, _, err := g.Check(context.Background()); err == nil {
		t.Fatal("expected a read error")
	}
}

func TestFileApplyBadMode(t *testing.T) {
	f := &resource.File{Path: filepath.Join(t.TempDir(), "x"), Content: "x", Mode: "bad"}
	f.SetContent([]byte("x"))
	if changed, err := f.Apply(context.Background()); err == nil || changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
}

func TestFileApplyMkdirError(t *testing.T) {
	parent := t.TempDir()
	if err := os.Chmod(parent, 0500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(parent, 0700) })
	f := &resource.File{Path: filepath.Join(parent, "sub", "x"), Content: "x"}
	f.SetContent([]byte("x"))
	if changed, err := f.Apply(context.Background()); err == nil || changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
}

func TestFileApplyCreateTempError(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0700) })
	f := &resource.File{Path: filepath.Join(dir, "x"), Content: "x"}
	f.SetContent([]byte("x"))
	if changed, err := f.Apply(context.Background()); err == nil || changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
}

func TestFileApplyReloadFailure(t *testing.T) {
	f := &resource.File{Path: filepath.Join(t.TempDir(), "x"), Content: "x", Reload: "exit 3"}
	f.SetContent([]byte("x"))
	changed, err := f.Apply(context.Background())
	if err == nil || !changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
	if !strings.Contains(err.Error(), "reload failed") {
		t.Fatalf("err = %v", err)
	}
}

func TestFileApplyOwnerAndGroupLookupErrors(t *testing.T) {
	f := &resource.File{Path: filepath.Join(t.TempDir(), "x"), Content: "x", Owner: "gofig-no-such-user"}
	f.SetContent([]byte("x"))
	if changed, err := f.Apply(context.Background()); err == nil || !changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}

	g := &resource.File{Path: filepath.Join(t.TempDir(), "y"), Content: "y", Group: "gofig-no-such-group"}
	g.SetContent([]byte("y"))
	if changed, err := g.Apply(context.Background()); err == nil || !changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
}

func TestFileApplyOwnerSuccess(t *testing.T) {
	u, err := user.Current()
	if err != nil {
		t.Skip(err)
	}
	f := &resource.File{Path: filepath.Join(t.TempDir(), "x"), Content: "x", Owner: u.Username}
	f.SetContent([]byte("x"))
	if changed, err := f.Apply(context.Background()); err != nil || !changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
}

func TestFileApplyChownError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root")
	}
	f := &resource.File{Path: filepath.Join(t.TempDir(), "x"), Content: "x", Owner: "root"}
	f.SetContent([]byte("x"))
	if changed, err := f.Apply(context.Background()); err == nil || !changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
}

func TestFileBackup(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "conf")
	if err := os.WriteFile(path, []byte("before"), 0644); err != nil {
		t.Fatal(err)
	}
	b, err := bucket.New(filepath.Join(dir, "bucket"))
	if err != nil {
		t.Fatal(err)
	}
	f := &resource.File{Path: path, Content: "after"}
	if err := f.Backup(b, "run-1"); err != nil {
		t.Fatal(err)
	}
	entries, err := b.List()
	if err != nil || len(entries) != 1 || entries[0].RunID != "run-1" {
		t.Fatalf("entries = %+v, %v", entries, err)
	}
}

type badIDLookup struct{}

func (badIDLookup) Lookup(string) (*user.User, error) { return &user.User{Uid: "not-a-uid"}, nil }
func (badIDLookup) LookupGroup(string) (*user.Group, error) {
	return &user.Group{Gid: "not-a-gid"}, nil
}

func TestFileApplyInvalidNumericIDs(t *testing.T) {
	f := &resource.File{Path: filepath.Join(t.TempDir(), "u"), Content: "x", Owner: "someone", Lookup: badIDLookup{}}
	f.SetContent([]byte("x"))
	if changed, err := f.Apply(context.Background()); err == nil || !changed || !strings.Contains(err.Error(), "parse uid") {
		t.Fatalf("expected parse uid error, got changed=%v err=%v", changed, err)
	}

	g := &resource.File{Path: filepath.Join(t.TempDir(), "g"), Content: "x", Group: "somegroup", Lookup: badIDLookup{}}
	g.SetContent([]byte("x"))
	if changed, err := g.Apply(context.Background()); err == nil || !changed || !strings.Contains(err.Error(), "parse gid") {
		t.Fatalf("expected parse gid error, got changed=%v err=%v", changed, err)
	}
}

func TestFileRunPostReload(t *testing.T) {
	dir := t.TempDir()
	f := &resource.File{Path: filepath.Join(dir, "a")}
	if err := f.RunPostReload(context.Background()); err != nil {
		t.Fatalf("empty post_reload: %v", err)
	}

	marker := filepath.Join(dir, "post_reloaded")
	f.PostReload = "touch " + marker
	if err := f.RunPostReload(context.Background()); err != nil {
		t.Fatalf("post_reload: %v", err)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("post_reload marker missing: %v", err)
	}

	f.PostReload = "echo boom >&2; exit 1"
	err := f.RunPostReload(context.Background())
	if err == nil || !strings.Contains(err.Error(), "post_reload failed") || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("expected post_reload error, got %v", err)
	}
}
