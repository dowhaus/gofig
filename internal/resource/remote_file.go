package resource

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/dowhaus/gofig/internal/bucket"
)

const (
	defaultRemoteStateDir = "/var/lib/gofig/remote"
	defaultRemoteFileMode = 0o644
)

// RemoteFile downloads a remote file over HTTP(S), optionally verifies its
// SHA-256 checksum, and either writes it atomically to Dest or extracts a
// .tar.gz/.tgz/.tar/.zip archive into Dest.
type RemoteFile struct {
	Meta            `yaml:"-"`
	IDField         string `yaml:"id"`
	URL             string `yaml:"url"`
	Dest            string `yaml:"dest"`
	SHA256          string `yaml:"sha256"`
	SHA256URL       string `yaml:"sha256_url"`
	Version         string `yaml:"version"`
	VersionFile     string `yaml:"version_file"`
	Mode            string `yaml:"mode"`
	Owner           string `yaml:"owner"`
	Group           string `yaml:"group"`
	Extract         bool   `yaml:"extract"`
	StripComponents int    `yaml:"strip_components"`
	Subpath         string `yaml:"subpath"`

	// Test seams (nil/empty uses production defaults):
	Arch     string                                `yaml:"-"`
	OS       string                                `yaml:"-"`
	Client   *http.Client                          `yaml:"-"`
	StateDir string                                `yaml:"-"`
	Lookup   IDLookup                              `yaml:"-"`
	Chown    func(path string, uid, gid int) error `yaml:"-"`
	Rename   func(oldpath, newpath string) error   `yaml:"-"`
}

func (r *RemoteFile) ID() string {
	if r.IDField != "" {
		return r.IDField
	}
	return "remote_file:" + r.Dest
}

func (r *RemoteFile) Phase() Phase { return PhaseFiles }

func (r *RemoteFile) expand(raw string) string {
	arch := r.Arch
	if arch == "" {
		arch = runtime.GOARCH
	}
	goos := r.OS
	if goos == "" {
		goos = runtime.GOOS
	}
	return strings.NewReplacer("{arch}", arch, "{os}", goos, "{version}", r.Version).Replace(raw)
}

func (r *RemoteFile) mode() (fs.FileMode, error) {
	if r.Mode == "" {
		return defaultRemoteFileMode, nil
	}
	m, err := strconv.ParseUint(r.Mode, 8, 32)
	if err != nil {
		return 0, fmt.Errorf("bad mode %q: %w", r.Mode, err)
	}
	return fs.FileMode(m), nil
}

func (r *RemoteFile) idLookup() IDLookup {
	if r.Lookup != nil {
		return r.Lookup
	}
	return osIDLookup{}
}

func (r *RemoteFile) chown(p string, uid, gid int) error {
	if r.Chown != nil {
		return r.Chown(p, uid, gid)
	}
	return os.Chown(p, uid, gid)
}

func (r *RemoteFile) rename(oldpath, newpath string) error {
	if r.Rename != nil {
		return r.Rename(oldpath, newpath)
	}
	return os.Rename(oldpath, newpath)
}

func (r *RemoteFile) versionFilePath() string {
	if r.VersionFile != "" {
		return r.VersionFile
	}
	stateDir := r.StateDir
	if stateDir == "" {
		stateDir = defaultRemoteStateDir
	}
	sum := sha256.Sum256([]byte(filepath.Clean(r.Dest)))
	return filepath.Join(stateDir, hex.EncodeToString(sum[:8])+".version")
}

