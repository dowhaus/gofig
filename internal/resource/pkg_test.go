package resource_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dowhaus/gofig/internal/resource"
)

func TestPkgValidationAndMetadata(t *testing.T) {
	p := &resource.Pkg{}
	if err := p.Validate(); err == nil {
		t.Fatal("expected validate error when name/names empty")
	}
	p.Name = "vim"
	if err := p.Validate(); err != nil {
		t.Fatalf("unexpected validate error: %v", err)
	}
	if p.ID() != "pkg:vim" {
		t.Fatalf("unexpected ID: %q", p.ID())
	}
	p.IDField = "custom-vim"
	if p.ID() != "custom-vim" {
		t.Fatalf("unexpected custom ID: %q", p.ID())
	}
	if p.Phase() != resource.PhasePackages {
		t.Fatalf("unexpected phase: %v", p.Phase())
	}
}

func TestPkgCheckAndApply(t *testing.T) {
	exitErr := exec.Command("false").Run()
	ctx := context.Background()

	// No package manager.
	p := &resource.Pkg{
		Names:    []string{"cron"},
		LookPath: func(string) (string, error) { return "", errors.New("missing") },
	}
	if _, _, err := p.Check(ctx); err == nil {
		t.Fatal("expected check error when no pkg manager")
	}
	if _, err := p.Apply(ctx); err == nil {
		t.Fatal("expected apply error when no pkg manager")
	}

	// apt-get: installed vs missing (exit error and deinstall status) + apply.
	installed := map[string]bool{"curl": true}
	var calls []string
	p = &resource.Pkg{
		Names: []string{"curl", "cron", "vim"},
		LookPath: func(bin string) (string, error) {
			if bin == "apt-get" {
				return "/usr/bin/apt-get", nil
			}
			return "", errors.New("missing")
		},
		Run: func(_ context.Context, bin string, args ...string) ([]byte, error) {
			calls = append(calls, bin+" "+strings.Join(args, " "))
			if bin == "dpkg-query" {
				pkg := args[len(args)-1]
				if installed[pkg] {
					return []byte("install ok installed"), nil
				}
				if pkg == "vim" {
					return []byte("deinstall ok config-files"), nil
				}
				return nil, exitErr
			}
			if bin == "apt-get" && slices.Contains(args, "install") {
				installed["cron"] = true
				installed["vim"] = true
			}
			return nil, nil
		},
	}

	drifted, detail, err := p.Check(ctx)
	if err != nil || !drifted || detail != "missing: cron, vim" {
		t.Fatalf("unexpected check: drifted=%v detail=%q err=%v", drifted, detail, err)
	}
	changed, err := p.Apply(ctx)
	if err != nil || !changed {
		t.Fatalf("unexpected apply: changed=%v err=%v", changed, err)
	}
	drifted, _, err = p.Check(ctx)
	if err != nil || drifted {
		t.Fatalf("expected clean after apply: drifted=%v err=%v", drifted, err)
	}
	changed, err = p.Apply(ctx)
	if err != nil || changed {
		t.Fatalf("expected no-op apply when clean: changed=%v err=%v", changed, err)
	}
}

func TestPkgErrorsAndOtherManagers(t *testing.T) {
	ctx := context.Background()
	exitErr := exec.Command("false").Run()

	// Real non-ExitError from check propagates.
	p := &resource.Pkg{
		Name: "cron",
		LookPath: func(bin string) (string, error) {
			if bin == "apk" || bin == "dnf" || bin == "yum" {
				return "/usr/bin/" + bin, nil
			}
			return "", errors.New("missing")
		},
		Run: func(_ context.Context, bin string, _ ...string) ([]byte, error) {
			if bin == "apk" {
				return nil, errors.New("exec failure")
			}
			return nil, nil
		},
	}
	if _, _, err := p.Check(ctx); err == nil {
		t.Fatal("expected check error")
	}
	if _, err := p.Apply(ctx); err == nil {
		t.Fatal("expected apply error")
	}

	// apt-get update failure and install failure.
	for _, failAt := range []string{"update", "install"} {
		p := &resource.Pkg{
			Name: "cron",
			LookPath: func(bin string) (string, error) {
				if bin == "apt-get" {
					return "/usr/bin/apt-get", nil
				}
				return "", errors.New("missing")
			},
			Run: func(_ context.Context, bin string, args ...string) ([]byte, error) {
				if bin == "dpkg-query" {
					return nil, exitErr
				}
				if bin == "apt-get" && slices.Contains(args, failAt) {
					return []byte("boom"), errors.New("apt failed")
				}
				return nil, nil
			},
		}
		if _, err := p.Apply(ctx); err == nil {
			t.Fatalf("expected %s error", failAt)
		}
	}

	// Exercise dnf and yum checkCmd paths + default LookPath/Run.
	for _, mgr := range []string{"dnf", "yum"} {
		p := &resource.Pkg{
			Name: mgr + "-pkg",
			LookPath: func(bin string) (string, error) {
				if bin == mgr {
					return "/usr/bin/" + bin, nil
				}
				return "", errors.New("missing")
			},
			Run: func(context.Context, string, ...string) ([]byte, error) { return nil, nil },
		}
		if drifted, _, err := p.Check(ctx); err != nil || drifted {
			t.Fatalf("%s check: drifted=%v err=%v", mgr, drifted, err)
		}
	}
	// Default LookPath/Run using a fake apk on PATH.
	binDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(binDir, "apk"), []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir)
	if drifted, _, err := (&resource.Pkg{Name: "curl"}).Check(ctx); err != nil || drifted {
		t.Fatalf("expected fake apk check clean: drifted=%v err=%v", drifted, err)
	}
}
