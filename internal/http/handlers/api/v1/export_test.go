package api_v1

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/PuerkitoBio/goquery"
	"github.com/go-shiori/shiori/internal/model"
	"github.com/go-shiori/shiori/internal/testutil"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/require"
)

// parseExportedBookmarks parses a Netscape export body the same way
// internal/cmd/import.go does and returns DTOs ready to be saved into a
// database (the export->import acceptance loop).
func parseExportedBookmarks(t *testing.T, body []byte) []model.BookmarkDTO {
	t.Helper()

	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(body))
	require.NoError(t, err)

	bookmarks := []model.BookmarkDTO{}
	doc.Find("dt>a").Each(func(_ int, a *goquery.Selection) {
		title := a.Text()
		url, _ := a.Attr("href")
		strTags, _ := a.Attr("tags")

		dateStr, exists := a.Attr("last_modified")
		if !exists {
			dateStr, _ = a.Attr("add_date")
		}

		tags := []model.TagDTO{}
		for _, strTag := range strings.Split(strTags, ",") {
			strTag = strings.TrimSpace(strTag)
			if strTag != "" {
				tags = append(tags, model.TagDTO{Tag: model.Tag{Name: strTag}})
			}
		}

		modifiedAt := ""
		if dateStr != "" {
			ts, err := strconv.ParseInt(dateStr, 10, 64)
			require.NoError(t, err)
			modifiedAt = time.Unix(ts, 0).UTC().Format(model.DatabaseDateFormat)
		}

		bookmarks = append(bookmarks, model.BookmarkDTO{
			Bookmark: model.Bookmark{
				URL:        url,
				Title:      title,
				ModifiedAt: modifiedAt,
			},
			Tags: tags,
		})
	})

	return bookmarks
}

func bookmarkSignature(b model.BookmarkDTO) string {
	tags := make([]string, 0, len(b.Tags))
	for _, tag := range b.Tags {
		tags = append(tags, tag.Name)
	}
	sort.Strings(tags)
	return b.URL + "\x00" + b.Title + "\x00" + strings.Join(tags, ",")
}

// storedSignatures reads all bookmarks (id ascending) and returns their
// normalized content signatures.
func storedSignatures(t *testing.T, deps model.Dependencies) []string {
	t.Helper()
	ctx := context.Background()
	bookmarks, err := deps.Database().GetBookmarks(ctx, model.DBGetBookmarksOptions{
		OrderMethod: model.DefaultOrder,
	})
	require.NoError(t, err)

	sigs := make([]string, 0, len(bookmarks))
	for _, b := range bookmarks {
		sigs = append(sigs, bookmarkSignature(b))
	}
	return sigs
}

func TestParseExportOptions(t *testing.T) {
	tests := []struct {
		name         string
		target       string
		wantKeyword  string
		wantTags     []string
		wantExcluded []string
	}{
		{
			name:         "no filters",
			target:       "/api/v1/bookmarks/export",
			wantTags:     nil,
			wantExcluded: nil,
		},
		{
			name:         "keyword and tags",
			target:       "/api/v1/bookmarks/export?keyword=golang&tags=go,web",
			wantKeyword:  "golang",
			wantTags:     []string{"go", "web"},
			wantExcluded: nil,
		},
		{
			name:         "exclude tags and empty entries dropped",
			target:       "/api/v1/bookmarks/export?tags=alpha,,beta,&exclude=gamma,",
			wantTags:     []string{"alpha", "beta"},
			wantExcluded: []string{"gamma"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tt.target, nil)
			opts := ParseExportOptions(req)
			require.Equal(t, tt.wantKeyword, opts.Keyword)
			require.Equal(t, tt.wantTags, opts.Tags)
			require.Equal(t, tt.wantExcluded, opts.ExcludedTags)
			// Export must never paginate and must use the stable id order.
			require.Equal(t, 0, opts.Limit)
			require.Equal(t, model.DefaultOrder, opts.OrderMethod)
		})
	}
}

func TestHandleExportBookmarks_RequiresAuthentication(t *testing.T) {
	logger := logrus.New()
	_, deps := testutil.GetTestConfigurationAndDependencies(t, context.Background(), logger)

	w := testutil.PerformRequest(
		deps,
		HandleExportBookmarks,
		http.MethodGet,
		"/api/v1/bookmarks/export",
	)
	require.Equal(t, http.StatusUnauthorized, w.Code)
	require.Contains(t, w.Body.String(), "Authentication required")
}

