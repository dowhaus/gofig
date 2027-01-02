package resource

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

const defaultLingerDir = "/var/lib/systemd/linger"

// UserInfo describes an existing local user observed during Check/Apply.
type UserInfo struct {
	UID          string
	GID          string
	PrimaryGroup string
	Home         string
	Shell        string
	Groups       []string
}

// User ensures a local Unix user exists (or is absent) with the desired home,
// shell, supplementary groups, and optional systemd linger state.
type User struct {
	Meta       `yaml:"-"`
	IDField    string   `yaml:"id"`
	Name       string   `yaml:"name"`
	State      string   `yaml:"state"` // "present" (default) | "absent"
	Home       string   `yaml:"home"`
	Shell      string   `yaml:"shell"`
	Groups     []string `yaml:"groups"`
	System     bool     `yaml:"system"`
	CreateHome *bool    `yaml:"create_home"` // default: !System
	UID        string   `yaml:"uid"`
	GID        string   `yaml:"gid"`    // primary group name or numeric GID
	Linger     *bool    `yaml:"linger"` // systemd loginctl linger

	// Test seams (nil uses OS defaults):
	LookupUser func(name string) (UserInfo, bool, error)                             `yaml:"-"`
	PasswdPath string                                                                `yaml:"-"`
	GroupPath  string                                                                `yaml:"-"`
	LingerDir  string                                                                `yaml:"-"`
	Run        func(ctx context.Context, bin string, args ...string) ([]byte, error) `yaml:"-"`
}

func (u *User) ID() string {
	if u.IDField != "" {
		return u.IDField
	}
	return "user:" + u.Name
}

func (u *User) Phase() Phase { return PhaseUsers }

func (u *User) state() string {
	if u.State == "" {
		return "present"
	}
	return u.State
}

func (u *User) createHome() bool {
	if u.CreateHome != nil {
		return *u.CreateHome
	}
	return !u.System
}

func (u *User) lingerDir() string {
	if u.LingerDir != "" {
		return u.LingerDir
	}
	return defaultLingerDir
}

func (u *User) run(ctx context.Context, bin string, args ...string) ([]byte, error) {
	if u.Run != nil {
		return u.Run(ctx, bin, args...)
	}
	return exec.CommandContext(ctx, bin, args...).CombinedOutput() //nolint:gosec // user attributes are declared in managed config
}

func (u *User) lookup(name string) (UserInfo, bool, error) {
	if u.LookupUser != nil {
		return u.LookupUser(name)
	}
	passwdPath := u.PasswdPath
	if passwdPath == "" {
		passwdPath = "/etc/passwd"
	}
	groupPath := u.GroupPath
	if groupPath == "" {
		groupPath = "/etc/group"
	}
	return lookupLocalUser(passwdPath, groupPath, name)
}

func (u *User) Validate() error {
	name := strings.TrimSpace(u.Name)
	if name == "" {
		return errors.New("user: name required")
	}
	if strings.ContainsAny(name, " \t\n:") {
		return fmt.Errorf("user %s: invalid name %q", u.ID(), u.Name)
	}
	switch u.state() {
	case "present", "absent":
	default:
		return fmt.Errorf("user %s: invalid state %q (want present or absent)", u.ID(), u.State)
	}
	if u.Home != "" && !filepath.IsAbs(u.Home) {
		return fmt.Errorf("user %s: home %q must be absolute", u.ID(), u.Home)
	}
	if u.Shell != "" && !filepath.IsAbs(u.Shell) {
		return fmt.Errorf("user %s: shell %q must be absolute", u.ID(), u.Shell)
	}
	if u.UID != "" {
		if n, err := strconv.Atoi(u.UID); err != nil || n < 0 {
			return fmt.Errorf("user %s: invalid uid %q", u.ID(), u.UID)
		}
	}
	return nil
}

func (u *User) missingGroups(info UserInfo) []string {
	var missing []string
	for _, g := range u.Groups {
		g = strings.TrimSpace(g)
		if g == "" {
			continue
		}
		if g == info.PrimaryGroup || slices.Contains(info.Groups, g) {
			continue
		}
		missing = append(missing, g)
	}
	return missing
}

func (u *User) lingerMatches() (bool, error) {
	if u.Linger == nil {
		return true, nil
	}
	_, err := os.Stat(filepath.Join(u.lingerDir(), u.Name))
	if err == nil {
		return *u.Linger, nil
	}
	if os.IsNotExist(err) {
		return !*u.Linger, nil
	}
	return false, err
}

func (u *User) gidMatches(info UserInfo) bool {
	if u.GID == "" {
		return true
	}
	return info.GID == u.GID || (info.PrimaryGroup != "" && info.PrimaryGroup == u.GID)
}

