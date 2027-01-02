package resource

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/dowhaus/gofig/internal/bucket"
)

const (
	defaultCronDir   = "/etc/cron.d"
	defaultCronShell = "/bin/sh"
	defaultCronPath  = "/usr/local/sbin:/usr/local/bin:/sbin:/bin:/usr/sbin:/usr/bin"
	defaultCronUser  = "root"
)

var validCronMacros = []string{
	"@reboot", "@yearly", "@annually", "@monthly", "@weekly", "@daily", "@midnight", "@hourly",
}

// Cron manages a drop-in cron job under /etc/cron.d/<name>.
type Cron struct {
	Meta     `yaml:"-"`
	IDField  string            `yaml:"id"`
	Name     string            `yaml:"name"`
	State    string            `yaml:"state"`    // "present" (default) | "absent"
	Schedule string            `yaml:"schedule"` // 5-field cron expression or @macro
	User     string            `yaml:"user"`     // default: "root"
	Command  string            `yaml:"command"`
	Shell    string            `yaml:"shell"`  // default: "/bin/sh"
	PathEnv  string            `yaml:"path"`   // default: standard sbin/bin PATH
	MailTo   string            `yaml:"mailto"` // optional MAILTO header
	Lock     string            `yaml:"lock"`   // optional flock lockfile path
	Jitter   int               `yaml:"jitter"` // optional random delay upper bound in seconds
	Env      map[string]string `yaml:"env"`    // optional extra KEY=VALUE headers

	// Dir overrides /etc/cron.d in tests.
	Dir string `yaml:"-"`
	// FS overrides FileFS on the underlying file in tests.
	FS FileFS `yaml:"-"`
}

func (c *Cron) ID() string {
	if c.IDField != "" {
		return c.IDField
	}
	return "cron:" + c.Name
}

func (c *Cron) Phase() Phase { return PhaseFiles }

func (c *Cron) state() string {
	if c.State == "" {
		return "present"
	}
	return c.State
}

func (c *Cron) filePath() string {
	dir := c.Dir
	if dir == "" {
		dir = defaultCronDir
	}
	return filepath.Join(dir, c.Name)
}

func validCronName(name string) bool {
	if name == "" {
		return false
	}
	for _, r := range name {
		isAlpha := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
		isDigit := r >= '0' && r <= '9'
		if !isAlpha && !isDigit && r != '-' && r != '_' {
			return false
		}
	}
	return true
}

func validCronSchedule(sched string) bool {
	fields := strings.Fields(sched)
	if len(fields) == 1 {
		return slices.Contains(validCronMacros, fields[0])
	}
	return len(fields) == 5
}

func (c *Cron) Validate() error {
	if !validCronName(c.Name) {
		return fmt.Errorf("cron %s: name %q must contain only letters, digits, '-' and '_'", c.ID(), c.Name)
	}
	switch c.state() {
	case "present":
	case "absent":
		return nil
	default:
		return fmt.Errorf("cron %s: invalid state %q (want present or absent)", c.ID(), c.State)
	}
	if !validCronSchedule(c.Schedule) {
		return fmt.Errorf("cron %s: schedule %q must be 5 cron fields or a standard @macro", c.ID(), c.Schedule)
	}
	if strings.TrimSpace(c.Command) == "" {
		return errors.New("cron: command required")
	}
	if c.Jitter < 0 {
		return fmt.Errorf("cron %s: jitter must be >= 0", c.ID())
	}
	for k := range c.Env {
		if k == "" || strings.ContainsAny(k, " \t\n=") {
			return fmt.Errorf("cron %s: invalid env key %q", c.ID(), k)
		}
	}
	return nil
}

func (c *Cron) render() string {
	shell := c.Shell
	if shell == "" {
		shell = defaultCronShell
	}
	pathEnv := c.PathEnv
	if pathEnv == "" {
		pathEnv = defaultCronPath
	}
	user := c.User
	if user == "" {
		user = defaultCronUser
	}

	var b strings.Builder
	b.WriteString("# Managed by gofig. Do not edit by hand.\n")
	fmt.Fprintf(&b, "SHELL=%s\n", shell)
	fmt.Fprintf(&b, "PATH=%s\n", pathEnv)
	if c.MailTo != "" {
		fmt.Fprintf(&b, "MAILTO=%s\n", c.MailTo)
	}
	keys := slices.Sorted(maps.Keys(c.Env))
	for _, k := range keys {
		fmt.Fprintf(&b, "%s=%s\n", k, c.Env[k])
	}
	b.WriteByte('\n')

	cmd := strings.TrimSpace(c.Command)
	if c.Lock != "" {
		cmd = fmt.Sprintf("flock -n %s %s", c.Lock, cmd)
	}
	if c.Jitter > 0 {
		cmd = fmt.Sprintf("sleep $(shuf -i 0-%d -n 1) && %s", c.Jitter, cmd)
	}
	fmt.Fprintf(&b, "%s %s %s\n", strings.Join(strings.Fields(c.Schedule), " "), user, cmd)
	return b.String()
}

func (c *Cron) managedFile() *File {
	f := &File{
		IDField: c.ID(),
		Path:    c.filePath(),
		State:   c.state(),
		Mode:    "0644",
		FS:      c.FS,
	}
	if c.state() == "present" {
		body := c.render()
		f.Content = body
		f.SetContent([]byte(body))
	}
	return f
}

func (c *Cron) Check(ctx context.Context) (bool, string, error) {
	return c.managedFile().Check(ctx)
}

func (c *Cron) Apply(ctx context.Context) (bool, error) {
	return c.managedFile().Apply(ctx)
}

func (c *Cron) Backup(b *bucket.Bucket, runID string) error {
	return c.managedFile().Backup(b, runID)
}

func (c *Cron) Diff(ctx context.Context) (string, error) {
	return c.managedFile().Diff(ctx)
}
