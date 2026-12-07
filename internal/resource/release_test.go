package resource_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/dowhaus/gofig/internal/resource"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func newMockClient(routes map[string][]byte) *http.Client {
	return &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			body, ok := routes[req.URL.Path]
			if !ok {
				return &http.Response{
					StatusCode: http.StatusNotFound,
					Body:       io.NopCloser(bytes.NewReader(nil)),
					Request:    req,
				}, nil
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(bytes.NewReader(body)),
				Request:    req,
			}, nil
		}),
	}
}

func TestGitHubReleaseValidationAndMetadata(t *testing.T) {
	for _, r := range []*resource.GitHubRelease{
		{},
		{Repo: "a/b"},
		{Repo: "a/b", Version: "v1.0.0"},
		{Repo: "a/b", Version: "v1.0.0", Asset: "bin"},
	} {
		if err := r.Validate(); err == nil {
			t.Fatalf("expected validate error for %+v", r)
		}
	}

	r := &resource.GitHubRelease{Repo: "dowhaus/calsyncer", Version: "v0.2.3", Asset: "calsyncer_{version}_linux_{arch}", Dest: "/usr/local/bin/calsyncer"}
	if err := r.Validate(); err != nil {
		t.Fatalf("unexpected validate error: %v", err)
	}
	if r.ID() != "github_release:dowhaus/calsyncer" {
		t.Fatalf("unexpected ID: %q", r.ID())
	}
	r.IDField = "custom-rel"
	if r.ID() != "custom-rel" {
		t.Fatalf("unexpected custom ID: %q", r.ID())
	}
	if r.Phase() != resource.PhasePackages {
		t.Fatalf("unexpected phase: %v", r.Phase())
	}
}

