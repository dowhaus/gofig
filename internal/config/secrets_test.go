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
