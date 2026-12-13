package config_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/dowhaus/gofig/internal/config"
)

func writeSecretTestFile(t *testing.T, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestHostSecrets(t *testing.T) {
	root := t.TempDir()
	writeSecretTestFile(t, root, "gofig.yaml", "version: 1\ndefaults:\n  roles: [base]\n")
	writeSecretTestFile(t, root, "roles/base/role.yaml", `vars:
  smtp_secret: secrets/smtp.age
resources:
  - id: smtp
    file:
      path: /etc/smtp.json
      source: "{{.Vars.smtp_secret}}"
      decrypt: age
`)
	writeSecretTestFile(t, root, "roles/kiosk/role.yaml", `vars:
  enabled: true
resources:
  - id: kiosk
    when: var:enabled
    file:
      path: /etc/kiosk.env
      source: secrets/kiosk.age
      decrypt: age
`)
	writeSecretTestFile(t, root, "hosts/a.yaml", "age_pubkey: age1aaa\nroles: [kiosk]\n")
	writeSecretTestFile(t, root, "hosts/b.yaml", `age_pubkey: age1bbb
vars:
  smtp_secret: secrets/hosts/b/smtp.age
roles:
  - kiosk:
      vars:
        enabled: false
resources:
  - id: own
    file:
      path: /etc/own
      source: secrets/hosts/b/own.age
      decrypt: age
`)

	got, err := config.HostSecrets(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d hosts, want 2", len(got))
	}
	if got[0].Name != "a" || got[0].AgePubkey != "age1aaa" || !slices.Equal(got[0].Paths, []string{"secrets/kiosk.age", "secrets/smtp.age"}) {
		t.Fatalf("host a: %+v", got[0])
	}
	if got[1].Name != "b" || got[1].AgePubkey != "age1bbb" || !slices.Equal(got[1].Paths, []string{"secrets/hosts/b/own.age", "secrets/hosts/b/smtp.age"}) {
		t.Fatalf("host b: %+v", got[1])
	}
}

func TestHostSecretsNonSecretResourcesAndErrors(t *testing.T) {
	// Non-file resources, inline files, and non-age templates are ignored.
	root := t.TempDir()
	writeSecretTestFile(t, root, "gofig.yaml", "version: 1\n")
	writeSecretTestFile(t, root, "roles/r/role.yaml", `resources:
  - id: inline
    file:
      path: /etc/motd
      content: hi
  - id: tmpl
    file:
      path: /etc/cfg
      source: cfg.tmpl
`)
	writeSecretTestFile(t, root, "hosts/h.yaml", "roles: [r]\n")
	got, err := config.HostSecrets(root)
	if err != nil || len(got) != 1 || len(got[0].Paths) != 0 {
		t.Fatalf("got=%+v err=%v", got, err)
	}

	// Missing gofig.yaml.
	if _, err := config.HostSecrets(t.TempDir()); err == nil {
		t.Fatal("expected error for missing gofig.yaml")
	}

	// Undefined role.
	r2 := t.TempDir()
	writeSecretTestFile(t, r2, "gofig.yaml", "version: 1\n")
	writeSecretTestFile(t, r2, "hosts/h.yaml", "roles: [missing]\n")
	if _, err := config.HostSecrets(r2); err == nil {
		t.Fatal("expected error for undefined role")
	}

	// Bad when in role, missing template var in role, escaping source in host.
	for _, tc := range []struct {
		role string
		host string
	}{
		{"resources:\n  - id: x\n    when: bad\n    file:\n      path: /a\n      source: s.age\n      decrypt: age\n", "roles: [r]\n"},
		{"resources:\n  - id: x\n    file:\n      path: /a\n      source: \"{{.Vars.nope}}\"\n      decrypt: age\n", "roles: [r]\n"},
		{"resources: []\n", "roles: [r]\nresources:\n  - id: x\n    file:\n      path: /a\n      source: /etc/passwd\n      decrypt: age\n"},
	} {
		d := t.TempDir()
		writeSecretTestFile(t, d, "gofig.yaml", "version: 1\n")
		writeSecretTestFile(t, d, "roles/r/role.yaml", tc.role)
		writeSecretTestFile(t, d, "hosts/h.yaml", tc.host)
		if _, err := config.HostSecrets(d); err == nil {
			t.Fatalf("expected error for %+v", tc)
		}
	}
}
