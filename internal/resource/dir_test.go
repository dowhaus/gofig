package resource_test

import (
	"context"
	"errors"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/dowhaus/gofig/internal/resource"
)

func TestDirValidateAndMetadata(t *testing.T) {
	if err := (&resource.Dir{}).Validate(); err == nil {
		t.Fatal("expected error when no paths")
	}
	if err := (&resource.Dir{Path: "rel/dir"}).Validate(); err == nil {
		t.Fatal("expected relative path error")
	}
	if err := (&resource.Dir{Path: "/tmp/a", State: "weird"}).Validate(); err == nil {
		t.Fatal("expected state error")
	}
	if err := (&resource.Dir{Path: "/tmp/a", Mode: "bad"}).Validate(); err == nil {
		t.Fatal("expected mode error")
	}
	d := &resource.Dir{Path: "/tmp/a", Paths: []string{" /tmp/b ", ""}}
	if err := d.Validate(); err != nil {
		t.Fatalf("validate: %v", err)
	}
	if d.ID() != "dir:/tmp/a,/tmp/b" {
		t.Fatalf("ID = %q", d.ID())
	}
	d.IDField = "my-dirs"
	if d.ID() != "my-dirs" {
		t.Fatalf("custom ID = %q", d.ID())
	}
	if d.Phase() != resource.PhaseDirs {
		t.Fatalf("Phase = %v", d.Phase())
	}
}

