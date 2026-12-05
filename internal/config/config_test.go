package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/dowhaus/gofig/internal/config"
	"github.com/dowhaus/gofig/internal/resource"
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
