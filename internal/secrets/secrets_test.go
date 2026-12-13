package secrets_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dowhaus/gofig/internal/secret"
	"github.com/dowhaus/gofig/internal/secrets"
)

func write(t *testing.T, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func setupRepo(t *testing.T) (root, adminKey, hostAKey, hostBKey string) {
	t.Helper()
	root = t.TempDir()
	keysDir := t.TempDir()
	adminKey = filepath.Join(keysDir, "admin.key")
	hostAKey = filepath.Join(keysDir, "a.key")
	hostBKey = filepath.Join(keysDir, "b.key")
	adminPub, _, err := secret.EnsureKey(adminKey)
	if err != nil {
		t.Fatal(err)
	}
	aPub, _, err := secret.EnsureKey(hostAKey)
	if err != nil {
		t.Fatal(err)
	}
	bPub, _, err := secret.EnsureKey(hostBKey)
	if err != nil {
		t.Fatal(err)
	}

	write(t, root, "gofig.yaml", "version: 1\ndefaults:\n  roles: [base]\n")
	write(t, root, "secrets/admins.txt", "# admin\n"+adminPub+"\n")
	write(t, root, "roles/base/role.yaml", `vars:
  smtp_secret: secrets/smtp.age
resources:
  - id: smtp
    file:
      path: /etc/smtp.json
      source: "{{.Vars.smtp_secret}}"
      decrypt: age
`)
	write(t, root, "roles/kiosk/role.yaml", `resources:
  - id: kiosk
    file:
      path: /etc/kiosk.env
      source: secrets/kiosk.age
      decrypt: age
`)
	write(t, root, "hosts/a.yaml", "age_pubkey: "+aPub+"\nroles: [kiosk]\n")
	write(t, root, "hosts/b.yaml", "age_pubkey: "+bPub+"\n")

	ctSMTP, err := secret.Encrypt([]byte("SMTP=1"), []string{adminPub})
	if err != nil {
		t.Fatal(err)
	}
	ctKiosk, err := secret.Encrypt([]byte("KIOSK=1"), []string{adminPub})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "secrets/smtp.age"), ctSMTP, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "secrets/kiosk.age"), ctKiosk, 0o644); err != nil {
		t.Fatal(err)
	}
	return root, adminKey, hostAKey, hostBKey
}

func TestSyncAndLeastPrivilege(t *testing.T) {
	root, adminKey, hostAKey, hostBKey := setupRepo(t)

	// Dry-run does not modify files.
	p, err := secrets.Sync(root, secrets.SyncOptions{Identity: adminKey, Update: false})
	if err != nil {
		t.Fatalf("dry-run sync: %v", err)
	}
	if len(p.Stale) != 2 {
		t.Fatalf("want 2 stale, got %d", len(p.Stale))
	}

	// Apply sync.
	if _, err := secrets.Sync(root, secrets.SyncOptions{Identity: adminKey, Update: true}); err != nil {
		t.Fatalf("sync: %v", err)
	}

	// hostA can decrypt both smtp.age and kiosk.age; hostB can decrypt smtp.age only.
	smtpCT, _ := os.ReadFile(filepath.Join(root, "secrets/smtp.age"))
	kioskCT, _ := os.ReadFile(filepath.Join(root, "secrets/kiosk.age"))
	if _, err := secret.Decrypt(smtpCT, hostAKey); err != nil {
		t.Fatalf("hostA should decrypt smtp: %v", err)
	}
	if _, err := secret.Decrypt(smtpCT, hostBKey); err != nil {
		t.Fatalf("hostB should decrypt smtp: %v", err)
	}
	if _, err := secret.Decrypt(kioskCT, hostAKey); err != nil {
		t.Fatalf("hostA should decrypt kiosk: %v", err)
	}
	if _, err := secret.Decrypt(kioskCT, hostBKey); err == nil {
		t.Fatal("hostB must NOT be able to decrypt kiosk.age")
	}

	// Fresh plan has 0 stale.
	p2, _, err := secrets.BuildPlan(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(p2.Stale) != 0 {
		t.Fatalf("want 0 stale after sync, got %d", len(p2.Stale))
	}
}

func TestEncryptPerHostOverride(t *testing.T) {
	root, _, hostAKey, hostBKey := setupRepo(t)
	if err := secrets.Encrypt(root, "-", "secrets/hosts/b/own.age", secrets.EncryptOptions{
		Update: true,
		Stdin:  strings.NewReader("HOSTB_ONLY=1"),
	}); err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	ct, _ := os.ReadFile(filepath.Join(root, "secrets/hosts/b/own.age"))
	if _, err := secret.Decrypt(ct, hostBKey); err != nil {
		t.Fatalf("hostB should decrypt own.age: %v", err)
	}
	if _, err := secret.Decrypt(ct, hostAKey); err == nil {
		t.Fatal("hostA must NOT decrypt hostB own.age")
	}
}

func TestDefaultIdentity(t *testing.T) {
	t.Setenv("AGE_IDENTITY", "")
	cfg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfg)
	if got := secrets.DefaultIdentity(); got != "" {
		t.Fatalf("want empty, got %q", got)
	}
	write(t, cfg, "age/keys.txt", "key")
	if got := secrets.DefaultIdentity(); got != filepath.Join(cfg, "age/keys.txt") {
		t.Fatalf("got %q", got)
	}
}
