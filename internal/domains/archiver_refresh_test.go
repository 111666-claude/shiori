package domains_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/go-shiori/shiori/internal/domains"
	"github.com/go-shiori/shiori/internal/model"
	"github.com/go-shiori/shiori/internal/testutil"
	"github.com/go-shiori/warc"
	"github.com/sirupsen/logrus"
	"github.com/spf13/afero"
	"github.com/stretchr/testify/require"
)

// newMutableRefreshServer serves HTML whose body can be changed between refreshes.
func newMutableRefreshServer(t *testing.T, initial string) (*httptest.Server, *atomic.Value) {
	t.Helper()

	var body atomic.Value
	body.Store(initial)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, body.Load().(string))
	}))
	t.Cleanup(srv.Close)

	return srv, &body
}

func refreshArchivePath(dataDir string, id int) string {
	return filepath.Join(dataDir, "archive", fmt.Sprintf("%d", id))
}

// readRefreshArchiveRoot opens the WARC/bbolt archive and returns the
// gunzipped root resource content.
func readRefreshArchiveRoot(t *testing.T, path string) string {
	t.Helper()

	arc, err := warc.Open(path)
	require.NoError(t, err)
	defer arc.Close()

	raw, contentType, err := arc.Read("archive-root")
	require.NoError(t, err)
	require.Contains(t, contentType, "text/html")

	gz, err := gzip.NewReader(bytes.NewReader(raw))
	require.NoError(t, err)
	defer gz.Close()

	content, err := io.ReadAll(gz)
	require.NoError(t, err)
	return string(content)
}

func assertNoStagingTempFiles(t *testing.T, dir string) {
	t.Helper()

	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	for _, entry := range entries {
		require.False(t, strings.HasPrefix(entry.Name(), "."),
			"staging temp file %q was left behind in %s", entry.Name(), dir)
	}
}

