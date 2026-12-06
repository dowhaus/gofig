package resource_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dowhaus/gofig/internal/bucket"
	"github.com/dowhaus/gofig/internal/resource"
)

func TestFileDiffMissingAndModified(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "motd")

	// Missing file produces /dev/null -> path diff.
	f := &resource.File{Path: path, Content: "line1\nline2\n"}
	f.SetContent([]byte(f.Content))
	diff, err := f.Diff(ctx)
	if err != nil {
		t.Fatalf("missing diff: %v", err)
	}
	want := "--- /dev/null\n+++ " + path + "\n@@ -0,0 +1,2 @@\n+line1\n+line2"
	if diff != want {
		t.Fatalf("missing diff:\ngot:\n%s\nwant:\n%s", diff, want)
	}

	// Identical content produces empty diff.
	if err := os.WriteFile(path, []byte("line1\nline2\n"), 0644); err != nil {
		t.Fatal(err)
	}
	diff, err = f.Diff(ctx)
	if err != nil || diff != "" {
		t.Fatalf("identical diff=%q err=%v", diff, err)
	}

	// Empty desired body (all deleted) exercises newCount==0.
	empty := &resource.File{Path: path}
	empty.SetContent(nil)
	diff, err = empty.Diff(ctx)
	if err != nil {
		t.Fatalf("delete-all diff: %v", err)
	}
	if !strings.Contains(diff, "@@ -1,2 +0,0 @@") || !strings.Contains(diff, "-line1") {
		t.Fatalf("delete-all diff:\n%s", diff)
	}
}

func TestFileDiffHunksContextAndNoNewline(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "conf")

	// Multi-hunk diff with:
	// - one bridged gap (<= 6 unchanged lines between two edits)
	// - one split gap (> 6 unchanged lines)
	// - trailing delete, trailing insert, and missing trailing newline
	oldLines := []string{
		"a1\n", "a2\n", "a3\n", "a4\n",
		"old-one\n",
		"m1\n", "m2\n",
		"old-two\n",
		"s1\n", "s2\n", "s3\n", "s4\n", "s5\n", "s6\n", "s7\n", "s8\n",
		"tail-old\n", "tail-drop",
	}
	newLines := []string{
		"a1\n", "a2\n", "a3\n", "a4\n",
		"new-one\n", "new-one-extra\n",
		"m1\n", "m2\n",
		"new-two\n",
		"s1\n", "s2\n", "s3\n", "s4\n", "s5\n", "s6\n", "s7\n", "s8\n",
		"tail-new\n", "tail-added\n",
	}
	if err := os.WriteFile(path, []byte(strings.Join(oldLines, "")), 0644); err != nil {
		t.Fatal(err)
	}
	f := &resource.File{Path: path, Content: strings.Join(newLines, "")}
	f.SetContent([]byte(f.Content))

	diff, err := f.Diff(ctx)
	if err != nil {
		t.Fatalf("hunk diff: %v", err)
	}
	if strings.Count(diff, "\n@@ ") != 2 {
		t.Fatalf("expected 2 hunks, got:\n%s", diff)
	}
	for _, want := range []string{
		"--- " + path,
		"+++ " + path,
		"-old-one",
		"+new-one",
		"+new-one-extra",
		"-old-two",
		"+new-two",
		"-tail-drop\n\\ No newline at end of file",
		"+tail-added",
	} {
		if !strings.Contains(diff, want) {
			t.Fatalf("missing %q in:\n%s", want, diff)
		}
	}

	// Trailing deletions after common prefix hit trailing old loop.
	if err := os.WriteFile(path, []byte("keep\ndrop1\ndrop2\n"), 0644); err != nil {
		t.Fatal(err)
	}
	f2 := &resource.File{Path: path, Content: "keep\n"}
	f2.SetContent([]byte(f2.Content))
	diff, err = f2.Diff(ctx)
	if err != nil || !strings.Contains(diff, "-drop1\n-drop2") {
		t.Fatalf("trailing delete diff=%q err=%v", diff, err)
	}
}

func TestFileDiffBinaryAndReadError(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "bin")

	if err := os.WriteFile(path, []byte{0x00, 0x01}, 0644); err != nil {
		t.Fatal(err)
	}
	f := &resource.File{Path: path, Content: "text\n"}
	f.SetContent([]byte(f.Content))
	diff, err := f.Diff(ctx)
	if err != nil || !strings.Contains(diff, "binary files differ") {
		t.Fatalf("binary diff=%q err=%v", diff, err)
	}

	// Directory path fails ReadFile with non-IsNotExist error.
	fDir := &resource.File{Path: dir, Content: "text\n"}
	fDir.SetContent([]byte(fDir.Content))
	if _, err := fDir.Diff(ctx); err == nil {
		t.Fatal("expected read error for directory path")
	}
}

func TestFileSensitiveAndDecryptValidation(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "secret.env")
	if err := os.WriteFile(path, []byte("OLD=1\n"), 0600); err != nil {
		t.Fatal(err)
	}

	f := &resource.File{Path: path, Content: "NEW=top-secret\n", Mode: "0600", Sensitive: true}
	f.SetContent([]byte(f.Content))

	diff, err := f.Diff(ctx)
	if err != nil {
		t.Fatalf("sensitive diff: %v", err)
	}
	if !strings.Contains(diff, "sensitive file diff redacted") || strings.Contains(diff, "top-secret") {
		t.Fatalf("expected redacted diff, got:\n%s", diff)
	}

	b, err := bucket.New(filepath.Join(dir, "bucket"))
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Backup(b, "run-1"); err != nil {
		t.Fatalf("sensitive backup: %v", err)
	}
	entries, err := b.List()
	if err != nil || len(entries) != 1 {
		t.Fatalf("sensitive file should still be bucketed: entries=%v err=%v", entries, err)
	}

	badDecrypt := &resource.File{Path: path, Source: "a.age", Decrypt: "gpg"}
	badDecrypt.SetContent([]byte("x"))
	if err := badDecrypt.Validate(); err == nil {
		t.Fatal("expected unsupported decrypt error")
	}

	inlineDecrypt := &resource.File{Path: path, Content: "x", Decrypt: "age"}
	if err := inlineDecrypt.Validate(); err == nil {
		t.Fatal("expected decrypt-requires-source error")
	}
}
