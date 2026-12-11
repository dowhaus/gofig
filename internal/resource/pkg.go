package resource

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os/exec"
	"strings"
)

// Pkg ensures one or more OS packages are installed via the host package manager.
type Pkg struct {
	IDField string   `yaml:"id"`
	Name    string   `yaml:"name"`
	Names   []string `yaml:"names"`

	LookPath func(string) (string, error)                                           `yaml:"-"`
	Run      func(ctx context.Context, name string, args ...string) ([]byte, error) `yaml:"-"`
}

func (p *Pkg) allNames() []string {
	var out []string
	if n := strings.TrimSpace(p.Name); n != "" {
		out = append(out, n)
	}
	for _, n := range p.Names {
		if t := strings.TrimSpace(n); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func (p *Pkg) ID() string {
	if p.IDField != "" {
		return p.IDField
	}
	return "pkg:" + strings.Join(p.allNames(), ",")
}

func (p *Pkg) Phase() Phase { return PhasePackages }

func (p *Pkg) Validate() error {
	if len(p.allNames()) == 0 {
		return errors.New("pkg: name or names required")
	}
	return nil
}

func (p *Pkg) lookPath(name string) (string, error) {
	if p.LookPath != nil {
		return p.LookPath(name)
	}
	return exec.LookPath(name)
}

func (p *Pkg) run(ctx context.Context, name string, args ...string) ([]byte, error) {
	if p.Run != nil {
		return p.Run(ctx, name, args...)
	}
	return exec.CommandContext(ctx, name, args...).CombinedOutput() //nolint:gosec // package names are declared in managed config
}

type pkgDriver struct {
	bin      string
	checkBin string
	checkCmd func(pkg string) []string
	update   []string
	install  []string
}

var pkgDrivers = []pkgDriver{
	{
		bin:      "apt-get",
		checkBin: "dpkg-query",
		checkCmd: func(pkg string) []string { return []string{"-W", "-f=${Status}", pkg} },
		update:   []string{"update"},
		install:  []string{"install", "-y"},
	},
	{
		bin:      "apk",
		checkBin: "apk",
		checkCmd: func(pkg string) []string { return []string{"info", "-e", pkg} },
		install:  []string{"add", "--no-cache"},
	},
	{
		bin:      "dnf",
		checkBin: "rpm",
		checkCmd: func(pkg string) []string { return []string{"-q", pkg} },
		install:  []string{"install", "-y"},
	},
	{
		bin:      "yum",
		checkBin: "rpm",
		checkCmd: func(pkg string) []string { return []string{"-q", pkg} },
		install:  []string{"install", "-y"},
	},
}

func (p *Pkg) detectDriver() (pkgDriver, error) {
	for _, d := range pkgDrivers {
		if _, err := p.lookPath(d.bin); err == nil {
			return d, nil
		}
	}
	return pkgDriver{}, errors.New("pkg: no supported package manager found")
}

func (p *Pkg) missingPackages(ctx context.Context, d pkgDriver) ([]string, error) {
	var missing []string
	for _, name := range p.allNames() {
		out, err := p.run(ctx, d.checkBin, d.checkCmd(name)...)
		if err == nil {
			if d.bin == "apt-get" && !strings.Contains(string(out), "install ok installed") {
				missing = append(missing, name)
			}
			continue
		}
		if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
			slog.Debug("package check exited non-zero", "package", name, "code", exitErr.ExitCode())
			missing = append(missing, name)
			continue
		}
		return nil, fmt.Errorf("%s check %s: %w", d.checkBin, name, err)
	}
	return missing, nil
}

func (p *Pkg) Check(ctx context.Context) (bool, string, error) {
	d, err := p.detectDriver()
	if err != nil {
		return false, "", err
	}
	slog.Debug("checking packages", "manager", d.bin, "packages", p.allNames())
	missing, err := p.missingPackages(ctx, d)
	if err != nil {
		return false, "", err
	}
	if len(missing) == 0 {
		return false, "", nil
	}
	return true, "missing: " + strings.Join(missing, ", "), nil
}

func (p *Pkg) Apply(ctx context.Context) (bool, error) {
	d, err := p.detectDriver()
	if err != nil {
		return false, err
	}
	missing, err := p.missingPackages(ctx, d)
	if err != nil {
		return false, err
	}
	if len(missing) == 0 {
		return false, nil
	}
	slog.Info("installing packages", "manager", d.bin, "packages", missing)
	if len(d.update) > 0 {
		if out, err := p.run(ctx, d.bin, d.update...); err != nil {
			return false, fmt.Errorf("%s update: %w: %s", d.bin, err, strings.TrimSpace(string(out)))
		}
	}
	args := append(append([]string{}, d.install...), missing...)
	if out, err := p.run(ctx, d.bin, args...); err != nil {
		return false, fmt.Errorf("%s install: %w: %s", d.bin, err, strings.TrimSpace(string(out)))
	}
	return true, nil
}
