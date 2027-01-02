package upgrade_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dowhaus/gofig/internal/upgrade"
)

func TestApplyVersion(t *testing.T) {
	ctx := context.Background()
	archive := buildTarGz(t, map[string][]byte{"gofig": []byte("new-bin")})
	target := filepath.Join(t.TempDir(), "gofig")
	if err := os.WriteFile(target, []byte("old-bin"), 0o755); err != nil {
		t.Fatal(err)
	}

	// Matching version makes no network calls.
	uNoNet := upgrade.New(
		upgrade.WithBaseURL("http://127.0.0.1:1"),
		upgrade.WithExecPath(target),
	)
	res, err := uNoNet.ApplyVersion(ctx, "v0.2.0", "0.2.0")
	if err != nil || res.Updated || res.Outdated {
		t.Fatalf("matching ApplyVersion: res=%+v err=%v", res, err)
	}

	// Target version installs exact release without hitting /releases/latest.
	u := upgrade.New(
		upgrade.WithBaseURL("https://example.test"),
		upgrade.WithHTTPClient(newReleaseClient(archive, "")),
		upgrade.WithPlatform("linux", "amd64"),
		upgrade.WithExecPath(target),
	)
	res, err = u.ApplyVersion(ctx, "v0.1.0", "v0.2.0")
	if err != nil || !res.Updated || res.Latest != "v0.2.0" || res.Target != target {
		t.Fatalf("pinned ApplyVersion: res=%+v err=%v", res, err)
	}
	got, err := os.ReadFile(target)
	if err != nil || string(got) != "new-bin" {
		t.Fatalf("target content = %q err=%v", got, err)
	}

	// Empty targetVersion falls back to Apply (latest).
	res, err = u.ApplyVersion(ctx, "v0.1.0", "")
	if err != nil || !res.Updated {
		t.Fatalf("fallback ApplyVersion: res=%+v err=%v", res, err)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func textResp(status int, body string, headers map[string]string) *http.Response {
	h := make(http.Header, len(headers))
	for k, v := range headers {
		h.Set(k, v)
	}
	return &http.Response{
		StatusCode: status,
		Header:     h,
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func bytesResp(status int, body []byte) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     make(http.Header),
		Body:       io.NopCloser(bytes.NewReader(body)),
	}
}

func buildTarGz(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range files {
		hdr := &tar.Header{
			Name:     name,
			Mode:     0755,
			Size:     int64(len(body)),
			Typeflag: tar.TypeReg,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func newReleaseClient(archive []byte, checksumOverride string) *http.Client {
	const (
		tag   = "v0.2.0"
		asset = "gofig_linux_amd64.tar.gz"
	)
	sum := sha256.Sum256(archive)
	checksums := fmt.Sprintf("%s  %s\n", hex.EncodeToString(sum[:]), asset)
	if checksumOverride != "" {
		checksums = checksumOverride
	}
	return &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			switch r.URL.Path {
			case "/releases/latest":
				return textResp(http.StatusFound, "", map[string]string{"Location": "/releases/tag/" + tag}), nil
			case "/releases/download/" + tag + "/checksums.txt":
				return textResp(http.StatusOK, checksums, nil), nil
			case "/releases/download/" + tag + "/" + asset:
				return bytesResp(http.StatusOK, archive), nil
			default:
				return textResp(http.StatusNotFound, "not found", nil), nil
			}
		}),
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

type fakeFS struct {
	createTempFn func(string, string) (upgrade.TempFile, error)
	renameFn     func(string, string) error
}

func (f fakeFS) CreateTemp(dir, pattern string) (upgrade.TempFile, error) {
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

func TestCheckOutdatedAndUpToDate(t *testing.T) {
	archive := buildTarGz(t, map[string][]byte{"gofig": []byte("new-bin")})
	client := newReleaseClient(archive, "")
	u := upgrade.New(
		nil,
		upgrade.WithBaseURL("https://example.test"),
		upgrade.WithHTTPClient(client),
		upgrade.WithPlatform("linux", "amd64"),
	)

	res, err := u.Check(context.Background(), "0.1.2")
	if err != nil {
		t.Fatal(err)
	}
	if !res.Outdated || res.Current != "v0.1.2" || res.Latest != "v0.2.0" {
		t.Fatalf("unexpected check result: %+v", res)
	}

	res, err = u.Check(context.Background(), "v0.2.0")
	if err != nil {
		t.Fatal(err)
	}
	if res.Outdated {
		t.Fatalf("expected up to date, got %+v", res)
	}

	res, err = u.Check(context.Background(), "dev")
	if err != nil {
		t.Fatal(err)
	}
	if !res.Outdated || res.Current != "dev" {
		t.Fatalf("expected dev outdated, got %+v", res)
	}
}

func TestApplyInstallsVerifiedBinary(t *testing.T) {
	archive := buildTarGz(t, map[string][]byte{
		"README.md": []byte("readme"),
		"gofig":     []byte("#!/bin/sh\necho v0.2.0\n"),
	})
	client := newReleaseClient(archive, "")
	target := filepath.Join(t.TempDir(), "gofig")
	if err := os.WriteFile(target, []byte("old"), 0755); err != nil {
		t.Fatal(err)
	}

	u := upgrade.New(
		upgrade.WithBaseURL("https://example.test"),
		upgrade.WithHTTPClient(client),
		upgrade.WithPlatform("linux", "amd64"),
		upgrade.WithExecPath(target),
	)
	res, err := u.Apply(context.Background(), "v0.1.2")
	if err != nil {
		t.Fatal(err)
	}
	if !res.Updated || res.Target != target {
		t.Fatalf("unexpected apply result: %+v", res)
	}
	got, err := os.ReadFile(target)
	if err != nil || string(got) != "#!/bin/sh\necho v0.2.0\n" {
		t.Fatalf("installed binary = %q, %v", got, err)
	}
	st, err := os.Stat(target)
	if err != nil || st.Mode().Perm() != 0755 {
		t.Fatalf("mode = %v, %v", st.Mode().Perm(), err)
	}

	// Already up to date is a no-op.
	res, err = u.Apply(context.Background(), "v0.2.0")
	if err != nil || res.Updated {
		t.Fatalf("expected no-op apply, got %+v, %v", res, err)
	}
}

func TestApplyUsesExecutableLookup(t *testing.T) {
	archive := buildTarGz(t, map[string][]byte{"gofig": []byte("bin")})
	client := newReleaseClient(archive, "")

	// Default os.Executable path covered without touching the test binary.
	u := upgrade.New(
		upgrade.WithBaseURL("https://example.test"),
		upgrade.WithHTTPClient(client),
		upgrade.WithPlatform("linux", "amd64"),
		upgrade.WithFS(fakeFS{
			createTempFn: func(string, string) (upgrade.TempFile, error) {
				return nil, errors.New("stop before write")
			},
		}),
	)
	if _, err := u.Apply(context.Background(), "v0.1.0"); err == nil {
		t.Fatal("expected createTemp error")
	}

	// Injectable executable error.
	u = upgrade.New(
		upgrade.WithBaseURL("https://example.test"),
		upgrade.WithHTTPClient(client),
		upgrade.WithExecutable(func() (string, error) { return "", errors.New("exec") }),
	)
	if _, err := u.Apply(context.Background(), "v0.1.0"); err == nil {
		t.Fatal("expected executable lookup error")
	}
}

func TestCheckAndDownloadErrors(t *testing.T) {
	ctx := context.Background()

	// Invalid URL for latestTag.
	u := upgrade.New(upgrade.WithBaseURL("://bad"))
	if _, err := u.Check(ctx, "v0.1.0"); err == nil {
		t.Fatal("expected invalid URL error")
	}

	// Transport error during latestTag.
	errClient := &http.Client{
		Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return nil, errors.New("network down")
		}),
	}
	u = upgrade.New(upgrade.WithBaseURL("https://example.test"), upgrade.WithHTTPClient(errClient))
	if _, err := u.Check(ctx, "v0.1.0"); err == nil {
		t.Fatal("expected connection error")
	}

	// Missing redirect Location header.
	noLocClient := &http.Client{
		Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return textResp(http.StatusOK, "", nil), nil
		}),
	}
	u = upgrade.New(upgrade.WithBaseURL("https://example.test"), upgrade.WithHTTPClient(noLocClient))
	if _, err := u.Check(ctx, "v0.1.0"); err == nil {
		t.Fatal("expected redirect error")
	}

	// Checksums 404.
	noChecksumsClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path == "/releases/latest" {
				return textResp(http.StatusFound, "", map[string]string{"Location": "/releases/tag/v0.2.0"}), nil
			}
			return textResp(http.StatusNotFound, "", nil), nil
		}),
	}
	u = upgrade.New(
		upgrade.WithBaseURL("https://example.test"),
		upgrade.WithHTTPClient(noChecksumsClient),
		upgrade.WithPlatform("linux", "amd64"),
		upgrade.WithExecPath(filepath.Join(t.TempDir(), "gofig")),
	)
	if _, err := u.Apply(ctx, "v0.1.0"); err == nil {
		t.Fatal("expected checksums 404 error")
	}

	// Invalid request URL during download (bad percent escape in arch).
	badArchClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			switch r.URL.Path {
			case "/releases/latest":
				return textResp(http.StatusFound, "", map[string]string{"Location": "/releases/tag/v0.2.0"}), nil
			case "/releases/download/v0.2.0/checksums.txt":
				return textResp(http.StatusOK, "deadbeef  gofig_linux_%zz.tar.gz\n", nil), nil
			default:
				return textResp(http.StatusNotFound, "", nil), nil
			}
		}),
	}
	u = upgrade.New(
		upgrade.WithBaseURL("https://example.test"),
		upgrade.WithHTTPClient(badArchClient),
		upgrade.WithPlatform("linux", "%zz"),
		upgrade.WithExecPath(filepath.Join(t.TempDir(), "gofig")),
	)
	if _, err := u.Apply(ctx, "v0.1.0"); err == nil {
		t.Fatal("expected invalid download URL error")
	}

	// Transport error during download after latest redirect succeeds.
	dropClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path == "/releases/latest" {
				return textResp(http.StatusFound, "", map[string]string{"Location": "/releases/tag/v0.2.0"}), nil
			}
			return nil, errors.New("connection reset")
		}),
	}
	u = upgrade.New(
		upgrade.WithBaseURL("https://example.test"),
		upgrade.WithHTTPClient(dropClient),
		upgrade.WithExecPath(filepath.Join(t.TempDir(), "gofig")),
	)
	if _, err := u.Apply(ctx, "v0.1.0"); err == nil {
		t.Fatal("expected download transport error")
	}
}

