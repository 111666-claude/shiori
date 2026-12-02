package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"testing"

	"github.com/go-shiori/shiori/internal/model"
	"github.com/go-shiori/shiori/internal/testutil"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// performLegacyUpdate invokes the legacy PUT /api/bookmarks handler (the
// endpoint that updates title and tags in a single atomic save) with a real
// admin session.
func performLegacyUpdate(t *testing.T, deps model.Dependencies, legacy *LegacyHandler, account *model.AccountDTO, body any) (int, map[string]any, model.BookmarkDTO) {
	t.Helper()

	raw, err := json.Marshal(body)
	require.NoError(t, err)

	c, w := testutil.NewTestWebContextWithMethod(http.MethodPut, "/api/bookmarks", testutil.WithBody(string(raw)))
	c.SetAccount(account)
	SetFakeAuthorizationHeader(t, deps, c)

	legacy.HandleUpdateBookmark(deps, c)

	var bodyMap map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &bodyMap)

	var bookmark model.BookmarkDTO
	_ = json.Unmarshal(w.Body.Bytes(), &bookmark)

	return w.Code, bodyMap, bookmark
}

func TestLegacyUpdateBookmarkVersioning(t *testing.T) {
	logger := logrus.New()
	ctx := context.Background()
	_, deps := testutil.GetTestConfigurationAndDependencies(t, ctx, logger)
	legacy := NewLegacyHandler(deps)

	account, err := deps.Domains().Accounts().CreateAccount(ctx, model.AccountDTO{
		Username: "legacy-version-admin",
		Password: "password",
		Owner:    model.Ptr(true),
	})
	require.NoError(t, err)

	createLegacyBookmark := func(title, tagName string) model.BookmarkDTO {
		bm := testutil.GetValidBookmark()
		bm.Title = title
		bm.Tags = []model.TagDTO{{Tag: model.Tag{Name: tagName}}}
		saved, err := deps.Database().SaveBookmarks(ctx, true, *bm)
		require.NoError(t, err)
		require.Len(t, saved, 1)
		return saved[0]
	}

	t.Run("matched version updates title and tags atomically and returns new version", func(t *testing.T) {
		created := createLegacyBookmark("Legacy Original", "old-legacy-tag")
		require.Equal(t, 1, created.Version)

		request := model.BookmarkDTO{
			Bookmark: model.Bookmark{
				ID:      created.ID,
				URL:     created.URL,
				Title:   "Legacy Updated Title",
				Version: 1, // client-read version, serialized as "Version"
			},
			// The legacy endpoint treats request.Tags as the desired tag set:
			// the existing "old-legacy-tag" is not listed, so the handler marks
			// its association for deletion; the new name is created and linked.
			Tags: []model.TagDTO{
				{Tag: model.Tag{Name: "new-legacy-tag"}},
			},
		}

		code, bodyMap, updated := performLegacyUpdate(t, deps, legacy, account, request)
		require.Equal(t, http.StatusOK, code, "body: %v", bodyMap)
		assert.Equal(t, "Legacy Updated Title", updated.Title)
		assert.Equal(t, 2, updated.Version, "success response must include the new version")

		stored, exists, err := deps.Database().GetBookmark(ctx, created.ID, "")
		require.NoError(t, err)
		require.True(t, exists)
		assert.Equal(t, 2, stored.Version)
		assert.Equal(t, "Legacy Updated Title", stored.Title)
		require.Len(t, stored.Tags, 1, "tag replacement must be persisted atomically")
		assert.Equal(t, "new-legacy-tag", stored.Tags[0].Name)
	})

	t.Run("stale version conflicts and leaves title and tags unchanged", func(t *testing.T) {
		created := createLegacyBookmark("Conflict Legacy", "keep-legacy-tag")

		// First editor commits version 1 -> 2 and replaces keep-legacy-tag
		// with first-legacy-tag by submitting the desired tag set.
		firstReq := model.BookmarkDTO{
			Bookmark: model.Bookmark{ID: created.ID, URL: created.URL, Title: "First Legacy Wins", Version: 1},
			Tags:     []model.TagDTO{{Tag: model.Tag{Name: "first-legacy-tag"}}},
		}
		code, _, first := performLegacyUpdate(t, deps, legacy, account, firstReq)
		require.Equal(t, http.StatusOK, code)
		require.Equal(t, 2, first.Version)

		// Second editor submits against the stale version 1 with a different
		// title and tag set.
		staleReq := model.BookmarkDTO{
			Bookmark: model.Bookmark{ID: created.ID, URL: created.URL, Title: "Second Legacy Loses", Version: 1},
			Tags:     []model.TagDTO{{Tag: model.Tag{Name: "intruder-legacy-tag"}}},
		}
		code, bodyMap, _ := performLegacyUpdate(t, deps, legacy, account, staleReq)
		require.Equal(t, http.StatusConflict, code)
		assert.Equal(t, "version_conflict", bodyMap["Code"])
		assert.Equal(t, float64(1), bodyMap["ExpectedVersion"])
		assert.Equal(t, float64(2), bodyMap["CurrentVersion"])

		stored, exists, err := deps.Database().GetBookmark(ctx, created.ID, "")
		require.NoError(t, err)
		require.True(t, exists)
		assert.Equal(t, 2, stored.Version)
		assert.Equal(t, "First Legacy Wins", stored.Title)
		require.Len(t, stored.Tags, 1)
		assert.Equal(t, "first-legacy-tag", stored.Tags[0].Name)
	})

	t.Run("request without version stays compatible", func(t *testing.T) {
		created := createLegacyBookmark("Old Client", "old-client-tag")

		oldClientReq := model.BookmarkDTO{
			Bookmark: model.Bookmark{ID: created.ID, URL: created.URL, Title: "Old Client Update"},
			Tags:     []model.TagDTO{{Tag: model.Tag{Name: "old-client-tag"}}},
		}
		code, bodyMap, updated := performLegacyUpdate(t, deps, legacy, account, oldClientReq)
		require.Equal(t, http.StatusOK, code, "body: %v", bodyMap)
		assert.Equal(t, "Old Client Update", updated.Title)
		assert.Equal(t, 2, updated.Version, "unconditional update still returns the new version")
	})

	t.Run("update after deletion returns 404", func(t *testing.T) {
		created := createLegacyBookmark("Deleted Legacy", "deleted-legacy-tag")
		require.NoError(t, deps.Database().DeleteBookmarks(ctx, created.ID))

		req := model.BookmarkDTO{
			Bookmark: model.Bookmark{ID: created.ID, URL: created.URL, Title: "Zombie Legacy", Version: 1},
			Tags:     []model.TagDTO{{Tag: model.Tag{Name: "zombie-legacy-tag"}}},
		}
		code, bodyMap, _ := performLegacyUpdate(t, deps, legacy, account, req)
		require.Equal(t, http.StatusNotFound, code, "body: %v", bodyMap)

		_, exists, err := deps.Database().GetBookmark(ctx, created.ID, "")
		require.NoError(t, err)
		assert.False(t, exists, "deleted bookmark must not be resurrected")
	})

	t.Run("If-Match header precondition is honored", func(t *testing.T) {
		created := createLegacyBookmark("Header Legacy", "header-legacy-tag")

		body := `{"ID":` + strconv.Itoa(created.ID) + `,"URL":` + quoteJSON(created.URL) +
			`,"Title":"Header Legacy Update"}`
		c, w := testutil.NewTestWebContextWithMethod(http.MethodPut, "/api/bookmarks",
			testutil.WithBody(body),
			testutil.WithHeader("If-Match", `"1"`),
		)
		c.SetAccount(account)
		SetFakeAuthorizationHeader(t, deps, c)
		legacy.HandleUpdateBookmark(deps, c)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())

		var updated model.BookmarkDTO
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &updated))
		assert.Equal(t, 2, updated.Version)
	})
}

// quoteJSON encodes a string as a JSON string literal.
func quoteJSON(s string) string {
	b, err := json.Marshal(s)
	if err != nil {
		return `""`
	}
	return string(b)
}