func (r *RemoteFile) Validate() error {
	if r.URL == "" {
		return fmt.Errorf("remote_file %s: url required", r.ID())
	}
	u, err := url.Parse(r.expand(r.URL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("remote_file %s: url %q must be http(s)", r.ID(), r.URL)
	}
	if !filepath.IsAbs(r.Dest) || filepath.Clean(r.Dest) == "/" {
		return fmt.Errorf("remote_file %s: dest %q must be a non-root absolute path", r.ID(), r.Dest)
	}
	if r.SHA256 != "" && r.SHA256URL != "" {
		return fmt.Errorf("remote_file %s: set at most one of sha256 or sha256_url", r.ID())
	}
	if r.SHA256 != "" && !isHexSHA256(r.SHA256) {
		return fmt.Errorf("remote_file %s: invalid sha256 %q", r.ID(), r.SHA256)
	}
	if r.SHA256URL != "" {
		su, err := url.Parse(r.expand(r.SHA256URL))
		if err != nil || (su.Scheme != "http" && su.Scheme != "https") || su.Host == "" {
			return fmt.Errorf("remote_file %s: sha256_url %q must be http(s)", r.ID(), r.SHA256URL)
		}
	}
	if r.StripComponents < 0 {
		return fmt.Errorf("remote_file %s: strip_components must be >= 0", r.ID())
	}
	if (r.StripComponents > 0 || r.Subpath != "") && !r.Extract {
		return fmt.Errorf("remote_file %s: strip_components and subpath require extract: true", r.ID())
	}
	_, err = r.mode()
	return err
}

func isHexSHA256(s string) bool {
	if len(s) != 64 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

// Check is strictly read-only and offline: it compares local state (existence,
// version marker, SHA-256 of existing file, mode, ownership) without contacting
// the network.
func (r *RemoteFile) Check(_ context.Context) (bool, string, error) {
	drifted, detail, _, err := r.check()
	return drifted, detail, err
}

func (r *RemoteFile) check() (bool, string, fs.FileMode, error) {
	slog.Debug("checking remote_file", "url", r.URL, "dest", r.Dest, "extract", r.Extract)
	wantMode, err := r.mode()
	if err != nil {
		return false, "", 0, err
	}
	st, err := os.Stat(r.Dest)
	if err != nil {
		if os.IsNotExist(err) {
			return true, r.Dest + ": missing", wantMode, nil
		}
		return false, "", 0, err
	}
	if r.Extract {
		if !st.IsDir() {
			return true, r.Dest + ": not a directory", wantMode, nil
		}
	} else {
		if st.IsDir() {
			return true, r.Dest + ": is a directory", wantMode, nil
		}
	}
	if r.Version != "" {
		raw, err := os.ReadFile(r.versionFilePath())
		if err != nil {
			if os.IsNotExist(err) {
				return true, "version unknown", wantMode, nil
			}
			return false, "", 0, err
		}
		if strings.TrimSpace(string(raw)) != r.Version {
			return true, "version differs", wantMode, nil
		}
	}
	if !r.Extract {
		if r.SHA256 != "" {
			got, err := fileSHA256(r.Dest)
			if err != nil {
				return false, "", 0, err
			}
			if !strings.EqualFold(got, r.SHA256) {
				return true, r.Dest + ": checksum differs", wantMode, nil
			}
		}
		if r.Mode != "" && st.Mode().Perm() != wantMode.Perm() {
			return true, fmt.Sprintf("%s: mode %04o -> %04o", r.Dest, st.Mode().Perm(), wantMode.Perm()), wantMode, nil
		}
	}
	drifted, detail, err := checkOwnership(r.idLookup(), r.Dest, st, r.Owner, r.Group)
	return drifted, detail, wantMode, err
}

func (r *RemoteFile) Apply(ctx context.Context) (bool, error) {
	drifted, _, wantMode, err := r.check()
	if err != nil || !drifted {
		return false, err
	}

	dlURL := r.expand(r.URL)
	slog.Info("downloading remote_file", "url", dlURL, "dest", r.Dest, "extract", r.Extract)
	data, err := r.download(ctx, dlURL)
	if err != nil {
		return false, err
	}
	if err := r.verifyDownload(ctx, dlURL, data); err != nil {
		return false, err
	}
	uid, gid, err := resolveOwnership(r.idLookup(), r.Owner, r.Group)
	if err != nil {
		return false, err
	}

	if r.Extract {
		if err := r.extractAtomic(dlURL, data, uid, gid); err != nil {
			return false, err
		}
	} else {
		if err := r.writeFileAtomic(data, wantMode.Perm(), uid, gid); err != nil {
			return false, err
		}
	}

	if r.Version != "" {
		vf := r.versionFilePath()
		if err := os.MkdirAll(filepath.Dir(vf), defaultReleaseStateDirMode); err != nil {
			return true, err
		}
		if err := os.WriteFile(vf, []byte(r.Version+"\n"), defaultReleaseFileMode); err != nil {
			return true, err
		}
	}
	return true, nil
}

// Backup saves the existing target file before overwriting. Extracted
// directory targets are not stored in the single-file filebucket.
func (r *RemoteFile) Backup(b *bucket.Bucket, runID string) error {
	if r.Extract {
		return nil
	}
	return b.Save(r.Dest, runID)
}

func (r *RemoteFile) download(ctx context.Context, rawURL string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	client := r.Client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download %s: status %d", rawURL, resp.StatusCode)
	}
	return io.ReadAll(resp.Body)
}

func (r *RemoteFile) verifyDownload(ctx context.Context, dlURL string, data []byte) error {
	if r.SHA256 != "" {
		sum := sha256.Sum256(data)
		got := hex.EncodeToString(sum[:])
		if !strings.EqualFold(got, r.SHA256) {
			return fmt.Errorf("checksum mismatch for %s: got %s, want %s", dlURL, got, r.SHA256)
		}
		return nil
	}
	if r.SHA256URL == "" {
		return nil
	}
	sums, err := r.download(ctx, r.expand(r.SHA256URL))
	if err != nil {
		return err
	}
	trimmed := strings.TrimSpace(string(sums))
	if isHexSHA256(trimmed) {
		sum := sha256.Sum256(data)
		got := hex.EncodeToString(sum[:])
		if !strings.EqualFold(got, trimmed) {
			return fmt.Errorf("checksum mismatch for %s: got %s, want %s", dlURL, got, trimmed)
		}
		return nil
	}
	return verifyChecksum(sums, path.Base(dlURL), data)
}

func (r *RemoteFile) writeFileAtomic(data []byte, perm fs.FileMode, uid, gid int) error {
	parent := filepath.Dir(r.Dest)
	if err := os.MkdirAll(parent, 0o755); err != nil { //nolint:gosec // target parent dir must be traversable
		return err
	}
	tmpPath := filepath.Join(parent, "."+filepath.Base(r.Dest)+".gofig-tmp")
	if err := os.WriteFile(tmpPath, data, perm); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, r.Dest); err != nil {
		return errors.Join(err, os.Remove(tmpPath))
	}
	if uid != -1 || gid != -1 {
		return r.chown(r.Dest, uid, gid)
	}
	return nil
}