func TestHandleExportBookmarks_EmptyCollection(t *testing.T) {
	logger := logrus.New()
	_, deps := testutil.GetTestConfigurationAndDependencies(t, context.Background(), logger)

	w := testutil.PerformRequest(
		deps,
		HandleExportBookmarks,
		http.MethodGet,
		"/api/v1/bookmarks/export",
		testutil.WithFakeUser(),
	)

	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, "text/html; charset=utf-8", w.Header().Get("Content-Type"))
	require.Contains(t, w.Header().Get("Content-Disposition"), `attachment; filename="shiori-bookmarks.html"`)
	require.Equal(t, "no-store", w.Header().Get("Cache-Control"))

	body := w.Body.Bytes()
	require.Contains(t, string(body), "<!DOCTYPE NETSCAPE-Bookmark-file-1>")
	require.Contains(t, string(body), "</DL>")

	entries := parseExportedBookmarks(t, body)
	require.Empty(t, entries)
}

// TestHandleExportBookmarks_FixedSetExportImport is the acceptance test for
// the feature: a fixed bookmark set (including injection/special-character
// payloads) is exported over HTTP and the result is re-imported into a fresh
// database. The re-imported set must match the original stored set exactly,
// with no extra entries.
func TestHandleExportBookmarks_FixedSetExportImport(t *testing.T) {
	logger := logrus.New()
	ctx := context.Background()

	// Source database with the fixed set.
	_, sourceDeps := testutil.GetTestConfigurationAndDependencies(t, ctx, logger)
	fixed := testutil.FixedExportBookmarks()
	saved, err := sourceDeps.Database().SaveBookmarks(ctx, true, fixed...)
	require.NoError(t, err)
	require.Len(t, saved, len(fixed))

	// Canonical state of the source database after tag normalization.
	wantSignatures := storedSignatures(t, sourceDeps)
	require.Len(t, wantSignatures, len(fixed))

	// Export through the HTTP handler as a logged-in user.
	w := testutil.PerformRequest(
		sourceDeps,
		HandleExportBookmarks,
		http.MethodGet,
		"/api/v1/bookmarks/export",
		testutil.WithFakeUser(),
	)
	require.Equal(t, http.StatusOK, w.Code, "export should succeed: %s", w.Body.String())
	require.Equal(t, "text/html; charset=utf-8", w.Header().Get("Content-Type"))
	require.Contains(t, w.Header().Get("Content-Disposition"), "attachment")

	body := w.Body.Bytes()
	exported := string(body)

	// The document must be complete (header + closing tag).
	require.True(t, strings.HasPrefix(exported, "<!DOCTYPE NETSCAPE-Bookmark-file-1>"))
	require.True(t, strings.HasSuffix(exported, "</DL>\n"))

	// Injection safety: exactly one anchor per seeded bookmark, and the forged
	// "injected" URL must never be emitted as a real entry.
	parsedEntries := parseExportedBookmarks(t, body)
	require.Len(t, parsedEntries, len(fixed), "export must contain exactly the fixed set, no injected entries")
	for _, entry := range parsedEntries {
		require.NotEqual(t, "https://injected.example/extra", entry.URL)
	}
	require.NotContains(t, exported, `<A HREF="https://injected.example/extra">`)
	require.NotContains(t, exported, "<script>alert(1)</script>")

	// Stable order: the exported URLs must follow source id-ascending order.
	sourceBookmarks, err := sourceDeps.Database().GetBookmarks(ctx, model.DBGetBookmarksOptions{
		OrderMethod: model.DefaultOrder,
	})
	require.NoError(t, err)
	require.Len(t, sourceBookmarks, len(fixed))
	for i, b := range sourceBookmarks {
		require.Equal(t, b.URL, parsedEntries[i].URL, "export order must be stable id-ascending")
	}

	// Re-import the exported document into a fresh, empty database using the
	// same parsing/normalization path as the CLI import command.
	_, targetDeps := testutil.GetTestConfigurationAndDependencies(t, ctx, logger)
	imported := parseExportedBookmarks(t, body)
	_, err = targetDeps.Database().SaveBookmarks(ctx, true, imported...)
	require.NoError(t, err)

	gotSignatures := storedSignatures(t, targetDeps)
	require.ElementsMatch(t, wantSignatures, gotSignatures,
		"export -> import roundtrip must preserve every title, URL and tag")

	// And the ordered sequences must be identical as well (stable order).
	require.Equal(t, wantSignatures, gotSignatures)
}

