// Package upgrade checks for and installs newer gofig releases from GitHub.
package upgrade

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
	"runtime"
	"strings"
	"time"
)

// DefaultBaseURL is the GitHub repository URL used for release lookups and downloads.
const DefaultBaseURL = "https://github.com/dowhaus/gofig"

const (
	maxChecksumsBytes = 1 << 20   // 1 MiB
	maxArchiveBytes   = 128 << 20 // 128 MiB
	maxBinaryBytes    = 128 << 20 // 128 MiB
)

// Result describes the outcome of a version check or binary upgrade.
type Result struct {
	Current  string
	Latest   string
	Target   string
	Outdated bool
	Updated  bool
}

// TempFile is the subset of *os.File used while replacing the binary atomically.
type TempFile interface {
	Name() string
	Chmod(fs.FileMode) error
	Write([]byte) (int, error)
	Sync() error
	Close() error
}

// FS abstracts atomic temp-file creation and rename for binary replacement.
type FS interface {
	CreateTemp(dir, pattern string) (TempFile, error)
	Rename(oldpath, newpath string) error
}

type osFS struct{}

func (osFS) CreateTemp(dir, pattern string) (TempFile, error) {
	return os.CreateTemp(dir, pattern)
}
func (osFS) Rename(oldpath, newpath string) error { return os.Rename(oldpath, newpath) }

// Option configures an Updater.
type Option func(*Updater)

// WithBaseURL overrides the GitHub repository base URL.
func WithBaseURL(raw string) Option {
	return func(u *Updater) {
		if raw != "" {
			u.baseURL = strings.TrimRight(raw, "/")
		}
	}
}

// WithHTTPClient overrides the HTTP client used for release checks and downloads.
func WithHTTPClient(client *http.Client) Option {
	return func(u *Updater) {
		if client != nil {
			u.client = client
		}
	}
}

// WithPlatform overrides runtime.GOOS and runtime.GOARCH for asset selection.
func WithPlatform(goos, goarch string) Option {
	return func(u *Updater) {
		if goos != "" {
			u.goos = goos
		}
		if goarch != "" {
			u.goarch = goarch
		}
	}
}

// WithExecPath sets the target executable path directly instead of inspecting os.Executable.
func WithExecPath(path string) Option {
	return func(u *Updater) {
		if path != "" {
			u.execPath = path
		}
	}
}

// WithExecutable overrides os.Executable used to locate the running binary.
func WithExecutable(fn func() (string, error)) Option {
	return func(u *Updater) {
		if fn != nil {
			u.executable = fn
		}
	}
}

// WithFS overrides filesystem operations used during atomic binary replacement.
func WithFS(fsys FS) Option {
	return func(u *Updater) {
		if fsys != nil {
			u.fs = fsys
		}
	}
}

// Updater checks GitHub Releases and atomically replaces the gofig binary.
type Updater struct {
	baseURL    string
	client     *http.Client
	goos       string
	goarch     string
	execPath   string
	executable func() (string, error)
	fs         FS
}

// New constructs an Updater with sensible defaults.
func New(opts ...Option) *Updater {
	u := &Updater{
		baseURL:    DefaultBaseURL,
		client:     &http.Client{Timeout: 30 * time.Second},
		goos:       runtime.GOOS,
		goarch:     runtime.GOARCH,
		executable: os.Executable,
		fs:         osFS{},
	}
	for _, opt := range opts {
		if opt != nil {
			opt(u)
		}
	}
	return u
}

// Check queries the latest release tag and compares it with currentVersion.
func (u *Updater) Check(ctx context.Context, currentVersion string) (Result, error) {
	latest, err := u.latestTag(ctx)
	if err != nil {
		return Result{}, err
	}
	current := normalizeVersion(currentVersion)
	return Result{
		Current:  current,
		Latest:   latest,
		Outdated: current != latest,
	}, nil
}

// Apply downloads, SHA-256 verifies, extracts, and atomically installs the
// latest release over the running gofig binary when outdated.
func (u *Updater) Apply(ctx context.Context, currentVersion string) (Result, error) {
	res, err := u.Check(ctx, currentVersion)
	if err != nil || !res.Outdated {
		return res, err
	}
	return u.installVersion(ctx, res)
}

