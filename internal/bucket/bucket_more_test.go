package bucket_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dowhaus/gofig/internal/bucket"
)

func paths(root, hash string) (string, string) {
	return filepath.Join(root, "contents", hash[:2], hash[2:]),
		filepath.Join(root, "meta", hash[:2], hash+".json")
}

func saveFile(t *testing.T, b *bucket.Bucket, dir, name, body string) bucket.Entry {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	if err := b.Save(path, "run"); err != nil {
		t.Fatal(err)
	}
	entries, err := b.List()
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Path == path {
			return e
		}
	}
	t.Fatalf("no entry for %s", path)
	return bucket.Entry{}
}

func TestOpenRequiresRoot(t *testing.T) {
	if _, err := bucket.Open(""); err == nil {
		t.Fatal("expected a root error")
	}
}

func TestNewMkdirError(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := bucket.New(filepath.Join(file, "bucket")); err == nil {
		t.Fatal("expected a mkdir error")
	}
}

func TestSaveReadError(t *testing.T) {
	b, err := bucket.New(filepath.Join(t.TempDir(), "bucket"))
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Save(t.TempDir(), "run"); err == nil {
		t.Fatal("expected a read error")
	}
}

func TestSaveDeduplicates(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "bucket")
	b, err := bucket.New(root)
	if err != nil {
		t.Fatal(err)
	}
	e := saveFile(t, b, dir, "conf", "same")
	if err := b.Save(filepath.Join(dir, "conf"), "run-2"); err != nil {
		t.Fatal(err)
	}
	content, _ := paths(root, e.Hash)
	if _, err := os.Stat(content); err != nil {
		t.Fatal(err)
	}
	entries, err := b.List()
	if err != nil || len(entries) != 1 {
		t.Fatalf("entries = %+v, %v", entries, err)
	}
}

func TestListDecodeError(t *testing.T) {
	root := t.TempDir()
	b, err := bucket.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	meta := filepath.Join(root, "meta", "aa")
	if err := os.MkdirAll(meta, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(meta, "bad.json"), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := b.List(); err == nil {
		t.Fatal("expected a decode error")
	}
}

func TestListWalkError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root")
	}
	root := t.TempDir()
	meta := filepath.Join(root, "meta")
	if err := os.MkdirAll(meta, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(meta, 0000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(meta, 0700) })
	b, err := bucket.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.List(); err == nil {
		t.Fatal("expected a walk error")
	}
}

func TestRestoreMissingEntryAndContent(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "bucket")
	b, err := bucket.New(root)
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "target")
	if err := b.Restore("abcdef", target); err == nil {
		t.Fatal("expected a missing entry error")
	}

	e := saveFile(t, b, dir, "conf", "body")
	content, _ := paths(root, e.Hash)
	if err := os.Remove(content); err != nil {
		t.Fatal(err)
	}
	if err := b.Restore(e.Hash, target); err == nil {
		t.Fatal("expected a missing content error")
	}
}

func TestRestoreCreatesParentAndDefaultsMode(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "bucket")
	b, err := bucket.New(root)
	if err != nil {
		t.Fatal(err)
	}
	e := saveFile(t, b, dir, "conf", "body")
	_, meta := paths(root, e.Hash)
	raw, err := os.ReadFile(meta)
	if err != nil {
		t.Fatal(err)
	}
	var stored bucket.Entry
	if err := json.Unmarshal(raw, &stored); err != nil {
		t.Fatal(err)
	}
	stored.Mode = 0
	raw, err = json.Marshal(stored)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(meta, raw, 0600); err != nil {
		t.Fatal(err)
	}

	target := filepath.Join(dir, "nested", "dir", "target")
	if err := b.Restore(e.Hash, target); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(target)
	if err != nil || string(got) != "body" {
		t.Fatalf("body = %q, %v", got, err)
	}
	st, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0644 {
		t.Fatalf("mode = %04o", st.Mode().Perm())
	}
}

func TestGCKeepsSharedContent(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "bucket")
	b, err := bucket.New(root)
	if err != nil {
		t.Fatal(err)
	}
	first := saveFile(t, b, dir, "a", "same")
	content, meta := paths(root, first.Hash)
	// A second metadata record referencing the same content, as happens when
	// two paths hold identical bytes.
	raw, err := os.ReadFile(meta)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(meta), "other.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}

	removed, err := b.GC(time.Nanosecond, 1)
	if err != nil || removed != 1 {
		t.Fatalf("gc = %d, %v", removed, err)
	}
	if _, err := os.Stat(content); err != nil {
		t.Fatal("shared content was removed too early")
	}

	removed, err = b.GC(time.Nanosecond, 0)
	if err != nil || removed != 1 {
		t.Fatalf("second gc = %d, %v", removed, err)
	}
	if _, err := os.Stat(content); !os.IsNotExist(err) {
		t.Fatalf("content still exists: %v", err)
	}
}

func TestGCListError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root")
	}
	root := t.TempDir()
	meta := filepath.Join(root, "meta")
	if err := os.MkdirAll(meta, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(meta, 0000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(meta, 0700) })
	b, err := bucket.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.GC(time.Hour, 0); err == nil {
		t.Fatal("expected a list error")
	}
}

func TestGCRemoveError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root")
	}
	dir := t.TempDir()
	root := filepath.Join(dir, "bucket")
	b, err := bucket.New(root)
	if err != nil {
		t.Fatal(err)
	}
	e := saveFile(t, b, dir, "conf", "body")
	_, meta := paths(root, e.Hash)
	parent := filepath.Dir(meta)
	if err := os.Chmod(parent, 0500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(parent, 0700) })
	if _, err := b.GC(time.Nanosecond, 0); err == nil {
		t.Fatal("expected a remove error")
	}
}

func TestNewRequiresRoot(t *testing.T) {
	if _, err := bucket.New(""); err == nil {
		t.Fatal("expected a root error")
	}
}

func TestRestoreMkdirError(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "bucket")
	b, err := bucket.New(root)
	if err != nil {
		t.Fatal(err)
	}
	e := saveFile(t, b, dir, "conf", "body")
	if err := b.Restore(e.Hash, "/dev/null/nope"); err == nil {
		t.Fatal("expected a mkdir error")
	}
}

func TestRestoreRenameError(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "bucket")
	b, err := bucket.New(root)
	if err != nil {
		t.Fatal(err)
	}
	e := saveFile(t, b, dir, "conf", "body")
	target := filepath.Join(dir, "target")
	if err := os.Mkdir(target, 0700); err != nil {
		t.Fatal(err)
	}
	if err := b.Restore(e.Hash, target); err == nil {
		t.Fatal("expected a rename error")
	}
}

func TestGCRemoveContentError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("running as root")
	}
	dir := t.TempDir()
	root := filepath.Join(dir, "bucket")
	b, err := bucket.New(root)
	if err != nil {
		t.Fatal(err)
	}
	e := saveFile(t, b, dir, "conf", "body")
	content, _ := paths(root, e.Hash)
	parent := filepath.Dir(content)
	if err := os.Chmod(parent, 0500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(parent, 0700) })
	if _, err := b.GC(time.Nanosecond, 0); err == nil {
		t.Fatal("expected a content remove error")
	}
}