func TestApplyChecksumAndArchiveErrors(t *testing.T) {
	ctx := context.Background()
	target := filepath.Join(t.TempDir(), "gofig")

	// Missing asset entry in checksums.txt.
	client := newReleaseClient([]byte("x"), "deadbeef  other.tar.gz\n")
	u := upgrade.New(
		upgrade.WithBaseURL("https://example.test"),
		upgrade.WithHTTPClient(client),
		upgrade.WithPlatform("linux", "amd64"),
		upgrade.WithExecPath(target),
	)
	if _, err := u.Apply(ctx, "v0.1.0"); err == nil || !strings.Contains(err.Error(), "no checksum") {
		t.Fatalf("expected missing checksum error, got %v", err)
	}

	// Archive download 404 after checksums succeed.
	noArchiveClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			switch r.URL.Path {
			case "/releases/latest":
				return textResp(http.StatusFound, "", map[string]string{"Location": "/releases/tag/v0.2.0"}), nil
			case "/releases/download/v0.2.0/checksums.txt":
				return textResp(http.StatusOK, "deadbeef  gofig_linux_amd64.tar.gz\n", nil), nil
			default:
				return textResp(http.StatusNotFound, "", nil), nil
			}
		}),
	}
	u = upgrade.New(
		upgrade.WithBaseURL("https://example.test"),
		upgrade.WithHTTPClient(noArchiveClient),
		upgrade.WithPlatform("linux", "amd64"),
		upgrade.WithExecPath(target),
	)
	if _, err := u.Apply(ctx, "v0.1.0"); err == nil {
		t.Fatal("expected archive 404 error")
	}

	// Checksum mismatch.
	client = newReleaseClient([]byte("actual"), "00000000  gofig_linux_amd64.tar.gz\n")
	u = upgrade.New(
		upgrade.WithBaseURL("https://example.test"),
		upgrade.WithHTTPClient(client),
		upgrade.WithPlatform("linux", "amd64"),
		upgrade.WithExecPath(target),
	)
	if _, err := u.Apply(ctx, "v0.1.0"); err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("expected checksum mismatch, got %v", err)
	}

	// Corrupt gzip archive (with matching checksum).
	client = newReleaseClient([]byte("not gzip"), "")
	u = upgrade.New(
		upgrade.WithBaseURL("https://example.test"),
		upgrade.WithHTTPClient(client),
		upgrade.WithPlatform("linux", "amd64"),
		upgrade.WithExecPath(target),
	)
	if _, err := u.Apply(ctx, "v0.1.0"); err == nil {
		t.Fatal("expected gzip error")
	}

	// Valid gzip wrapping corrupt tar bytes.
	var badTar bytes.Buffer
	gz := gzip.NewWriter(&badTar)
	_, _ = gz.Write([]byte("not a tar archive at all"))
	_ = gz.Close()
	client = newReleaseClient(badTar.Bytes(), "")
	u = upgrade.New(
		upgrade.WithBaseURL("https://example.test"),
		upgrade.WithHTTPClient(client),
		upgrade.WithPlatform("linux", "amd64"),
		upgrade.WithExecPath(target),
	)
	if _, err := u.Apply(ctx, "v0.1.0"); err == nil {
		t.Fatal("expected tar error")
	}

	// Valid tar.gz missing the gofig binary.
	noBin := buildTarGz(t, map[string][]byte{"README.md": []byte("hi")})
	client = newReleaseClient(noBin, "")
	u = upgrade.New(
		upgrade.WithBaseURL("https://example.test"),
		upgrade.WithHTTPClient(client),
		upgrade.WithPlatform("linux", "amd64"),
		upgrade.WithExecPath(target),
	)
	if _, err := u.Apply(ctx, "v0.1.0"); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("expected missing binary error, got %v", err)
	}
}

