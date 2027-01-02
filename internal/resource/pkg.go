package resource

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os/exec"
	"slices"
	"strings"
)

// Pkg ensures one or more OS packages are installed or removed via the host
// package manager.
type Pkg struct {
	Meta     `yaml:"-"`
	IDField  string   `yaml:"id"`
	Name     string   `yaml:"name"`
	Names    []string `yaml:"names"`
	State    string   `yaml:"state"` // "present" (default) | "absent"
	IDPrefix string   `yaml:"-"`     // defaults to "pkg:" (or "package:" when declared as package)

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

func (p *Pkg) state() string {
	if p.State == "" {
		return "present"
	}
	return p.State
}

func (p *Pkg) ID() string {
	if p.IDField != "" {
		return p.IDField
	}
	prefix := p.IDPrefix
	if prefix == "" {
		prefix = "pkg:"
	}
	return prefix + strings.Join(p.allNames(), ",")
}

func (p *Pkg) Phase() Phase { return PhasePackages }

func (p *Pkg) Validate() error {
	if len(p.allNames()) == 0 {
		return errors.New("pkg: name or names required")
	}
	switch p.state() {
	case "present", "absent":
		return nil
	default:
		return fmt.Errorf("pkg %s: invalid state %q (want present or absent)", p.ID(), p.State)
	}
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
	listCmd  []string // when set, lists all installed package names (one per line)
	update   []string
	install  []string
	remove   []string
	perPkg   bool // when true, invokes install/remove once per package
}

var pkgDrivers = []pkgDriver{
	{
		bin:      "apt-get",
		checkBin: "dpkg-query",
		checkCmd: func(pkg string) []string { return []string{"-W", "-f=${Status}", pkg} },
		update:   []string{"update"},
		install:  []string{"install", "-y"},
		remove:   []string{"remove", "-y"},
	},
	{
		bin:      "apk",
		checkBin: "apk",
		checkCmd: func(pkg string) []string { return []string{"info", "-e", pkg} },
		install:  []string{"add", "--no-cache"},
		remove:   []string{"del"},
	},
	{
		bin:      "dnf",
		checkBin: "rpm",
		checkCmd: func(pkg string) []string { return []string{"-q", pkg} },
		install:  []string{"install", "-y"},
		remove:   []string{"remove", "-y"},
	},
	{
		bin:      "yum",
		checkBin: "rpm",
		checkCmd: func(pkg string) []string { return []string{"-q", pkg} },
		install:  []string{"install", "-y"},
		remove:   []string{"remove", "-y"},
	},
	{
		bin:      "synopkg",
		checkBin: "synopkg",
		listCmd:  []string{"list", "--name"},
		install:  []string{"install_from_server"},
		remove:   []string{"uninstall"},
		perPkg:   true,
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

// synopkgFailed reports whether DSM 7 synopkg JSON output indicates failure,
// since synopkg can exit 0 while reporting {"success":false}.
func synopkgFailed(out []byte) bool {
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var res struct {
			Success *bool `json:"success"`
		}
		if err := dec.Decode(&res); err != nil {
			return false
		}
		if res.Success != nil && !*res.Success {
			return true
		}
	}
}

func (p *Pkg) partitionPackages(ctx context.Context, d pkgDriver) (present, missing []string, err error) {
	if len(d.listCmd) > 0 {
		out, err := p.run(ctx, d.checkBin, d.listCmd...)
		if err != nil {
			return nil, nil, fmt.Errorf("%s list: %w: %s", d.checkBin, err, strings.TrimSpace(string(out)))
		}
		var installed []string
		for line := range strings.SplitSeq(string(out), "\n") {
			if name := strings.TrimSpace(line); name != "" {
				installed = append(installed, name)
			}
		}
		for _, name := range p.allNames() {
			if slices.Contains(installed, name) {
				present = append(present, name)
			} else {
				missing = append(missing, name)
			}
		}
		return present, missing, nil
	}
	for _, name := range p.allNames() {
		out, err := p.run(ctx, d.checkBin, d.checkCmd(name)...)
		if err == nil {
			if d.bin == "apt-get" && !strings.Contains(string(out), "install ok installed") {
				missing = append(missing, name)
			} else {
				present = append(present, name)
			}
			continue
		}
		if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
			slog.Debug("package check exited non-zero", "package", name, "code", exitErr.ExitCode())
			missing = append(missing, name)
			continue
		}
		return nil, nil, fmt.Errorf("%s check %s: %w", d.checkBin, name, err)
	}
	return present, missing, nil
}

func (p *Pkg) Check(ctx context.Context) (bool, string, error) {
	d, err := p.detectDriver()
	if err != nil {
		return false, "", err
	}
	slog.Debug("checking packages", "manager", d.bin, "packages", p.allNames(), "state", p.state())
	present, missing, err := p.partitionPackages(ctx, d)
	if err != nil {
		return false, "", err
	}
	if p.state() == "absent" {
		if len(present) == 0 {
			return false, "", nil
		}
		return true, "installed: " + strings.Join(present, ", "), nil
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
	present, missing, err := p.partitionPackages(ctx, d)
	if err != nil {
		return false, err
	}
	if p.state() == "absent" {
		if len(present) == 0 {
			return false, nil
		}
		slog.Info("removing packages", "manager", d.bin, "packages", present)
		return p.runAction(ctx, d, "remove", d.remove, present)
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
	return p.runAction(ctx, d, "install", d.install, missing)
}

func (p *Pkg) runAction(ctx context.Context, d pkgDriver, verb string, baseArgs, names []string) (bool, error) {
	if d.perPkg {
		for _, name := range names {
			args := append(append([]string{}, baseArgs...), name)
			out, err := p.run(ctx, d.bin, args...)
			if err != nil {
				return false, fmt.Errorf("%s %s %s: %w: %s", d.bin, verb, name, err, strings.TrimSpace(string(out)))
			}
			if d.bin == "synopkg" && synopkgFailed(out) {
				return false, fmt.Errorf("%s %s %s failed: %s", d.bin, verb, name, strings.TrimSpace(string(out)))
			}
		}
		return true, nil
	}
	args := append(append([]string{}, baseArgs...), names...)
	if out, err := p.run(ctx, d.bin, args...); err != nil {
		return false, fmt.Errorf("%s %s: %w: %s", d.bin, verb, err, strings.TrimSpace(string(out)))
	}
	return true, nil
}
