package config_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"filippo.io/age"
	"github.com/dowhaus/gofig/internal/config"
	"github.com/dowhaus/gofig/internal/resource"
	"github.com/dowhaus/gofig/internal/secret"
)

func TestLoadResolvesIdentityWhenAndTemplate(t *testing.T) {
	repo := t.TempDir()
	spec := `version: 1
identity:
  uuid-1: media
hosts:
  media:
    roles: [common, plex]
    vars:
      fqdn: media.example.com
      gpu: true
  backup:
    roles: [common]
    vars:
      fqdn: backup.example.com
roles:
  common:
    - id: hosts-file
      file:
        path: /etc/hosts.gofig
        source: files/hosts.tmpl
        mode: "0644"
  plex:
    - id: plex-setup
      when: var:gpu
      exec:
        command: "true"
        creates: /tmp/gofig-never-exists
    - id: skip-me
      when: "!var:gpu"
      exec:
        command: "false"
        onlyif: "true"
`
	if err := os.WriteFile(filepath.Join(repo, "gofig.yaml"), []byte(spec), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "files"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "files/hosts.tmpl"),
		[]byte("fqdn={{.Vars.fqdn}}\n"), 0644); err != nil {
		t.Fatal(err)
	}
	idPath := filepath.Join(t.TempDir(), "identity")
	if err := os.WriteFile(idPath, []byte("uuid-1\n"), 0600); err != nil {
		t.Fatal(err)
	}

	rs, err := config.Load(repo, idPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) != 2 {
		t.Fatalf("got %d resources, want 2: %v", len(rs), rs)
	}
	f, ok := rs[0].(*resource.File)
	if !ok {
		t.Fatalf("first resource is %T", rs[0])
	}
	if string(f.Body()) != "fqdn=media.example.com\n" {
		t.Fatalf("rendered %q", f.Body())
	}
	if rs[1].ID() != "plex-setup" {
		t.Fatalf("second resource is %q", rs[1].ID())
	}
}

func TestLoadRejectsUnsupportedVersion(t *testing.T) {
	repo := t.TempDir()
	if err := os.WriteFile(filepath.Join(repo, "gofig.yaml"), []byte("version: 2\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := config.Load(repo, filepath.Join(repo, "identity")); err == nil {
		t.Fatal("expected an error")
	}
}

func TestLoadDefaultsForUnmappedAndMappedHosts(t *testing.T) {
	repo := t.TempDir()
	spec := `version: 1
defaults:
  roles: [common]
  vars:
    env: prod
    tier: base
identity:
  uuid-mapped: media
hosts:
  media:
    roles: [common, extra]
    vars:
      tier: media
      gpu: true
roles:
  common:
    - id: info
      file:
        path: /etc/info
        source: files/info.tmpl
        mode: "0644"
  extra:
    - id: extra-exec
      when: var:gpu
      exec:
        command: "true"
        creates: /tmp/gofig-never-exists
`
	if err := os.WriteFile(filepath.Join(repo, "gofig.yaml"), []byte(spec), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "files"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "files/info.tmpl"),
		[]byte("host={{.Host}} env={{.Vars.env}} tier={{.Vars.tier}}\n"), 0644); err != nil {
		t.Fatal(err)
	}

	// Unmapped host with identity file gets defaults and uses hostname for Facts.Host.
	unmappedID := filepath.Join(t.TempDir(), "identity")
	if err := os.WriteFile(unmappedID, []byte("uuid-unmapped\n"), 0600); err != nil {
		t.Fatal(err)
	}
	rs, err := config.Load(repo, unmappedID, config.WithHostname(func() (string, error) {
		return "mini-server", nil
	}))
	if err != nil {
		t.Fatalf("unmapped load: %v", err)
	}
	if len(rs) != 1 {
		t.Fatalf("got %d resources for unmapped host, want 1", len(rs))
	}
	f, ok := rs[0].(*resource.File)
	if !ok || string(f.Body()) != "host=mini-server env=prod tier=base\n" {
		t.Fatalf("unmapped rendered %q", f.Body())
	}

	// Unmapped host falls back to identity UUID if hostname fails.
	rs, err = config.Load(repo, unmappedID, config.WithHostname(func() (string, error) {
		return "", errors.New("no hostname")
	}))
	if err != nil {
		t.Fatalf("unmapped fallback load: %v", err)
	}
	if f, ok := rs[0].(*resource.File); !ok || string(f.Body()) != "host=uuid-unmapped env=prod tier=base\n" {
		t.Fatalf("fallback rendered %q", f.Body())
	}

	// Mapped host inherits defaults, deduplicates roles, and overrides vars.
	mappedID := filepath.Join(t.TempDir(), "identity")
	if err := os.WriteFile(mappedID, []byte("uuid-mapped\n"), 0600); err != nil {
		t.Fatal(err)
	}
	rs, err = config.Load(repo, mappedID)
	if err != nil {
		t.Fatalf("mapped load: %v", err)
	}
	if len(rs) != 2 {
		t.Fatalf("got %d resources for mapped host, want 2 (common should not duplicate)", len(rs))
	}
	if f, ok := rs[0].(*resource.File); !ok || string(f.Body()) != "host=media env=prod tier=media\n" {
		t.Fatalf("mapped rendered %q", f.Body())
	}
	if rs[1].ID() != "extra-exec" {
		t.Fatalf("second resource is %q, want extra-exec", rs[1].ID())
	}
}

func TestLoadDecryptsAgeSecretFile(t *testing.T) {
	base := t.TempDir()
	repo := filepath.Join(base, "config")
	if err := os.MkdirAll(filepath.Join(repo, "secrets"), 0755); err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(base, "custom-age.key")
	pub, _, err := secret.EnsureKey(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	recip, err := age.ParseHybridRecipient(pub)
	if err != nil {
		t.Fatal(err)
	}
	var ct bytes.Buffer
	w, err := age.Encrypt(&ct, recip)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("SECRET={{keep-literal}}\n")); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "secrets/app.env.age"), ct.Bytes(), 0644); err != nil {
		t.Fatal(err)
	}
	spec := `version: 1
defaults:
  roles: [secrets]
roles:
  secrets:
    - id: app-env
      file:
        path: /etc/app/secret.env
        source: secrets/app.env.age
        decrypt: age
        mode: "0600"
`
	if err := os.WriteFile(filepath.Join(repo, "gofig.yaml"), []byte(spec), 0644); err != nil {
		t.Fatal(err)
	}

	rs, err := config.Load(repo, filepath.Join(base, "missing-id"), config.WithAgeKeyPath(keyPath))
	if err != nil {
		t.Fatalf("Load age secret: %v", err)
	}
	if len(rs) != 1 {
		t.Fatalf("got %d resources, want 1", len(rs))
	}
	f, ok := rs[0].(*resource.File)
	if !ok {
		t.Fatalf("resource is %T", rs[0])
	}
	if !f.Sensitive || string(f.Body()) != "SECRET={{keep-literal}}\n" {
		t.Fatalf("sensitive=%v body=%q", f.Sensitive, f.Body())
	}

	// Missing age key returns a decrypt error.
	if _, err := config.Load(repo, filepath.Join(base, "missing-id"), config.WithAgeKeyPath(filepath.Join(base, "nope.key"))); err == nil {
		t.Fatal("expected decrypt error when age key is missing")
	}
}
