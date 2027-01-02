package resource_test

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"github.com/dowhaus/gofig/internal/resource"
)

func TestMetaAndDefaultUserLingerDir(t *testing.T) {
	var m resource.Meta
	m.SetMeta([]string{"a"}, []string{"b"}, []string{"c"})
	if !slices.Equal(m.BeforeIDs(), []string{"a"}) ||
		!slices.Equal(m.AfterIDs(), []string{"b"}) ||
		!slices.Equal(m.NotifyTargets(), []string{"c"}) {
		t.Fatalf("meta = %+v", m)
	}

	u := &resource.User{
		Name:   "gofig-no-such-user-999",
		Linger: new(false),
		LookupUser: func(string) (resource.UserInfo, bool, error) {
			return resource.UserInfo{}, true, nil
		},
	}
	if _, _, err := u.Check(context.Background()); err != nil {
		t.Fatalf("default linger dir check: %v", err)
	}
}

func TestDirAndFileExtraErrorPaths(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()

	// Dir Chmod error on root-owned directory (when non-root).
	if os.Geteuid() != 0 {
		if _, err := (&resource.Dir{Path: "/", Mode: "0700"}).Apply(ctx); err == nil {
			t.Fatal("expected chmod error on /")
		}
	}

	// File absent: Remove error on read-only parent dir.
	ro := filepath.Join(root, "ro")
	victim := filepath.Join(ro, "f")
	_ = os.MkdirAll(ro, 0o755)
	_ = os.WriteFile(victim, []byte("x"), 0o644)
	_ = os.Chmod(ro, 0o500)
	t.Cleanup(func() { _ = os.Chmod(ro, 0o700) })
	if _, err := (&resource.File{Path: victim, State: "absent"}).Apply(ctx); err == nil {
		t.Fatal("expected remove error")
	}

	// File absent Diff: ReadFile error on directory.
	subDir := filepath.Join(root, "adir")
	_ = os.MkdirAll(subDir, 0o755)
	if _, err := (&resource.File{Path: subDir, State: "absent"}).Diff(ctx); err == nil {
		t.Fatal("expected read error on directory absent diff")
	}

	// File link: MkdirAll error under read-only parent.
	if _, err := (&resource.File{Path: filepath.Join(ro, "sub", "lnk"), Link: "/a"}).Apply(ctx); err == nil {
		t.Fatal("expected link mkdir error")
	}

	// File link: Symlink error in read-only parent.
	if _, err := (&resource.File{Path: filepath.Join(ro, "lnk"), Link: "/a"}).Apply(ctx); err == nil {
		t.Fatal("expected symlink error")
	}

	// File link: stale temp symlink path is a non-empty directory (triggers remove debug log + symlink error).
	staleDir := filepath.Join(root, ".gofig-link-target")
	_ = os.MkdirAll(filepath.Join(staleDir, "inner"), 0o755)
	if _, err := (&resource.File{Path: filepath.Join(root, "target"), Link: "/a"}).Apply(ctx); err == nil {
		t.Fatal("expected symlink error when temp link path is a non-empty dir")
	}
}

type staticLookup struct {
	uid string
	gid string
}

func (s staticLookup) Lookup(string) (*user.User, error)       { return &user.User{Uid: s.uid}, nil }
func (s staticLookup) LookupGroup(string) (*user.Group, error) { return &user.Group{Gid: s.gid}, nil }