func makeTarGz(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, content := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(content))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(content); err != nil {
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

func TestGitHubReleaseCheckAndApply(t *testing.T) {
	ctx := context.Background()
	binContent := []byte("#!/bin/sh\necho v1\n")
	tarball := makeTarGz(t, map[string][]byte{"gofig": binContent})
	sum := sha256.Sum256(tarball)
	sums := hex.EncodeToString(sum[:]) + "  gofig_linux_amd64.tar.gz\n"

	client := newMockClient(map[string][]byte{
		"/dowhaus/gofig/releases/download/v0.9.0/gofig_linux_amd64.tar.gz":         tarball,
		"/dowhaus/gofig/releases/download/v0.9.0/checksums.txt":                    []byte(sums),
		"/dowhaus/calsyncer/releases/download/v0.2.3/calsyncer_v0.2.3_linux_amd64": binContent,
	})

	dir := t.TempDir()
	dest := filepath.Join(dir, "bin", "gofig")
	vf := filepath.Join(dir, "state", "gofig.version")
	r := &resource.GitHubRelease{
		Repo:        "dowhaus/gofig",
		Version:     "v0.9.0",
		Asset:       "gofig_linux_{arch}.tar.gz",
		Checksums:   "checksums.txt",
		Dest:        dest,
		VersionFile: vf,
		BaseURL:     "https://github.com",
		Arch:        "amd64",
		Client:      client,
	}

	// Missing dest -> drifted.
	if drifted, _, err := r.Check(ctx); err != nil || !drifted {
		t.Fatalf("expected drifted when missing: drifted=%v err=%v", drifted, err)
	}

	// Apply installs binary and version file.
	changed, err := r.Apply(ctx)
	if err != nil || !changed {
		t.Fatalf("apply: changed=%v err=%v", changed, err)
	}
	got, err := os.ReadFile(dest)
	if err != nil || !bytes.Equal(got, binContent) {
		t.Fatalf("unexpected binary content: got=%q err=%v", got, err)
	}

	// Clean after apply.
	if drifted, _, err := r.Check(ctx); err != nil || drifted {
		t.Fatalf("expected clean after apply: drifted=%v err=%v", drifted, err)
	}

	// Version bump -> drifted.
	r.Version = "v0.9.1"
	if drifted, _, err := r.Check(ctx); err != nil || !drifted {
		t.Fatalf("expected drifted on version bump: drifted=%v err=%v", drifted, err)
	}

	// Missing version file -> drifted.
	_ = os.Remove(vf)
	if drifted, _, err := r.Check(ctx); err != nil || !drifted {
		t.Fatalf("expected drifted when version file missing: drifted=%v err=%v", drifted, err)
	}

	// Raw binary download (no tarball, no checksums).
	rawDest := filepath.Join(dir, "calsyncer")
	raw := &resource.GitHubRelease{
		Repo:        "dowhaus/calsyncer",
		Version:     "v0.2.3",
		Asset:       "calsyncer_{version}_linux_{arch}",
		Dest:        rawDest,
		VersionFile: filepath.Join(dir, "calsyncer.version"),
		BaseURL:     "https://github.com",
		Arch:        "amd64",
		Client:      client,
	}
	if changed, err := raw.Apply(ctx); err != nil || !changed {
		t.Fatalf("raw apply: changed=%v err=%v", changed, err)
	}
}

func TestGitHubReleaseErrors(t *testing.T) {
	ctx := context.Background()
	badTar := makeTarGz(t, map[string][]byte{"other": []byte("x")})
	badSum := sha256.Sum256([]byte("other"))

	dir := t.TempDir()
	dest := filepath.Join(dir, "app")
	vf := filepath.Join(dir, "app.ver")

	// Check stat error & versionFile stat error.
	rStat := &resource.GitHubRelease{Repo: "a/b", Version: "v1", Asset: "good.bin", Dest: "/dev/null/app"}
	if _, _, err := rStat.Check(ctx); err == nil {
		t.Fatal("expected stat error")
	}
	if err := os.WriteFile(dest, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	rVF := &resource.GitHubRelease{Repo: "a/b", Version: "v1", Asset: "good.bin", Dest: dest, VersionFile: "/dev/null/vf"}
	if _, _, err := rVF.Check(ctx); err == nil {
		t.Fatal("expected version file read error")
	}
	// Default VersionFile path.
	_, _, _ = (&resource.GitHubRelease{Repo: "a/b", Version: "v1", Asset: "good.bin", Dest: dest}).Check(ctx)

	// Truncated gzip/tar archive.
	var truncTar bytes.Buffer
	gz := gzip.NewWriter(&truncTar)
	_, _ = gz.Write([]byte("not-a-valid-tar-header"))
	_ = gz.Close()
	client := newMockClient(map[string][]byte{
		"/a/b/releases/download/v1/good.bin":       []byte("ok"),
		"/a/b/releases/download/v1/bad.sums":       []byte(hex.EncodeToString(badSum[:]) + "  good.bin\n"),
		"/a/b/releases/download/v1/empty.sums":     []byte("deadbeef  other.bin\n"),
		"/a/b/releases/download/v1/bad.tar.gz":     badTar,
		"/a/b/releases/download/v1/corrupt.tar.gz": []byte("not gzip"),
		"/a/b/releases/download/v1/trunc.tar.gz":   truncTar.Bytes(),
	})

	// Read-only dir and directory-as-dest cover CreateTemp and Rename errors.
	roDir := filepath.Join(dir, "ro")
	if err := os.MkdirAll(roDir, 0o555); err != nil {
		t.Fatal(err)
	}
	dirDest := filepath.Join(dir, "existingdir")
	if err := os.MkdirAll(dirDest, 0o755); err != nil {
		t.Fatal(err)
	}

	// Download 404, checksum 404, checksum mismatch, checksum missing, missing binary in tar, corrupt gzip, truncated tar, unwritable dest.
	for _, tc := range []*resource.GitHubRelease{
		{Repo: "a/b", Version: "v1", Asset: "missing.bin", Dest: dest, VersionFile: vf, Client: client},
		{Repo: "a/b", Version: "v1", Asset: "good.bin", Checksums: "missing.sums", Dest: dest, VersionFile: vf, Client: client},
		{Repo: "a/b", Version: "v1", Asset: "good.bin", Checksums: "bad.sums", Dest: dest, VersionFile: vf, Client: client},
		{Repo: "a/b", Version: "v1", Asset: "good.bin", Checksums: "empty.sums", Dest: dest, VersionFile: vf, Client: client},
		{Repo: "a/b", Version: "v1", Asset: "bad.tar.gz", Dest: dest, VersionFile: vf, Client: client},
		{Repo: "a/b", Version: "v1", Asset: "corrupt.tar.gz", Dest: dest, VersionFile: vf, Client: client},
		{Repo: "a/b", Version: "v1", Asset: "trunc.tar.gz", Dest: dest, VersionFile: vf, Client: client},
		{Repo: "a/b", Version: "v1", Asset: "good.bin", Dest: "/dev/null/bin", VersionFile: vf, Client: client},
		{Repo: "a/b", Version: "v1", Asset: "good.bin", Dest: filepath.Join(roDir, "bin"), VersionFile: vf, Client: client},
		{Repo: "a/b", Version: "v1", Asset: "good.bin", Dest: dirDest, VersionFile: vf, Client: client},
		{Repo: "a/b", Version: "v1", Asset: "good.bin", Dest: filepath.Join(dir, "okbin"), VersionFile: "/dev/null/sub/vf", Client: client},
		{Repo: "a/b", Version: "v1", Asset: "good.bin", Dest: filepath.Join(dir, "okbin"), VersionFile: dirDest, Client: client},
	} {
		if _, err := tc.Apply(ctx); err == nil {
			t.Fatalf("expected apply error for %+v", tc)
		}
	}

	// Invalid URL and default http.Client dial error in download.
	badURL := &resource.GitHubRelease{Repo: "a/b", Version: "v1", Asset: "good.bin", Dest: dest, BaseURL: "://bad"}
	if _, err := badURL.Apply(ctx); err == nil {
		t.Fatal("expected invalid URL error")
	}
	dialErr := &resource.GitHubRelease{Repo: "a/b", Version: "v1", Asset: "good.bin", Dest: dest, BaseURL: "http://127.0.0.1:0"}
	if _, err := dialErr.Apply(ctx); err == nil {
		t.Fatal("expected dial error")
	}
}