func (r *RemoteFile) extractAtomic(dlURL string, data []byte, uid, gid int) error {
	dest := filepath.Clean(r.Dest)
	parent := filepath.Dir(dest)
	if err := os.MkdirAll(parent, 0o755); err != nil { //nolint:gosec // target parent dir must be traversable
		return err
	}
	staging, err := os.MkdirTemp(parent, ".gofig-extract-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)

	if err := extractArchive(dlURL, data, staging, r.StripComponents, r.Subpath); err != nil {
		return err
	}
	if uid != -1 || gid != -1 {
		if err := chownTree(staging, uid, gid, r.chown); err != nil {
			return err
		}
	}

	var backup string
	if _, err := os.Lstat(dest); err == nil {
		backup = dest + ".gofig-old"
		if err := os.RemoveAll(backup); err != nil {
			return err
		}
		if err := r.rename(dest, backup); err != nil {
			return err
		}
	}
	if err := r.rename(staging, dest); err != nil {
		return err
	}
	if backup != "" {
		return os.RemoveAll(backup)
	}
	return nil
}

func extractArchive(dlURL string, data []byte, destDir string, strip int, subpath string) error {
	lower := strings.ToLower(dlURL)
	switch {
	case strings.HasSuffix(lower, ".zip") || bytes.HasPrefix(data, []byte("PK\x03\x04")):
		return extractZip(data, destDir, strip, subpath)
	case strings.HasSuffix(lower, ".tar.gz") || strings.HasSuffix(lower, ".tgz") || bytes.HasPrefix(data, []byte{0x1f, 0x8b}):
		gz, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			return fmt.Errorf("open gzip: %w", err)
		}
		defer gz.Close()
		return extractTar(tar.NewReader(gz), destDir, strip, subpath)
	default:
		return extractTar(tar.NewReader(bytes.NewReader(data)), destDir, strip, subpath)
	}
}