func TestHandleExportBookmarks_AppliesFilters(t *testing.T) {
	logger := logrus.New()
	ctx := context.Background()
	_, deps := testutil.GetTestConfigurationAndDependencies(t, ctx, logger)

	_, err := deps.Database().SaveBookmarks(ctx, true, testutil.FixedExportFilterBookmarks()...)
	require.NoError(t, err)

	tests := []struct {
		name     string
		query    string
		wantURLs []string
	}{
		{
			name:     "include single tag",
			query:    "?tags=alpha",
			wantURLs: []string{"https://example.com/alpha-page", "https://example.com/alpha-beta-page"},
		},
		{
			name:     "include multiple tags required together",
			query:    "?tags=alpha,beta",
			wantURLs: []string{"https://example.com/alpha-beta-page"},
		},
		{
			name:     "exclude tag",
			query:    "?exclude=beta",
			wantURLs: []string{"https://example.com/alpha-page", "https://example.com/plain-page"},
		},
		{
			name:     "keyword",
			query:    "?keyword=alpha-page",
			wantURLs: []string{"https://example.com/alpha-page"},
		},
		{
			name:     "combined keyword and tag",
			query:    "?keyword=beta&tags=alpha",
			wantURLs: []string{"https://example.com/alpha-beta-page"},
		},
		{
			name:     "no match",
			query:    "?tags=does-not-exist",
			wantURLs: []string{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := testutil.PerformRequest(
				deps,
				HandleExportBookmarks,
				http.MethodGet,
				"/api/v1/bookmarks/export"+tt.query,
				testutil.WithFakeUser(),
			)
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())

			entries := parseExportedBookmarks(t, w.Body.Bytes())
			gotURLs := make([]string, 0, len(entries))
			for _, e := range entries {
				gotURLs = append(gotURLs, e.URL)
			}
			require.ElementsMatch(t, tt.wantURLs, gotURLs)
		})
	}
}

// TestHandleExportBookmarks_LargeCollectionStableOrder verifies that the
// unpaginated export returns every bookmark of a large collection in a stable
// total order (id ascending) and always emits a complete document.
func TestHandleExportBookmarks_LargeCollectionStableOrder(t *testing.T) {
	logger := logrus.New()
	ctx := context.Background()
	_, deps := testutil.GetTestConfigurationAndDependencies(t, ctx, logger)

	const n = 300
	bookmarks := make([]model.BookmarkDTO, 0, n)
	for i := 0; i < n; i++ {
		bookmarks = append(bookmarks, model.BookmarkDTO{
			Bookmark: model.Bookmark{
				URL:   "https://example.com/big/" + strconv.Itoa(i),
				Title: "Big collection item " + strconv.Itoa(i),
			},
		})
	}
	saved, err := deps.Database().SaveBookmarks(ctx, true, bookmarks...)
	require.NoError(t, err)
	require.Len(t, saved, n)

	w := testutil.PerformRequest(
		deps,
		HandleExportBookmarks,
		http.MethodGet,
		"/api/v1/bookmarks/export",
		testutil.WithFakeUser(),
	)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	body := w.Body.Bytes()
	require.True(t, bytes.HasSuffix(body, []byte("</DL>\n")))

	entries := parseExportedBookmarks(t, body)
	require.Len(t, entries, n, "export must not paginate or drop rows")

	// The handler uses the database default order (id ascending), matching the
	// source query order, so the streamed order is stable and deterministic.
	source, err := deps.Database().GetBookmarks(ctx, model.DBGetBookmarksOptions{
		OrderMethod: model.DefaultOrder,
	})
	require.NoError(t, err)
	require.Len(t, source, n)
	for i := range source {
		require.Equal(t, source[i].URL, entries[i].URL, "URL order mismatch at index %d", i)
		require.Equal(t, source[i].Title, entries[i].Title, "title order mismatch at index %d", i)
	}
}
