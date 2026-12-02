package domains_test

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/go-shiori/shiori/internal/domains"
	"github.com/go-shiori/shiori/internal/model"
	"github.com/go-shiori/shiori/internal/testutil"
	"github.com/sirupsen/logrus"
	"github.com/spf13/afero"
	"github.com/stretchr/testify/require"
)

// newAtomicStorageDomain builds a StorageDomain backed by fsys using the
// shared test dependencies (database/config are not touched by storage).
func newAtomicStorageDomain(t *testing.T, fsys afero.Fs) *domains.StorageDomain {
	t.Helper()

	logger := logrus.New()
	_, deps := testutil.GetTestConfigurationAndDependencies(t, context.Background(), logger)

	return domains.NewStorageDomain(deps, fsys)
}

// newAtomicSourceFile creates an open *os.File containing content, rewound to the
// start. The file is closed when the test finishes.
func newAtomicSourceFile(t *testing.T, content string) *os.File {
	t.Helper()

	f, err := os.CreateTemp(t.TempDir(), "archive-source-*")
	require.NoError(t, err)

	_, err = f.WriteString(content)
	require.NoError(t, err)

	_, err = f.Seek(0, io.SeekStart)
	require.NoError(t, err)

	t.Cleanup(func() { _ = f.Close() })
	return f
}

// assertAtomicArchiveDir asserts that the entries of dir have exactly the
// given base names (order-independent).
func assertAtomicArchiveDir(t *testing.T, fsys afero.Fs, dir string, want ...string) {
	t.Helper()

	entries, err := afero.ReadDir(fsys, dir)
	require.NoError(t, err)

	got := make([]string, 0, len(entries))
	for _, entry := range entries {
		got = append(got, entry.Name())
	}
	require.ElementsMatch(t, want, got, "unexpected files left in %s", dir)
}

func TestWriteFileAtomic_FailureKeepsOldArchiveAndCleansTemp(t *testing.T) {
	fsys := testutil.NewFaultFS(afero.NewMemMapFs())
	domain := newAtomicStorageDomain(t, fsys)

	const dst = "archive/1"
	oldContent := "this is the complete old archive content"
	require.NoError(t, afero.WriteFile(fsys, dst, []byte(oldContent), 0o644))

	// Arm a failure that happens after a few bytes of the new payload have
	// reached the staging file, i.e. a mid-write interruption.
	fsys.ArmWriteFailure(4)

	newSource := newAtomicSourceFile(t, strings.Repeat("new-archive-content-", 32))
	err := domain.WriteFile(dst, newSource)
	require.Error(t, err)
	require.ErrorIs(t, err, testutil.ErrInjectedWriteFailure)

	// The previous destination must be byte-for-byte intact and readable.
	got, err := afero.ReadFile(fsys, dst)
	require.NoError(t, err)
	require.Equal(t, oldContent, string(got))

	// The staging file must have been removed; only the destination remains.
	assertAtomicArchiveDir(t, fsys, "archive", "1")

	// Once the fault is removed, the refresh completes and replaces the file.
	fsys.DisarmWriteFailure()
	nextSource := newAtomicSourceFile(t, "brand new complete archive")
	require.NoError(t, domain.WriteFile(dst, nextSource))

	got, err = afero.ReadFile(fsys, dst)
	require.NoError(t, err)
	require.Equal(t, "brand new complete archive", string(got))
	assertAtomicArchiveDir(t, fsys, "archive", "1")
}

func TestWriteFileAtomic_FirstWriteFailureWithoutExistingArchive(t *testing.T) {
	fsys := testutil.NewFaultFS(afero.NewMemMapFs())
	domain := newAtomicStorageDomain(t, fsys)

	const dst = "archive/7"
	fsys.ArmWriteFailure(0)

	source := newAtomicSourceFile(t, "first ever archive")
	err := domain.WriteFile(dst, source)
	require.Error(t, err)
	require.ErrorIs(t, err, testutil.ErrInjectedWriteFailure)

	// No destination was created and no staging file remains.
	require.False(t, domain.FileExists(dst))
	assertAtomicArchiveDir(t, fsys, "archive")

	fsys.DisarmWriteFailure()
	require.NoError(t, domain.WriteFile(dst, newAtomicSourceFile(t, "first ever archive ok")))
	got, err := afero.ReadFile(fsys, dst)
	require.NoError(t, err)
	require.Equal(t, "first ever archive ok", string(got))
	assertAtomicArchiveDir(t, fsys, "archive", "7")
}

func TestWriteFileAtomic_RenameFailureLeavesDestinationAndCleansTemp(t *testing.T) {
	fsys := testutil.NewFaultFS(afero.NewMemMapFs())
	domain := newAtomicStorageDomain(t, fsys)

	const dst = "archive/3"
	oldContent := "old archive before rename failure"
	require.NoError(t, afero.WriteFile(fsys, dst, []byte(oldContent), 0o644))

	fsys.ArmRenameFailure()
	err := domain.WriteFile(dst, newAtomicSourceFile(t, "new content that never gets renamed"))
	require.Error(t, err)
	require.ErrorIs(t, err, testutil.ErrInjectedRenameFailure)

	got, err := afero.ReadFile(fsys, dst)
	require.NoError(t, err)
	require.Equal(t, oldContent, string(got))
	assertAtomicArchiveDir(t, fsys, "archive", "3")

	fsys.DisarmRenameFailure()
	require.NoError(t, domain.WriteFile(dst, newAtomicSourceFile(t, "replacement after recovery")))
	got, err = afero.ReadFile(fsys, dst)
	require.NoError(t, err)
	require.Equal(t, "replacement after recovery", string(got))
}

