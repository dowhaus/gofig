package resource

import (
	"bytes"
	"context"
	"errors"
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

// IDLookup resolves user and group names for file ownership changes.
type IDLookup interface {
	Lookup(username string) (*user.User, error)
	LookupGroup(name string) (*user.Group, error)
}

type osIDLookup struct{}

func (osIDLookup) Lookup(username string) (*user.User, error)   { return user.Lookup(username) }
func (osIDLookup) LookupGroup(name string) (*user.Group, error) { return user.LookupGroup(name) }

// File manages the full contents, mode, and ownership of a target file.
type File struct {
	IDField    string `yaml:"id"`
	Path       string `yaml:"path"`
	Source     string `yaml:"source"`  // repo-relative template path
	Content    string `yaml:"content"` // inline content (exactly one of source/content)
	Mode       string `yaml:"mode"`    // octal string, e.g. "0644"
	Owner      string `yaml:"owner"`
	Group      string `yaml:"group"`
	Reload     string `yaml:"reload"`      // shell command, only when changed
	PostReload string `yaml:"post_reload"` // shell command deferred until all phases finish
	Decrypt    string `yaml:"decrypt"`     // optional: "age"
	Sensitive  bool   `yaml:"sensitive"`   // redact diffs (still backed up to the root-only filebucket)

	// FS overrides atomic temp-file operations; nil uses the OS filesystem.
	FS FileFS `yaml:"-"`
	// Lookup overrides user/group name resolution; nil uses os/user.
	Lookup IDLookup `yaml:"-"`

	body []byte // rendered by the config loader
}

func (f *File) fsys() FileFS {
	if f.FS != nil {
		return f.FS
	}
	return osFileFS{}
}

func (f *File) idLookup() IDLookup {
	if f.Lookup != nil {
		return f.Lookup
	}
	return osIDLookup{}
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
		return false, errors.Join(err, tmp.Close())
	}
	if _, err := tmp.Write(f.body); err != nil {
		return false, errors.Join(err, tmp.Close())
	}
	if err := tmp.Sync(); err != nil {
		return false, errors.Join(err, tmp.Close())
	}
	if err := tmp.Close(); err != nil {
		return false, err
	}
	if err := fsys.Rename(tmpName, f.Path); err != nil {
		return false, err
	}
	slog.Info("wrote file", "path", f.Path, "mode", fmt.Sprintf("%04o", mode.Perm()))

	if f.Owner != "" || f.Group != "" {
		uid, gid := -1, -1
		lookup := f.idLookup()
		if f.Owner != "" {
			u, err := lookup.Lookup(f.Owner)
			if err != nil {
				return true, err
			}
			uid, err = parseUnixID("uid", u.Uid)
			if err != nil {
				return true, err
			}
		}
		if f.Group != "" {
			g, err := lookup.LookupGroup(f.Group)
			if err != nil {
				return true, err
			}
			gid, err = parseUnixID("gid", g.Gid)
			if err != nil {
				return true, err
			}
		}
		if err := os.Chown(f.Path, uid, gid); err != nil {
			return true, err
		}
	}

	if f.Reload != "" {
		if err := runShellHook(ctx, "reload", f.ID(), f.Path, f.Reload); err != nil {
			return true, err
		}
	}
	return true, nil
}

// RunPostReload executes PostReload when configured. The engine invokes it
// after all phases finish applying so disruptive restarts do not break later
// resources in the same run.
func (f *File) RunPostReload(ctx context.Context) error {
	if f.PostReload == "" {
		return nil
	}
	return runShellHook(ctx, "post_reload", f.ID(), f.Path, f.PostReload)
}

func runShellHook(ctx context.Context, kind, id, path, command string) error {
	slog.Info("running "+kind+" command", "path", path, kind, command)
	cmd := exec.CommandContext(ctx, "sh", "-c", command) //nolint:gosec // hook command is declared in managed config
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%s failed for %s: %w: %s",
			kind, id, err, strings.TrimSpace(string(out)))
	}
	return nil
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

func parseUnixID(kind, raw string) (int, error) {
	id, err := strconv.Atoi(raw)
	if err != nil {
		return -1, fmt.Errorf("parse %s %q: %w", kind, raw, err)
	}
	return id, nil
}
