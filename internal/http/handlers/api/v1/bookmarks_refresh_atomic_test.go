package api_v1

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/go-shiori/shiori/internal/domains"
	"github.com/go-shiori/shiori/internal/model"
	"github.com/go-shiori/shiori/internal/testutil"
	"github.com/go-shiori/warc"
	"github.com/sirupsen/logrus"
	"github.com/spf13/afero"
	"github.com/stretchr/testify/require"
)

// TestHandleUpdateBookmarkData_AtomicArchiveFailure verifies the HTTP refresh
// contract around the atomic archive replacement:
//   - when the storage write fails mid-way, the handler returns 500 and does
//     not persist updated bookmark metadata; the old archive stays on disk;
//   - after the fault is removed, the same request succeeds and reports the
//     unchanged archive URL.
func TestHandleUpdateBookmarkData_AtomicArchiveFailure(t *testing.T) {
	logger := logrus.New()
	ctx := context.Background()
	_, deps := testutil.GetTestConfigurationAndDependencies(t, ctx, logger)

	// Self-contained page so the refresh never touches the public internet.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprint(w, `<!doctype html><html><head><title>Handler Refresh</title></head>
<body><p>handler refresh archive content</p></body></html>`)
	}))
	t.Cleanup(srv.Close)

	// Create the bookmark in the database.
	bookmark := &model.BookmarkDTO{
		Bookmark: model.Bookmark{
			URL:   srv.URL,
			Title: "Handler Refresh",
		},
	}
	saved, err := deps.Database().SaveBookmarks(ctx, true, *bookmark)
	require.NoError(t, err)
	require.Len(t, saved, 1)
	bookmarkID := saved[0].ID
	idStr := strconv.Itoa(bookmarkID)

	// Point storage at a real on-disk data directory and seed a valid old
	// archive through the same refresh pipeline the handler uses.
	dataDir := t.TempDir()
	deps.Domains().SetStorage(domains.NewStorageDomain(
		deps,
		afero.NewBasePathFs(afero.NewOsFs(), dataDir),
	))

	seeded, err := deps.Domains().Bookmarks().UpdateBookmarkCache(ctx, model.BookmarkDTO{
		Bookmark:      model.Bookmark{ID: bookmarkID, URL: srv.URL, Title: "Handler Refresh"},
		CreateArchive: true,
	}, false, false)
	require.NoError(t, err)
	require.True(t, seeded.HasArchive)

	archiveFile := filepath.Join(dataDir, "archive", idStr)
	oldArchiveBytes, err := os.ReadFile(archiveFile)
	require.NoError(t, err)
	require.NotEmpty(t, oldArchiveBytes)

	requestBody := `{"CreateArchive":true}`
	requestPath := "/api/v1/bookmarks/" + idStr + "/data"

	// Arm a storage that fails the staging write partway through.
	faultFS := testutil.NewFaultFS(afero.NewBasePathFs(afero.NewOsFs(), dataDir))
	deps.Domains().SetStorage(domains.NewStorageDomain(deps, faultFS))
	faultFS.ArmWriteFailure(64)

	failed := testutil.PerformRequest(
		deps,
		HandleUpdateBookmarkData,
		http.MethodPut,
		requestPath,
		testutil.WithFakeAdmin(),
		testutil.WithRequestPathValue("id", idStr),
		testutil.WithBody(requestBody),
	)
	require.Equal(t, http.StatusInternalServerError, failed.Code,
		"a failed archive write must surface as an error, not a success response")

	// The old archive must remain byte-for-byte intact and no staging files
	// may be left in the archive directory.
	surviving, err := os.ReadFile(archiveFile)
	require.NoError(t, err)
	require.Equal(t, oldArchiveBytes, surviving)

	entries, err := os.ReadDir(filepath.Join(dataDir, "archive"))
	require.NoError(t, err)
	for _, entry := range entries {
		require.False(t, len(entry.Name()) > 0 && entry.Name()[0] == '.',
			"staging file %q was not cleaned up", entry.Name())
	}
	require.Len(t, entries, 1)
	require.Equal(t, idStr, entries[0].Name())

	// The handler must have skipped the metadata save on failure: the DB
	// row still has no extracted content from this refresh attempt.
	stored, exists, err := deps.Database().GetBookmark(ctx, bookmarkID, "")
	require.NoError(t, err)
	require.True(t, exists)
	require.Empty(t, stored.Content, "metadata must not be updated after the archive write failed")

	// The filesystem-derived flag still reports the surviving archive.
	fetched, err := deps.Domains().Bookmarks().GetBookmark(ctx, model.DBID(bookmarkID))
	require.NoError(t, err)
	require.True(t, fetched.HasArchive)
	require.Equal(t, fmt.Sprintf("/bookmark/%d/archive", bookmarkID), model.GetArchiveURL(fetched))

	// Remove the fault: the same refresh request now succeeds and reports
	// the same archive URL (URL behavior preserved).
	faultFS.DisarmWriteFailure()

	ok := testutil.PerformRequest(
		deps,
		HandleUpdateBookmarkData,
		http.MethodPut,
		requestPath,
		testutil.WithFakeAdmin(),
		testutil.WithRequestPathValue("id", idStr),
		testutil.WithBody(requestBody),
	)
	require.Equal(t, http.StatusOK, ok.Code, "recovery refresh should succeed, body: %s", ok.Body.String())

	var response map[string]any
	require.NoError(t, json.Unmarshal(ok.Body.Bytes(), &response))
	require.Equal(t, true, response["HasArchive"])
	require.Equal(t, fmt.Sprintf("/bookmark/%d/archive", bookmarkID), response["ArchiveURL"])

	// The replaced archive is a complete, readable file and no temp files
	// remain. The page is identical for seed and recovery, so the archive
	// bytes may be identical; what matters is that the recovery request
	// replaced the destination through the atomic path and the archive opens.
	replaced, err := os.ReadFile(archiveFile)
	require.NoError(t, err)
	require.NotEmpty(t, replaced)
	require.Contains(t, readAtomicHandlerArchiveRoot(t, archiveFile), "handler refresh archive content")

	entries, err = os.ReadDir(filepath.Join(dataDir, "archive"))
	require.NoError(t, err)
	require.Len(t, entries, 1)
	require.Equal(t, idStr, entries[0].Name())
}

// readAtomicHandlerArchiveRoot opens the WARC/bbolt archive at path and returns the
// gunzipped root resource content.
func readAtomicHandlerArchiveRoot(t *testing.T, path string) string {
	t.Helper()

	arc, err := warc.Open(path)
	require.NoError(t, err)
	defer arc.Close()

	raw, _, err := arc.Read("archive-root")
	require.NoError(t, err)

	gz, err := gzip.NewReader(bytes.NewReader(raw))
	require.NoError(t, err)
	defer gz.Close()

	content, err := io.ReadAll(gz)
	require.NoError(t, err)
	return string(content)
}
