package resource

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

const defaultDirMode fs.FileMode = 0o755

// Dir ensures one or more directories exist (or are absent) with the desired
// mode and ownership.
type Dir struct {
	Meta    `yaml:"-"`
	IDField string   `yaml:"id"`
	Path    string   `yaml:"path"`
	Paths   []string `yaml:"paths"`
	Mode    string   `yaml:"mode"`  // octal string, default "0755"
	Owner   string   `yaml:"owner"` // username or numeric UID
	Group   string   `yaml:"group"` // group name or numeric GID
	State   string   `yaml:"state"` // "present" (default) | "absent"

	Lookup IDLookup                              `yaml:"-"`
	Chown  func(path string, uid, gid int) error `yaml:"-"`
}

func (d *Dir) allPaths() []string {
	var out []string
	if p := strings.TrimSpace(d.Path); p != "" {
		out = append(out, p)
	}
	for _, p := range d.Paths {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func (d *Dir) ID() string {
	if d.IDField != "" {
		return d.IDField
	}
	return "dir:" + strings.Join(d.allPaths(), ",")
}

func (d *Dir) Phase() Phase { return PhaseDirs }

func (d *Dir) mode() (fs.FileMode, error) {
	if d.Mode == "" {
		return defaultDirMode, nil
	}
	m, err := strconv.ParseUint(d.Mode, 8, 32)
	if err != nil {
		return 0, fmt.Errorf("bad mode %q: %w", d.Mode, err)
	}
	return fs.FileMode(m), nil
}

func (d *Dir) state() string {
	if d.State == "" {
		return "present"
	}
	return d.State
}

func (d *Dir) idLookup() IDLookup {
	if d.Lookup != nil {
		return d.Lookup
	}
	return osIDLookup{}
}

func (d *Dir) chown(path string, uid, gid int) error {
	if d.Chown != nil {
		return d.Chown(path, uid, gid)
	}
	return os.Chown(path, uid, gid)
}

func (d *Dir) Validate() error {
	paths := d.allPaths()
	if len(paths) == 0 {
		return fmt.Errorf("dir %s: path or paths required", d.ID())
	}
	for _, p := range paths {
		if !filepath.IsAbs(p) {
			return fmt.Errorf("dir %s: path %q must be absolute", d.ID(), p)
		}
	}
	switch d.state() {
	case "present", "absent":
	default:
		return fmt.Errorf("dir %s: invalid state %q (want present or absent)", d.ID(), d.State)
	}
	_, err := d.mode()
	return err
}

func (d *Dir) Check(_ context.Context) (bool, string, error) {
	drifted, detail, _, err := d.check()
	return drifted, detail, err
}

func (d *Dir) check() (bool, string, fs.FileMode, error) {
	paths := d.allPaths()
	slog.Debug("checking dir", "paths", paths, "state", d.state())
	if d.state() == "absent" {
		var present []string
		for _, p := range paths {
			if _, err := os.Lstat(p); err == nil {
				present = append(present, p)
			} else if !os.IsNotExist(err) {
				return false, "", 0, err
			}
		}
		if len(present) > 0 {
			return true, "present: " + strings.Join(present, ", "), 0, nil
		}
		return false, "", 0, nil
	}

	wantMode, err := d.mode()
	if err != nil {
		return false, "", 0, err
	}
	for _, p := range paths {
		st, err := os.Stat(p)
		if err != nil {
			if os.IsNotExist(err) {
				return true, p + ": missing", wantMode, nil
			}
			return false, "", 0, err
		}
		if !st.IsDir() {
			return false, "", 0, fmt.Errorf("dir %s: %s exists and is not a directory", d.ID(), p)
		}
		if d.Mode != "" && st.Mode().Perm() != wantMode.Perm() {
			return true, fmt.Sprintf("%s: mode %04o -> %04o", p, st.Mode().Perm(), wantMode.Perm()), wantMode, nil
		}
		if drifted, detail, err := checkOwnership(d.idLookup(), p, st, d.Owner, d.Group); err != nil || drifted {
			return drifted, detail, wantMode, err
		}
	}
	return false, "", wantMode, nil
}

func (d *Dir) Apply(_ context.Context) (bool, error) {
	drifted, _, wantMode, err := d.check()
	if err != nil || !drifted {
		return false, err
	}
	paths := d.allPaths()
	if d.state() == "absent" {
		for _, p := range paths {
			if err := os.RemoveAll(p); err != nil {
				return false, err
			}
		}
		slog.Info("removed dirs", "paths", paths)
		return true, nil
	}

	uid, gid, err := resolveOwnership(d.idLookup(), d.Owner, d.Group)
	if err != nil {
		return false, err
	}
	for _, p := range paths {
		if err := os.MkdirAll(p, wantMode.Perm()); err != nil {
			return false, err
		}
		if d.Mode != "" {
			if err := os.Chmod(p, wantMode.Perm()); err != nil {
				return false, err
			}
		}
		if uid != -1 || gid != -1 {
			if err := d.chown(p, uid, gid); err != nil {
				return false, err
			}
		}
	}
	slog.Info("ensured dirs", "paths", paths, "mode", fmt.Sprintf("%04o", wantMode.Perm()))
	return true, nil
}

// resolveOwnership resolves optional owner/group names or numeric IDs into
// uid/gid pairs suitable for os.Chown (-1 leaves that component unchanged).
func resolveOwnership(lookup IDLookup, owner, group string) (int, int, error) {
	uid, gid := -1, -1
	if owner != "" {
		if n, err := strconv.Atoi(owner); err == nil && n >= 0 {
			uid = n
		} else {
			u, err := lookup.Lookup(owner)
			if err != nil {
				return -1, -1, err
			}
			uid, err = parseUnixID("uid", u.Uid)
			if err != nil {
				return -1, -1, err
			}
		}
	}
	if group != "" {
		if n, err := strconv.Atoi(group); err == nil && n >= 0 {
			gid = n
		} else {
			g, err := lookup.LookupGroup(group)
			if err != nil {
				return -1, -1, err
			}
			gid, err = parseUnixID("gid", g.Gid)
			if err != nil {
				return -1, -1, err
			}
		}
	}
	return uid, gid, nil
}

// checkOwnership reports whether st's owner/group differs from the desired
// owner/group. If the desired user or group does not exist yet (for example
// during an offline dry-run before a User resource creates it), checkOwnership
// reports drift rather than failing the plan.
func checkOwnership(lookup IDLookup, path string, st fs.FileInfo, owner, group string) (bool, string, error) {
	if owner == "" && group == "" {
		return false, "", nil
	}
	uid, gid, err := resolveOwnership(lookup, owner, group)
	if err != nil {
		var unkUser user.UnknownUserError
		var unkGroup user.UnknownGroupError
		if errors.As(err, &unkUser) || errors.As(err, &unkGroup) {
			return true, fmt.Sprintf("%s: ownership pending (%s)", path, err.Error()), nil
		}
		return false, "", err
	}
	stat := st.Sys().(*syscall.Stat_t) //nolint:forcetypeassert // Unix FileInfo.Sys() is *syscall.Stat_t
	if uid != -1 && int(stat.Uid) != uid {
		return true, fmt.Sprintf("%s: uid %d -> %d", path, stat.Uid, uid), nil
	}
	if gid != -1 && int(stat.Gid) != gid {
		return true, fmt.Sprintf("%s: gid %d -> %d", path, stat.Gid, gid), nil
	}
	return false, "", nil
}
