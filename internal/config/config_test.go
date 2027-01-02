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
      template:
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
      template:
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

func TestLoadDirectoryRolesAndHosts(t *testing.T) {
	repo := t.TempDir()
	for _, dir := range []string{"roles/common", "roles/nginx", "roles/ignored", "hosts/subdir", "secrets"} {
		if err := os.MkdirAll(filepath.Join(repo, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(repo, "gofig.yaml"), []byte(`version: 1
defaults:
  vars:
    domain: example.com
  roles:
    - common:
        vars:
          tag: default
`), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "roles/common/role.yaml"), []byte(`vars:
  tag: role-default
  keep: yes
resources:
  - id: common-motd
    template:
      path: /etc/motd
      source: motd.tmpl
      mode: "0644"
`), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "roles/common/motd.tmpl"), []byte("{{.Host}} {{.Vars.domain}} {{.Vars.tag}} {{.Vars.keep}}\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "roles/nginx/role.yaml"), []byte(`vars:
  port: 80
resources:
  - id: nginx-conf
    template:
      path: /etc/nginx.conf
      source: site.tmpl
      mode: "0644"
  - id: nginx-secret
    template:
      path: /etc/nginx.key
      source: secrets/key.tmpl
      mode: "0600"
`), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "roles/nginx/site.tmpl"), []byte("port={{.Vars.port}} up={{.Vars.upstream}}\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "secrets/key.tmpl"), []byte("secret-for-{{.Host}}\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "secrets/host.tmpl"), []byte("host-only-{{.Vars.host_var}}\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "roles/not-a-dir.txt"), []byte("ignore"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "hosts/README.md"), []byte("ignore"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "hosts/mini-server.yaml"), []byte(`id: uuid-mini
vars:
  host_var: ok
roles:
  - common:
      vars:
        tag: host-override
  - nginx:
      vars:
        port: 443
        upstream: 127.0.0.1:4000
resources:
  - id: host-secret
    template:
      path: /etc/host-secret
      source: secrets/host.tmpl
      mode: "0600"
`), 0644); err != nil {
		t.Fatal(err)
	}

	idPath := filepath.Join(t.TempDir(), "identity")
	if err := os.WriteFile(idPath, []byte("uuid-mini\n"), 0600); err != nil {
		t.Fatal(err)
	}
	rs, err := config.Load(repo, idPath)
	if err != nil {
		t.Fatalf("Load directory layout: %v", err)
	}
	if len(rs) != 4 {
		t.Fatalf("got %d resources, want 4", len(rs))
	}
	got0 := string(rs[0].(*resource.File).Body())
	if got0 != "mini-server example.com host-override yes\n" {
		t.Fatalf("motd = %q", got0)
	}
	got1 := string(rs[1].(*resource.File).Body())
	if got1 != "port=443 up=127.0.0.1:4000\n" {
		t.Fatalf("nginx = %q", got1)
	}
	got2 := string(rs[2].(*resource.File).Body())
	if got2 != "secret-for-mini-server\n" {
		t.Fatalf("nginx secret = %q", got2)
	}
	got3 := string(rs[3].(*resource.File).Body())
	if got3 != "host-only-ok\n" {
		t.Fatalf("host secret = %q", got3)
	}
}

func TestLoadDirectoryErrors(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T, repo string)
	}{
		{
			name: "duplicate role",
			setup: func(t *testing.T, repo string) {
				t.Helper()
				_ = os.MkdirAll(filepath.Join(repo, "roles/dup"), 0755)
				_ = os.WriteFile(filepath.Join(repo, "gofig.yaml"), []byte("version: 1\nroles:\n  dup: []\n"), 0644)
				_ = os.WriteFile(filepath.Join(repo, "roles/dup/role.yaml"), []byte("resources: []\n"), 0644)
			},
		},
		{
			name: "bad role yaml",
			setup: func(t *testing.T, repo string) {
				t.Helper()
				_ = os.MkdirAll(filepath.Join(repo, "roles/bad"), 0755)
				_ = os.WriteFile(filepath.Join(repo, "gofig.yaml"), []byte("version: 1\n"), 0644)
				_ = os.WriteFile(filepath.Join(repo, "roles/bad/role.yaml"), []byte("resources: [\n"), 0644)
			},
		},
		{
			name: "duplicate host",
			setup: func(t *testing.T, repo string) {
				t.Helper()
				_ = os.MkdirAll(filepath.Join(repo, "hosts"), 0755)
				_ = os.WriteFile(filepath.Join(repo, "gofig.yaml"), []byte("version: 1\nhosts:\n  web: {}\n"), 0644)
				_ = os.WriteFile(filepath.Join(repo, "hosts/web.yaml"), []byte("roles: []\n"), 0644)
			},
		},
		{
			name: "duplicate host id",
			setup: func(t *testing.T, repo string) {
				t.Helper()
				_ = os.MkdirAll(filepath.Join(repo, "hosts"), 0755)
				_ = os.WriteFile(filepath.Join(repo, "gofig.yaml"), []byte("version: 1\n"), 0644)
				_ = os.WriteFile(filepath.Join(repo, "hosts/a.yaml"), []byte("id: same\n"), 0644)
				_ = os.WriteFile(filepath.Join(repo, "hosts/b.yml"), []byte("id: same\n"), 0644)
			},
		},
		{
			name: "bad host yaml",
			setup: func(t *testing.T, repo string) {
				t.Helper()
				_ = os.MkdirAll(filepath.Join(repo, "hosts"), 0755)
				_ = os.WriteFile(filepath.Join(repo, "gofig.yaml"), []byte("version: 1\n"), 0644)
				_ = os.WriteFile(filepath.Join(repo, "hosts/a.yaml"), []byte("roles: [\n"), 0644)
			},
		},
		{
			name: "empty role name",
			setup: func(t *testing.T, repo string) {
				t.Helper()
				_ = os.WriteFile(filepath.Join(repo, "gofig.yaml"), []byte("version: 1\ndefaults:\n  roles: [\"\"]\n"), 0644)
			},
		},
		{
			name: "multi-key role map",
			setup: func(t *testing.T, repo string) {
				t.Helper()
				_ = os.WriteFile(filepath.Join(repo, "gofig.yaml"), []byte("version: 1\ndefaults:\n  roles:\n    - nginx:\n      vars: {}\n"), 0644)
			},
		},
		{
			name: "invalid role key type",
			setup: func(t *testing.T, repo string) {
				t.Helper()
				_ = os.WriteFile(filepath.Join(repo, "gofig.yaml"), []byte("version: 1\ndefaults:\n  roles:\n    - \"\": {}\n"), 0644)
			},
		},
		{
			name: "invalid role vars body",
			setup: func(t *testing.T, repo string) {
				t.Helper()
				_ = os.WriteFile(filepath.Join(repo, "gofig.yaml"), []byte("version: 1\ndefaults:\n  roles:\n    - nginx: bad\n"), 0644)
			},
		},
		{
			name: "invalid role scalar decode",
			setup: func(t *testing.T, repo string) {
				t.Helper()
				_ = os.WriteFile(filepath.Join(repo, "gofig.yaml"), []byte("version: 1\ndefaults:\n  roles:\n    - !!binary \"!!!\"\n"), 0644)
			},
		},
		{
			name: "roles path is a file",
			setup: func(t *testing.T, repo string) {
				t.Helper()
				_ = os.WriteFile(filepath.Join(repo, "gofig.yaml"), []byte("version: 1\n"), 0644)
				_ = os.WriteFile(filepath.Join(repo, "roles"), []byte("not a dir"), 0644)
			},
		},
		{
			name: "role.yaml is a directory",
			setup: func(t *testing.T, repo string) {
				t.Helper()
				_ = os.WriteFile(filepath.Join(repo, "gofig.yaml"), []byte("version: 1\n"), 0644)
				_ = os.MkdirAll(filepath.Join(repo, "roles/bad/role.yaml"), 0755)
			},
		},
		{
			name: "hosts path is a file",
			setup: func(t *testing.T, repo string) {
				t.Helper()
				_ = os.WriteFile(filepath.Join(repo, "gofig.yaml"), []byte("version: 1\n"), 0644)
				_ = os.WriteFile(filepath.Join(repo, "hosts"), []byte("not a dir"), 0644)
			},
		},
		{
			name: "unreadable host file",
			setup: func(t *testing.T, repo string) {
				t.Helper()
				_ = os.WriteFile(filepath.Join(repo, "gofig.yaml"), []byte("version: 1\n"), 0644)
				_ = os.MkdirAll(filepath.Join(repo, "hosts"), 0755)
				_ = os.Symlink(filepath.Join(repo, "hosts/missing-target.yaml"), filepath.Join(repo, "hosts/broken.yaml"))
			},
		},
		{
			name: "absolute source path",
			setup: func(t *testing.T, repo string) {
				t.Helper()
				_ = os.WriteFile(filepath.Join(repo, "gofig.yaml"), []byte("version: 1\ndefaults:\n  resources:\n    - id: abs\n      file:\n        path: /etc/x\n        source: /etc/passwd\n"), 0644)
			},
		},
		{
			name: "host resource error",
			setup: func(t *testing.T, repo string) {
				t.Helper()
				_ = os.WriteFile(filepath.Join(repo, "gofig.yaml"), []byte("version: 1\ndefaults:\n  resources:\n    - id: bad\n      when: bogus\n      file:\n        path: /etc/x\n        content: hi\n"), 0644)
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := t.TempDir()
			tc.setup(t, repo)
			if _, err := config.Load(repo, filepath.Join(t.TempDir(), "missing")); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}
