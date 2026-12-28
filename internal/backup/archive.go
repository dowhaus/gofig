package backup

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// TempFile is the subset of *os.File used for atomic archive writes.
type TempFile interface {
	io.WriteCloser
	Name() string
	Sync() error
}

// FileSystem abstracts low-level file operations so archive writes can be
// tested deterministically without relying on host permission quirks.
type FileSystem interface {
	OpenFile(name string, flag int, perm fs.FileMode) (*os.File, error)
	CreateTemp(dir, pattern string) (TempFile, error)
	Rename(oldpath, newpath string) error
	RemoveAll(path string) error
	Readlink(name string) (string, error)
	Lstat(name string) (fs.FileInfo, error)
}

type osFS struct{}

func (osFS) OpenFile(name string, flag int, perm fs.FileMode) (*os.File, error) {
	return os.OpenFile(name, flag, perm) //nolint:gosec // paths are derived from configured backup targets and staging dirs
}

func (osFS) CreateTemp(dir, pattern string) (TempFile, error) {
	return os.CreateTemp(dir, pattern)
}

func (osFS) Rename(oldpath, newpath string) error {
	return os.Rename(oldpath, newpath)
}

func (osFS) RemoveAll(path string) error {
	return os.RemoveAll(path)
}

func (osFS) Readlink(name string) (string, error) {
	return os.Readlink(name)
}

func (osFS) Lstat(name string) (fs.FileInfo, error) {
	return os.Lstat(name)
}

type archiveEntry struct {
	archivePath string
	diskPath    string
}

func (r *Runner) buildTarGz(destFile, dir string, snapshots []archiveEntry, files, paths, excludes []string) (int64, error) {
	f, err := r.fs.OpenFile(destFile, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return 0, err
	}
	gw := gzip.NewWriter(f)
	tw := tar.NewWriter(gw)

	writeErr := r.writeArchiveContents(tw, dir, snapshots, files, paths, excludes)
	twErr := tw.Close()
	gwErr := gw.Close()
	info, statErr := f.Stat()
	closeErr := f.Close()
	if err := errors.Join(writeErr, twErr, gwErr, statErr, closeErr); err != nil {
		return 0, err
	}
	return info.Size(), nil
}

func (r *Runner) writeArchiveContents(tw *tar.Writer, dir string, snapshots []archiveEntry, files, paths, excludes []string) error {
	autoExcludes := make([]string, 0, len(snapshots)*3)
	for _, snap := range snapshots {
		if err := r.addFileToTar(tw, snap.diskPath, snap.archivePath); err != nil {
			return err
		}
		autoExcludes = append(autoExcludes,
			snap.archivePath,
			snap.archivePath+"-wal",
			snap.archivePath+"-shm",
		)
	}

	if dir != "" {
		allExcludes := append(slices.Clone(excludes), autoExcludes...)
		if err := r.addDirToTar(tw, dir, "", allExcludes); err != nil {
			return err
		}
	}

	for _, file := range files {
		if err := r.addFileToTar(tw, file, filepath.Base(file)); err != nil {
			return err
		}
	}

	for _, p := range paths {
		clean := filepath.Clean(p)
		arcRoot := strings.TrimPrefix(filepath.ToSlash(clean), "/")
		info, err := r.fs.Lstat(clean)
		if err != nil {
			return err
		}
		if info.IsDir() {
			if err := r.addDirToTar(tw, clean, arcRoot, excludes); err != nil {
				return err
			}
			continue
		}
		if err := r.addPathToTar(tw, clean, arcRoot, info); err != nil {
			return err
		}
	}
	return nil
}

func (r *Runner) addDirToTar(tw *tar.Writer, rootDir, archivePrefix string, excludes []string) error {
	prefix := filepath.Clean(rootDir) + string(filepath.Separator)
	return filepath.WalkDir(rootDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == rootDir {
			return nil
		}
		relSlash := filepath.ToSlash(strings.TrimPrefix(path, prefix))
		if isExcluded(relSlash, excludes) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		arcPath := relSlash
		if archivePrefix != "" {
			arcPath = archivePrefix + "/" + relSlash
		}
		info, err := r.fs.Lstat(path)
		if err != nil {
			return err
		}
		return r.addPathToTar(tw, path, arcPath, info)
	})
}

func (r *Runner) addFileToTar(tw *tar.Writer, diskPath, archivePath string) error {
	info, err := os.Lstat(diskPath)
	if err != nil {
		return err
	}
	return r.addPathToTar(tw, diskPath, archivePath, info)
}

func (r *Runner) addPathToTar(tw *tar.Writer, diskPath, archivePath string, info fs.FileInfo) error {
	mode := info.Mode()
	hdr := &tar.Header{
		Name:    filepath.ToSlash(archivePath),
		Mode:    int64(mode.Perm()),
		ModTime: info.ModTime(),
	}
	switch {
	case mode.IsDir():
		hdr.Typeflag = tar.TypeDir
		if !strings.HasSuffix(hdr.Name, "/") {
			hdr.Name += "/"
		}
	case mode.IsRegular():
		hdr.Typeflag = tar.TypeReg
		hdr.Size = info.Size()
	case mode&fs.ModeSymlink != 0:
		target, err := r.fs.Readlink(diskPath)
		if err != nil {
			return err
		}
		hdr.Typeflag = tar.TypeSymlink
		hdr.Linkname = target
	default:
		slog.Debug("skipping special file in backup archive", "path", diskPath, "mode", mode.String())
		return nil
	}

	if hdr.Typeflag != tar.TypeReg {
		return tw.WriteHeader(hdr)
	}
	f, err := r.fs.OpenFile(diskPath, os.O_RDONLY, 0)
	if err != nil {
		return err
	}
	if err := tw.WriteHeader(hdr); err != nil {
		return errors.Join(err, f.Close())
	}
	_, copyErr := io.Copy(tw, io.LimitReader(f, hdr.Size))
	return errors.Join(copyErr, f.Close())
}

func isExcluded(relPath string, patterns []string) bool {
	base := filepath.Base(relPath)
	for _, pat := range patterns {
		pat = strings.TrimSuffix(filepath.ToSlash(pat), "/")
		if pat == "" {
			continue
		}
		if pat == relPath || strings.HasPrefix(relPath, pat+"/") {
			return true
		}
		if ok, err := filepath.Match(pat, relPath); err == nil && ok {
			return true
		}
		if ok, err := filepath.Match(pat, base); err == nil && ok {
			return true
		}
	}
	return false
}

func (r *Runner) copyFileAtomic(src, dest string) error {
	destDir := filepath.Dir(dest)
	if err := os.MkdirAll(destDir, 0o700); err != nil {
		return err
	}
	in, err := r.fs.OpenFile(src, os.O_RDONLY, 0)
	if err != nil {
		return err
	}
	tmp, err := r.fs.CreateTemp(destDir, ".gofig-backup-*.tmp")
	if err != nil {
		return errors.Join(err, in.Close())
	}
	tmpPath := tmp.Name()
	_, copyErr := io.Copy(tmp, in)
	inErr := in.Close()
	syncErr := tmp.Sync()
	closeErr := tmp.Close()
	if err := errors.Join(copyErr, inErr, syncErr, closeErr); err != nil {
		return errors.Join(err, os.Remove(tmpPath))
	}
	if err := r.fs.Rename(tmpPath, dest); err != nil {
		return errors.Join(err, os.Remove(tmpPath))
	}
	return nil
}

func formatBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}
