package resource

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/dowhaus/gofig/internal/bucket"
)

// TempFile is the subset of *os.File used while writing a target atomically.
type TempFile interface {
	Name() string
	Chmod(fs.FileMode) error
	Write([]byte) (int, error)
	Sync() error
	Close() error
}

// FileFS abstracts atomic temp-file creation and rename for File resources.
type FileFS interface {
	CreateTemp(dir, pattern string) (TempFile, error)
	Rename(oldpath, newpath string) error
}

type osFileFS struct{}

func (osFileFS) CreateTemp(dir, pattern string) (TempFile, error) {
	return os.CreateTemp(dir, pattern)
}
func (osFileFS) Rename(oldpath, newpath string) error { return os.Rename(oldpath, newpath) }

// File manages the full contents, mode, and ownership of a target file.
type File struct {
	IDField   string `yaml:"id"`
	Path      string `yaml:"path"`
	Source    string `yaml:"source"`  // repo-relative template path
	Content   string `yaml:"content"` // inline content (exactly one of source/content)
	Mode      string `yaml:"mode"`    // octal string, e.g. "0644"
	Owner     string `yaml:"owner"`
	Group     string `yaml:"group"`
	Reload    string `yaml:"reload"`    // shell command, only when changed
	Decrypt   string `yaml:"decrypt"`   // optional: "age"
	Sensitive bool   `yaml:"sensitive"` // redact diffs (still backed up to the root-only filebucket)

	// FS overrides atomic temp-file operations; nil uses the OS filesystem.
	FS FileFS `yaml:"-"`

	body []byte // rendered by the config loader
}

func (f *File) fsys() FileFS {
	if f.FS != nil {
		return f.FS
	}
	return osFileFS{}
}

func (f *File) ID() string {
	if f.IDField != "" {
		return f.IDField
	}
	return "file:" + f.Path
}

func (f *File) Phase() Phase { return PhaseFiles }

// SetContent supplies rendered content (used by the loader and by tests).
func (f *File) SetContent(b []byte) { f.body = b }

// Body returns the rendered content.
func (f *File) Body() []byte { return f.body }

func (f *File) mode() (fs.FileMode, error) {
	if f.Mode == "" {
		return 0644, nil
	}
	m, err := strconv.ParseUint(f.Mode, 8, 32)
	if err != nil {
		return 0, fmt.Errorf("bad mode %q: %w", f.Mode, err)
	}
	return fs.FileMode(m), nil
}

func (f *File) Validate() error {
	if !filepath.IsAbs(f.Path) {
		return fmt.Errorf("file %s: path must be absolute", f.ID())
	}
	if (f.Source == "") == (f.Content == "") {
		return fmt.Errorf("file %s: set exactly one of source or content", f.ID())
	}
	if f.Decrypt != "" {
		if f.Decrypt != "age" {
			return fmt.Errorf("file %s: unsupported decrypt %q (want age)", f.ID(), f.Decrypt)
		}
		if f.Source == "" {
			return fmt.Errorf("file %s: decrypt requires source", f.ID())
		}
	}
	if len(f.body) == 0 && f.Content != "" {
		f.body = []byte(f.Content)
	}
	if len(f.body) == 0 {
		return fmt.Errorf("file %s: empty content", f.ID())
	}
	_, err := f.mode()
	return err
}

func (f *File) Check(ctx context.Context) (bool, string, error) {
	slog.Debug("checking file", "path", f.Path)
	want, err := f.mode()
	if err != nil {
		return false, "", err
	}
	st, err := os.Stat(f.Path)
	if err != nil {
		if os.IsNotExist(err) {
			return true, f.Path + ": missing", nil
		}
		return false, "", err
	}
	got, err := os.ReadFile(f.Path)
	if err != nil {
		return false, "", err
	}
	if !bytes.Equal(got, f.body) {
		return true, f.Path + ": content differs", nil
	}
	if st.Mode().Perm() != want.Perm() {
		return true, fmt.Sprintf("%s: mode %04o -> %04o", f.Path, st.Mode().Perm(), want.Perm()), nil
	}
	return false, "", nil
}

func (f *File) Apply(ctx context.Context) (bool, error) {
	mode, err := f.mode()
	if err != nil {
		return false, err
	}
	drifted, _, err := f.Check(ctx)
	if err != nil {
		return false, err
	}
	if !drifted {
		return false, nil
	}

	if err := os.MkdirAll(filepath.Dir(f.Path), 0755); err != nil { //nolint:gosec // managed target parent directories must be traversable
		return false, err
	}
	fsys := f.fsys()
	tmp, err := fsys.CreateTemp(filepath.Dir(f.Path), ".gofig-*")
	if err != nil {
		return false, err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(mode.Perm()); err != nil {
		_ = tmp.Close()
		return false, err
	}
	if _, err := tmp.Write(f.body); err != nil {
		_ = tmp.Close()
		return false, err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return false, err
	}
	if err := tmp.Close(); err != nil {
		return false, err
	}
	if err := fsys.Rename(tmpName, f.Path); err != nil {
		return false, err
	}
	slog.Debug("wrote file", "path", f.Path, "mode", fmt.Sprintf("%04o", mode.Perm()))

	if f.Owner != "" || f.Group != "" {
		uid, gid := -1, -1
		if f.Owner != "" {
			u, err := user.Lookup(f.Owner)
			if err != nil {
				return true, err
			}
			uid, _ = strconv.Atoi(u.Uid)
		}
		if f.Group != "" {
			g, err := user.LookupGroup(f.Group)
			if err != nil {
				return true, err
			}
			gid, _ = strconv.Atoi(g.Gid)
		}
		if err := os.Chown(f.Path, uid, gid); err != nil {
			return true, err
		}
	}

	if f.Reload != "" {
		slog.Debug("running reload command", "path", f.Path, "reload", f.Reload)
		cmd := exec.CommandContext(ctx, "sh", "-c", f.Reload) //nolint:gosec // reload command is declared in managed config
		if out, err := cmd.CombinedOutput(); err != nil {
			return true, fmt.Errorf("reload failed for %s: %w: %s",
				f.ID(), err, strings.TrimSpace(string(out)))
		}
	}
	return true, nil
}

func (f *File) Backup(b *bucket.Bucket, runID string) error {
	return b.Save(f.Path, runID)
}

// Diff renders a unified diff between the current on-disk file and the desired
// body. It returns an empty string when file contents already match.
func (f *File) Diff(_ context.Context) (string, error) {
	oldName := f.Path
	got, err := os.ReadFile(f.Path)
	if err != nil {
		if !os.IsNotExist(err) {
			return "", err
		}
		oldName = "/dev/null"
		got = nil
	}
	if bytes.Equal(got, f.body) {
		return "", nil
	}
	if f.Sensitive {
		return fmt.Sprintf("--- %s\n+++ %s\n(sensitive file diff redacted)", oldName, f.Path), nil
	}
	if bytes.IndexByte(got, 0) >= 0 || bytes.IndexByte(f.body, 0) >= 0 {
		return fmt.Sprintf("--- %s\n+++ %s\nbinary files differ", oldName, f.Path), nil
	}
	return unifiedDiff(oldName, f.Path, got, f.body), nil
}
