package secret_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"filippo.io/age"
	"filippo.io/age/armor"
	"github.com/dowhaus/gofig/internal/secret"
)

func encryptFor(t *testing.T, pub string, plain []byte, armored bool) []byte {
	t.Helper()
	r, err := age.ParseHybridRecipient(pub)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	dst := &buf
	var aw interface{ Close() error }
	var out = &buf
	if armored {
		w := armor.NewWriter(out)
		aw = w
		ew, err := age.Encrypt(w, r)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ew.Write(plain); err != nil {
			t.Fatal(err)
		}
		if err := ew.Close(); err != nil {
			t.Fatal(err)
		}
		if err := aw.Close(); err != nil {
			t.Fatal(err)
		}
		return out.Bytes()
	}
	ew, err := age.Encrypt(dst, r)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ew.Write(plain); err != nil {
		t.Fatal(err)
	}
	if err := ew.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestKeyPathAndEnsureKeyIdempotent(t *testing.T) {
	if got := secret.KeyPath("/etc/gofig/config"); got != "/etc/gofig/age.key" {
		t.Fatalf("KeyPath = %q", got)
	}

	keyPath := filepath.Join(t.TempDir(), "sub", "age.key")
	pub1, created1, err := secret.EnsureKey(keyPath)
	if err != nil || !created1 || !strings.HasPrefix(pub1, "age1") {
		t.Fatalf("first EnsureKey: pub=%q created=%v err=%v", pub1, created1, err)
	}
	st, err := os.Stat(keyPath)
	if err != nil || st.Mode().Perm() != 0600 {
		t.Fatalf("mode = %v err = %v", st, err)
	}

	pub2, created2, err := secret.EnsureKey(keyPath)
	if err != nil || created2 || pub2 != pub1 {
		t.Fatalf("second EnsureKey: pub=%q created=%v err=%v", pub2, created2, err)
	}
}

func TestEnsureKeyErrors(t *testing.T) {
	// Stat error (non-NotExist).
	if _, _, err := secret.EnsureKey("/dev/null/age.key"); err == nil {
		t.Fatal("expected stat error")
	}

	// Generator error.
	if _, _, err := secret.EnsureKeyWithGenerator(filepath.Join(t.TempDir(), "age.key"), func() (*age.HybridIdentity, error) {
		return nil, errors.New("rand failed")
	}); err == nil {
		t.Fatal("expected generator error")
	}

	// MkdirAll error (file blocking parent dir).
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := secret.EnsureKey(filepath.Join(blocker, "nested", "age.key")); err == nil {
		t.Fatal("expected mkdir error")
	}

	// WriteFile error (read-only parent dir).
	roDir := filepath.Join(t.TempDir(), "ro")
	if err := os.Mkdir(roDir, 0500); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(roDir, 0700) }()
	if _, _, err := secret.EnsureKey(filepath.Join(roDir, "age.key")); err == nil {
		t.Fatal("expected write error")
	}

	// MkdirAll error (read-only parent prevents creating a missing subdir).
	if _, _, err := secret.EnsureKey(filepath.Join(roDir, "sub", "age.key")); err == nil {
		t.Fatal("expected mkdir error under read-only dir")
	}

	// Existing path is a directory (ReadFile fails).
	if _, _, err := secret.EnsureKey(t.TempDir()); err == nil {
		t.Fatal("expected read error for directory")
	}

	// Existing file has invalid key line.
	badKey := filepath.Join(t.TempDir(), "bad.key")
	if err := os.WriteFile(badKey, []byte("# comment\nnot-an-age-key\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := secret.EnsureKey(badKey); err == nil {
		t.Fatal("expected parse error")
	}

	// Existing file has only comments / blank lines.
	emptyKey := filepath.Join(t.TempDir(), "empty.key")
	if err := os.WriteFile(emptyKey, []byte("# only comments\n\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := secret.EnsureKey(emptyKey); err == nil {
		t.Fatal("expected no-identity error")
	}
}

func TestEnsureKeyReadsLegacyX25519Identity(t *testing.T) {
	id, err := age.GenerateX25519Identity() //nolint:staticcheck // verifies pre-hybrid keys stay readable
	if err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(t.TempDir(), "age.key")
	if err := os.WriteFile(keyPath, []byte("# legacy\n"+id.String()+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	pub, created, err := secret.EnsureKey(keyPath)
	if err != nil || created || pub != id.Recipient().String() {
		t.Fatalf("pub=%q created=%v err=%v", pub, created, err)
	}
}

func TestDecryptBinaryArmoredAndErrors(t *testing.T) {
	keyPath := filepath.Join(t.TempDir(), "age.key")
	pub, _, err := secret.EnsureKey(keyPath)
	if err != nil {
		t.Fatal(err)
	}

	want := []byte("API_KEY=super-secret-{{not-a-template}}\n")
	for _, armored := range []bool{false, true} {
		ct := encryptFor(t, pub, want, armored)
		got, err := secret.Decrypt(ct, keyPath)
		if err != nil {
			t.Fatalf("Decrypt(armored=%v): %v", armored, err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("Decrypt(armored=%v) = %q, want %q", armored, got, want)
		}
	}

	// Missing key file.
	if _, err := secret.Decrypt([]byte("x"), filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("expected missing key error")
	}

	// Unparseable key file.
	badKey := filepath.Join(t.TempDir(), "bad.key")
	if err := os.WriteFile(badKey, []byte("garbage\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := secret.Decrypt([]byte("x"), badKey); err == nil {
		t.Fatal("expected bad key error")
	}

	// Invalid ciphertext header.
	if _, err := secret.Decrypt([]byte("not ciphertext"), keyPath); err == nil {
		t.Fatal("expected decrypt header error")
	}

	// Corrupted payload after valid header hits io.ReadAll error.
	ct := encryptFor(t, pub, want, false)
	ct[len(ct)-1] ^= 0xff
	if _, err := secret.Decrypt(ct, keyPath); err == nil {
		t.Fatal("expected corrupted payload error")
	}
}

func TestEncryptRoundTrip(t *testing.T) {
	k1 := filepath.Join(t.TempDir(), "k1.key")
	k2 := filepath.Join(t.TempDir(), "k2.key")
	pub1, _, err := secret.EnsureKey(k1)
	if err != nil {
		t.Fatal(err)
	}
	pub2, _, err := secret.EnsureKey(k2)
	if err != nil {
		t.Fatal(err)
	}
	want := []byte("TOKEN=abc123\n")
	ct, err := secret.Encrypt(want, []string{pub1, pub2})
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	for _, k := range []string{k1, k2} {
		got, err := secret.Decrypt(ct, k)
		if err != nil {
			t.Fatalf("Decrypt(%s): %v", k, err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
	if _, err := secret.Encrypt(want, nil); err == nil {
		t.Fatal("expected error with empty recipients")
	}
	if _, err := secret.Encrypt(want, []string{"not-a-key"}); err == nil {
		t.Fatal("expected error with invalid recipient")
	}
	big := bytes.Repeat([]byte("a"), 200*1024)
	for n := range 50 {
		if err := secret.EncryptTo(&failWriter{after: n}, big, []string{pub1}); err == nil {
			if n == 0 {
				t.Fatal("expected error for after=0")
			}
			break
		}
	}
}

type failWriter struct{ after int }

func (f *failWriter) Write(p []byte) (int, error) {
	if f.after <= 0 {
		return 0, errors.New("write failed")
	}
	f.after--
	return len(p), nil
}