func archiveRelPath(raw string, strip int, subpath string) (string, bool) {
	cleaned := path.Clean(strings.TrimPrefix(raw, "./"))
	cleaned = strings.TrimPrefix(cleaned, "/")
	if cleaned == "" || cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", false
	}
	parts := strings.Split(cleaned, "/")
	if strip > 0 {
		if len(parts) <= strip {
			return "", false
		}
		parts = parts[strip:]
	}
	rel := strings.Join(parts, "/")
	if subpath != "" {
		want := strings.Trim(path.Clean(subpath), "/")
		// Match either exact prefix ("want/...") or nested suffix (".../want/...")
		// so GitHub tag archives ("repo-v1.0/custom_components/foo/...") match
		// without needing to know the top-level directory name.
		switch {
		case rel == want:
			return ".", true
		case strings.HasPrefix(rel, want+"/"):
			rel = strings.TrimPrefix(rel, want+"/")
		default:
			marker := "/" + want + "/"
			if idx := strings.Index(rel, marker); idx >= 0 {
				rel = rel[idx+len(marker):]
			} else if strings.HasSuffix(rel, "/"+want) {
				return ".", true
			} else {
				return "", false
			}
		}
	}
	return rel, true
}

func writeExtractedFile(target string, perm fs.FileMode, src io.Reader) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil { //nolint:gosec // extracted parent dir permissions
		return err
	}
	if perm == 0 {
		perm = 0o644
	}
	f, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm) //nolint:gosec // target path is cleaned relative to staging dir
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(f, src)
	return errors.Join(copyErr, f.Close())
}

func extractTar(tr *tar.Reader, destDir string, strip int, subpath string) error {
	extracted := 0
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("read tar: %w", err)
		}
		rel, ok := archiveRelPath(hdr.Name, strip, subpath)
		if !ok {
			continue
		}
		target := filepath.Join(destDir, filepath.FromSlash(rel))
		extracted++
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil { //nolint:gosec // extracted directory permissions
				return err
			}
		case tar.TypeReg:
			if err := writeExtractedFile(target, fs.FileMode(hdr.Mode).Perm(), tr); err != nil { //nolint:gosec // mode bits masked to Perm()
				return err
			}
		case tar.TypeSymlink:
			linkTarget := filepath.Clean(hdr.Linkname)
			if filepath.IsAbs(linkTarget) {
				return fmt.Errorf("archive symlink %q uses absolute target %q", hdr.Name, hdr.Linkname)
			}
			resolved := filepath.Join(filepath.Dir(target), linkTarget)
			if r, err := filepath.Rel(destDir, resolved); err != nil || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) {
				return fmt.Errorf("archive symlink %q escapes destination", hdr.Name)
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil { //nolint:gosec // extracted parent dir permissions
				return err
			}
			if err := os.Symlink(hdr.Linkname, target); err != nil {
				return err
			}
		}
	}
	if extracted == 0 {
		return fmt.Errorf("archive contained no matching entries (subpath=%q, strip=%d)", subpath, strip)
	}
	return nil
}

func extractZip(data []byte, destDir string, strip int, subpath string) error {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return fmt.Errorf("open zip: %w", err)
	}
	extracted := 0
	for _, zf := range zr.File {
		rel, ok := archiveRelPath(zf.Name, strip, subpath)
		if !ok {
			continue
		}
		target := filepath.Join(destDir, filepath.FromSlash(rel))
		extracted++
		if zf.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil { //nolint:gosec // extracted directory permissions
				return err
			}
			continue
		}
		rc, err := zf.Open()
		if err != nil {
			return err
		}
		err = errors.Join(writeExtractedFile(target, zf.Mode().Perm(), rc), rc.Close())
		if err != nil {
			return err
		}
	}
	if extracted == 0 {
		return fmt.Errorf("archive contained no matching entries (subpath=%q, strip=%d)", subpath, strip)
	}
	return nil
}

func chownTree(root string, uid, gid int, chownFn func(string, int, int) error) error {
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if d.Type()&fs.ModeSymlink != 0 {
			return err
		}
		return errors.Join(err, chownFn(p, uid, gid))
	})
}

func fileSHA256(p string) (string, error) {
	raw, err := os.ReadFile(p) //nolint:gosec // target path is declared in managed config
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}
