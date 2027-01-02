package resource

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
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	defaultReleaseStateDirMode = 0o750
	defaultReleaseFileMode     = 0o600
)

// GitHubRelease installs or updates a binary from a GitHub Release asset,
// optionally verifying SHA-256 checksums and extracting from a .tar.gz archive.
type GitHubRelease struct {
	Meta        `yaml:"-"`
	IDField     string `yaml:"id"`
	Repo        string `yaml:"repo"`
	Version     string `yaml:"version"`
	Asset       string `yaml:"asset"`
	Checksums   string `yaml:"checksums"`
	Binary      string `yaml:"binary"`
	Dest        string `yaml:"dest"`
	VersionFile string `yaml:"version_file"`

	BaseURL string       `yaml:"-"`
	Arch    string       `yaml:"-"`
	Client  *http.Client `yaml:"-"`
}

func (r *GitHubRelease) ID() string {
	if r.IDField != "" {
		return r.IDField
	}
	return "github_release:" + r.Repo
}

func (r *GitHubRelease) Phase() Phase { return PhasePackages }

func (r *GitHubRelease) Validate() error {
	switch {
	case r.Repo == "":
		return errors.New("github_release: repo required")
	case r.Version == "":
		return errors.New("github_release: version required")
	case r.Asset == "":
		return errors.New("github_release: asset required")
	case r.Dest == "":
		return errors.New("github_release: dest required")
	default:
		return nil
	}
}

func (r *GitHubRelease) versionFilePath() string {
	if r.VersionFile != "" {
		return r.VersionFile
	}
	return filepath.Join("/var/lib/gofig/releases", filepath.Base(r.Dest)+".version")
}

func (r *GitHubRelease) assetName() string {
	arch := r.Arch
	if arch == "" {
		arch = runtime.GOARCH
	}
	return strings.NewReplacer("{version}", r.Version, "{arch}", arch).Replace(r.Asset)
}

func (r *GitHubRelease) Check(context.Context) (bool, string, error) {
	slog.Debug("checking github release", "repo", r.Repo, "version", r.Version, "dest", r.Dest)
	if _, err := os.Stat(r.Dest); err != nil {
		if os.IsNotExist(err) {
			return true, "missing", nil
		}
		return false, "", err
	}
	raw, err := os.ReadFile(r.versionFilePath())
	if err != nil {
		if os.IsNotExist(err) {
			return true, "version unknown", nil
		}
		return false, "", err
	}
	if strings.TrimSpace(string(raw)) != r.Version {
		return true, "version differs", nil
	}
	return false, "", nil
}

func (r *GitHubRelease) Apply(ctx context.Context) (bool, error) {
	assetName := r.assetName()
	base := r.BaseURL
	if base == "" {
		base = "https://github.com"
	}
	baseURL := fmt.Sprintf("%s/%s/releases/download/%s", strings.TrimRight(base, "/"), r.Repo, r.Version)

	slog.Info("downloading github release", "repo", r.Repo, "version", r.Version, "asset", assetName)
	data, err := r.download(ctx, baseURL+"/"+assetName)
	if err != nil {
		return false, err
	}

	if r.Checksums != "" {
		sums, err := r.download(ctx, baseURL+"/"+r.Checksums)
		if err != nil {
			return false, err
		}
		if err := verifyChecksum(sums, assetName, data); err != nil {
			return false, err
		}
	}

	payload := data
	if strings.HasSuffix(assetName, ".tar.gz") || strings.HasSuffix(assetName, ".tgz") {
		binName := r.Binary
		if binName == "" {
			binName = filepath.Base(r.Dest)
		}
		payload, err = extractTarGzBinary(data, binName)
		if err != nil {
			return false, err
		}
	}

	if err := writeExecutableAtomic(r.Dest, payload); err != nil {
		return false, err
	}
	vf := r.versionFilePath()
	if err := os.MkdirAll(filepath.Dir(vf), defaultReleaseStateDirMode); err != nil {
		return false, err
	}
	if err := os.WriteFile(vf, []byte(r.Version+"\n"), defaultReleaseFileMode); err != nil {
		return false, err
	}
	return true, nil
}

func (r *GitHubRelease) download(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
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
		return nil, fmt.Errorf("download %s: status %d", url, resp.StatusCode)
	}
	return io.ReadAll(resp.Body)
}

func verifyChecksum(sums []byte, asset string, data []byte) error {
	sum := sha256.Sum256(data)
	got := hex.EncodeToString(sum[:])
	for line := range strings.SplitSeq(string(sums), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && filepath.Base(fields[len(fields)-1]) == asset {
			if strings.EqualFold(fields[0], got) {
				return nil
			}
			return fmt.Errorf("checksum mismatch for %s: got %s, want %s", asset, got, fields[0])
		}
	}
	return fmt.Errorf("checksum for %s not found", asset)
}

func extractTarGzBinary(archive []byte, name string) ([]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, fmt.Errorf("open gzip: %w", err)
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("read tar: %w", err)
		}
		if hdr.Typeflag == tar.TypeReg && filepath.Base(hdr.Name) == name {
			return io.ReadAll(tr)
		}
	}
	return nil, fmt.Errorf("binary %q not found in archive", name)
}

func writeExecutableAtomic(dest string, data []byte) error {
	dir := filepath.Dir(dest)
	if err := os.MkdirAll(dir, 0o755); err != nil { //nolint:gosec // system binary directory must be traversable
		return err
	}
	tmpPath := filepath.Join(dir, fmt.Sprintf(".%s.tmp", filepath.Base(dest)))
	if err := os.WriteFile(tmpPath, data, 0o755); err != nil { //nolint:gosec // installed binary must be executable
		return err
	}
	if err := os.Rename(tmpPath, dest); err != nil {
		return errors.Join(err, os.Remove(tmpPath))
	}
	return nil
}
