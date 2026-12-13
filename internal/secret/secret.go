// Package secret manages the host age keypair and decrypts age-encrypted files.
package secret

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"filippo.io/age"
	"filippo.io/age/armor"
)

// KeyPath returns the age identity file path stored beside the config repo directory.
func KeyPath(configDir string) string {
	return filepath.Join(filepath.Dir(configDir), "age.key")
}

// EnsureKey creates a hybrid age identity at path when it does not exist,
// or returns the public key of the existing identity without modifying it.
func EnsureKey(path string) (pub string, created bool, err error) {
	return EnsureKeyWithGenerator(path, age.GenerateHybridIdentity)
}

// EnsureKeyWithGenerator is EnsureKey with an injectable key generator for tests.
func EnsureKeyWithGenerator(path string, gen func() (*age.HybridIdentity, error)) (pub string, created bool, err error) {
	if _, err := os.Stat(path); err == nil {
		pub, err := readPublicKey(path)
		if err != nil {
			return "", false, err
		}
		return pub, false, nil
	} else if !os.IsNotExist(err) {
		return "", false, err
	}
	id, err := gen()
	if err != nil {
		return "", false, fmt.Errorf("generate age key: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return "", false, err
	}
	pub = id.Recipient().String()
	content := fmt.Sprintf("# created by gofig\n# public key: %s\n%s\n", pub, id.String())
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		return "", false, err
	}
	return pub, true, nil
}

// Encrypt encrypts plaintext to the given post-quantum age recipient public keys.
func Encrypt(plaintext []byte, recipients []string) ([]byte, error) {
	var out bytes.Buffer
	if err := EncryptTo(&out, plaintext, recipients); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// EncryptTo writes age ciphertext for plaintext encrypted to the given
// post-quantum age recipient public keys.
func EncryptTo(dst io.Writer, plaintext []byte, recipients []string) error {
	if len(recipients) == 0 {
		return errors.New("no age recipients provided")
	}
	rcpts, err := age.ParsePostQuantumRecipients(strings.NewReader(strings.Join(recipients, "\n")))
	if err != nil {
		return fmt.Errorf("parse age recipients: %w", err)
	}
	w, err := age.Encrypt(dst, rcpts...)
	if err != nil {
		return fmt.Errorf("encrypt age payload: %w", err)
	}
	if _, err := w.Write(plaintext); err != nil {
		return fmt.Errorf("write age payload: %w", err)
	}
	return w.Close()
}

// Decrypt decrypts binary or ASCII-armored age ciphertext using the identities in keyPath.
func Decrypt(ciphertext []byte, keyPath string) ([]byte, error) {
	rawKey, err := os.ReadFile(keyPath) //nolint:gosec // keyPath is the configured host age identity path
	if err != nil {
		return nil, fmt.Errorf("read age key %s: %w", keyPath, err)
	}
	ids, err := age.ParseIdentities(bytes.NewReader(rawKey))
	if err != nil {
		return nil, fmt.Errorf("parse age key %s: %w", keyPath, err)
	}
	var src io.Reader = bytes.NewReader(ciphertext)
	if bytes.HasPrefix(bytes.TrimSpace(ciphertext), []byte(armor.Header)) {
		src = armor.NewReader(bytes.NewReader(ciphertext))
	}
	r, err := age.Decrypt(src, ids...)
	if err != nil {
		return nil, fmt.Errorf("decrypt age payload: %w", err)
	}
	plain, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("read decrypted payload: %w", err)
	}
	return plain, nil
}

func readPublicKey(path string) (string, error) {
	raw, err := os.ReadFile(path) //nolint:gosec // path is the configured host age identity path
	if err != nil {
		return "", err
	}
	for line := range strings.SplitSeq(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if id, err := age.ParseHybridIdentity(line); err == nil {
			return id.Recipient().String(), nil
		}
		id, err := age.ParseX25519Identity(line)
		if err != nil {
			return "", fmt.Errorf("parse age key %s: %w", path, err)
		}
		return id.Recipient().String(), nil
	}
	return "", fmt.Errorf("no age identity found in %s", path)
}
