package domains

import (
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"github.com/go-shiori/shiori/internal/model"
	"github.com/spf13/afero"
)

type StorageDomain struct {
	deps model.Dependencies
	fs   afero.Fs

	// writeLocks guards writeLockMap.
	writeLocks sync.Mutex
	// writeLockMap holds one mutex per destination path so that concurrent
	// replacements of the same file are serialized. Atomic renames already
	// make each replacement safe on its own; the lock additionally keeps
	// the staging -> rename sequence for a path deterministic.
	writeLockMap map[string]*sync.Mutex
}

func NewStorageDomain(deps model.Dependencies, fs afero.Fs) *StorageDomain {
	return &StorageDomain{
		deps:         deps,
		fs:           fs,
		writeLockMap: make(map[string]*sync.Mutex),
	}
}

// pathLock returns the mutex that serializes writes targeting name.
func (d *StorageDomain) pathLock(name string) *sync.Mutex {
	d.writeLocks.Lock()
	defer d.writeLocks.Unlock()

	mu, ok := d.writeLockMap[name]
	if !ok {
		mu = &sync.Mutex{}
		d.writeLockMap[name] = mu
	}
	return mu
}

// Stat returns the FileInfo structure describing file.
func (d *StorageDomain) Stat(name string) (fs.FileInfo, error) {
	return d.fs.Stat(name)
}

// FS returns the filesystem used by this domain.
func (d *StorageDomain) FS() afero.Fs {
	return d.fs
}

// FileExists checks if a file exists in storage.
func (d *StorageDomain) FileExists(name string) bool {
	info, err := d.Stat(name)
	return err == nil && !info.IsDir()
}

// DirExists checks if a directory exists in storage.
func (d *StorageDomain) DirExists(name string) bool {
	info, err := d.Stat(name)
	return err == nil && info.IsDir()
}

// WriteData writes bytes data to a file in storage.
// CAUTION: This function will overwrite existing file.
func (d *StorageDomain) WriteData(dst string, data []byte) error {
	// Create directory if not exist
	dir := filepath.Dir(dst)
	if !d.DirExists(dir) {
		err := d.fs.MkdirAll(dir, os.ModePerm)
		if err != nil {
			return err
		}
	}

	// Create file
	file, err := d.fs.OpenFile(dst, os.O_RDWR|os.O_CREATE|os.O_TRUNC, os.ModePerm)
	if err != nil {
		return err
	}
	defer file.Close()

	// Write data
	_, err = file.Write(data)
	return err
}

// WriteDataAtomic writes data to dst through a temporary file in the same
// directory and atomically renames it over dst once the full payload has
// been written and synced. A failure at any point leaves any existing dst
// untouched and removes the temporary file.
func (d *StorageDomain) WriteDataAtomic(dst string, data []byte) error {
	return d.WriteFileAtomic(dst, bytes.NewReader(data))
}

// WriteFile writes a file to storage.
//
// The source is copied to a temporary file located in the same directory as
// dst and the temporary file is atomically renamed over dst only after the
// complete contents have been written and synced. This means an interrupted
// or failed write can never truncate an existing destination: the previous
// file stays readable, and the staging file is cleaned up. The destination
// path (and therefore the archive URL derived from it) is unchanged.
func (d *StorageDomain) WriteFile(dst string, tmpFile *os.File) error {
	if tmpFile == nil {
		return fmt.Errorf("source file is nil")
	}

	// The caller may have written through another handle (for example the
	// archive generator), so make sure we read the source from its start.
	if _, err := tmpFile.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("failed to rewind temporary file: %w", err)
	}

	return d.WriteFileAtomic(dst, tmpFile)
}

// WriteFileAtomic stages src in a uniquely named temporary file next to dst
// and atomically replaces dst with it. It is safe for concurrent use:
// replacements targeting the same path are serialized and every call uses
// its own staging file, which is removed on failure.
func (d *StorageDomain) WriteFileAtomic(dst string, src io.Reader) error {
	if dst == "" {
		return fmt.Errorf("destination path is empty")
	}
	if src == nil {
		return fmt.Errorf("source reader is nil")
	}

	mu := d.pathLock(dst)
	mu.Lock()
	defer mu.Unlock()

	dir := filepath.Dir(dst)
	if err := d.fs.MkdirAll(dir, model.DataDirPerm); err != nil {
		return fmt.Errorf("failed to create destination directory %q: %w", dir, err)
	}

	// Create the staging file in the destination directory so the rename
	// stays within one filesystem and is atomic on both local disks and
	// in-memory test filesystems.
	tmp, err := afero.TempFile(d.fs, dir, "."+filepath.Base(dst)+".tmp-*")
	if err != nil {
		return fmt.Errorf("failed to create temporary file for %q: %w", dst, err)
	}
	tmpName := tmp.Name()

	committed := false
	defer func() {
		if committed {
			return
		}
		// Best-effort cleanup of the staging file. A missing file is fine
		// (the rename may already have consumed it); other removal errors
		// are swallowed because the write error is the actionable result and
		// the uniquely named staging file is never served as the destination.
		_ = d.fs.Remove(tmpName)
	}()

	if _, err := io.Copy(tmp, src); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("failed to write temporary file for %q: %w", dst, err)
	}

	// Flush buffered data to the underlying storage before the rename so
	// that a successful replacement implies the new content is durable.
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("failed to sync temporary file for %q: %w", dst, err)
	}

	if err := tmp.Close(); err != nil {
		return fmt.Errorf("failed to close temporary file for %q: %w", dst, err)
	}

	if err := d.fs.Rename(tmpName, dst); err != nil {
		return fmt.Errorf("failed to replace destination file %q: %w", dst, err)
	}

	committed = true
	return nil
}
