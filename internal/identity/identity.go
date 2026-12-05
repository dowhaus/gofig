// Package identity manages the stable host UUID used to select a config profile.
package identity

import (
	"crypto/rand"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// Path returns the identity file path stored beside the config repo directory.
func Path(configDir string) string {
	return filepath.Join(filepath.Dir(configDir), "identity")
}

// Ensure creates a random UUID at path when it does not exist. Existing
// identity files are never overwritten.
func Ensure(path string) error {
	return EnsureWithReader(path, rand.Reader)
}

// EnsureWithReader creates a random UUID at path using r when path does not
// exist. Existing identity files are never overwritten.
func EnsureWithReader(path string, r io.Reader) error {
	if _, err := os.Stat(path); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}
	raw := make([]byte, 16)
	if _, err := io.ReadFull(r, raw); err != nil {
		return err
	}
	raw[6] = (raw[6] & 0x0f) | 0x40
	raw[8] = (raw[8] & 0x3f) | 0x80
	id := fmt.Sprintf("%x-%x-%x-%x-%x", raw[0:4], raw[4:6], raw[6:8], raw[8:10], raw[10:16])
	return os.WriteFile(path, []byte(id+"\n"), 0600)
}
