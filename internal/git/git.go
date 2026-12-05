// Package git clones and updates the configuration repository over SSH using a
// read-only deploy key.
package git

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func sshCommand(key string) string {
	knownHosts := filepath.Join(filepath.Dir(key), "known_hosts")
	return fmt.Sprintf("ssh -i %s -o IdentitiesOnly=yes -o StrictHostKeyChecking=accept-new -o UserKnownHostsFile=%s", key, knownHosts)
}

func command(ctx context.Context, key string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "git", args...) //nolint:gosec // git CLI with explicit subcommand args
	if key != "" {
		cmd.Env = append(os.Environ(), "GIT_SSH_COMMAND="+sshCommand(key))
	}
	return cmd
}

func run(ctx context.Context, key string, args ...string) error {
	cmd := command(ctx, key, args...)
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	return cmd.Run()
}

func output(ctx context.Context, key string, args ...string) (string, error) {
	cmd := command(ctx, key, args...)
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}

// Clone clones url into dir using key.
func Clone(ctx context.Context, url, dir, key string) error {
	if err := ensureEmptyDir(dir); err != nil {
		return err
	}
	return run(ctx, key, "clone", url, dir)
}

// InitRemote initializes an empty git repository in dir with origin set to url,
// without contacting the remote. If dir is already a git repository, it updates
// origin's URL idempotently.
func InitRemote(ctx context.Context, url, dir string) error {
	if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
		return run(ctx, "", "-C", dir, "remote", "set-url", "origin", url)
	}
	if err := ensureEmptyDir(dir); err != nil {
		return err
	}
	if err := run(ctx, "", "init", "--quiet", dir); err != nil {
		return err
	}
	return run(ctx, "", "-C", dir, "remote", "add", "origin", url)
}

// RemoteDefault resolves the default branch name and commit hash on origin.
func RemoteDefault(ctx context.Context, dir, key string) (string, string, error) {
	if _, err := output(ctx, key, "-C", dir, "remote", "set-head", "origin", "-a"); err != nil {
		return "", "", err
	}
	ref, err := output(ctx, key, "-C", dir, "symbolic-ref", "--short", "refs/remotes/origin/HEAD")
	if err != nil {
		return "", "", err
	}
	hash, err := output(ctx, key, "-C", dir, "rev-parse", "refs/remotes/origin/HEAD")
	if err != nil {
		return "", "", err
	}
	return strings.TrimPrefix(ref, "origin/"), hash, nil
}

// CheckoutTrack creates or resets branch to track origin/<branch> and updates
// the worktree.
func CheckoutTrack(ctx context.Context, dir, key, branch string) error {
	return run(ctx, key, "-C", dir, "checkout", "--quiet", "-B", branch, "--track", "origin/"+branch)
}

// GenerateKey creates an ed25519 SSH deploy keypair at path and returns the
// public key line from path+".pub".
func GenerateKey(ctx context.Context, path, comment string) (string, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return "", err
	}
	cmd := exec.CommandContext(ctx, "ssh-keygen", "-t", "ed25519", "-f", path, "-N", "", "-C", comment, "-q") //nolint:gosec // generate deploy keypair at configured path
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Run(); err != nil {
		return "", err
	}
	pub, err := os.ReadFile(path + ".pub") //nolint:gosec // public key written by ssh-keygen beside path
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(pub)), nil
}

func ensureEmptyDir(dir string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	empty, err := isEmpty(dir)
	if err != nil {
		return err
	}
	if !empty {
		return fmt.Errorf("%s is not empty; refusing to initialize it", dir)
	}
	return nil
}

// Fetch updates remote-tracking refs in dir without touching the worktree.
func Fetch(ctx context.Context, dir, key string) error {
	return run(ctx, key, "-C", dir, "fetch", "--prune", "--quiet")
}

// Head returns the current local commit hash.
func Head(ctx context.Context, dir, key string) (string, error) {
	return output(ctx, key, "-C", dir, "rev-parse", "HEAD")
}

// Upstream returns the commit hash of the current branch's upstream.
func Upstream(ctx context.Context, dir, key string) (string, error) {
	return output(ctx, key, "-C", dir, "rev-parse", "@{u}")
}

// Dirty reports whether the worktree has tracked or untracked changes.
func Dirty(ctx context.Context, dir, key string) (bool, error) {
	out, err := output(ctx, key, "-C", dir, "status", "--porcelain")
	if err != nil {
		return false, err
	}
	return out != "", nil
}

// Diff returns the unified diff from the current worktree to ref, showing the
// tracked file changes that resetting to ref would apply.
func Diff(ctx context.Context, dir, key, ref string) (string, error) {
	return output(ctx, key, "-C", dir, "diff", "-R", ref)
}

// Extract unpacks the tree at ref into dest using git archive and tar without
// modifying the worktree or index.
func Extract(ctx context.Context, dir, key, ref, dest string) error {
	raw, err := command(ctx, key, "-C", dir, "archive", "--format=tar", ref).Output()
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, "tar", "-xf", "-", "-C", dest) //nolint:gosec // unpack trusted config archive into temp dir
	cmd.Stdin = bytes.NewReader(raw)
	return cmd.Run()
}

// ResetHard moves the worktree and HEAD to ref, discarding local changes.
func ResetHard(ctx context.Context, dir, key, ref string) error {
	return run(ctx, key, "-C", dir, "reset", "--hard", "--quiet", ref)
}

// Clean removes untracked and ignored files from the worktree.
func Clean(ctx context.Context, dir, key string) error {
	return run(ctx, key, "-C", dir, "clean", "-fdxq")
}

func isEmpty(dir string) (bool, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false, err
	}
	return len(entries) == 0, nil
}

// Version reports the installed git version.
func Version(ctx context.Context) (string, error) {
	out, err := exec.CommandContext(ctx, "git", "--version").Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}