// ApplyVersion downloads, SHA-256 verifies, extracts, and atomically installs
// targetVersion over the running gofig binary when currentVersion differs.
// When targetVersion is empty, it falls back to Apply (latest release).
func (u *Updater) ApplyVersion(ctx context.Context, currentVersion, targetVersion string) (Result, error) {
	want := normalizeVersion(targetVersion)
	if want == "" {
		return u.Apply(ctx, currentVersion)
	}
	current := normalizeVersion(currentVersion)
	res := Result{
		Current:  current,
		Latest:   want,
		Outdated: current != want,
	}
	if !res.Outdated {
		return res, nil
	}
	return u.installVersion(ctx, res)
}

func (u *Updater) installVersion(ctx context.Context, res Result) (Result, error) {
	target, err := u.targetPath()
	if err != nil {
		return res, fmt.Errorf("locate executable: %w", err)
	}
	asset := fmt.Sprintf("gofig_%s_%s.tar.gz", u.goos, u.goarch)
	releaseBase := u.baseURL + "/releases/download/" + res.Latest

	checksumsRaw, err := u.download(ctx, releaseBase+"/checksums.txt", maxChecksumsBytes)
	if err != nil {
		return res, fmt.Errorf("download checksums: %w", err)
	}
	wantSum, err := lookupChecksum(string(checksumsRaw), asset)
	if err != nil {
		return res, err
	}

	archiveRaw, err := u.download(ctx, releaseBase+"/"+asset, maxArchiveBytes)
	if err != nil {
		return res, fmt.Errorf("download %s: %w", asset, err)
	}
	gotSum := sha256Hex(archiveRaw)
	if gotSum != wantSum {
		return res, fmt.Errorf("checksum mismatch for %s: got %s, want %s", asset, gotSum, wantSum)
	}

	binaryRaw, err := extractBinary(archiveRaw)
	if err != nil {
		return res, fmt.Errorf("extract %s: %w", asset, err)
	}
	if err := u.writeAtomic(target, binaryRaw); err != nil {
		return res, fmt.Errorf("install binary to %s: %w", target, err)
	}
	res.Target = target
	res.Updated = true
	return res, nil
}

func (u *Updater) targetPath() (string, error) {
	if u.execPath != "" {
		return u.execPath, nil
	}
	p, err := u.executable()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(p)
}

func (u *Updater) latestTag(ctx context.Context) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, u.baseURL+"/releases/latest", nil)
	if err != nil {
		return "", err
	}
	noRedirect := *u.client
	noRedirect.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	resp, err := noRedirect.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	loc := resp.Header.Get("Location")
	_, tag, ok := strings.Cut(loc, "/tag/")
	tag = strings.TrimSpace(tag)
	if !ok || tag == "" {
		return "", fmt.Errorf("unexpected release redirect %q (status %d)", loc, resp.StatusCode)
	}
	return normalizeVersion(tag), nil
}

func (u *Updater) download(ctx context.Context, rawURL string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := u.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d for %s", resp.StatusCode, rawURL)
	}
	return io.ReadAll(io.LimitReader(resp.Body, limit))
}

func (u *Updater) writeAtomic(target string, data []byte) error {
	tmp, err := u.fs.CreateTemp(filepath.Dir(target), ".gofig-upgrade-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0755); err != nil {
		return errors.Join(err, tmp.Close())
	}
	if _, err := tmp.Write(data); err != nil {
		return errors.Join(err, tmp.Close())
	}
	if err := tmp.Sync(); err != nil {
		return errors.Join(err, tmp.Close())
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return u.fs.Rename(tmpName, target)
}

func normalizeVersion(v string) string {
	v = strings.TrimSpace(v)
	if v == "" || v == "dev" {
		return v
	}
	if !strings.HasPrefix(v, "v") {
		return "v" + v
	}
	return v
}

func lookupChecksum(checksums, filename string) (string, error) {
	for line := range strings.SplitSeq(checksums, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[1] == filename {
			return strings.ToLower(fields[0]), nil
		}
	}
	return "", fmt.Errorf("no checksum found for %s", filename)
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func extractBinary(archive []byte) ([]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, err
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil, errors.New(`binary "gofig" not found in archive`)
		}
		if err != nil {
			return nil, err
		}
		if hdr.Typeflag == tar.TypeReg && filepath.Base(hdr.Name) == "gofig" {
			return io.ReadAll(io.LimitReader(tr, maxBinaryBytes))
		}
	}
}
