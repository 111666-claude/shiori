package testutil

import (
	"errors"
	"os"
	"sync"

	"github.com/spf13/afero"
)

// ErrInjectedWriteFailure is returned by FaultFS/FaultFile when a write
// failure has been armed.
var ErrInjectedWriteFailure = errors.New("injected storage write failure")

// ErrInjectedRenameFailure is returned by FaultFS when a rename failure has
// been armed.
var ErrInjectedRenameFailure = errors.New("injected storage rename failure")

// FaultFS wraps an afero.Fs and can inject failures into file writes and
// renames. It is used by storage tests to prove that an interrupted atomic
// replacement leaves the previous destination file intact and cleans up
// its staging file.
type FaultFS struct {
	afero.Fs

	mu sync.Mutex

	// FailWrite arms write failures.
	FailWrite bool
	// WriteFailAfter is the number of bytes of a write stream allowed to
	// reach the underlying file before ErrInjectedWriteFailure is returned.
	// A negative value fails the first write without writing anything.
	WriteFailAfter int64
	written        int64

	// FailRename arms rename failures.
	FailRename bool

	// Renames counts Rename calls, useful for assertions.
	Renames int
}

// NewFaultFS wraps base with a fault-injecting filesystem. Writes are not
// failed until ArmWriteFailure is called.
func NewFaultFS(base afero.Fs) *FaultFS {
	return &FaultFS{
		Fs:             base,
		WriteFailAfter: -1,
	}
}

// ArmWriteFailure makes subsequent writes fail after allowing afterBytes
// bytes to be written (use 0 to fail on the first write).
func (f *FaultFS) ArmWriteFailure(afterBytes int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.FailWrite = true
	f.WriteFailAfter = afterBytes
	f.written = 0
}

// DisarmWriteFailure stops injecting write failures and resets the counter.
func (f *FaultFS) DisarmWriteFailure() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.FailWrite = false
	f.written = 0
}

// ArmRenameFailure makes every Rename call return ErrInjectedRenameFailure.
func (f *FaultFS) ArmRenameFailure() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.FailRename = true
}

// DisarmRenameFailure stops injecting rename failures.
func (f *FaultFS) DisarmRenameFailure() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.FailRename = false
}

// WriteFailureCount returns the number of bytes accepted by wrapped writes
// since the last arm/reset.
func (f *FaultFS) WrittenBytes() int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.written
}

// OpenFile wraps the returned file so writes can be fault-injected.
func (f *FaultFS) OpenFile(name string, flag int, perm os.FileMode) (afero.File, error) {
	file, err := f.Fs.OpenFile(name, flag, perm)
	if err != nil {
		return nil, err
	}
	return &FaultFile{File: file, fs: f}, nil
}

// Create wraps the returned file so writes can be fault-injected.
func (f *FaultFS) Create(name string) (afero.File, error) {
	file, err := f.Fs.Create(name)
	if err != nil {
		return nil, err
	}
	return &FaultFile{File: file, fs: f}, nil
}

// Rename optionally injects a failure instead of performing the rename.
func (f *FaultFS) Rename(oldname, newname string) error {
	f.mu.Lock()
	f.Renames++
	fail := f.FailRename
	f.mu.Unlock()

	if fail {
		return ErrInjectedRenameFailure
	}
	return f.Fs.Rename(oldname, newname)
}

// FaultFile wraps an afero.File and injects write failures according to the
// owning FaultFS configuration.
type FaultFile struct {
	afero.File
	fs *FaultFS
}

// Write forwards bytes to the underlying file, possibly failing mid-payload
// after the configured number of bytes.
func (f *FaultFile) Write(p []byte) (int, error) {
	f.fs.mu.Lock()
	if !f.fs.FailWrite {
		f.fs.mu.Unlock()
		return f.File.Write(p)
	}

	allowed := f.fs.WriteFailAfter - f.fs.written
	if allowed <= 0 {
		f.fs.mu.Unlock()
		return 0, ErrInjectedWriteFailure
	}

	n := int64(len(p))
	if n > allowed {
		n = allowed
	}
	f.fs.written += n
	f.fs.mu.Unlock()

	written, err := f.File.Write(p[:n])
	if err != nil {
		return written, err
	}
	if n < int64(len(p)) {
		// Simulate a failure midway through the write: the prefix reached
		// disk but the rest did not.
		return written, ErrInjectedWriteFailure
	}
	return written, nil
}
