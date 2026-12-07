package http

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-shiori/shiori/internal/model"
	"github.com/go-shiori/shiori/internal/testutil"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/require"
)

// rlRequest performs an HTTP request against the registered mux. It never
// calls t.FailNow from goroutines; assertions stay in the test goroutine.
func rlRequest(mux http.Handler, method, path, token string, body any, setNewFormat bool) *httptest.ResponseRecorder {
	var reader io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		reader = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, path, reader)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if setNewFormat {
		req.Header.Set("X-Shiori-Response-Format", "new")
	}
	if token != "" {
		req.Header.Set(model.AuthorizationHeader, model.AuthorizationTokenType+" "+token)
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	return w
}

func rlDecode[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	var out T
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out), "response body: %s", w.Body.String())
	return out
}

// TestReadingListCuratedScenario is the acceptance check for the public reading
// list feature, mirroring the required workflow:
//  1. three existing bookmarks are curated into one stable public list;
//  2. one bookmark is switched to private and must disappear from every
//     anonymous list projection (JSON and server-rendered HTML) without any
//     title / excerpt / URL / thumbnail / archive leakage;
//  3. two editors reorder concurrently from the same version: exactly one
//     edit wins, the stale edit is rejected with a version conflict, and the
//     loser retries on the fresh version;
//  4. the anonymous view follows the final curated order with private entries
//     filtered; deleting a bookmark removes it through the cascade and the old
//     per-bookmark public entry points keep working for still-public books.
func TestReadingListCuratedScenario(t *testing.T) {
	logger := logrus.New()
	logger.SetLevel(logrus.WarnLevel)
	ctx := context.Background()

	cfg, deps := testutil.GetTestConfigurationAndDependencies(t, ctx, logger)
	server := NewHttpServer(logger)
	srv, err := server.Setup(cfg, deps)
	require.NoError(t, err)
	mux := srv.mux

	// Two distinct editors, each with their own account and token.
	editorToken := func(username string) string {
		account, err := deps.Domains().Accounts().CreateAccount(ctx, model.AccountDTO{
			Username: username,
			Password: "editor-pass-123",
			Owner:    model.Ptr(true),
		})
		require.NoError(t, err)
		token, err := deps.Domains().Auth().CreateTokenForAccount(account, time.Now().Add(time.Hour))
		require.NoError(t, err)
		return token
	}
	tokenA := editorToken("editor-alice")
	tokenB := editorToken("editor-bob")

	// Three existing bookmarks with unique, searchable secret markers.
	books := []model.BookmarkDTO{
		{
			URL: "https://research.example.org/alpha-paper", Title: "Alpha Paper — public research entry",
			Excerpt: "alpha excerpt marker ALPHA-EXCERPT", Public: 1,
		},
		{
			URL: "https://research.example.org/beta-secret", Title: "Beta Paper SECRET-BETA-TITLE",
			Excerpt: "SECRET-BETA-EXCERPT-MARKER", Public: 1,
		},
		{
			URL: "https://research.example.org/gamma-paper", Title: "Gamma Paper — public research entry",
			Excerpt: "gamma excerpt marker GAMMA-EXCERPT", Public: 1,
		},
	}
	saved, err := deps.Database().SaveBookmarks(ctx, true, books...)
	require.NoError(t, err)
	require.Len(t, saved, 3)
	b1, b2, b3 := saved[0].ID, saved[1].ID, saved[2].ID
	t.Logf("bookmark ids: alpha=%d beta=%d gamma=%d", b1, b2, b3)

	// Give every bookmark a thumbnail file and an archive file on disk so the
	// privacy assertions would catch asset-URL leakage too.
	for _, b := range saved {
		require.NoError(t, os.MkdirAll(filepath.Join(cfg.Storage.DataDir, "thumb"), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(cfg.Storage.DataDir, "thumb", fmt.Sprintf("%d", b.ID)),
			[]byte("FAKE-THUMBNAIL-BYTES-FOR-"+b.Title), 0o644))
		require.NoError(t, os.MkdirAll(filepath.Join(cfg.Storage.DataDir, "archive"), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(cfg.Storage.DataDir, "archive", fmt.Sprintf("%d", b.ID)),
			[]byte("FAKE-ARCHIVE-BYTES-FOR-"+b.Title), 0o644))
	}

	const slug = "research-notes"
	secretBetaTitle := "SECRET-BETA-TITLE"
	secretBetaExcerpt := "SECRET-BETA-EXCERPT-MARKER"
	secretBetaURL := "https://research.example.org/beta-secret"

	// ---- Step 1: create the stable public list with the three bookmarks ----
	w := rlRequest(mux, http.MethodPost, "/api/v1/reading-lists", tokenA, map[string]any{
		"title":        "Public Research Reading List",
		"description":  "A curated order of public research materials.",
		"slug":         slug,
		"bookmark_ids": []int{b1, b2, b3},
	}, true)
	require.Equal(t, http.StatusCreated, w.Code, "create list: %s", w.Body.String())
	list := rlDecode[model.ReadingListDetail](t, w)
	listID := list.ID
	require.Equal(t, slug, list.Slug)
	require.Equal(t, 1, list.Version)
	require.Equal(t, []int{b1, b2, b3}, rlItemIDs(list.Items))

	// The editor detail exposes all three, including the (still public) beta.
	w = rlRequest(mux, http.MethodGet, fmt.Sprintf("/api/v1/reading-lists/%d", listID), tokenA, nil, true)
	require.Equal(t, http.StatusOK, w.Code)
	detail := rlDecode[model.ReadingListDetail](t, w)
	require.Len(t, detail.Items, 3)

	// ---- Step 2: anonymous visibility while all three are public ----
	w = rlRequest(mux, http.MethodGet, "/api/v1/public/reading-lists/"+slug, "", nil, true)
	require.Equal(t, http.StatusOK, w.Code)
	pub := rlDecode[model.PublicReadingList](t, w)
	require.Equal(t, []int{b1, b2, b3}, rlPublicItemIDs(pub.Items))
	for _, item := range pub.Items {
		require.NotEmpty(t, item.Title)
		require.NotEmpty(t, item.ImageURL, "thumbnail URL should be enriched for %d", item.ID)
		require.True(t, item.HasArchive)
	}

	htmlBefore := rlRequest(mux, http.MethodGet, "/lists/"+slug, "", nil, false)
	require.Equal(t, http.StatusOK, htmlBefore.Code)
	htmlBeforeStr := htmlBefore.Body.String()
	require.Contains(t, htmlBeforeStr, books[0].Title)
	require.Contains(t, htmlBeforeStr, secretBetaTitle)
	require.Contains(t, htmlBeforeStr, books[2].Title)
	require.Contains(t, htmlBeforeStr, fmt.Sprintf("/bookmark/%d/thumb", b2))

	// Public index reports three visible entries.
	w = rlRequest(mux, http.MethodGet, "/api/v1/public/reading-lists", "", nil, true)
	require.Equal(t, http.StatusOK, w.Code)
	indexResp := rlDecode[struct {
		Lists []model.PublicReadingListSummary `json:"lists"`
	}](t, w)
	require.Len(t, indexResp.Lists, 1)
	require.Equal(t, 3, indexResp.Lists[0].PublicItemCount)

	// The reader-facing index page and the editor shell + asset are served.
	require.Equal(t, http.StatusOK, rlRequest(mux, http.MethodGet, "/lists", "", nil, false).Code)
	managePage := rlRequest(mux, http.MethodGet, "/manage/reading-lists", "", nil, false)
	require.Equal(t, http.StatusOK, managePage.Code)
	require.Contains(t, managePage.Body.String(), "reading-lists-manage.js")
	manageJS := rlRequest(mux, http.MethodGet, "/assets/js/reading-lists-manage.js", "", nil, false)
	require.Equal(t, http.StatusOK, manageJS.Code)
	require.Contains(t, manageJS.Body.String(), "/api/v1/reading-lists")

	// ---- Step 3: switch beta to private through the real bookmark API ----
	beta, err := deps.Domains().Bookmarks().GetBookmark(ctx, model.DBID(b2))
	require.NoError(t, err)
	beta.Public = 0
	w = rlRequest(mux, http.MethodPut, "/api/bookmarks", tokenA, beta, true)
	require.Equal(t, http.StatusOK, w.Code, "make beta private via legacy API: %s", w.Body.String())

	// Confirm the flag really changed in the database.
	updatedBeta, exists, err := deps.Database().GetBookmark(ctx, b2, "")
	require.NoError(t, err)
	require.True(t, exists)
	require.Equal(t, 0, updatedBeta.Public)

	// ---- Step 4: anonymous visibility after beta is private ----
	w = rlRequest(mux, http.MethodGet, "/api/v1/public/reading-lists/"+slug, "", nil, true)
	require.Equal(t, http.StatusOK, w.Code)
	pubAfterPrivate := rlDecode[model.PublicReadingList](t, w)
	// The private entry is projected out entirely; visible order keeps alpha, gamma.
	require.Equal(t, []int{b1, b3}, rlPublicItemIDs(pubAfterPrivate.Items))
	require.Equal(t, []int{0, 2}, rlPublicPositions(pubAfterPrivate.Items),
		"curated positions must survive the filtered middle entry")

	// No leakage of the private bookmark's metadata anywhere in the JSON.
	rawPub := w.Body.String()
	require.NotContains(t, rawPub, secretBetaTitle)
	require.NotContains(t, rawPub, secretBetaExcerpt)
	require.NotContains(t, rawPub, secretBetaURL)
	require.NotContains(t, rawPub, fmt.Sprintf(`"id":%d`, b2))
	require.NotContains(t, rawPub, fmt.Sprintf("bookmark/%d", b2))
	for _, item := range pubAfterPrivate.Items {
		require.NotEqual(t, b2, item.ID)
	}

	// Server-rendered page has the same privacy boundary.
	htmlAfter := rlRequest(mux, http.MethodGet, "/lists/"+slug, "", nil, false)
	require.Equal(t, http.StatusOK, htmlAfter.Code)
	htmlAfterStr := htmlAfter.Body.String()
	require.Contains(t, htmlAfterStr, books[0].Title)
	require.Contains(t, htmlAfterStr, books[2].Title)
	require.NotContains(t, htmlAfterStr, secretBetaTitle)
	require.NotContains(t, htmlAfterStr, secretBetaExcerpt)
	require.NotContains(t, htmlAfterStr, secretBetaURL)
	require.NotContains(t, htmlAfterStr, fmt.Sprintf("/bookmark/%d/", b2),
		"private bookmark must not appear via content/thumb/archive links in the list page")
	// Visible entries still link to the unchanged old public entries/assets.
	require.Contains(t, htmlAfterStr, fmt.Sprintf("/bookmark/%d/content", b1))
	require.Contains(t, htmlAfterStr, fmt.Sprintf("/bookmark/%d/content", b3))
	require.Contains(t, htmlAfterStr, fmt.Sprintf("/bookmark/%d/thumb", b1))
	require.Contains(t, htmlAfterStr, fmt.Sprintf("/bookmark/%d/thumb", b3))

	// Public index count dropped to two.
	w = rlRequest(mux, http.MethodGet, "/api/v1/public/reading-lists", "", nil, true)
	indexResp = rlDecode[struct {
		Lists []model.PublicReadingListSummary `json:"lists"`
	}](t, w)
	require.Equal(t, 2, indexResp.Lists[0].PublicItemCount)

	// Old per-bookmark public entry points are unchanged: public books still
	// render and serve their thumbnail; the now-private beta redirects
	// anonymous readers to login for content, thumbnail and archive.
	w = rlRequest(mux, http.MethodGet, fmt.Sprintf("/bookmark/%d/content", b1), "", nil, false)
	require.Equal(t, http.StatusOK, w.Code)
	require.Contains(t, w.Body.String(), books[0].Title)

	w = rlRequest(mux, http.MethodGet, fmt.Sprintf("/bookmark/%d/thumb", b1), "", nil, false)
	require.Equal(t, http.StatusOK, w.Code)
	require.Contains(t, w.Body.String(), "FAKE-THUMBNAIL-BYTES")

	for _, path := range []string{
		fmt.Sprintf("/bookmark/%d/content", b2),
		fmt.Sprintf("/bookmark/%d/thumb", b2),
		fmt.Sprintf("/bookmark/%d/archive", b2),
	} {
		w = rlRequest(mux, http.MethodGet, path, "", nil, false)
		require.Equal(t, http.StatusFound, w.Code, "private bookmark %s must redirect anonymous users", path)
		require.Contains(t, w.Header().Get("Location"), "dst=")
	}

	// Editors can still open the private bookmark through the old entry.
	w = rlRequest(mux, http.MethodGet, fmt.Sprintf("/bookmark/%d/content", b2), tokenA, nil, false)
	require.Equal(t, http.StatusOK, w.Code, "authenticated editor should still see private bookmark content")

	// ---- Step 5: two editors reorder concurrently from version 1 ----
	// Alice moves beta to the front (publicly the visible order stays alpha then gamma).
	aliceOrder := []int{b2, b1, b3}
	// Bob puts gamma first (publicly the visible order becomes gamma then alpha).
	bobOrder := []int{b3, b2, b1}

	type raceResult struct {
		who  string
		code int
		body map[string]any
	}
	var wg sync.WaitGroup
	start := make(chan struct{})
	resultsCh := make(chan raceResult, 2)

	race := func(who, token string, order []int) {
		defer wg.Done()
		<-start
		rec := rlRequest(mux, http.MethodPut, fmt.Sprintf("/api/v1/reading-lists/%d/items", listID),
			token, map[string]any{"version": 1, "bookmark_ids": order}, true)
		var body map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		resultsCh <- raceResult{who: who, code: rec.Code, body: body}
	}
	wg.Add(2)
	go race("alice", tokenA, aliceOrder)
	go race("bob", tokenB, bobOrder)
	close(start)
	wg.Wait()
	close(resultsCh)

	var winners, losers []raceResult
	for r := range resultsCh {
		t.Logf("concurrent reorder %s -> HTTP %d", r.who, r.code)
		if r.code == http.StatusOK {
			winners = append(winners, r)
		} else {
			losers = append(losers, r)
		}
	}
	require.Len(t, winners, 1, "exactly one concurrent reorder must win")
	require.Len(t, losers, 1, "the stale concurrent reorder must be rejected")
	conflict := losers[0]
	require.Equal(t, http.StatusConflict, conflict.code)
	require.Equal(t, float64(2), conflict.body["currentVersion"],
		"conflict response must report the new current version")
	require.Equal(t, float64(1), conflict.body["expectedVersion"])

	winner := winners[0]
	// Decode the winner body directly.
	winnerRaw, _ := json.Marshal(winner.body)
	var winnerList model.ReadingListDetail
	require.NoError(t, json.Unmarshal(winnerRaw, &winnerList))
	require.Equal(t, 2, winnerList.Version)

	winnerOrder := rlItemIDs(winnerList.Items)
	var loserOrder []int
	var loserToken string
	if winner.who == "alice" {
		require.Equal(t, aliceOrder, winnerOrder)
		loserOrder, loserToken = bobOrder, tokenB
	} else {
		require.Equal(t, bobOrder, winnerOrder)
		loserOrder, loserToken = aliceOrder, tokenA
	}

	// The losing editor reloads the fresh version (2) and retries its order.
	w = rlRequest(mux, http.MethodPut, fmt.Sprintf("/api/v1/reading-lists/%d/items", listID),
		loserToken, map[string]any{"version": 2, "bookmark_ids": loserOrder}, true)
	require.Equal(t, http.StatusOK, w.Code, "retry with fresh version must succeed: %s", w.Body.String())
	finalList := rlDecode[model.ReadingListDetail](t, w)
	require.Equal(t, 3, finalList.Version)
	require.Equal(t, loserOrder, rlItemIDs(finalList.Items), "final curated order must be the retried editor's order")

	// A stale retry against version 1 is still rejected.
	w = rlRequest(mux, http.MethodPut, fmt.Sprintf("/api/v1/reading-lists/%d/items", listID),
		tokenA, map[string]any{"version": 1, "bookmark_ids": loserOrder}, true)
	require.Equal(t, http.StatusConflict, w.Code)
	var conflictBody map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &conflictBody))
	require.Equal(t, float64(3), conflictBody["currentVersion"])

	// Duplicate ids are a 400 and must not bump the version.
	w = rlRequest(mux, http.MethodPut, fmt.Sprintf("/api/v1/reading-lists/%d/items", listID),
		tokenA, map[string]any{"version": 3, "bookmark_ids": []int{b1, b1}}, true)
	require.Equal(t, http.StatusBadRequest, w.Code)

	// ---- Step 6: anonymous order after the reconciled concurrent edits ----
	w = rlRequest(mux, http.MethodGet, "/api/v1/public/reading-lists/"+slug, "", nil, true)
	require.Equal(t, http.StatusOK, w.Code)
	finalPublic := rlDecode[model.PublicReadingList](t, w)
	expectedVisible := rlFilterPublic(loserOrder, map[int]bool{b2: false, b1: true, b3: true})
	require.Equal(t, expectedVisible, rlPublicItemIDs(finalPublic.Items),
		"anonymous list must follow the final curated order with the private entry removed")

	finalHTML := rlRequest(mux, http.MethodGet, "/lists/"+slug, "", nil, false).Body.String()
	require.NotContains(t, finalHTML, secretBetaTitle)
	require.NotContains(t, finalHTML, fmt.Sprintf("/bookmark/%d/", b2))
	// Card order in the rendered page matches the expected visible sequence.
	firstOccurrence := func(id int) int {
		return strings.Index(finalHTML, fmt.Sprintf("/bookmark/%d/content", id))
	}
	for i := 1; i < len(expectedVisible); i++ {
		require.Less(t, firstOccurrence(expectedVisible[i-1]), firstOccurrence(expectedVisible[i]),
			"rendered cards must be in curated order")
	}

	// ---- Step 7: delete gamma; cascade removes its list membership and all
	// traces from the anonymous projections ----
	w = rlRequest(mux, http.MethodDelete, "/api/bookmarks", tokenA, []int{b3}, true)
	require.Equal(t, http.StatusOK, w.Code, "delete gamma via legacy API: %s", w.Body.String())

	rows, err := deps.Database().GetReadingListItems(ctx, listID)
	require.NoError(t, err)
	var remainingRows []int
	for _, row := range rows {
		remainingRows = append(remainingRows, row.BookmarkID)
	}
	require.NotContains(t, remainingRows, b3, "deleted bookmark membership must cascade away")
	expectedAfterDelete := rlFilterOut(loserOrder, b3)
	require.Equal(t, expectedAfterDelete, remainingRows)

	w = rlRequest(mux, http.MethodGet, "/api/v1/public/reading-lists/"+slug, "", nil, true)
	require.Equal(t, http.StatusOK, w.Code)
	afterDelete := rlDecode[model.PublicReadingList](t, w)
	// Only alpha remains visible: beta is private, gamma is deleted.
	require.Equal(t, []int{b1}, rlPublicItemIDs(afterDelete.Items))
	rawAfterDelete := w.Body.String()
	require.NotContains(t, rawAfterDelete, books[2].Title)
	require.NotContains(t, rawAfterDelete, books[2].URL)
	require.NotContains(t, rawAfterDelete, secretBetaTitle)

	htmlAfterDelete := rlRequest(mux, http.MethodGet, "/lists/"+slug, "", nil, false).Body.String()
	require.Contains(t, htmlAfterDelete, books[0].Title)
	require.NotContains(t, htmlAfterDelete, books[2].Title)
	require.NotContains(t, htmlAfterDelete, fmt.Sprintf("/bookmark/%d/", b3))
	require.NotContains(t, htmlAfterDelete, fmt.Sprintf("/bookmark/%d/", b2))

	// The deleted bookmark's old entry is gone (404).
	w = rlRequest(mux, http.MethodGet, fmt.Sprintf("/bookmark/%d/content", b3), "", nil, false)
	require.Equal(t, http.StatusNotFound, w.Code)

	// ---- Step 8: authorization and not-found checks ----
	w = rlRequest(mux, http.MethodPost, "/api/v1/reading-lists", "", map[string]any{
		"title": "should be rejected",
	}, true)
	require.Equal(t, http.StatusUnauthorized, w.Code)

	w = rlRequest(mux, http.MethodPut, fmt.Sprintf("/api/v1/reading-lists/%d/items", listID), "",
		map[string]any{"version": 3, "bookmark_ids": []int{b1}}, true)
	require.Equal(t, http.StatusUnauthorized, w.Code)

	w = rlRequest(mux, http.MethodGet, "/api/v1/public/reading-lists/does-not-exist", "", nil, true)
	require.Equal(t, http.StatusNotFound, w.Code)

	w = rlRequest(mux, http.MethodGet, "/api/v1/reading-lists/999999", tokenA, nil, true)
	require.Equal(t, http.StatusNotFound, w.Code)

	// The list itself still exists and the editor view reflects the cascade.
	finalDetail, err := deps.Domains().ReadingLists().GetDetail(ctx, listID)
	require.NoError(t, err)
	require.Equal(t, 3, finalDetail.Version, "bookmark deletion must not rewrite list version")
	require.Equal(t, rlFilterOut(loserOrder, b3), rlItemIDs(finalDetail.Items),
		"editor view keeps the private beta in its curated position but loses the deleted gamma")
}

// rlItemIDs extracts bookmark ids from an editor detail in order.
func rlItemIDs(items []model.ReadingListItem) []int {
	ids := make([]int, 0, len(items))
	for _, item := range items {
		ids = append(ids, item.Bookmark.ID)
	}
	return ids
}

// rlPublicItemIDs extracts bookmark ids from a public projection in order.
func rlPublicItemIDs(items []model.PublicReadingListItem) []int {
	ids := make([]int, 0, len(items))
	for _, item := range items {
		ids = append(ids, item.ID)
	}
	return ids
}

func rlPublicPositions(items []model.PublicReadingListItem) []int {
	positions := make([]int, 0, len(items))
	for _, item := range items {
		positions = append(positions, item.Position)
	}
	return positions
}

// rlFilterPublic keeps ids whose visibility flag is true, preserving order.
func rlFilterPublic(order []int, public map[int]bool) []int {
	out := make([]int, 0, len(order))
	for _, id := range order {
		if public[id] {
			out = append(out, id)
		}
	}
	return out
}

// rlFilterOut removes a single id while preserving order.
func rlFilterOut(order []int, removed int) []int {
	out := make([]int, 0, len(order))
	for _, id := range order {
		if id != removed {
			out = append(out, id)
		}
	}
	return out
}
