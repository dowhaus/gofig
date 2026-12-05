package doctor_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dowhaus/gofig/internal/doctor"
)

func TestRunReportsOK(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "gofig.yaml"), []byte("version: 1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	identityPath := filepath.Join(dir, "identity")
	if err := os.WriteFile(identityPath, []byte("id\n"), 0600); err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(dir, "key")
	if err := os.WriteFile(keyPath, []byte("key\n"), 0600); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	doctor.New(dir, identityPath, keyPath,
		doctor.WithStat(func(path string) (os.FileInfo, error) {
			if path == "/usr/sbin/sshd" {
				return nil, os.ErrNotExist
			}
			return os.Stat(path)
		}),
		doctor.WithLookPath(func(string) (string, error) { return "/bin/systemctl", nil }),
	).Run(context.Background(), &out)

	got := out.String()
	for _, want := range []string{"OK   config repo", "OK   host identity", "OK   deploy key", "OK   git", "OK   ssh", "OK   systemctl", "OK   sshd config"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in:\n%s", want, got)
		}
	}
}

func TestRunReportsFailures(t *testing.T) {
	statErr := errors.New("stat failed")
	commandErr := errors.New("sshd failed")
	var out bytes.Buffer
	doctor.New("/missing/config", "/missing/identity", "/missing/key",
		doctor.WithStat(func(string) (os.FileInfo, error) {
			return nil, statErr
		}),
		doctor.WithLookPath(func(string) (string, error) { return "", errors.New("missing systemctl") }),
		doctor.WithCommandRunner(func(context.Context, string, ...string) error { return commandErr }),
	).Run(context.Background(), &out)

	got := out.String()
	for _, want := range []string{"FAIL config repo", "FAIL host identity", "FAIL deploy key", "FAIL git", "FAIL ssh", "FAIL systemctl", "OK   sshd config"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in:\n%s", want, got)
		}
	}
}

func TestRunReportsSSHDFailure(t *testing.T) {
	var out bytes.Buffer
	doctor.New("/etc/gofig/config", "/etc/gofig/identity", "/etc/gofig/key",
		doctor.WithStat(func(string) (os.FileInfo, error) { return os.Stat("/") }),
		doctor.WithLookPath(func(string) (string, error) { return "/bin/systemctl", nil }),
		doctor.WithCommandRunner(func(context.Context, string, ...string) error { return errors.New("bad config") }),
	).Run(context.Background(), &out)

	if !strings.Contains(out.String(), "FAIL sshd config") {
		t.Fatalf("unexpected output:\n%s", out.String())
	}
}

func TestNewIgnoresNilOption(t *testing.T) {
	d := doctor.New("/config", "/identity", "/key", nil)
	if d == nil {
		t.Fatal("New returned nil")
	}
}

func TestNewDefaultCommandRunner(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "gofig.yaml"), []byte("version: 1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	fakeDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(fakeDir, "sshd"), []byte("#!/bin/sh\nexit 0\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", fakeDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	var out bytes.Buffer
	doctor.New(dir, filepath.Join(dir, "identity"), filepath.Join(dir, "key"),
		doctor.WithStat(func(string) (os.FileInfo, error) { return os.Stat(filepath.Join(dir, "gofig.yaml")) }),
	).Run(context.Background(), &out)
	if !strings.Contains(out.String(), "OK   sshd config") {
		t.Fatalf("unexpected output:\n%s", out.String())
	}
}
