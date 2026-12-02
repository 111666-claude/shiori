package api_v1

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/go-shiori/shiori/internal/model"
	"github.com/go-shiori/shiori/internal/testutil"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// performV1Update sends a PUT /api/v1/bookmarks/{id} request directly to the
// handler with the given JSON body and optional headers.
func performV1Update(t *testing.T, deps model.Dependencies, id int, body string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	opts := []testutil.Option{
		testutil.WithFakeAdmin(),
		testutil.WithBody(body),
		testutil.WithRequestPathValue("id", strconv.Itoa(id)),
	}
	for key, value := range headers {
		opts = append(opts, testutil.WithHeader(key, value))
	}
	return testutil.PerformRequest(
		deps,
		HandleUpdateBookmark,
		http.MethodPut,
		"/api/v1/bookmarks/"+strconv.Itoa(id),
		opts...,
	)
}

func decodeBookmarkDTO(t *testing.T, w *httptest.ResponseRecorder) model.BookmarkDTO {
	t.Helper()
	var bm model.BookmarkDTO
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &bm))
	return bm
}

func TestHandleUpdateBookmarkVersioning(t *testing.T) {
	logger := logrus.New()
	logger.SetOutput(io.Discard)
	ctx := context.Background()

	newDeps := func(t *testing.T) model.Dependencies {
		_, deps := testutil.GetTestConfigurationAndDependencies(t, ctx, logger)
		return deps
	}

	createVersionedBookmark := func(t *testing.T, deps model.Dependencies, title string, tags ...model.TagDTO) model.BookmarkDTO {
		bm := testutil.GetValidBookmark()
		bm.Title = title
		bm.Tags = tags
		saved, err := deps.Database().SaveBookmarks(ctx, true, *bm)
		require.NoError(t, err)
		require.Len(t, saved, 1)
		return saved[0]
	}

	t.Run("get exposes version and matched update returns the new version", func(t *testing.T) {
		deps := newDeps(t)
		created := createVersionedBookmark(t, deps, "Versioned Original")
		require.Equal(t, 1, created.Version)

		// The client reads the current version through GET.
		getW := testutil.PerformRequest(
			deps, HandleGetBookmark, http.MethodGet,
			"/api/v1/bookmarks/"+strconv.Itoa(created.ID),
			testutil.WithFakeUser(),
			testutil.WithRequestPathValue("id", strconv.Itoa(created.ID)),
		)
		require.Equal(t, http.StatusOK, getW.Code)
		read := decodeBookmarkDTO(t, getW)
		require.Equal(t, 1, read.Version)

		// Submit the update with the version the client read.
		w := performV1Update(t, deps, created.ID,
			`{"Title":"Versioned Updated","Version":1}`, nil)
		require.Equal(t, http.StatusOK, w.Code)

		updated := decodeBookmarkDTO(t, w)
		assert.Equal(t, "Versioned Updated", updated.Title)
		assert.Equal(t, 2, updated.Version, "success response must return the new version")

		stored, exists, err := deps.Database().GetBookmark(ctx, created.ID, "")
		require.NoError(t, err)
		require.True(t, exists)
		assert.Equal(t, 2, stored.Version)
		assert.Equal(t, "Versioned Updated", stored.Title)
	})

	t.Run("stale version returns 409 and changes nothing", func(t *testing.T) {
		deps := newDeps(t)
		created := createVersionedBookmark(t, deps, "Conflict Original",
			model.TagDTO{Tag: model.Tag{Name: "keep-tag"}})

		// Another editor advances the bookmark to version 2.
		first := performV1Update(t, deps, created.ID, `{"Title":"Current Title","Version":1}`, nil)
		require.Equal(t, http.StatusOK, first.Code)
		firstBook := decodeBookmarkDTO(t, first)
		require.Equal(t, 2, firstBook.Version)

		// The slow editor submits against version 1.
		w := performV1Update(t, deps, created.ID,
			`{"Title":"Stale Title","Version":1}`, nil)
		require.Equal(t, http.StatusConflict, w.Code)

		var conflictBody map[string]any
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &conflictBody))
		assert.Equal(t, "version_conflict", conflictBody["Code"])
		assert.Equal(t, float64(1), conflictBody["ExpectedVersion"])
		assert.Equal(t, float64(2), conflictBody["CurrentVersion"])
		assert.Contains(t, conflictBody["Error"], "conflict")

		// Bookmark and tags must be untouched by the rejected update.
		stored, exists, err := deps.Database().GetBookmark(ctx, created.ID, "")
		require.NoError(t, err)
		require.True(t, exists)
		assert.Equal(t, 2, stored.Version)
		assert.Equal(t, "Current Title", stored.Title)
		require.Len(t, stored.Tags, 1)
		assert.Equal(t, "keep-tag", stored.Tags[0].Name)
	})

	t.Run("update without version stays compatible and keeps returning new versions", func(t *testing.T) {
		deps := newDeps(t)
		created := createVersionedBookmark(t, deps, "Legacy Client")

		w1 := performV1Update(t, deps, created.ID, `{"Title":"No Precondition One"}`, nil)
		require.Equal(t, http.StatusOK, w1.Code)
		b1 := decodeBookmarkDTO(t, w1)
		assert.Equal(t, 2, b1.Version)

		w2 := performV1Update(t, deps, created.ID, `{"Title":"No Precondition Two"}`, nil)
		require.Equal(t, http.StatusOK, w2.Code)
		b2 := decodeBookmarkDTO(t, w2)
		assert.Equal(t, 3, b2.Version)

		stored, exists, err := deps.Database().GetBookmark(ctx, created.ID, "")
		require.NoError(t, err)
		require.True(t, exists)
		assert.Equal(t, "No Precondition Two", stored.Title)
		assert.Equal(t, 3, stored.Version)
	})

	t.Run("If-Match header carries the precondition", func(t *testing.T) {
		deps := newDeps(t)
		created := createVersionedBookmark(t, deps, "Header Match")

		// Quoted ETag form accepted.
		w1 := performV1Update(t, deps, created.ID, `{"Title":"Header Updated"}`,
			map[string]string{"If-Match": `"1"`})
		require.Equal(t, http.StatusOK, w1.Code)
		assert.Equal(t, 2, decodeBookmarkDTO(t, w1).Version)

		// Weak ETag with the stale version conflicts.
		w2 := performV1Update(t, deps, created.ID, `{"Title":"Header Stale"}`,
			map[string]string{"If-Match": `W/"1"`})
		require.Equal(t, http.StatusConflict, w2.Code)

		// Current weak ETag succeeds and returns version 3.
		w3 := performV1Update(t, deps, created.ID, `{"Title":"Header Updated Again"}`,
			map[string]string{"If-Match": `W/"2"`})
		require.Equal(t, http.StatusOK, w3.Code)
		assert.Equal(t, 3, decodeBookmarkDTO(t, w3).Version)
	})

	t.Run("update after deletion returns 404", func(t *testing.T) {
		deps := newDeps(t)
		created := createVersionedBookmark(t, deps, "Will Be Deleted")

		require.NoError(t, deps.Database().DeleteBookmarks(ctx, created.ID))

		w := performV1Update(t, deps, created.ID,
			`{"Title":"Zombie","Version":1}`, nil)
		require.Equal(t, http.StatusNotFound, w.Code)

		_, exists, err := deps.Database().GetBookmark(ctx, created.ID, "")
		require.NoError(t, err)
		assert.False(t, exists, "deleted bookmark must not be resurrected")
	})

	t.Run("versioned field update preserves existing tags", func(t *testing.T) {
		deps := newDeps(t)
		created := createVersionedBookmark(t, deps, "Tagged Fields",
			model.TagDTO{Tag: model.Tag{Name: "alpha"}},
			model.TagDTO{Tag: model.Tag{Name: "beta"}},
		)

		w := performV1Update(t, deps, created.ID,
			`{"Title":"Tagged Fields Updated","Version":1}`, nil)
		require.Equal(t, http.StatusOK, w.Code)
		assert.Equal(t, 2, decodeBookmarkDTO(t, w).Version)

		stored, exists, err := deps.Database().GetBookmark(ctx, created.ID, "")
		require.NoError(t, err)
		require.True(t, exists)
		assert.Equal(t, "Tagged Fields Updated", stored.Title)
		assert.ElementsMatch(t, []string{"alpha", "beta"}, []string{stored.Tags[0].Name, stored.Tags[1].Name})
	})

	t.Run("expected_version snake case alias is accepted", func(t *testing.T) {
		deps := newDeps(t)
		created := createVersionedBookmark(t, deps, "Alias")

		w := performV1Update(t, deps, created.ID,
			`{"Title":"Alias Updated","expected_version":1}`, nil)
		require.Equal(t, http.StatusOK, w.Code)
		assert.Equal(t, 2, decodeBookmarkDTO(t, w).Version)
	})
}
