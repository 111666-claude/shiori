package api_v1

import (
	"net/http"
	"strings"

	"github.com/go-shiori/shiori/internal/export"
	"github.com/go-shiori/shiori/internal/http/middleware"
	"github.com/go-shiori/shiori/internal/http/response"
	"github.com/go-shiori/shiori/internal/model"
)

// HandleExportBookmarks exports the bookmarks matching the same search
// conditions supported by GET /api/v1/bookmarks (keyword, tags and exclude)
// as a streaming Netscape Bookmark HTML document.
//
// The endpoint is permission controlled: a valid authenticated account
// (Authorization bearer token or the token cookie) is required. Unlike the
// paginated list endpoint, every matching bookmark is exported without a limit.
//
// The document is rendered with stable ordering (bookmark id ascending, the
// same order used by the command-line export) and every dynamic value is
// HTML-escaped, so bookmark data cannot inject additional entries. Any
// database failure happens before the response headers are committed; write
// failures while streaming are logged and abort the export instead of being
// swallowed.
//
//	@Summary	Export filtered bookmarks as Netscape HTML
//	@Tags		Bookmarks
//	@Security	ApiKeyAuth
//	@Param		keyword	query	string	false	"Search keyword (same as the bookmarks list)"
//	@Param		tags	query	string	false	"Comma-separated list of tags to include"
//	@Param		exclude	query	string	false	"Comma-separated list of tags to exclude"
//	@Produce	text/html
//	@Success	200	{string}	string	"Netscape Bookmark HTML file"
//	@Failure	401	{object}	nil		"Authentication required"
//	@Failure	500	{object}	nil		"Failed to export bookmarks"
//	@Router		/api/v1/bookmarks/export [get]
func HandleExportBookmarks(deps model.Dependencies, c model.WebContext) {
	if err := middleware.RequireLoggedInUser(deps, c); err != nil {
		return
	}

	options := ParseExportOptions(c.Request())

	// Fetch the complete matching set in one query. The query has a stable
	// total ORDER BY (primary key ascending), so the exported order is
	// deterministic even for large collections.
	bookmarks, err := deps.Database().GetBookmarks(c.Request().Context(), options)
	if err != nil {
		deps.Logger().
			WithError(err).
			WithField("request_id", c.GetRequestID()).
			Error("failed to fetch bookmarks for Netscape export")
		response.SendInternalServerError(c)
		return
	}

	w := c.ResponseWriter()
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+export.Filename+`"`)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")

	exporter := export.NewExporter(w)

	if err := exporter.WriteHeader(); err != nil {
		deps.Logger().
			WithError(err).
			WithField("request_id", c.GetRequestID()).
			Error("failed to write Netscape export header")
		return
	}

	for i := range bookmarks {
		if err := exporter.WriteBookmark(bookmarks[i]); err != nil {
			// The response is already committed, so we cannot change the
			// status code. Log the failure and stop without writing the
			// closing tag: the caller sees a broken/incomplete transfer
			// rather than a document that claims to be a complete backup.
			deps.Logger().
				WithError(err).
				WithField("request_id", c.GetRequestID()).
				WithField("bookmark_id", bookmarks[i].ID).
				Error("failed to write bookmark to Netscape export")
			return
		}
	}

	if err := exporter.WriteFooter(); err != nil {
		deps.Logger().
			WithError(err).
			WithField("request_id", c.GetRequestID()).
			Error("failed to write Netscape export footer")
	}
}

// ParseExportOptions converts the export request query string into database
// options using the same filter semantics as the bookmarks list endpoints
// (keyword search plus comma-separated included/excluded tag names).
//
// Export never paginates: Limit is left zero so every matching bookmark is
// returned. Ordering defaults to the database default (id ascending), which
// matches the command-line `shiori export` output and gives a stable order.
func ParseExportOptions(r *http.Request) model.DBGetBookmarksOptions {
	query := r.URL.Query()

	return model.DBGetBookmarksOptions{
		Keyword:      query.Get("keyword"),
		Tags:         SplitTagFilter(query.Get("tags")),
		ExcludedTags: SplitTagFilter(query.Get("exclude")),
		OrderMethod:  model.DefaultOrder,
	}
}

// SplitTagFilter splits a comma-separated tag filter value. Empty entries are
// dropped so an empty or trailing comma does not turn into an impossible
// empty-tag predicate.
func SplitTagFilter(raw string) []string {
	if raw == "" {
		return nil
	}

	parts := strings.Split(raw, ",")
	tags := make([]string, 0, len(parts))
	for _, part := range parts {
		if part != "" {
			tags = append(tags, part)
		}
	}
	return tags
}
