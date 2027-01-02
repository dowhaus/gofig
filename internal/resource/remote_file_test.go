package resource_test

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dowhaus/gofig/internal/bucket"
	"github.com/dowhaus/gofig/internal/resource"
)

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func makeTarArchive(t *testing.T, gzipped bool, entries []struct {
	name     string
	typeflag byte
	body     string
	linkname string
	mode     int64
}) []byte {
	t.Helper()
	var buf bytes.Buffer
	var tw *tar.Writer
	var gw *gzip.Writer
	if gzipped {
		gw = gzip.NewWriter(&buf)
		tw = tar.NewWriter(gw)
	} else {
		tw = tar.NewWriter(&buf)
	}
	for _, e := range entries {
		tf := e.typeflag
		if tf == 0 {
			tf = tar.TypeReg
		}
		hdr := &tar.Header{
			Name:     e.name,
			Typeflag: tf,
			Mode:     e.mode,
			Size:     int64(len(e.body)),
			Linkname: e.linkname,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if tf == tar.TypeReg {
			if _, err := tw.Write([]byte(e.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if gw != nil {
		if err := gw.Close(); err != nil {
			t.Fatal(err)
		}
	}
	return buf.Bytes()
}

func makeZipArchive(t *testing.T, files map[string]string, dirs []string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, d := range dirs {
		hdr := &zip.FileHeader{Name: d}
		hdr.SetMode(os.ModeDir | 0o755)
		if _, err := zw.CreateHeader(hdr); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestRemoteFileValidateAndMetadata(t *testing.T) {
	bad := []*resource.RemoteFile{
		{Dest: "/tmp/a"},
		{URL: "ftp://example.com/a", Dest: "/tmp/a"},
		{URL: "https://example.com/a", Dest: "rel"},
		{URL: "https://example.com/a", Dest: "/"},
		{URL: "https://example.com/a", Dest: "/tmp/a", SHA256: "abc", SHA256URL: "https://example.com/a.sha256"},
		{URL: "https://example.com/a", Dest: "/tmp/a", SHA256: "not-hex"},
		{URL: "https://example.com/a", Dest: "/tmp/a", SHA256: strings.Repeat("z", 64)},
		{URL: "https://example.com/a", Dest: "/tmp/a", SHA256URL: "ftp://bad"},
		{URL: "https://example.com/a", Dest: "/tmp/a", StripComponents: -1},
		{URL: "https://example.com/a", Dest: "/tmp/a", StripComponents: 1},
		{URL: "https://example.com/a", Dest: "/tmp/a", Subpath: "sub"},
		{URL: "https://example.com/a", Dest: "/tmp/a", Mode: "bad"},
	}
	for i, r := range bad {
		if err := r.Validate(); err == nil {
			t.Fatalf("case %d: expected validate error for %+v", i, r)
		}
	}

	r := &resource.RemoteFile{URL: "https://example.com/a.tgz", Dest: "/opt/a", Extract: true, StripComponents: 1}
	if err := r.Validate(); err != nil {
		t.Fatalf("validate: %v", err)
	}
	if r.ID() != "remote_file:/opt/a" {
		t.Fatalf("ID = %q", r.ID())
	}
	r.IDField = "custom-rf"
	if r.ID() != "custom-rf" {
		t.Fatalf("custom ID = %q", r.ID())
	}
	if r.Phase() != resource.PhaseFiles {
		t.Fatalf("Phase = %v", r.Phase())
	}
}

func TestRemoteFilePlainDownloadChecksumAndBackup(t *testing.T) {
	ctx := context.Background()
	payload := []byte("#!/bin/sh\necho hi\n")
	sum := sha256Hex(payload)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/tool-linux-amd64-v1":
			_, _ = w.Write(payload)
		case "/tool.sha256":
			_, _ = w.Write([]byte(sum + "\n"))
		case "/checksums.txt":
			_, _ = w.Write([]byte(sum + "  tool-linux-amd64-v1\n"))
		case "/bad.sha256":
			_, _ = w.Write([]byte(strings.Repeat("0", 64) + "\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	root := t.TempDir()
	dest := filepath.Join(root, "bin", "tool")
	rf := &resource.RemoteFile{
		URL:      srv.URL + "/tool-{os}-{arch}-{version}",
		Dest:     dest,
		SHA256:   sum,
		Version:  "v1",
		Mode:     "0755",
		StateDir: filepath.Join(root, "state"),
		Arch:     "amd64",
		OS:       "linux",
		Client:   srv.Client(),
	}
	if drifted, detail, err := rf.Check(ctx); err != nil || !drifted || !strings.Contains(detail, "missing") {
		t.Fatalf("missing check: drifted=%v detail=%q err=%v", drifted, detail, err)
	}
	if changed, err := rf.Apply(ctx); err != nil || !changed {
		t.Fatalf("apply: changed=%v err=%v", changed, err)
	}
	if drifted, detail, err := rf.Check(ctx); err != nil || drifted {
		t.Fatalf("clean check: drifted=%v detail=%q err=%v", drifted, detail, err)
	}
	if changed, err := rf.Apply(ctx); err != nil || changed {
		t.Fatalf("noop apply: changed=%v err=%v", changed, err)
	}

	// Backup saves plain file.
	b, err := bucket.New(filepath.Join(root, "bucket"))
	if err != nil {
		t.Fatal(err)
	}
	if err := rf.Backup(b, "run-1"); err != nil {
		t.Fatal(err)
	}

	// Mode drift & checksum drift & version drift.
	if err := os.Chmod(dest, 0o600); err != nil {
		t.Fatal(err)
	}
	if drifted, detail, err := rf.Check(ctx); err != nil || !drifted || !strings.Contains(detail, "mode") {
		t.Fatalf("mode drift: drifted=%v detail=%q err=%v", drifted, detail, err)
	}
	if err := os.WriteFile(dest, []byte("tampered"), 0o755); err != nil {
		t.Fatal(err)
	}
	if drifted, detail, err := rf.Check(ctx); err != nil || !drifted || !strings.Contains(detail, "checksum") {
		t.Fatalf("checksum drift: drifted=%v detail=%q err=%v", drifted, detail, err)
	}
	rf.Version = "v2"
	if drifted, detail, err := rf.Check(ctx); err != nil || !drifted || detail != "version differs" {
		t.Fatalf("version drift: drifted=%v detail=%q err=%v", drifted, detail, err)
	}
	rf.VersionFile = filepath.Join(root, "missing.ver")
	if drifted, detail, err := rf.Check(ctx); err != nil || !drifted || detail != "version unknown" {
		t.Fatalf("version unknown: drifted=%v detail=%q err=%v", drifted, detail, err)
	}

	// SHA256URL single-hash and checksum-list formats + mismatch.
	for _, sumPath := range []string{"/tool.sha256", "/checksums.txt"} {
		d2 := filepath.Join(root, "out-"+strings.TrimPrefix(sumPath, "/"))
		rf2 := &resource.RemoteFile{
			URL:       srv.URL + "/tool-{os}-{arch}-{version}",
			Dest:      d2,
			SHA256URL: srv.URL + sumPath,
			Version:   "v1",
			Arch:      "amd64",
			OS:        "linux",
			StateDir:  filepath.Join(root, "state2"),
			Client:    srv.Client(),
			Owner:     "1000",
			Group:     "1000",
			Chown:     func(string, int, int) error { return nil },
		}
		if changed, err := rf2.Apply(ctx); err != nil || !changed {
			t.Fatalf("%s apply: changed=%v err=%v", sumPath, changed, err)
		}
	}

	// Mismatched inline sha256 and sha256_url fail.
	rfBadInline := &resource.RemoteFile{
		URL:    srv.URL + "/tool-linux-amd64-v1",
		Dest:   filepath.Join(root, "bad1"),
		SHA256: strings.Repeat("0", 64),
		Client: srv.Client(),
	}
	if _, err := rfBadInline.Apply(ctx); err == nil {
		t.Fatal("expected inline checksum mismatch")
	}
	rfBadURL := &resource.RemoteFile{
		URL:       srv.URL + "/tool-linux-amd64-v1",
		Dest:      filepath.Join(root, "bad2"),
		SHA256URL: srv.URL + "/bad.sha256",
		Client:    srv.Client(),
	}
	if _, err := rfBadURL.Apply(ctx); err == nil {
		t.Fatal("expected sha256_url mismatch")
	}
}

func TestRemoteFileExtractTarGzTarAndZip(t *testing.T) {
	ctx := context.Background()

	tgz := makeTarArchive(t, true, []struct {
		name     string
		typeflag byte
		body     string
		linkname string
		mode     int64
	}{
		{name: "go/", typeflag: tar.TypeDir, mode: 0o755},
		{name: "go/bin/", typeflag: tar.TypeDir, mode: 0o755},
		{name: "go/bin/go", body: "binary", mode: 0o755},
		{name: "go/bin/go-link", typeflag: tar.TypeSymlink, linkname: "go"},
	})
	subTgz := makeTarArchive(t, true, []struct {
		name     string
		typeflag byte
		body     string
		linkname string
		mode     int64
	}{
		{name: "repo-v1.0/custom_components/fireboard/", typeflag: tar.TypeDir, mode: 0o755},
		{name: "repo-v1.0/custom_components/fireboard/manifest.json", body: `{"version":"1.0"}`},
		{name: "repo-v1.0/README.md", body: "ignored"},
	})
	plainTar := makeTarArchive(t, false, []struct {
		name     string
		typeflag byte
		body     string
		linkname string
		mode     int64
	}{
		{name: "sub/", typeflag: tar.TypeDir, mode: 0o755},
		{name: "sub/a.txt", body: "hello"},
	})
	zipData := makeZipArchive(t, map[string]string{
		"pkg-1/inner/file.txt": "zipped",
		"pkg-1/other.txt":      "skip",
	}, []string{"pkg-1/inner/"})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/go.tar.gz":
			_, _ = w.Write(tgz)
		case "/fireboard.tar.gz":
			_, _ = w.Write(subTgz)
		case "/plain.tar":
			_, _ = w.Write(plainTar)
		case "/pkg.zip":
			_, _ = w.Write(zipData)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	root := t.TempDir()

	// 1. tar.gz with strip_components + atomic replace of existing dir + Backup no-op.
	goDest := filepath.Join(root, "go")
	if err := os.MkdirAll(goDest, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(goDest, "stale.txt"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	rfGo := &resource.RemoteFile{
		URL:             srv.URL + "/go.tar.gz",
		Dest:            goDest,
		Version:         "1.27",
		Extract:         true,
		StripComponents: 1,
		StateDir:        filepath.Join(root, "state"),
		Client:          srv.Client(),
		Owner:           "1000",
		Chown:           func(string, int, int) error { return nil },
	}
	if err := rfGo.Backup(nil, "r1"); err != nil {
		t.Fatalf("extract backup should be noop: %v", err)
	}
	if changed, err := rfGo.Apply(ctx); err != nil || !changed {
		t.Fatalf("go extract: changed=%v err=%v", changed, err)
	}
	if _, err := os.Stat(filepath.Join(goDest, "stale.txt")); !os.IsNotExist(err) {
		t.Fatal("stale file was not replaced")
	}
	if got, err := os.ReadFile(filepath.Join(goDest, "bin/go")); err != nil || string(got) != "binary" {
		t.Fatalf("extracted bin/go = %q err=%v", got, err)
	}

	// 2. tar.gz with nested subpath (GitHub archive layout).
	fbDest := filepath.Join(root, "fireboard")
	rfFB := &resource.RemoteFile{
		URL:      srv.URL + "/fireboard.tar.gz",
		Dest:     fbDest,
		Version:  "v1.0",
		Extract:  true,
		Subpath:  "custom_components/fireboard",
		StateDir: filepath.Join(root, "state"),
		Client:   srv.Client(),
	}
	if changed, err := rfFB.Apply(ctx); err != nil || !changed {
		t.Fatalf("fireboard extract: changed=%v err=%v", changed, err)
	}
	if got, err := os.ReadFile(filepath.Join(fbDest, "manifest.json")); err != nil || string(got) != `{"version":"1.0"}` {
		t.Fatalf("manifest = %q err=%v", got, err)
	}

	// 3. plain .tar with exact subpath.
	tarDest := filepath.Join(root, "plain")
	rfTar := &resource.RemoteFile{
		URL:     srv.URL + "/plain.tar",
		Dest:    tarDest,
		Extract: true,
		Subpath: "sub",
		Client:  srv.Client(),
	}
	if changed, err := rfTar.Apply(ctx); err != nil || !changed {
		t.Fatalf("plain tar extract: changed=%v err=%v", changed, err)
	}
	if got, err := os.ReadFile(filepath.Join(tarDest, "a.txt")); err != nil || string(got) != "hello" {
		t.Fatalf("a.txt = %q err=%v", got, err)
	}

	// 4. .zip with subpath.
	zipDest := filepath.Join(root, "zipped")
	rfZip := &resource.RemoteFile{
		URL:     srv.URL + "/pkg.zip",
		Dest:    zipDest,
		Extract: true,
		Subpath: "inner",
		Client:  srv.Client(),
	}
	if changed, err := rfZip.Apply(ctx); err != nil || !changed {
		t.Fatalf("zip extract: changed=%v err=%v", changed, err)
	}
	if got, err := os.ReadFile(filepath.Join(zipDest, "file.txt")); err != nil || string(got) != "zipped" {
		t.Fatalf("file.txt = %q err=%v", got, err)
	}
}

func TestRemoteFileErrorsAndSafety(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()

	// Dest type mismatches (dir vs file).
	asDir := filepath.Join(root, "dir")
	_ = os.MkdirAll(asDir, 0o755)
	if drifted, detail, err := (&resource.RemoteFile{URL: "https://example.com/a", Dest: asDir}).Check(ctx); err != nil || !drifted || !strings.Contains(detail, "is a directory") {
		t.Fatalf("dir mismatch: drifted=%v detail=%q err=%v", drifted, detail, err)
	}
	asFile := filepath.Join(root, "file")
	_ = os.WriteFile(asFile, []byte("x"), 0o644)
	if drifted, detail, err := (&resource.RemoteFile{URL: "https://example.com/a.tgz", Dest: asFile, Extract: true}).Check(ctx); err != nil || !drifted || !strings.Contains(detail, "not a directory") {
		t.Fatalf("file mismatch: drifted=%v detail=%q err=%v", drifted, detail, err)
	}

	// Stat error and bad version file read.
	if _, _, err := (&resource.RemoteFile{URL: "https://example.com/a", Dest: "/dev/null/nope"}).Check(ctx); err == nil {
		t.Fatal("expected stat error")
	}
	if _, _, err := (&resource.RemoteFile{URL: "https://example.com/a", Dest: asFile, Version: "1", VersionFile: root}).Check(ctx); err == nil {
		t.Fatal("expected version read error")
	}
	// Ownership drift check on existing file.
	if drifted, _, err := (&resource.RemoteFile{URL: "https://example.com/a", Dest: asFile, Owner: "gofig-no-such-user-999"}).Check(ctx); err != nil || !drifted {
		t.Fatalf("expected ownership pending drift: drifted=%v err=%v", drifted, err)
	}

	// Unsafe archives (absolute symlink, escaping symlink, corrupt gzip, corrupt zip, empty match, HTTP 404).
	absLinkTar := makeTarArchive(t, false, []struct {
		name     string
		typeflag byte
		body     string
		linkname string
		mode     int64
	}{{name: "bad", typeflag: tar.TypeSymlink, linkname: "/etc/passwd"}})
	escLinkTar := makeTarArchive(t, false, []struct {
		name     string
		typeflag byte
		body     string
		linkname string
		mode     int64
	}{{name: "bad", typeflag: tar.TypeSymlink, linkname: "../../etc/passwd"}})
	emptyMatchTar := makeTarArchive(t, false, []struct {
		name     string
		typeflag byte
		body     string
		linkname string
		mode     int64
	}{{name: "other/a", body: "x"}})
	emptyMatchZip := makeZipArchive(t, map[string]string{"other/a": "x"}, nil)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/abs.tar":
			_, _ = w.Write(absLinkTar)
		case "/esc.tar":
			_, _ = w.Write(escLinkTar)
		case "/bad.tar.gz":
			_, _ = w.Write([]byte("not gzip"))
		case "/corrupt.tar":
			_, _ = w.Write([]byte("not a tar header at all"))
		case "/bad.zip":
			_, _ = w.Write([]byte("not a zip"))
		case "/nomatch.tar":
			_, _ = w.Write(emptyMatchTar)
		case "/nomatch.zip":
			_, _ = w.Write(emptyMatchZip)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	for _, tc := range []struct {
		path    string
		subpath string
	}{
		{"/404.tar", ""},
		{"/abs.tar", ""},
		{"/esc.tar", ""},
		{"/bad.tar.gz", ""},
		{"/corrupt.tar", ""},
		{"/bad.zip", ""},
		{"/nomatch.tar", "missing"},
		{"/nomatch.zip", "missing"},
	} {
		rf := &resource.RemoteFile{
			URL:     srv.URL + tc.path,
			Dest:    filepath.Join(root, "out-"+strings.TrimPrefix(tc.path, "/")),
			Extract: true,
			Subpath: tc.subpath,
			Client:  srv.Client(),
		}
		if _, err := rf.Apply(ctx); err == nil {
			t.Fatalf("%s: expected error", tc.path)
		}
	}

	// Chown failure during extract and plain download.
	okTar := makeTarArchive(t, false, []struct {
		name     string
		typeflag byte
		body     string
		linkname string
		mode     int64
	}{{name: "a", body: "x"}})
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(okTar)
	}))
	t.Cleanup(srv2.Close)

	if _, err := (&resource.RemoteFile{
		URL:     srv2.URL + "/ok.tar",
		Dest:    filepath.Join(root, "chown-extract"),
		Extract: true,
		Owner:   "1000",
		Chown:   func(string, int, int) error { return errors.New("chown failed") },
		Client:  srv2.Client(),
	}).Apply(ctx); err == nil {
		t.Fatal("expected chown error in extract")
	}
	if _, err := (&resource.RemoteFile{
		URL:    srv2.URL + "/ok.bin",
		Dest:   filepath.Join(root, "chown-plain"),
		Owner:  "1000",
		Chown:  func(string, int, int) error { return errors.New("chown failed") },
		Client: srv2.Client(),
	}).Apply(ctx); err == nil {
		t.Fatal("expected chown error in plain write")
	}
	// sha256_url 404 propagates.
	if _, err := (&resource.RemoteFile{
		URL:       srv2.URL + "/ok.bin",
		Dest:      filepath.Join(root, "sum404"),
		SHA256URL: srv.URL + "/404.sha256",
		Client:    srv2.Client(),
	}).Apply(ctx); err == nil {
		t.Fatal("expected sha256_url download error")
	}
}
