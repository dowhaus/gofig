package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dowhaus/gofig/internal/config"
	"github.com/dowhaus/gofig/internal/resource"
)

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0644); err != nil {
		t.Fatal(err)
	}
}

func writeIdentity(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "identity")
	writeFile(t, path, body)
	return path
}

func loadSpec(t *testing.T, spec string) ([]resource.Resource, error) {
	t.Helper()
	repo := t.TempDir()
	writeFile(t, filepath.Join(repo, "gofig.yaml"), spec)
	return config.Load(repo, writeIdentity(t, "host-1\n"))
}

func TestTruthy(t *testing.T) {
	cases := []struct {
		in   any
		want bool
	}{
		{nil, false},
		{true, true},
		{false, false},
		{"", false},
		{"false", false},
		{"0", false},
		{"no", false},
		{"yes", true},
		{0, false},
		{2, true},
		{0.0, false},
		{1.5, true},
		{[]string{}, true},
	}
	for _, c := range cases {
		if got := config.Truthy(c.in); got != c.want {
			t.Errorf("Truthy(%v) = %v, want %v", c.in, got, c.want)
		}
	}
}

func TestLoadMissingFile(t *testing.T) {
	if _, err := config.Load(t.TempDir(), writeIdentity(t, "x")); err == nil {
		t.Fatal("expected a missing gofig.yaml error")
	}
}

func TestLoadBadYAML(t *testing.T) {
	if _, err := loadSpec(t, "version: [\n"); err == nil {
		t.Fatal("expected a parse error")
	}
}

func TestLoadUnknownIdentity(t *testing.T) {
	rs, err := loadSpec(t, "version: 1\nidentity: {}\nhosts: {}\n")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(rs) != 0 {
		t.Fatalf("got %d resources, want 0", len(rs))
	}
}

