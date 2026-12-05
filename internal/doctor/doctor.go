// Package doctor checks the host prerequisites needed to bootstrap gofig.
package doctor

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
)

// Options configures the filesystem and command dependencies used by Doctor.
type Options struct {
	ConfigDir    string
	IdentityPath string
	KeyPath      string
	Stat         func(string) (os.FileInfo, error)
	LookPath     func(string) (string, error)
	RunCommand   func(context.Context, string, ...string) error
}

// Option overrides a Doctor dependency.
type Option func(*Options)

// WithStat overrides os.Stat.
func WithStat(fn func(string) (os.FileInfo, error)) Option {
	return func(o *Options) {
		if fn != nil {
			o.Stat = fn
		}
	}
}

// WithLookPath overrides exec.LookPath.
func WithLookPath(fn func(string) (string, error)) Option {
	return func(o *Options) {
		if fn != nil {
			o.LookPath = fn
		}
	}
}

// WithCommandRunner overrides command execution.
func WithCommandRunner(fn func(context.Context, string, ...string) error) Option {
	return func(o *Options) {
		if fn != nil {
			o.RunCommand = fn
		}
	}
}

// Doctor runs host prerequisite checks.
type Doctor struct {
	opts Options
}

// New constructs a Doctor for the given config, identity, and key paths.
func New(configDir, identityPath, keyPath string, opts ...Option) *Doctor {
	o := Options{
		ConfigDir:    configDir,
		IdentityPath: identityPath,
		KeyPath:      keyPath,
		Stat:         os.Stat,
		LookPath:     exec.LookPath,
		RunCommand: func(ctx context.Context, name string, args ...string) error {
			return exec.CommandContext(ctx, name, args...).Run() //nolint:gosec // doctor runs known host prerequisite checks
		},
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&o)
		}
	}
	return &Doctor{opts: o}
}

// Run prints OK/FAIL for every check. Individual failures are reported but do
// not abort the remaining checks.
func (d *Doctor) Run(ctx context.Context, out io.Writer) {
	checks := []struct {
		name string
		fn   func() error
	}{
		{"config repo", func() error {
			return mustExist(d.opts.Stat, filepath.Join(d.opts.ConfigDir, "gofig.yaml"))
		}},
		{"host identity", func() error { return mustExist(d.opts.Stat, d.opts.IdentityPath) }},
		{"deploy key", func() error { return mustExist(d.opts.Stat, d.opts.KeyPath) }},
		{"git", func() error {
			_, err := d.opts.LookPath("git")
			return err
		}},
		{"ssh", func() error {
			_, err := d.opts.LookPath("ssh")
			return err
		}},
		{"systemctl", func() error {
			_, err := d.opts.LookPath("systemctl")
			return err
		}},
		{"sshd config", func() error {
			if _, err := d.opts.Stat("/usr/sbin/sshd"); err != nil {
				return nil //nolint:nilerr // not an ssh host
			}
			return d.opts.RunCommand(ctx, "sshd", "-t")
		}},
	}
	for _, check := range checks {
		if err := check.fn(); err != nil {
			fmt.Fprintf(out, "FAIL %-14s %v\n", check.name, err)
		} else {
			fmt.Fprintf(out, "OK   %s\n", check.name)
		}
	}
}

func mustExist(stat func(string) (os.FileInfo, error), path string) error {
	_, err := stat(path)
	return err
}