// TestArchiveRefresh_AtomicFailureRecoveryAndConcurrency exercises the full
// refresh pipeline (download -> WARC/bbolt archive -> storage replacement ->
// bookmark metadata derived from disk) against a real on-disk data directory.
func TestArchiveRefresh_AtomicFailureRecoveryAndConcurrency(t *testing.T) {
	logger := logrus.New()
	ctx := context.Background()
	_, deps := testutil.GetTestConfigurationAndDependencies(t, ctx, logger)

	dataDir := t.TempDir()

	// Start with a healthy OsFs-backed storage rooted at the temp data dir.
	deps.Domains().SetStorage(domains.NewStorageDomain(
		deps,
		afero.NewBasePathFs(afero.NewOsFs(), dataDir),
	))

	const bookmarkID = 1
	htmlV1 := `<!doctype html><html><head><title>Refresh Test</title></head>
<body><h1>Version One</h1><p>old archive content marker ALPHA</p></body></html>`
	htmlV2 := `<!doctype html><html><head><title>Refresh Test</title></head>
<body><h1>Version Two</h1><p>new archive content marker BETA</p></body></html>`

	srv, pageBody := newMutableRefreshServer(t, htmlV1)

	makeBookmark := func() model.BookmarkDTO {
		return model.BookmarkDTO{
			Bookmark:      model.Bookmark{ID: bookmarkID, URL: srv.URL, Title: "Refresh Test"},
			CreateArchive: true,
		}
	}

	archivePath := refreshArchivePath(dataDir, bookmarkID)

	// 1. Initial refresh with no previous archive creates the archive.
	updated, err := deps.Domains().Bookmarks().UpdateBookmarkCache(ctx, makeBookmark(), false, false)
	require.NoError(t, err)
	require.NotNil(t, updated)
	require.True(t, updated.HasArchive, "HasArchive must be true after a successful refresh")

	oldArchiveBytes, err := os.ReadFile(archivePath)
	require.NoError(t, err)
	require.NotEmpty(t, oldArchiveBytes)
	require.Contains(t, readRefreshArchiveRoot(t, archivePath), "ALPHA")
	assertNoStagingTempFiles(t, filepath.Join(dataDir, "archive"))

	// 2. Arm a storage that fails writes midway through the staging copy and
	// run a refresh against the updated page. The old archive must survive.
	pageBody.Store(htmlV2)

	faultFS := testutil.NewFaultFS(afero.NewBasePathFs(afero.NewOsFs(), dataDir))
	deps.Domains().SetStorage(domains.NewStorageDomain(deps, faultFS))
	faultFS.ArmWriteFailure(64)

	failed, err := deps.Domains().Bookmarks().UpdateBookmarkCache(ctx, makeBookmark(), false, false)
	require.Error(t, err)
	require.Nil(t, failed, "a failed refresh must not return a bookmark claiming success")
	require.ErrorIs(t, err, testutil.ErrInjectedWriteFailure)

	survivingBytes, err := os.ReadFile(archivePath)
	require.NoError(t, err)
	require.Equal(t, oldArchiveBytes, survivingBytes, "failed write must not truncate/replace the old archive")

	// The old archive is still a valid, readable archive with the old content.
	require.Contains(t, readRefreshArchiveRoot(t, archivePath), "ALPHA")
	assertNoStagingTempFiles(t, filepath.Join(dataDir, "archive"))

	// Metadata derived from the filesystem must still report the existing
	// archive truthfully (it must not flip to a false "updated" state).
	require.True(t, deps.Domains().Bookmarks().HasArchive(&model.BookmarkDTO{
		Bookmark: model.Bookmark{ID: bookmarkID},
	}))

	// 3. Remove the fault and refresh again: recovery succeeds and the new
	// content is now atomically in place at the same archive path/URL.
	faultFS.DisarmWriteFailure()

	recovered, err := deps.Domains().Bookmarks().UpdateBookmarkCache(ctx, makeBookmark(), false, false)
	require.NoError(t, err)
	require.True(t, recovered.HasArchive)

	newArchiveBytes, err := os.ReadFile(archivePath)
	require.NoError(t, err)
	require.NotEqual(t, oldArchiveBytes, newArchiveBytes)
	require.Contains(t, readRefreshArchiveRoot(t, archivePath), "BETA")
	assertNoStagingTempFiles(t, filepath.Join(dataDir, "archive"))

	// The public archive URL is unchanged.
	require.Equal(t, "/bookmark/1/archive", model.GetArchiveURL(recovered))

	// 4. Concurrent refreshes of the same bookmark are serialized by the
	// domain lock and the atomic storage replacement; every call succeeds
	// and the final archive is valid with no staging files left behind.
	const workers = 8
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, e := deps.Domains().Bookmarks().UpdateBookmarkCache(ctx, makeBookmark(), false, false)
			errs <- e
		}()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		require.NoError(t, e)
	}

	require.Contains(t, readRefreshArchiveRoot(t, archivePath), "BETA")
	assertNoStagingTempFiles(t, filepath.Join(dataDir, "archive"))

	entries, err := os.ReadDir(filepath.Join(dataDir, "archive"))
	require.NoError(t, err)
	require.Len(t, entries, 1, "only the destination archive may remain")
	require.Equal(t, "1", entries[0].Name())
}

// TestArchiveRefresh_DuplicateSequentialRefreshes verifies that repeating the
// same refresh request many times stays consistent and never leaves temp
// files or corrupts the archive.
func TestArchiveRefresh_DuplicateSequentialRefreshes(t *testing.T) {
	logger := logrus.New()
	ctx := context.Background()
	_, deps := testutil.GetTestConfigurationAndDependencies(t, ctx, logger)

	dataDir := t.TempDir()
	deps.Domains().SetStorage(domains.NewStorageDomain(
		deps,
		afero.NewBasePathFs(afero.NewOsFs(), dataDir),
	))

	srv, _ := newMutableRefreshServer(t, "<html><head><title>Dup</title></head><body><p>duplicate refresh</p></body></html>")
	book := model.BookmarkDTO{
		Bookmark:      model.Bookmark{ID: 5, URL: srv.URL},
		CreateArchive: true,
	}
	archivePath := refreshArchivePath(dataDir, 5)

	for i := 0; i < 5; i++ {
		updated, err := deps.Domains().Bookmarks().UpdateBookmarkCache(ctx, book, false, false)
		require.NoError(t, err, "refresh %d failed", i)
		require.True(t, updated.HasArchive)
		_, err = os.Stat(archivePath)
		require.NoError(t, err)
		require.Contains(t, readRefreshArchiveRoot(t, archivePath), "duplicate refresh")
		assertNoStagingTempFiles(t, filepath.Join(dataDir, "archive"))
	}
}