func TestLoadMappedHostMissing(t *testing.T) {
	spec := `version: 1
identity:
  host-1: ghost
hosts:
  media:
    roles: []
`
	_, err := loadSpec(t, spec)
	if err == nil || !strings.Contains(err.Error(), "ghost") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestLoadUndefinedRole(t *testing.T) {
	spec := `version: 1
identity:
  host-1: media
hosts:
  media:
    roles: [missing]
roles: {}
`
	_, err := loadSpec(t, spec)
	if err == nil || !strings.Contains(err.Error(), "not defined") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestLoadInvalidWhen(t *testing.T) {
	spec := `version: 1
identity:
  host-1: media
hosts:
  media:
    roles: [common]
roles:
  common:
    - id: x
      when: "gpu:true"
      exec:
        command: "true"
        onlyif: "true"
`
	_, err := loadSpec(t, spec)
	if err == nil || !strings.Contains(err.Error(), "invalid when") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestLoadResourceCountErrors(t *testing.T) {
	empty := `version: 1
identity:
  host-1: media
hosts:
  media:
    roles: [common]
roles:
  common:
    - id: nothing
`
	if _, err := loadSpec(t, empty); err == nil || !strings.Contains(err.Error(), "exactly one") {
		t.Fatalf("unexpected error: %v", err)
	}

	both := `version: 1
identity:
  host-1: media
hosts:
  media:
    roles: [common]
roles:
  common:
    - id: both
      file:
        path: /tmp/x
        content: x
      exec:
        command: "true"
        onlyif: "true"
`
	if _, err := loadSpec(t, both); err == nil || !strings.Contains(err.Error(), "exactly one") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestLoadSourceErrors(t *testing.T) {
	base := `version: 1
identity:
  host-1: media
hosts:
  media:
    roles: [common]
roles:
  common:
    - id: f
      file:
        path: /tmp/x
        source: %s
`
	for _, source := range []string{"../escape", "missing.tmpl"} {
		if _, err := loadSpec(t, strings.Replace(base, "%s", source, 1)); err == nil {
			t.Fatalf("source %q: expected an error", source)
		}
	}
}

func TestLoadTemplateErrors(t *testing.T) {
	cases := map[string]string{
		"bad":        "{{",
		"missingkey": "{{.Vars.missing}}",
	}
	for name, tmpl := range cases {
		t.Run(name, func(t *testing.T) {
			repo := t.TempDir()
			writeFile(t, filepath.Join(repo, "files/x.tmpl"), tmpl)
			spec := `version: 1
identity:
  host-1: media
hosts:
  media:
    roles: [common]
roles:
  common:
    - id: f
      template:
        path: /tmp/x
        source: files/x.tmpl
`
			writeFile(t, filepath.Join(repo, "gofig.yaml"), spec)
			_, err := config.Load(repo, writeIdentity(t, "host-1\n"))
			if err == nil {
				t.Fatal("expected a template error")
			}
		})
	}
}

func TestLoadServiceAndInlineFile(t *testing.T) {
	spec := `version: 1
identity:
  host-1: media
hosts:
  media:
    roles: [common]
roles:
  common:
    - id: conf
      file:
        path: /tmp/gofig-inline
        content: hello
        mode: "0600"
    - id: sshd
      service:
        name: sshd
`
	rs, err := loadSpec(t, spec)
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) != 2 {
		t.Fatalf("got %d resources", len(rs))
	}
	f, ok := rs[0].(*resource.File)
	if !ok || string(f.Body()) != "hello" {
		t.Fatalf("file = %#v", rs[0])
	}
	s, ok := rs[1].(*resource.Service)
	if !ok || s.Name != "sshd" || s.ID() != "sshd" {
		t.Fatalf("service = %#v", rs[1])
	}
}

func TestLoadWhenNegations(t *testing.T) {
	spec := `version: 1
identity:
  host-1: media
hosts:
  media:
    roles: [common]
    vars:
      gpu: false
roles:
  common:
    - id: include-not-role
      when: "!role:plex"
      file:
        path: /tmp/a
        content: a
    - id: exclude-role
      when: "!role:common"
      file:
        path: /tmp/b
        content: b
    - id: include-not-var
      when: "!var:gpu"
      file:
        path: /tmp/c
        content: c
    - id: exclude-var
      when: "var:gpu"
      file:
        path: /tmp/d
        content: d
    - id: include-no-when
      file:
        path: /tmp/e
        content: e
`
	rs, err := loadSpec(t, spec)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, r := range rs {
		ids = append(ids, r.ID())
	}
	want := []string{"include-not-role", "include-not-var", "include-no-when"}
	if strings.Join(ids, ",") != strings.Join(want, ",") {
		t.Fatalf("ids = %v, want %v", ids, want)
	}
}

func TestLoadHostnameFallback(t *testing.T) {
	hostname, err := os.Hostname()
	if err != nil {
		t.Skip(err)
	}
	repo := t.TempDir()
	spec := `version: 1
identity:
  ` + hostname + `: media
hosts:
  media:
    roles: []
`
	writeFile(t, filepath.Join(repo, "gofig.yaml"), spec)
	rs, err := config.Load(repo, filepath.Join(t.TempDir(), "absent-identity"))
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) != 0 {
		t.Fatalf("got %d resources", len(rs))
	}
}

func TestLoadIdentityReadError(t *testing.T) {
	repo := t.TempDir()
	writeFile(t, filepath.Join(repo, "gofig.yaml"), "version: 1\n")
	if _, err := config.Load(repo, repo); err == nil {
		t.Fatal("expected an identity read error")
	}
}

func TestLoadHostMatchesIdentityDirectly(t *testing.T) {
	spec := `version: 1
identity: {}
hosts:
  host-1:
    roles: []
`
	rs, err := loadSpec(t, spec)
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) != 0 {
		t.Fatalf("got %d resources", len(rs))
	}
}

func TestLoadNewResourceProviders(t *testing.T) {
	spec := `version: 1
hosts:
  host-1:
    roles: [base]
roles:
  base:
    - id: base-pkgs
      pkg:
        names: [cron, curl]
    - id: calsyncer-bin
      github_release:
        repo: dowhaus/calsyncer
        version: v0.2.3
        asset: calsyncer_{version}_linux_{arch}
        dest: /usr/local/bin/calsyncer
    - id: mealie-up
      compose:
        file: /srv/mealie/docker-compose.yaml
`
	rs, err := loadSpec(t, spec)
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) != 3 || rs[0].ID() != "base-pkgs" || rs[1].ID() != "calsyncer-bin" || rs[2].ID() != "mealie-up" {
		t.Fatalf("unexpected resources: %+v", rs)
	}
}

