package runner

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"strings"
)

const synologyGitDir = "/var/packages/Git/target/bin"

type pkgManager struct {
	bin      string
	update   []string
	install  []string
	packages []string
}

var basePkgManagers = []pkgManager{
	{
		bin:      "apt-get",
		update:   []string{"update"},
		install:  []string{"install", "-y"},
		packages: []string{"ca-certificates", "curl", "git", "age", "openssh-client", "sudo"},
	},
	{
		bin:      "apk",
		install:  []string{"add", "--no-cache"},
		packages: []string{"ca-certificates", "curl", "git", "age", "openssh-client", "sudo"},
	},
	{
		bin:      "dnf",
		install:  []string{"install", "-y"},
		packages: []string{"ca-certificates", "curl", "git", "age", "openssh-clients", "sudo"},
	},
	{
		bin:      "yum",
		install:  []string{"install", "-y"},
		packages: []string{"ca-certificates", "curl", "git", "age", "openssh-clients", "sudo"},
	},
	{
		bin:      "synopkg",
		install:  []string{"install_from_server"},
		packages: []string{"Git"},
	},
}

func defaultRunCmd(ctx context.Context, name string, args ...string) error {
	return exec.CommandContext(ctx, name, args...).Run() //nolint:gosec // runs fixed package manager commands for bootstrap
}

func (r *Runner) ensureBasePackages(ctx context.Context) error {
	var missing []string
	for _, bin := range []string{"git", "ssh", "curl", "sudo"} {
		if _, err := r.lookPath(bin); err != nil {
			missing = append(missing, bin)
		}
	}
	if len(missing) == 0 {
		return nil
	}

	pm, ok := r.detectPkgManager()
	if !ok {
		if !r.update {
			r.summary.AddLinef("missing base commands (%s); install manually", strings.Join(missing, ", "))
			return nil
		}
		return fmt.Errorf("missing base commands (%s) and no supported package manager found", strings.Join(missing, ", "))
	}

	if !r.update {
		r.summary.AddLinef("would install base packages via %s: %s", pm.bin, strings.Join(pm.packages, " "))
		return nil
	}

	slog.Info("installing base bootstrap packages", "manager", pm.bin, "missing", missing)
	if len(pm.update) > 0 {
		if err := r.runCmd(ctx, pm.bin, pm.update...); err != nil {
			return fmt.Errorf("update package index with %s: %w", pm.bin, err)
		}
	}
	args := append(append([]string{}, pm.install...), pm.packages...)
	if err := r.runCmd(ctx, pm.bin, args...); err != nil {
		return fmt.Errorf("install base packages with %s: %w", pm.bin, err)
	}
	if pm.bin == "synopkg" {
		r.prependPath(synologyGitDir)
	}
	r.summary.AddLinef("installed base packages via %s: %s", pm.bin, strings.Join(pm.packages, " "))
	return nil
}

func (r *Runner) prependPath(dir string) {
	next := dir
	if cur := os.Getenv("PATH"); cur != "" {
		next = dir + string(os.PathListSeparator) + cur
	}
	if err := r.setenv("PATH", next); err != nil {
		slog.Debug("update PATH failed", "dir", dir, "err", err)
	}
}

func (r *Runner) detectPkgManager() (pkgManager, bool) {
	for _, pm := range basePkgManagers {
		if _, err := r.lookPath(pm.bin); err == nil {
			return pm, true
		}
	}
	return pkgManager{}, false
}