func TestApplyAtomicWriteErrors(t *testing.T) {
	ctx := context.Background()
	archive := buildTarGz(t, map[string][]byte{"gofig": []byte("bin")})
	client := newReleaseClient(archive, "")
	target := filepath.Join(t.TempDir(), "gofig")

	cases := []struct {
		name string
		fsys upgrade.FS
	}{
		{"chmod", fakeFS{createTempFn: func(string, string) (upgrade.TempFile, error) {
			return &fakeTemp{name: "tmp", chmodErr: errors.New("chmod")}, nil
		}}},
		{"write", fakeFS{createTempFn: func(string, string) (upgrade.TempFile, error) {
			return &fakeTemp{name: "tmp", writeErr: errors.New("write")}, nil
		}}},
		{"sync", fakeFS{createTempFn: func(string, string) (upgrade.TempFile, error) {
			return &fakeTemp{name: "tmp", syncErr: errors.New("sync")}, nil
		}}},
		{"close", fakeFS{createTempFn: func(string, string) (upgrade.TempFile, error) {
			return &fakeTemp{name: "tmp", closeErr: errors.New("close")}, nil
		}}},
		{"rename", fakeFS{renameFn: func(string, string) error {
			return errors.New("rename")
		}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			u := upgrade.New(
				upgrade.WithBaseURL("https://example.test"),
				upgrade.WithHTTPClient(client),
				upgrade.WithPlatform("linux", "amd64"),
				upgrade.WithExecPath(target),
				upgrade.WithFS(tc.fsys),
			)
			if _, err := u.Apply(ctx, "v0.1.0"); err == nil {
				t.Fatalf("expected %s error", tc.name)
			}
		})
	}
}
