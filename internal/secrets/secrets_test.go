package secrets_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/iotest"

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
	t.Setenv("AGE_IDENTITY", "/custom/age.key")
	if got := secrets.DefaultIdentity(); got != "/custom/age.key" {
		t.Fatalf("got %q", got)
	}
}

func TestDefaultIdentityHomeFallback(t *testing.T) {
	t.Setenv("AGE_IDENTITY", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	home := t.TempDir()
	t.Setenv("HOME", home)
	write(t, home, ".config/age/key.txt", "key")
	if got := secrets.DefaultIdentity(); got != filepath.Join(home, ".config/age/key.txt") {
		t.Fatalf("got %q", got)
	}
}

func TestBuildPlanProblemsAndOrphans(t *testing.T) {
	root, _, _, _ := setupRepo(t)
	// Orphan secret, unknown host dir secret, host without key, missing referenced secret.
	write(t, root, "secrets/orphan.age", "ct")
	write(t, root, "secrets/hosts/ghost/x.age", "ct")
	write(t, root, "hosts/nokey.yaml", "age_pubkey: TODO\nroles: [kiosk]\n")
	write(t, root, "secrets/hosts/nokey/x.age", "ct")
	write(t, root, "hosts/a.yaml", "age_pubkey: TODO\nroles: [kiosk]\n")
	write(t, root, "roles/missing/role.yaml", "resources:\n  - id: m\n    file:\n      path: /m\n      source: secrets/missing.age\n      decrypt: age\n")
	write(t, root, "hosts/needmissing.yaml", "age_pubkey: "+func() string {
		p, _, _ := secret.EnsureKey(filepath.Join(t.TempDir(), "k"))
		return p
	}()+"\nroles: [missing]\n")

	p, _, err := secrets.BuildPlan(root)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(p.Orphans, "secrets/orphan.age") {
		t.Fatalf("orphans: %v", p.Orphans)
	}
	if len(p.Problems) < 4 {
		t.Fatalf("expected problems, got: %v", p.Problems)
	}
}

func TestPlanAndSyncErrors(t *testing.T) {
	// Missing admins.txt
	if _, _, err := secrets.BuildPlan(t.TempDir()); err == nil {
		t.Fatal("expected error without admins.txt")
	}
	// Empty admins.txt
	d := t.TempDir()
	write(t, d, "secrets/admins.txt", "# only comments\n")
	if _, _, err := secrets.BuildPlan(d); err == nil {
		t.Fatal("expected error with empty admins.txt")
	}
	// Invalid gofig.yaml
	write(t, d, "secrets/admins.txt", "age1pq1x\n")
	if _, _, err := secrets.BuildPlan(d); err == nil {
		t.Fatal("expected error without gofig.yaml")
	}

	root, adminKey, _, hostBKey := setupRepo(t)
	// Corrupt index.yaml
	write(t, root, "secrets/index.yaml", ":\nbad")
	if _, _, err := secrets.BuildPlan(root); err == nil {
		t.Fatal("expected corrupt index error")
	}
	if _, err := secrets.Sync(root, secrets.SyncOptions{}); err == nil {
		t.Fatal("expected Sync BuildPlan error")
	}
	_ = os.Remove(filepath.Join(root, "secrets/index.yaml"))

	// Sync -u without identity
	t.Setenv("AGE_IDENTITY", "")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if _, err := secrets.Sync(root, secrets.SyncOptions{Update: true}); err == nil {
		t.Fatal("expected missing identity error")
	}

	// Sync -u with wrong identity (hostB cannot decrypt initial admin-only secret)
	if _, err := secrets.Sync(root, secrets.SyncOptions{Identity: hostBKey, Update: true}); err == nil {
		t.Fatal("expected decrypt error")
	}

	// Sync with Force: true after initial sync
	if _, err := secrets.Sync(root, secrets.SyncOptions{Identity: adminKey, Update: true}); err != nil {
		t.Fatalf("initial sync: %v", err)
	}
	// Idempotent second sync (index already equal)
	if _, err := secrets.Sync(root, secrets.SyncOptions{Identity: adminKey, Update: true}); err != nil {
		t.Fatalf("second sync: %v", err)
	}
	// Force re-encrypt
	if _, err := secrets.Sync(root, secrets.SyncOptions{Identity: adminKey, Update: true, Force: true}); err != nil {
		t.Fatalf("force sync: %v", err)
	}
	// Sync when host lacks age_pubkey returns problem error
	write(t, root, "hosts/a.yaml", "age_pubkey: TODO\nroles: [kiosk]\n")
	if _, err := secrets.Sync(root, secrets.SyncOptions{Identity: adminKey, Update: true}); err == nil {
		t.Fatal("expected problem error from Sync")
	}
}

func TestEncryptFromFileAndErrors(t *testing.T) {
	root, _, _, _ := setupRepo(t)
	plain := filepath.Join(t.TempDir(), "plain.env")
	if err := os.WriteFile(plain, []byte("K=V"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Dry-run encrypt from file (unreferenced secret warns)
	if err := secrets.Encrypt(root, plain, "secrets/unreferenced.age", secrets.EncryptOptions{Update: false}); err != nil {
		t.Fatalf("dry-run encrypt: %v", err)
	}
	// Apply encrypt from file
	if err := secrets.Encrypt(root, plain, "secrets/unreferenced.age", secrets.EncryptOptions{Update: true}); err != nil {
		t.Fatalf("apply encrypt: %v", err)
	}
	// Invalid destination
	if err := secrets.Encrypt(root, plain, "other/x.txt", secrets.EncryptOptions{}); err == nil {
		t.Fatal("expected invalid path error")
	}
	// Missing plaintext file
	if err := secrets.Encrypt(root, "/no/such/file", "secrets/x.age", secrets.EncryptOptions{}); err == nil {
		t.Fatal("expected missing plaintext error")
	}
	// BuildPlan failure during Encrypt
	if err := secrets.Encrypt(t.TempDir(), plain, "secrets/x.age", secrets.EncryptOptions{}); err == nil {
		t.Fatal("expected BuildPlan error")
	}
	// Invalid admin key triggers Encrypt failure
	write(t, root, "secrets/admins.txt", "not-an-age-key\n")
	if err := secrets.Encrypt(root, plain, "secrets/x.age", secrets.EncryptOptions{Update: true}); err == nil {
		t.Fatal("expected secret.Encrypt error")
	}
}

func TestIOAndPermissionErrors(t *testing.T) {
	// Stdin read failure in Encrypt.
	root, adminKey, _, _ := setupRepo(t)
	if err := secrets.Encrypt(root, "-", "secrets/x.age", secrets.EncryptOptions{
		Stdin: iotest.ErrReader(errors.New("read failed")),
	}); err == nil {
		t.Fatal("expected stdin read error")
	}

	// DefaultIdentity with empty HOME and XDG_CONFIG_HOME.
	t.Setenv("AGE_IDENTITY", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("HOME", "")
	if got := secrets.DefaultIdentity(); got != "" {
		t.Fatalf("expected empty identity, got %q", got)
	}

	// Missing secrets/ directory is handled cleanly.
	rNoSec := t.TempDir()
	write(t, rNoSec, "gofig.yaml", "version: 1\n")
	write(t, rNoSec, "secrets/admins.txt", "age1pq1x\n")
	// Remove secrets/ after reading admins? No, test unreadable secrets/index.yaml.
	write(t, root, "secrets/index.yaml", "secrets: {}\n")
	idxPath := filepath.Join(root, "secrets/index.yaml")
	if err := os.Chmod(idxPath, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(idxPath, 0o644) })
	if _, _, err := secrets.BuildPlan(root); err == nil {
		t.Fatal("expected index read error")
	}
	_ = os.Chmod(idxPath, 0o644)
	// Empty index.yaml (nil Secrets map) and stale deleted entry in index.yaml.
	write(t, root, "secrets/index.yaml", "")
	if _, _, err := secrets.BuildPlan(root); err != nil {
		t.Fatalf("empty index.yaml: %v", err)
	}
	if _, err := secrets.Sync(root, secrets.SyncOptions{Identity: adminKey, Update: true}); err != nil {
		t.Fatalf("sync before index write failure test: %v", err)
	}
	// Add a deleted entry to index.yaml so todo is empty but writeIndex must update it.
	idxBytes, _ := os.ReadFile(idxPath)
	write(t, root, "secrets/index.yaml", string(idxBytes)+"    secrets/deleted.age:\n        hosts: []\n        fingerprint: deadbeef\n")
	if err := os.Chmod(filepath.Join(root, "secrets"), 0o555); err != nil {
		t.Fatal(err)
	}
	if _, err := secrets.Sync(root, secrets.SyncOptions{Identity: adminKey, Update: true}); err == nil {
		t.Fatal("expected writeIndex error in Sync")
	}
	_ = os.Chmod(filepath.Join(root, "secrets"), 0o755)
	_ = os.Remove(idxPath)

	// Unreadable secret file during Sync.
	smtpPath := filepath.Join(root, "secrets/smtp.age")
	if err := os.Chmod(smtpPath, 0o000); err != nil {
		t.Fatal(err)
	}
	if _, err := secrets.Sync(root, secrets.SyncOptions{Identity: adminKey, Update: true}); err == nil {
		t.Fatal("expected secret read error")
	}
	_ = os.Chmod(smtpPath, 0o644)

	// Invalid recipient in hosts/a.yaml triggers secret.Encrypt error in Sync.
	origA, _ := os.ReadFile(filepath.Join(root, "hosts/a.yaml"))
	write(t, root, "hosts/a.yaml", "age_pubkey: age1invalid\nroles: [kiosk]\n")
	if _, err := secrets.Sync(root, secrets.SyncOptions{Identity: adminKey, Update: true}); err == nil {
		t.Fatal("expected encrypt error in Sync")
	}
	_ = os.WriteFile(filepath.Join(root, "hosts/a.yaml"), origA, 0o644)

	// Unreadable secrets subdir triggers WalkDir error.
	sub := filepath.Join(root, "secrets/sub")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(sub, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(sub, 0o755) })
	if _, _, err := secrets.BuildPlan(root); err == nil {
		t.Fatal("expected WalkDir error")
	}
	_ = os.Chmod(sub, 0o755)
	_ = os.RemoveAll(sub)

	// Read-only secrets/ triggers writeAtomic failure in Sync and Encrypt.
	secDir := filepath.Join(root, "secrets")
	if err := os.Chmod(secDir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(secDir, 0o755) })
	if _, err := secrets.Sync(root, secrets.SyncOptions{Identity: adminKey, Update: true}); err == nil {
		t.Fatal("expected write error in Sync")
	}
	if err := secrets.Encrypt(root, "-", "secrets/new.age", secrets.EncryptOptions{
		Update: true,
		Stdin:  strings.NewReader("x"),
	}); err == nil {
		t.Fatal("expected write error in Encrypt")
	}
	_ = os.Chmod(secDir, 0o755)

	// Missing secrets/ directory in listSecrets (using admins.txt as a symlink? No, BuildPlan needs admins.txt, so test Encrypt writeAtomic MkdirAll error via file-as-dir).
	write(t, root, "secrets/notadir", "x")
	if err := secrets.Encrypt(root, "-", "secrets/notadir/sub.age", secrets.EncryptOptions{
		Update: true,
		Stdin:  strings.NewReader("x"),
	}); err == nil {
		t.Fatal("expected MkdirAll error in writeAtomic")
	}

	// Sync on repo with no .age files (only a missing referenced secret) writes `secrets: {}` index.
	emptyRepo := t.TempDir()
	write(t, emptyRepo, "gofig.yaml", "version: 1\n")
	write(t, emptyRepo, "secrets/admins.txt", "age1pq1x\n")
	write(t, emptyRepo, "roles/r/role.yaml", "resources:\n  - id: m\n    file:\n      path: /m\n      source: secrets/missing.age\n      decrypt: age\n")
	pubEmpty, _, _ := secret.EnsureKey(filepath.Join(t.TempDir(), "k"))
	write(t, emptyRepo, "hosts/h.yaml", "age_pubkey: "+pubEmpty+"\nroles: [r]\n")
	if _, err := secrets.Sync(emptyRepo, secrets.SyncOptions{Update: true}); err == nil {
		t.Fatal("expected missing secret problem")
	}
}