func (u *User) Check(_ context.Context) (bool, string, error) {
	slog.Debug("checking user", "name", u.Name, "state", u.state())
	info, exists, err := u.lookup(u.Name)
	if err != nil {
		return false, "", err
	}
	if u.state() == "absent" {
		if exists {
			return true, "user exists", nil
		}
		return false, "", nil
	}
	if !exists {
		return true, "user missing", nil
	}
	var diffs []string
	if u.Home != "" && info.Home != u.Home {
		diffs = append(diffs, fmt.Sprintf("home %s -> %s", info.Home, u.Home))
	}
	if u.Shell != "" && info.Shell != u.Shell {
		diffs = append(diffs, fmt.Sprintf("shell %s -> %s", info.Shell, u.Shell))
	}
	if u.UID != "" && info.UID != u.UID {
		diffs = append(diffs, fmt.Sprintf("uid %s -> %s", info.UID, u.UID))
	}
	if !u.gidMatches(info) {
		diffs = append(diffs, fmt.Sprintf("gid %s -> %s", info.GID, u.GID))
	}
	if missing := u.missingGroups(info); len(missing) > 0 {
		diffs = append(diffs, "missing groups: "+strings.Join(missing, ", "))
	}
	lingerOK, err := u.lingerMatches()
	if err != nil {
		return false, "", err
	}
	if !lingerOK {
		if *u.Linger {
			diffs = append(diffs, "linger disabled")
		} else {
			diffs = append(diffs, "linger enabled")
		}
	}
	if len(diffs) > 0 {
		return true, strings.Join(diffs, "; "), nil
	}
	return false, "", nil
}

func (u *User) Apply(ctx context.Context) (bool, error) {
	info, exists, err := u.lookup(u.Name)
	if err != nil {
		return false, err
	}
	if u.state() == "absent" {
		if !exists {
			return false, nil
		}
		slog.Info("removing user", "name", u.Name)
		if out, err := u.run(ctx, "userdel", u.Name); err != nil {
			return false, fmt.Errorf("userdel %s: %w: %s", u.Name, err, strings.TrimSpace(string(out)))
		}
		return true, nil
	}

	changed := false
	if !exists {
		args := u.useraddArgs()
		slog.Info("creating user", "name", u.Name)
		if out, err := u.run(ctx, "useradd", args...); err != nil {
			return false, fmt.Errorf("useradd %s: %w: %s", u.Name, err, strings.TrimSpace(string(out)))
		}
		changed = true
	} else {
		if args := u.usermodArgs(info); len(args) > 0 {
			args = append(args, u.Name)
			slog.Info("updating user", "name", u.Name)
			if out, err := u.run(ctx, "usermod", args...); err != nil {
				return false, fmt.Errorf("usermod %s: %w: %s", u.Name, err, strings.TrimSpace(string(out)))
			}
			changed = true
		}
	}

	lingerOK, err := u.lingerMatches()
	if err != nil {
		return changed, err
	}
	if !lingerOK {
		sub := "disable-linger"
		if *u.Linger {
			sub = "enable-linger"
		}
		slog.Info("updating user linger", "name", u.Name, "action", sub)
		if out, err := u.run(ctx, "loginctl", sub, u.Name); err != nil {
			return changed, fmt.Errorf("loginctl %s %s: %w: %s", sub, u.Name, err, strings.TrimSpace(string(out)))
		}
		changed = true
	}
	return changed, nil
}

func (u *User) useraddArgs() []string {
	var args []string
	if u.System {
		args = append(args, "-r")
	}
	if u.createHome() {
		args = append(args, "-m")
	} else {
		args = append(args, "-M")
	}
	if u.Home != "" {
		args = append(args, "-d", u.Home)
	}
	if u.Shell != "" {
		args = append(args, "-s", u.Shell)
	}
	if u.UID != "" {
		args = append(args, "-u", u.UID)
	}
	if u.GID != "" {
		args = append(args, "-g", u.GID)
	}
	var groups []string
	for _, g := range u.Groups {
		if t := strings.TrimSpace(g); t != "" {
			groups = append(groups, t)
		}
	}
	if len(groups) > 0 {
		args = append(args, "-G", strings.Join(groups, ","))
	}
	args = append(args, u.Name)
	return args
}

func (u *User) usermodArgs(info UserInfo) []string {
	var args []string
	if u.Home != "" && info.Home != u.Home {
		args = append(args, "-d", u.Home)
	}
	if u.Shell != "" && info.Shell != u.Shell {
		args = append(args, "-s", u.Shell)
	}
	if u.UID != "" && info.UID != u.UID {
		args = append(args, "-u", u.UID)
	}
	if !u.gidMatches(info) {
		args = append(args, "-g", u.GID)
	}
	if missing := u.missingGroups(info); len(missing) > 0 {
		args = append(args, "-a", "-G", strings.Join(missing, ","))
	}
	return args
}

func lookupLocalUser(passwdPath, groupPath, name string) (UserInfo, bool, error) {
	rawPasswd, err := os.ReadFile(passwdPath) //nolint:gosec // system passwd path or test fixture
	if err != nil {
		return UserInfo{}, false, err
	}
	var info UserInfo
	found := false
	for line := range strings.SplitSeq(string(rawPasswd), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Split(line, ":")
		if len(fields) < 7 || fields[0] != name {
			continue
		}
		info = UserInfo{
			UID:   fields[2],
			GID:   fields[3],
			Home:  fields[5],
			Shell: fields[6],
		}
		found = true
		break
	}
	if !found {
		return UserInfo{}, false, nil
	}

	rawGroup, err := os.ReadFile(groupPath) //nolint:gosec // system group path or test fixture
	if err != nil {
		if os.IsNotExist(err) {
			return info, true, nil
		}
		return UserInfo{}, false, err
	}
	for line := range strings.SplitSeq(string(rawGroup), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Split(line, ":")
		if len(fields) < 4 {
			continue
		}
		gname, gid, members := fields[0], fields[2], fields[3]
		if gid == info.GID {
			info.PrimaryGroup = gname
		}
		for member := range strings.SplitSeq(members, ",") {
			if member == name {
				info.Groups = append(info.Groups, gname)
				break
			}
		}
	}
	return info, true, nil
}