func TestRemoteFileExtraCoveragePaths(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()

	// Default StateDir, Lookup seam, bad mode in Check, unreadable file for fileSHA256.
	existing := filepath.Join(root, "existing")
	_ = os.WriteFile(existing, []byte("hello"), 0o644)
	rfState := &resource.RemoteFile{
		URL:     "https://example.com/a",
		Dest:    existing,
		Version: "v1",
		Owner:   "someone",
		Lookup:  staticLookup{uid: strconv.Itoa(os.Getuid()), gid: strconv.Itoa(os.Getgid())},
	}
	// Exercise default StateDir path (on hosts with root-only /var/lib/gofig this may return permission denied).
	_, _, _ = rfState.Check(ctx)
	rfState.StateDir = filepath.Join(root, "state-check")
	if drifted, _, err := rfState.Check(ctx); err != nil || !drifted {
		t.Fatalf("StateDir check: drifted=%v err=%v", drifted, err)
	}
	// Exercise Lookup seam on clean file without Version.
	rfLookup := &resource.RemoteFile{
		URL:    "https://example.com/a",
		Dest:   existing,
		Owner:  "someone",
		Lookup: staticLookup{uid: strconv.Itoa(os.Getuid()), gid: strconv.Itoa(os.Getgid())},
	}
	if drifted, _, err := rfLookup.Check(ctx); err != nil || drifted {
		t.Fatalf("Lookup check: drifted=%v err=%v", drifted, err)
	}
	if _, _, err := (&resource.RemoteFile{URL: "https://example.com/a", Dest: existing, Mode: "bad"}).Check(ctx); err == nil {
		t.Fatal("expected bad mode check error")
	}

	if os.Geteuid() != 0 {
		unreadable := filepath.Join(root, "unreadable")
		_ = os.WriteFile(unreadable, []byte("x"), 0o000)
		t.Cleanup(func() { _ = os.Chmod(unreadable, 0o644) })
		if _, _, err := (&resource.RemoteFile{URL: "https://example.com/a", Dest: unreadable, SHA256: sha256Hex([]byte("x"))}).Check(ctx); err == nil {
			t.Fatal("expected fileSHA256 read error")
		}
	}

	// Download errors: invalid URL, connection error, and default http.DefaultClient + default os.Chown.
	if _, err := (&resource.RemoteFile{URL: "http://\x7f/bad", Dest: filepath.Join(root, "u1")}).Apply(ctx); err == nil {
		t.Fatal("expected bad URL request error")
	}
	if _, err := (&resource.RemoteFile{URL: "http://127.0.0.1:1/unreachable", Dest: filepath.Join(root, "u2")}).Apply(ctx); err == nil {
		t.Fatal("expected connection error")
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok.bin":
			_, _ = w.Write([]byte("payload"))
		case "/dotdot.tar":
			_, _ = w.Write(makeTarArchive(t, false, []struct {
				name     string
				typeflag byte
				body     string
				linkname string
				mode     int64
			}{
				{name: "./", typeflag: tar.TypeDir},
				{name: "../escape", body: "no"},
				{name: "good.txt", body: "yes"},
			}))
		case "/dir-conflict.tar":
			_, _ = w.Write(makeTarArchive(t, false, []struct {
				name     string
				typeflag byte
				body     string
				linkname string
				mode     int64
			}{
				{name: "a", body: "file"},
				{name: "a/b/", typeflag: tar.TypeDir},
			}))
		case "/file-conflict.tar":
			_, _ = w.Write(makeTarArchive(t, false, []struct {
				name     string
				typeflag byte
				body     string
				linkname string
				mode     int64
			}{
				{name: "a/", typeflag: tar.TypeDir},
				{name: "a", body: "file"},
			}))
		case "/file-parent-conflict.tar":
			_, _ = w.Write(makeTarArchive(t, false, []struct {
				name     string
				typeflag byte
				body     string
				linkname string
				mode     int64
			}{
				{name: "a", body: "file"},
				{name: "a/b", body: "nested"},
			}))
		case "/symlink-parent-conflict.tar":
			_, _ = w.Write(makeTarArchive(t, false, []struct {
				name     string
				typeflag byte
				body     string
				linkname string
				mode     int64
			}{
				{name: "a", body: "file"},
				{name: "a/b", typeflag: tar.TypeSymlink, linkname: "x"},
			}))
		case "/symlink-dup.tar":
			_, _ = w.Write(makeTarArchive(t, false, []struct {
				name     string
				typeflag byte
				body     string
				linkname string
				mode     int64
			}{
				{name: "a", typeflag: tar.TypeSymlink, linkname: "x"},
				{name: "a", typeflag: tar.TypeSymlink, linkname: "y"},
			}))
		case "/dir-conflict.zip":
			var buf bytes.Buffer
			zw := zip.NewWriter(&buf)
			w1, _ := zw.Create("a")
			_, _ = w1.Write([]byte("file"))
			hdr := &zip.FileHeader{Name: "a/b/"}
			hdr.SetMode(os.ModeDir | 0o755)
			_, _ = zw.CreateHeader(hdr)
			_ = zw.Close()
			_, _ = w.Write(buf.Bytes())
		case "/file-conflict.zip":
			var buf bytes.Buffer
			zw := zip.NewWriter(&buf)
			hdr := &zip.FileHeader{Name: "a/"}
			hdr.SetMode(os.ModeDir | 0o755)
			_, _ = zw.CreateHeader(hdr)
			w1, _ := zw.Create("a")
			_, _ = w1.Write([]byte("file"))
			_ = zw.Close()
			_, _ = w.Write(buf.Bytes())
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	// Default Client (nil) + default os.Chown (nil) with current UID.
	rfDefault := &resource.RemoteFile{
		URL:   srv.URL + "/ok.bin",
		Dest:  filepath.Join(root, "default-client.bin"),
		Owner: strconv.Itoa(os.Getuid()),
	}
	if changed, err := rfDefault.Apply(ctx); err != nil || !changed {
		t.Fatalf("default client/chown apply: changed=%v err=%v", changed, err)
	}

	// Unknown owner in Apply.
	if _, err := (&resource.RemoteFile{
		URL:    srv.URL + "/ok.bin",
		Dest:   filepath.Join(root, "unk-owner.bin"),
		Owner:  "gofig-no-such-user-999",
		Client: srv.Client(),
	}).Apply(ctx); err == nil {
		t.Fatal("expected unknown owner error in Apply")
	}

	// VersionFile mkdir and write errors.
	if _, err := (&resource.RemoteFile{
		URL:         srv.URL + "/ok.bin",
		Dest:        filepath.Join(root, "vf1.bin"),
		Version:     "1",
		VersionFile: "/dev/null/sub/v",
		Client:      srv.Client(),
	}).Apply(ctx); err == nil {
		t.Fatal("expected versionFile mkdir error")
	}
	vfDir := filepath.Join(root, "vfdir")
	_ = os.MkdirAll(vfDir, 0o755)
	if _, err := (&resource.RemoteFile{
		URL:         srv.URL + "/ok.bin",
		Dest:        filepath.Join(root, "vf2.bin"),
		Version:     "1",
		VersionFile: vfDir,
		Client:      srv.Client(),
	}).Apply(ctx); err == nil {
		t.Fatal("expected versionFile write error")
	}

	// writeFileAtomic errors: mkdir, write, rename (dest is non-empty dir).
	ro := filepath.Join(root, "ro-rf")
	_ = os.MkdirAll(ro, 0o500)
	t.Cleanup(func() { _ = os.Chmod(ro, 0o700) })
	if _, err := (&resource.RemoteFile{URL: srv.URL + "/ok.bin", Dest: filepath.Join(ro, "sub", "f"), Client: srv.Client()}).Apply(ctx); err == nil {
		t.Fatal("expected writeFileAtomic mkdir error")
	}
	if _, err := (&resource.RemoteFile{URL: srv.URL + "/ok.bin", Dest: filepath.Join(ro, "f"), Client: srv.Client()}).Apply(ctx); err == nil {
		t.Fatal("expected writeFileAtomic write error")
	}
	nonEmpty := filepath.Join(root, "nonempty")
	_ = os.MkdirAll(filepath.Join(nonEmpty, "child"), 0o755)
	if _, err := (&resource.RemoteFile{URL: srv.URL + "/ok.bin", Dest: nonEmpty, Client: srv.Client()}).Apply(ctx); err == nil {
		t.Fatal("expected writeFileAtomic rename error over non-empty dir")
	}

	// extractAtomic errors: mkdir, MkdirTemp, RemoveAll(backup) fail, Rename(dest, backup) fail, Rename(staging, dest) fail.
	if _, err := (&resource.RemoteFile{URL: srv.URL + "/dotdot.tar", Dest: filepath.Join(ro, "sub", "d"), Extract: true, Client: srv.Client()}).Apply(ctx); err == nil {
		t.Fatal("expected extractAtomic mkdir error")
	}
	if _, err := (&resource.RemoteFile{URL: srv.URL + "/dotdot.tar", Dest: filepath.Join(ro, "d"), Extract: true, Client: srv.Client()}).Apply(ctx); err == nil {
		t.Fatal("expected extractAtomic MkdirTemp error")
	}
	// dotdot tar skips ./ and ../escape and extracts good.txt.
	dotDest := filepath.Join(root, "dotdest")
	if changed, err := (&resource.RemoteFile{URL: srv.URL + "/dotdot.tar", Dest: dotDest, Extract: true, Client: srv.Client()}).Apply(ctx); err != nil || !changed {
		t.Fatalf("dotdot.tar apply: changed=%v err=%v", changed, err)
	}
	// Existing backup dir is read-only with child -> os.RemoveAll(backup) fails.
	lockedDest := filepath.Join(root, "locked")
	_ = os.MkdirAll(lockedDest, 0o755)
	lockedBackup := lockedDest + ".gofig-old"
	_ = os.MkdirAll(filepath.Join(lockedBackup, "inner"), 0o755)
	_ = os.Chmod(lockedBackup, 0o500)
	t.Cleanup(func() { _ = os.Chmod(lockedBackup, 0o700) })
	if _, err := (&resource.RemoteFile{
		URL:      srv.URL + "/dotdot.tar",
		Dest:     lockedDest,
		Version:  "v2",
		StateDir: filepath.Join(root, "state-locked"),
		Extract:  true,
		Client:   srv.Client(),
	}).Apply(ctx); err == nil {
		t.Fatal("expected RemoveAll(backup) error")
	}
	// Rename(dest, backup) and Rename(staging, dest) errors.
	swapDest := filepath.Join(root, "swap-dest")
	_ = os.MkdirAll(swapDest, 0o755)
	if _, err := (&resource.RemoteFile{
		URL:      srv.URL + "/dotdot.tar",
		Dest:     swapDest,
		Version:  "v2",
		StateDir: filepath.Join(root, "state-swap"),
		Extract:  true,
		Client:   srv.Client(),
		Rename:   func(string, string) error { return errors.New("rename backup fail") },
	}).Apply(ctx); err == nil {
		t.Fatal("expected rename backup error")
	}
	if _, err := (&resource.RemoteFile{
		URL:     srv.URL + "/dotdot.tar",
		Dest:    filepath.Join(root, "swap-new"),
		Extract: true,
		Client:  srv.Client(),
		Rename:  func(string, string) error { return errors.New("rename staging fail") },
	}).Apply(ctx); err == nil {
		t.Fatal("expected rename staging error")
	}

	// Tar/zip entry conflict errors.
	for _, path := range []string{
		"/dir-conflict.tar",
		"/file-conflict.tar",
		"/file-parent-conflict.tar",
		"/symlink-parent-conflict.tar",
		"/symlink-dup.tar",
		"/dir-conflict.zip",
		"/file-conflict.zip",
	} {
		rf := &resource.RemoteFile{
			URL:     srv.URL + path,
			Dest:    filepath.Join(root, "err-"+filepath.Base(path)),
			Extract: true,
			Client:  srv.Client(),
		}
		if _, err := rf.Apply(ctx); err == nil {
			t.Fatalf("%s: expected extract error", path)
		}
	}

	// Unsupported compression method in zip (triggers zf.Open error).
	rawZip := makeZipArchive(t, map[string]string{"a.txt": "hi"}, nil)
	// Patch compression method bytes (offset 8..9 in local file header and central directory) to 99.
	if len(rawZip) > 10 {
		patched := append([]byte(nil), rawZip...)
		patched[8] = 99
		patched[9] = 0
		if idx := bytes.Index(patched, []byte("PK\x01\x02")); idx >= 0 && idx+12 < len(patched) {
			patched[idx+10] = 99
			patched[idx+11] = 0
		}
		srvZip := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write(patched)
		}))
		t.Cleanup(srvZip.Close)
		if _, err := (&resource.RemoteFile{
			URL:     srvZip.URL + "/badmethod.zip",
			Dest:    filepath.Join(root, "badmethod"),
			Extract: true,
			Client:  srvZip.Client(),
		}).Apply(ctx); err == nil {
			t.Fatal("expected unsupported zip method error")
		}
	}
}
