package bucket_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dowhaus/gofig/internal/bucket"
)

func TestSaveListRestore(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "00-gofig.conf")
	if err := os.WriteFile(target, []byte("before\n"), 0644); err != nil {
		t.Fatal(err)
	}
	b, err := bucket.New(filepath.Join(dir, "bucket"))
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Save(target, "run-1"); err != nil {
		t.Fatal(err)
	}
	entries, err := b.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Path != target {
		t.Fatalf("unexpected entries: %+v", entries)
	}
	if err := os.WriteFile(target, []byte("after\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := b.Restore(entries[0].Hash, target); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "before\n" {
		t.Fatalf("restore produced %q", got)
	}
}

func TestSaveMissingIsNoop(t *testing.T) {
	b, err := bucket.New(filepath.Join(t.TempDir(), "bucket"))
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Save("/definitely/not/here", "run-1"); err != nil {
		t.Fatal(err)
	}
}

func TestGC(t *testing.T) {
	b, err := bucket.New(filepath.Join(t.TempDir(), "bucket"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for i := range 3 {
		p := filepath.Join(dir, string(rune('a'+i)))
		if err := os.WriteFile(p, []byte{byte(i)}, 0600); err != nil {
			t.Fatal(err)
		}
		if err := b.Save(p, "run"); err != nil {
			t.Fatal(err)
		}
	}
	removed, err := b.GC(time.Nanosecond, 1)
	if err != nil {
		t.Fatal(err)
	}
	if removed != 2 {
		t.Fatalf("removed %d, want 2", removed)
	}
}

func TestOpenDoesNotCreateRoot(t *testing.T) {
	root := filepath.Join(t.TempDir(), "missing")
	b, err := bucket.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatalf("open created %s: %v", root, err)
	}
	entries, err := b.List()
	if err != nil || len(entries) != 0 {
		t.Fatalf("list = %v, %v", entries, err)
	}
}

func TestRestoreRejectsShortHash(t *testing.T) {
	b, err := bucket.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Restore("x", filepath.Join(t.TempDir(), "target")); err == nil {
		t.Fatal("expected an error for a short hash")
	}
}