func TestDirPresentAbsentModeAndOwnership(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	d1 := filepath.Join(root, "a", "sub")
	d2 := filepath.Join(root, "b")

	d := &resource.Dir{
		Paths: []string{d1, d2},
		Mode:  "0750",
		Owner: strconv.Itoa(os.Getuid()),
		Group: strconv.Itoa(os.Getgid()),
	}
	drifted, detail, err := d.Check(ctx)
	if err != nil || !drifted || !strings.Contains(detail, "missing") {
		t.Fatalf("check missing: drifted=%v detail=%q err=%v", drifted, detail, err)
	}
	changed, err := d.Apply(ctx)
	if err != nil || !changed {
		t.Fatalf("apply: changed=%v err=%v", changed, err)
	}
	drifted, detail, err = d.Check(ctx)
	if err != nil || drifted {
		t.Fatalf("check clean: drifted=%v detail=%q err=%v", drifted, detail, err)
	}
	changed, err = d.Apply(ctx)
	if err != nil || changed {
		t.Fatalf("clean apply: changed=%v err=%v", changed, err)
	}

	// When Mode is omitted, existing directories with different permissions
	// (such as NFS mountpoints or Postgres 0700 data dirs) are left untouched.
	pgDir := filepath.Join(root, "pgdata")
	if err := os.MkdirAll(pgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	dNoMode := &resource.Dir{Path: pgDir}
	if drifted, detail, err := dNoMode.Check(ctx); err != nil || drifted {
		t.Fatalf("omitted mode should not drift on existing dir: drifted=%v detail=%q err=%v", drifted, detail, err)
	}

	// Mode drift detected and fixed when Mode is explicitly set.
	if err := os.Chmod(d2, 0o700); err != nil {
		t.Fatal(err)
	}
	drifted, detail, err = d.Check(ctx)
	if err != nil || !drifted || !strings.Contains(detail, "mode") {
		t.Fatalf("mode drift: drifted=%v detail=%q err=%v", drifted, detail, err)
	}
	if changed, err := d.Apply(ctx); err != nil || !changed {
		t.Fatalf("fix mode: changed=%v err=%v", changed, err)
	}

	// Ownership drift (numeric uid/gid and pending unknown user/group).
	dUID := &resource.Dir{Path: d2, Mode: "0750", Owner: strconv.Itoa(os.Getuid() + 1)}
	if drifted, detail, err := dUID.Check(ctx); err != nil || !drifted || !strings.Contains(detail, "uid") {
		t.Fatalf("uid drift: drifted=%v detail=%q err=%v", drifted, detail, err)
	}
	dGID := &resource.Dir{Path: d2, Mode: "0750", Group: strconv.Itoa(os.Getgid() + 1)}
	if drifted, detail, err := dGID.Check(ctx); err != nil || !drifted || !strings.Contains(detail, "gid") {
		t.Fatalf("gid drift: drifted=%v detail=%q err=%v", drifted, detail, err)
	}
	dPending := &resource.Dir{Path: d2, Mode: "0750", Owner: "gofig-no-such-user-999"}
	if drifted, detail, err := dPending.Check(ctx); err != nil || !drifted || !strings.Contains(detail, "pending") {
		t.Fatalf("pending owner: drifted=%v detail=%q err=%v", drifted, detail, err)
	}
	dPendingGrp := &resource.Dir{Path: d2, Mode: "0750", Group: "gofig-no-such-group-999"}
	if drifted, detail, err := dPendingGrp.Check(ctx); err != nil || !drifted || !strings.Contains(detail, "pending") {
		t.Fatalf("pending group: drifted=%v detail=%q err=%v", drifted, detail, err)
	}
	// Apply with unknown user errors (user must exist by apply time).
	if _, err := dPending.Apply(ctx); err == nil {
		t.Fatal("expected unknown user error in Apply")
	}

	// Custom Chown seam.
	var chowned []string
	dChown := &resource.Dir{
		Path:  filepath.Join(root, "c"),
		Owner: "1000",
		Group: "1000",
		Chown: func(p string, uid, gid int) error {
			chowned = append(chowned, p)
			if uid != 1000 || gid != 1000 {
				return errors.New("wrong ids")
			}
			return nil
		},
	}
	if changed, err := dChown.Apply(ctx); err != nil || !changed || len(chowned) != 1 {
		t.Fatalf("chown seam: changed=%v err=%v chowned=%v", changed, err, chowned)
	}
	// Chown error propagates.
	dChownErr := &resource.Dir{
		Path:  filepath.Join(root, "c-err"),
		Owner: "1000",
		Chown: func(string, int, int) error { return errors.New("chown boom") },
	}
	if _, err := dChownErr.Apply(ctx); err == nil {
		t.Fatal("expected chown error")
	}

	// State absent removes directories and becomes clean.
	dAbs := &resource.Dir{Paths: []string{d1, d2}, State: "absent"}
	drifted, detail, err = dAbs.Check(ctx)
	if err != nil || !drifted || !strings.Contains(detail, "present:") {
		t.Fatalf("absent check: drifted=%v detail=%q err=%v", drifted, detail, err)
	}
	if changed, err := dAbs.Apply(ctx); err != nil || !changed {
		t.Fatalf("absent apply: changed=%v err=%v", changed, err)
	}
	if drifted, _, err := dAbs.Check(ctx); err != nil || drifted {
		t.Fatalf("absent clean: drifted=%v err=%v", drifted, err)
	}
}

type errLookup struct{ err error }

func (e errLookup) Lookup(string) (*user.User, error)       { return nil, e.err }
func (e errLookup) LookupGroup(string) (*user.Group, error) { return nil, e.err }

func TestDirErrorPaths(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()

	// File exists where dir is expected.
	f := filepath.Join(root, "not-a-dir")
	if err := os.WriteFile(f, []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := (&resource.Dir{Path: f}).Check(ctx); err == nil {
		t.Fatal("expected not-a-directory error")
	}

	// Stat error on present and absent.
	if _, _, err := (&resource.Dir{Path: "/dev/null/sub"}).Check(ctx); err == nil {
		t.Fatal("expected stat error")
	}
	if _, _, err := (&resource.Dir{Path: "/dev/null/sub", State: "absent"}).Check(ctx); err == nil {
		t.Fatal("expected lstat error on absent")
	}

	// Bad mode in Check/Apply.
	if _, _, err := (&resource.Dir{Path: filepath.Join(root, "x"), Mode: "bad"}).Check(ctx); err == nil {
		t.Fatal("expected bad mode check error")
	}
	if _, err := (&resource.Dir{Path: filepath.Join(root, "x"), Mode: "bad"}).Apply(ctx); err == nil {
		t.Fatal("expected bad mode apply error")
	}

	// Non-Unknown lookup error propagates from checkOwnership.
	dExisting := filepath.Join(root, "exists")
	if err := os.MkdirAll(dExisting, 0o755); err != nil {
		t.Fatal(err)
	}
	dLookupErr := &resource.Dir{Path: dExisting, Owner: "alice", Lookup: errLookup{err: errors.New("nss down")}}
	if _, _, err := dLookupErr.Check(ctx); err == nil {
		t.Fatal("expected lookup error")
	}

	// MkdirAll error on read-only parent.
	ro := filepath.Join(root, "ro")
	if err := os.MkdirAll(ro, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(ro, 0o700) })
	if _, err := (&resource.Dir{Path: filepath.Join(ro, "sub")}).Apply(ctx); err == nil {
		t.Fatal("expected mkdir error")
	}

	// RemoveAll error on read-only parent with child.
	ro2 := filepath.Join(root, "ro2")
	child := filepath.Join(ro2, "child")
	if err := os.MkdirAll(child, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(ro2, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(ro2, 0o700) })
	if _, err := (&resource.Dir{Path: child, State: "absent"}).Apply(ctx); err == nil {
		t.Fatal("expected remove error")
	}
}
