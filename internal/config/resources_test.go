package config_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dowhaus/gofig/internal/config"
	"github.com/dowhaus/gofig/internal/resource"
)

func TestLoadAllNativeResourcesAndDeps(t *testing.T) {
	repo := t.TempDir()
	if err := os.MkdirAll(filepath.Join(repo, "files"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Static file contains literal braces that must NOT be template-expanded.
	if err := os.WriteFile(filepath.Join(repo, "files/static.yaml"), []byte("jinja: '{{ states.sensor.x }}'\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "files/app.conf.tmpl"), []byte("host={{.Host}} user={{.Vars.app_user}}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	spec := `version: 1
defaults:
  roles: [full]
  vars:
    app_user: svc
    app_version: "1.2.3"
    admin_email: ops@example.com
roles:
  full:
    - id: app-pkg
      package:
        names: ["curl", "{{.Vars.app_user}}-tool"]
        state: present
    - id: app-user
      before: app-dir
      user:
        name: "{{.Vars.app_user}}"
        home: "/home/{{.Vars.app_user}}"
        shell: /bin/bash
        groups: ["docker", "{{.Vars.app_user}}"]
    - id: app-dir
      after: [app-user]
      dir:
        paths: ["/srv/{{.Vars.app_user}}", "/srv/{{.Vars.app_user}}/data"]
        owner: "{{.Vars.app_user}}"
        mode: "0750"
    - id: app-raw-file
      file:
        path: "/srv/{{.Vars.app_user}}/static.yaml"
        source: files/static.yaml
    - id: app-raw-inline
      file:
        path: "/srv/{{.Vars.app_user}}/inline.txt"
        content: "literal {{ .Vars.not_expanded }}"
    - id: app-tmpl
      after: app-dir
      notify: ["app-svc:reload", "app-docker:recreate"]
      template:
        path: "/srv/{{.Vars.app_user}}/app.conf"
        source: files/app.conf.tmpl
    - id: app-svc
      service:
        name: "{{.Vars.app_user}}"
        validate: "true"
        notify_action: reload
    - id: app-docker
      docker_service:
        file: "/srv/{{.Vars.app_user}}/docker-compose.yaml"
        env_file: "/srv/{{.Vars.app_user}}/.env"
        project: "{{.Vars.app_user}}"
        notify_action: recreate
    - id: app-cron
      cron:
        name: "{{.Vars.app_user}}-sync"
        schedule: "*/5 * * * *"
        mailto: "{{.Vars.admin_email}}"
        lock: "/run/{{.Vars.app_user}}.lock"
        jitter: 60
        command: "/usr/local/bin/{{.Vars.app_user}} --run"
        env:
          APP_HOST: "{{.Host}}"
    - id: app-remote
      remote_file:
        url: "https://example.com/{{.Vars.app_user}}-{{.Vars.app_version}}.tar.gz"
        dest: "/opt/{{.Vars.app_user}}"
        version: "{{.Vars.app_version}}"
        extract: true
        strip_components: 1
`
	if err := os.WriteFile(filepath.Join(repo, "gofig.yaml"), []byte(spec), 0o644); err != nil {
		t.Fatal(err)
	}

	rs, err := config.Load(repo, filepath.Join(t.TempDir(), "missing"), config.WithHostname(func() (string, error) {
		return "box1", nil
	}))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if len(rs) != 10 {
		t.Fatalf("got %d resources, want 10", len(rs))
	}

	pkg := rs[0].(*resource.Pkg)
	if pkg.ID() != "app-pkg" || !slices.Equal(pkg.Names, []string{"curl", "svc-tool"}) {
		t.Fatalf("pkg = %+v", pkg)
	}
	u := rs[1].(*resource.User)
	if u.Name != "svc" || u.Home != "/home/svc" || !slices.Equal(u.BeforeIDs(), []string{"app-dir"}) {
		t.Fatalf("user = %+v", u)
	}
	d := rs[2].(*resource.Dir)
	if !slices.Equal(d.Paths, []string{"/srv/svc", "/srv/svc/data"}) || !slices.Equal(d.AfterIDs(), []string{"app-user"}) {
		t.Fatalf("dir = %+v", d)
	}
	rawFile := rs[3].(*resource.File)
	if string(rawFile.Body()) != "jinja: '{{ states.sensor.x }}'\n" {
		t.Fatalf("raw file should not expand templates: %q", rawFile.Body())
	}
	rawInline := rs[4].(*resource.File)
	if string(rawInline.Body()) != "literal {{ .Vars.not_expanded }}" {
		t.Fatalf("raw inline should not expand templates: %q", rawInline.Body())
	}
	tmpl := rs[5].(*resource.File)
	if string(tmpl.Body()) != "host=box1 user=svc\n" || !slices.Equal(tmpl.NotifyTargets(), []string{"app-svc:reload", "app-docker:recreate"}) {
		t.Fatalf("tmpl body=%q notify=%v", tmpl.Body(), tmpl.NotifyTargets())
	}
	svc := rs[6].(*resource.Service)
	if svc.Name != "svc" || svc.ValidateCmd != "true" || svc.NotifyAction != "reload" {
		t.Fatalf("svc = %+v", svc)
	}
	ds := rs[7].(*resource.Compose)
	if ds.File != "/srv/svc/docker-compose.yaml" || ds.Project != "svc" || ds.NotifyAction != "recreate" {
		t.Fatalf("docker_service = %+v", ds)
	}
	cr := rs[8].(*resource.Cron)
	if cr.Name != "svc-sync" || cr.Env["APP_HOST"] != "box1" || cr.Jitter != 60 {
		t.Fatalf("cron = %+v", cr)
	}
	rf := rs[9].(*resource.RemoteFile)
	if rf.URL != "https://example.com/svc-1.2.3.tar.gz" || !rf.Extract || rf.StripComponents != 1 {
		t.Fatalf("remote_file = %+v", rf)
	}
}

func TestLoadNativeDefaultIDsAndEdgeCases(t *testing.T) {
	repo := t.TempDir()
	spec := `version: 1
defaults:
  roles: [r]
roles:
  r:
    - before: ""
      package:
        name: vim
    - docker_service:
        file: /srv/app/compose.yaml
    - template:
        path: /etc/app.conf
        content: "host={{.Host}}"
`
	if err := os.WriteFile(filepath.Join(repo, "gofig.yaml"), []byte(spec), 0o644); err != nil {
		t.Fatal(err)
	}
	rs, err := config.Load(repo, filepath.Join(t.TempDir(), "missing"), config.WithHostname(func() (string, error) {
		return "h1", nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	if rs[0].ID() != "package:vim" {
		t.Fatalf("pkg ID = %q", rs[0].ID())
	}
	if rs[1].ID() != "docker_service:/srv/app/compose.yaml" {
		t.Fatalf("docker_service ID = %q", rs[1].ID())
	}
	if rs[2].ID() != "template:/etc/app.conf" {
		t.Fatalf("template ID = %q", rs[2].ID())
	}
}

func TestLoadNativeErrors(t *testing.T) {
	cases := []struct {
		name string
		spec string
		want string
	}{
		{
			name: "template with decrypt",
			spec: "version: 1\ndefaults:\n  roles: [r]\nroles:\n  r:\n    - id: t\n      template:\n        path: /etc/x\n        source: s\n        decrypt: age\n",
			want: "only supported on file",
		},
		{
			name: "template with link",
			spec: "version: 1\ndefaults:\n  roles: [r]\nroles:\n  r:\n    - id: t\n      template:\n        path: /etc/x\n        link: /etc/y\n",
			want: "only supported on file",
		},
		{
			name: "template with state absent",
			spec: "version: 1\ndefaults:\n  roles: [r]\nroles:\n  r:\n    - id: t\n      template:\n        path: /etc/x\n        state: absent\n",
			want: "only supported on file",
		},
		{
			name: "cron env template error",
			spec: "version: 1\ndefaults:\n  roles: [r]\nroles:\n  r:\n    - id: c\n      cron:\n        name: job\n        schedule: '* * * * *'\n        command: true\n        env:\n          X: '{{.Vars.missing}}'\n",
			want: "render",
		},
		{
			name: "bad stringlist yaml scalar",
			spec: "version: 1\ndefaults:\n  roles: [r]\nroles:\n  r:\n    - id: p\n      before: !!binary \"!!!\"\n      package:\n        name: vim\n",
			want: "parse gofig.yaml",
		},
		{
			name: "bad stringlist yaml map",
			spec: "version: 1\ndefaults:\n  roles: [r]\nroles:\n  r:\n    - id: p\n      after: {a: b}\n      package:\n        name: vim\n",
			want: "parse gofig.yaml",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := t.TempDir()
			if err := os.WriteFile(filepath.Join(repo, "gofig.yaml"), []byte(tc.spec), 0o644); err != nil {
				t.Fatal(err)
			}
			_, err := config.Load(repo, filepath.Join(t.TempDir(), "missing"))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got err=%v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestPinnedGofigVersion(t *testing.T) {
	// Missing gofig.yaml -> empty.
	if got := config.PinnedGofigVersion(t.TempDir()); got != "" {
		t.Fatalf("missing = %q", got)
	}
	// Invalid yaml -> empty.
	dBad := t.TempDir()
	_ = os.WriteFile(filepath.Join(dBad, "gofig.yaml"), []byte(":::["), 0o644)
	if got := config.PinnedGofigVersion(dBad); got != "" {
		t.Fatalf("bad yaml = %q", got)
	}
	// Top-level gofig_version wins over defaults.vars.gofig_version.
	dTop := t.TempDir()
	_ = os.WriteFile(filepath.Join(dTop, "gofig.yaml"), []byte("version: 1\ngofig_version: v0.25.0\ndefaults:\n  vars:\n    gofig_version: v0.24.0\n"), 0o644)
	if got := config.PinnedGofigVersion(dTop); got != "v0.25.0" {
		t.Fatalf("top-level = %q", got)
	}
	// Falls back to defaults.vars.gofig_version.
	dVar := t.TempDir()
	_ = os.WriteFile(filepath.Join(dVar, "gofig.yaml"), []byte("version: 1\ndefaults:\n  vars:\n    gofig_version: v0.24.1\n"), 0o644)
	if got := config.PinnedGofigVersion(dVar); got != "v0.24.1" {
		t.Fatalf("defaults.vars = %q", got)
	}
	// Neither set -> empty.
	dNone := t.TempDir()
	_ = os.WriteFile(filepath.Join(dNone, "gofig.yaml"), []byte("version: 1\n"), 0o644)
	if got := config.PinnedGofigVersion(dNone); got != "" {
		t.Fatalf("none = %q", got)
	}
}
