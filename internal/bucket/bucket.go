// Package bucket is gofig's filebucket: a content-addressed record of every
// previous version of every file gofig has touched.
package bucket

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"syscall"
	"time"
)

// Entry records one saved version of a file.
type Entry struct {
	Hash    string    `json:"hash"`
	Path    string    `json:"path"`
	Mode    uint32    `json:"mode"`
	UID     int       `json:"uid"`
	GID     int       `json:"gid"`
	Size    int64     `json:"size"`
	SavedAt time.Time `json:"saved_at"`
	RunID   string    `json:"run_id"`
}

// TempFile is the subset of *os.File used by Restore.
type TempFile interface {
	Name() string
	Chmod(fs.FileMode) error
	Write([]byte) (int, error)
	Sync() error
	Close() error
}

// FS abstracts filesystem operations used by Bucket for atomic writes.
type FS interface {
	Stat(string) (os.FileInfo, error)
	MkdirAll(string, fs.FileMode) error
	WriteFile(string, []byte, fs.FileMode) error
	Rename(string, string) error
	CreateTemp(string, string) (TempFile, error)
}

type osFS struct{}

func (osFS) Stat(name string) (os.FileInfo, error)        { return os.Stat(name) }
func (osFS) MkdirAll(path string, perm fs.FileMode) error { return os.MkdirAll(path, perm) }
func (osFS) WriteFile(name string, data []byte, perm fs.FileMode) error {
	return os.WriteFile(name, data, perm) //nolint:gosec // writes content-addressed files inside bucket root
}
func (osFS) Rename(oldpath, newpath string) error { return os.Rename(oldpath, newpath) }
func (osFS) CreateTemp(dir, pattern string) (TempFile, error) {
	return os.CreateTemp(dir, pattern)
}

// Option configures a Bucket.
type Option func(*Bucket)

// WithFS overrides filesystem operations used by Bucket.
func WithFS(fsys FS) Option {
	return func(b *Bucket) {
		if fsys != nil {
			b.fs = fsys
		}
	}
}

// WithMarshal overrides JSON serialization for bucket metadata.
func WithMarshal(fn func(any, string, string) ([]byte, error)) Option {
	return func(b *Bucket) {
		if fn != nil {
			b.marshal = fn
		}
	}
}

// Bucket stores file contents and metadata under Root.
type Bucket struct {
	Root    string
	fs      FS
	marshal func(any, string, string) ([]byte, error)
}

// Open returns a Bucket for root without creating any directories. Read-only
// callers use Open so inspecting history cannot modify the filesystem.
func Open(root string, opts ...Option) (*Bucket, error) {
	if root == "" {
		return nil, errors.New("bucket root is required")
	}
	b := &Bucket{
		Root:    root,
		fs:      osFS{},
		marshal: json.MarshalIndent,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(b)
		}
	}
	return b, nil
}

// New creates root when needed and returns a Bucket.
func New(root string, opts ...Option) (*Bucket, error) {
	b, err := Open(root, opts...)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return nil, err
	}
	return b, nil
}

func (b *Bucket) paths(hash string) (string, string) {
	return filepath.Join(b.Root, "contents", hash[:2], hash[2:]),
		filepath.Join(b.Root, "meta", hash[:2], hash+".json")
}

// Save stores the current contents and metadata of path. A missing file is a
// no-op; there is nothing to preserve. Call this BEFORE modifying the target.
func (b *Bucket) Save(path, runID string) error {
	data, err := os.ReadFile(path) //nolint:gosec // path is a managed file being backed up
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	st, err := b.fs.Stat(path)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(data)
	hash := hex.EncodeToString(sum[:])
	contentPath, metaPath := b.paths(hash)
	for _, dir := range []string{filepath.Dir(contentPath), filepath.Dir(metaPath)} {
		if err := b.fs.MkdirAll(dir, 0700); err != nil {
			return err
		}
	}
	if _, err := b.fs.Stat(contentPath); os.IsNotExist(err) {
		if err := b.fs.WriteFile(contentPath, data, 0600); err != nil {
			return err
		}
	}
	e := Entry{
		Hash: hash, Path: path, Mode: uint32(st.Mode().Perm()),
		Size: int64(len(data)), SavedAt: time.Now().UTC(), RunID: runID,
	}
	if stat, ok := st.Sys().(*syscall.Stat_t); ok {
		e.UID, e.GID = int(stat.Uid), int(stat.Gid)
	}
	meta, err := b.marshal(e, "", "  ")
	if err != nil {
		return err
	}
	return b.fs.WriteFile(metaPath, meta, 0600)
}

// List returns all saved entries, newest first.
func (b *Bucket) List() ([]Entry, error) {
	var out []Entry
	root := filepath.Join(b.Root, "meta")
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || filepath.Ext(p) != ".json" {
			return nil
		}
		raw, err := os.ReadFile(p) //nolint:gosec // walking bucket metadata directory
		if err != nil {
			return err
		}
		var e Entry
		if err := json.Unmarshal(raw, &e); err != nil {
			return fmt.Errorf("decode %s: %w", p, err)
		}
		out = append(out, e)
		return nil
	})
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool { return out[i].SavedAt.After(out[j].SavedAt) })
	return out, nil
}

func (b *Bucket) entry(hash string) (Entry, error) {
	var e Entry
	if len(hash) < 2 {
		return e, fmt.Errorf("invalid hash %q", hash)
	}
	_, metaPath := b.paths(hash)
	raw, err := os.ReadFile(metaPath) //nolint:gosec // content-addressed metadata path inside bucket root
	if err != nil {
		return e, err
	}
	err = json.Unmarshal(raw, &e)
	return e, err
}

// Restore writes a bucket entry back to target using an atomic rename.
func (b *Bucket) Restore(hash, target string) error {
	e, err := b.entry(hash)
	if err != nil {
		return err
	}
	contentPath, _ := b.paths(hash)
	data, err := os.ReadFile(contentPath) //nolint:gosec // content-addressed path inside bucket root
	if err != nil {
		return err
	}
	mode := fs.FileMode(e.Mode)
	if mode == 0 {
		mode = 0644
	}
	if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil { //nolint:gosec // restored target parent directories must be traversable
		return err
	}
	tmp, err := b.fs.CreateTemp(filepath.Dir(target), ".gofig-restore-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(mode.Perm()); err != nil {
		return errors.Join(err, tmp.Close())
	}
	if _, err := tmp.Write(data); err != nil {
		return errors.Join(err, tmp.Close())
	}
	if err := tmp.Sync(); err != nil {
		return errors.Join(err, tmp.Close())
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return b.fs.Rename(name, target)
}

// GC removes metadata older than maxAge beyond the keep-newest count. Shared
// content is kept while any other entry still references it.
func (b *Bucket) GC(maxAge time.Duration, keep int) (int, error) {
	entries, err := b.List()
	if err != nil {
		return 0, err
	}
	refs := map[string]int{}
	for _, e := range entries {
		refs[e.Hash]++
	}
	removed := 0
	for i, e := range entries {
		if i < keep || time.Since(e.SavedAt) < maxAge {
			continue
		}
		contentPath, metaPath := b.paths(e.Hash)
		if err := os.Remove(metaPath); err != nil && !os.IsNotExist(err) {
			return removed, err
		}
		refs[e.Hash]--
		if refs[e.Hash] == 0 {
			if err := os.Remove(contentPath); err != nil && !os.IsNotExist(err) {
				return removed, err
			}
		}
		removed++
	}
	return removed, nil
}