func TestLoadRendersResourceFieldTemplates(t *testing.T) {
	spec := `version: 1
defaults:
  vars:
    gofig_version: v0.11.1
    domain: dowhaus.com
    update_flag: true
    pkg_extra: curl
hosts:
  host-1:
    roles: [app]
roles:
  app:
    - id: app-pkg
      pkg:
        names: ["cron", "{{.Vars.pkg_extra}}"]
    - id: app-svc
      service:
        name: "app-{{.Host}}"
    - id: app-rel
      github_release:
        repo: dowhaus/gofig
        version: "{{.Vars.gofig_version}}"
        asset: gofig_linux_{arch}.tar.gz
        dest: "/usr/local/bin/{{.Host}}-gofig"
    - id: app-file
      template:
        path: "/etc/hooks/{{.Vars.domain}}.sh"
        mode: "0755"
        content: "host={{.Host}}{{if .Vars.update_flag}} -u{{end}}"
        reload: "/etc/hooks/{{.Vars.domain}}.sh{{if .Vars.update_flag}} -u{{end}}"
    - id: app-exec
      exec:
        command: "echo {{.Vars.domain}}"
        creates: "/var/lib/{{.Host}}/done"
    - id: app-compose
      compose:
        file: "/srv/{{.Host}}/compose.yaml"
        env_file: "/srv/{{.Host}}/.env"
    - id: app-ha
      homeassistant:
        config: "/config/{{.Host}}/hasync.yaml"
        env_file: "/config/{{.Host}}/hass.env"
        env_files:
          - "/config/{{.Host}}/extra.env"
    - id: app-syno
      synowebapi:
        api: "SYNO.LogCenter.Client"
        version: 1
        preserve_keys: [app_filter]
        params:
          enable: true
          protocol: tcp
          server: "syslog.{{.Vars.domain}}"
          app_filter:
            Disk: true
`

	rs, err := loadSpec(t, spec)
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) != 8 {
		t.Fatalf("got %d resources, want 8", len(rs))
	}

	pkg := rs[0].(*resource.Pkg)
	if len(pkg.Names) != 2 || pkg.Names[1] != "curl" {
		t.Fatalf("pkg.Names = %v", pkg.Names)
	}
	svc := rs[1].(*resource.Service)
	if svc.Name != "app-host-1" {
		t.Fatalf("svc.Name = %q", svc.Name)
	}
	rel := rs[2].(*resource.GitHubRelease)
	if rel.Version != "v0.11.1" || rel.Dest != "/usr/local/bin/host-1-gofig" {
		t.Fatalf("rel = %+v", rel)
	}
	f := rs[3].(*resource.File)
	if f.Path != "/etc/hooks/dowhaus.com.sh" || f.Content != "host=host-1 -u" || f.Reload != "/etc/hooks/dowhaus.com.sh -u" {
		t.Fatalf("file = %+v", f)
	}
	ex := rs[4].(*resource.Exec)
	if ex.Command != "echo dowhaus.com" || ex.Creates != "/var/lib/host-1/done" {
		t.Fatalf("exec = %+v", ex)
	}
	comp := rs[5].(*resource.Compose)
	if comp.File != "/srv/host-1/compose.yaml" || comp.EnvFile != "/srv/host-1/.env" {
		t.Fatalf("compose = %+v", comp)
	}
	haRes := rs[6].(*resource.HomeAssistant)
	if haRes.Config != "/config/host-1/hasync.yaml" || haRes.EnvFile != "/config/host-1/hass.env" || len(haRes.EnvFiles) != 1 || haRes.EnvFiles[0] != "/config/host-1/extra.env" {
		t.Fatalf("homeassistant = %+v", haRes)
	}
	synoRes := rs[7].(*resource.SynoWebAPI)
	if synoRes.API != "SYNO.LogCenter.Client" || synoRes.Params["server"] != "syslog.dowhaus.com" || synoRes.Params["protocol"] != "tcp" {
		t.Fatalf("synowebapi = %+v", synoRes)
	}
}

func TestLoadSynoWebAPITemplateError(t *testing.T) {
	spec := `version: 1
hosts:
  host-1:
    roles: [syno]
roles:
  syno:
    - id: bad-syno
      synowebapi:
        api: SYNO.Test
        params:
          server: "{{.Vars.missing}}"
`
	if _, err := loadSpec(t, spec); err == nil {
		t.Fatal("expected error for missing template var in synowebapi params")
	}
}

func TestLoadResourceFieldTemplateMissingVar(t *testing.T) {
	spec := `version: 1
hosts:
  host-1:
    roles: [app]
roles:
  app:
    - id: rel
      github_release:
        repo: dowhaus/gofig
        version: "{{.Vars.missing}}"
        asset: gofig_linux_{arch}.tar.gz
        dest: /usr/local/bin/gofig
`

	if _, err := loadSpec(t, spec); err == nil {
		t.Fatal("expected error for missing template var")
	}
}