func TestWriteFileAtomic_RepeatedRefreshes(t *testing.T) {
	fsys := afero.NewMemMapFs()
	domain := newAtomicStorageDomain(t, fsys)

	const dst = "archive/11"

	// Repeated refreshes (duplicate submissions / retries) must each succeed
	// and leave exactly the latest complete content, with no temp leftovers.
	for i := 1; i <= 10; i++ {
		content := fmt.Sprintf("archive version %02d %s", i, strings.Repeat("x", i*8))
		require.NoError(t, domain.WriteFile(dst, newAtomicSourceFile(t, content)))

		got, err := afero.ReadFile(fsys, dst)
		require.NoError(t, err)
		require.Equal(t, content, string(got))

		assertAtomicArchiveDir(t, fsys, "archive", "11")
	}
}

func TestWriteFileAtomic_ConcurrentSameDestination(t *testing.T) {
	fsys := afero.NewMemMapFs()
	domain := newAtomicStorageDomain(t, fsys)

	const dst = "archive/21"
	const goroutines = 32

	payloads := make(map[string]struct{}, goroutines)
	sources := make([]*os.File, goroutines)
	for i := 0; i < goroutines; i++ {
		// Same length so a torn/interleaved write would be obvious and no
		// payload is a prefix of another.
		payload := fmt.Sprintf("concurrent-archive-%03d-%s", i, strings.Repeat("c", 24))
		payloads[payload] = struct{}{}
		sources[i] = newAtomicSourceFile(t, payload)
	}

	var wg sync.WaitGroup
	errs := make(chan error, goroutines)

	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func(src *os.File) {
			defer wg.Done()
			errs <- domain.WriteFile(dst, src)
		}(sources[i])
	}

	wg.Wait()
	close(errs)

	for err := range errs {
		require.NoError(t, err)
	}

	got, err := afero.ReadFile(fsys, dst)
	require.NoError(t, err)

	// The final file must be one complete payload, never a mix or prefix.
	_, isComplete := payloads[string(got)]
	require.True(t, isComplete, "final archive content is not one complete payload: %q", string(got))

	assertAtomicArchiveDir(t, fsys, "archive", "21")
}

func TestWriteFileAtomic_ConcurrentDifferentDestinations(t *testing.T) {
	fsys := afero.NewMemMapFs()
	domain := newAtomicStorageDomain(t, fsys)

	const goroutines = 16
	var wg sync.WaitGroup
	errs := make(chan error, goroutines)

	for i := 0; i < goroutines; i++ {
		dst := fmt.Sprintf("archive/%d", 100+i)
		content := fmt.Sprintf("archive for bookmark %d", i)
		wg.Add(1)
		go func(dst, content string) {
			defer wg.Done()
			errs <- domain.WriteFileAtomic(dst, strings.NewReader(content))
		}(dst, content)
	}

	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}

	for i := 0; i < goroutines; i++ {
		dst := fmt.Sprintf("archive/%d", 100+i)
		got, err := afero.ReadFile(fsys, dst)
		require.NoError(t, err)
		require.Equal(t, fmt.Sprintf("archive for bookmark %d", i), string(got))
	}

	entries, err := afero.ReadDir(fsys, "archive")
	require.NoError(t, err)
	require.Len(t, entries, goroutines)
}

func TestWriteDataAtomic_WritesCompleteContent(t *testing.T) {
	fsys := testutil.NewFaultFS(afero.NewMemMapFs())
	domain := newAtomicStorageDomain(t, fsys)

	require.NoError(t, domain.WriteDataAtomic("archive/5", []byte("atomic bytes")))
	got, err := afero.ReadFile(fsys, "archive/5")
	require.NoError(t, err)
	require.Equal(t, []byte("atomic bytes"), got)
	assertAtomicArchiveDir(t, fsys, "archive", "5")

	fsys.ArmWriteFailure(2)
	require.Error(t, domain.WriteDataAtomic("archive/5", []byte("should not replace")))
	got, err = afero.ReadFile(fsys, "archive/5")
	require.NoError(t, err)
	require.Equal(t, []byte("atomic bytes"), got)
	assertAtomicArchiveDir(t, fsys, "archive", "5")
}

// TestArchivePathAndURLUnchanged locks the on-disk layout and public URL
// behavior that archive serving depends on. The atomic replacement must not
// move archives to a new path or change the bookmark archive URL.
func TestArchivePathAndURLUnchanged(t *testing.T) {
	bookmark := &model.BookmarkDTO{Bookmark: model.Bookmark{ID: 42}}

	require.Equal(t, filepath.Join("archive", "42"), model.GetArchivePath(bookmark))
	require.Equal(t, "/bookmark/42/archive", model.GetArchiveURL(bookmark))

	// The storage domain writes to the same relative path the archiver and
	// HTTP handlers resolve against the data directory.
	fsys := afero.NewMemMapFs()
	domain := newAtomicStorageDomain(t, fsys)
	require.NoError(t, domain.WriteDataAtomic(model.GetArchivePath(bookmark), []byte("warc-bytes")))
	require.True(t, domain.FileExists(model.GetArchivePath(bookmark)))
}
