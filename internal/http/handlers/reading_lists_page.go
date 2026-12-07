package handlers

import (
	"errors"
	"html/template"
	"net/http"

	"github.com/go-shiori/shiori/internal/http/response"
	"github.com/go-shiori/shiori/internal/model"
	views "github.com/go-shiori/shiori/internal/view"
)

// readingListPageTemplates are parsed directly from the embedded legacy view
// FS so the server-rendered reading list pages keep working regardless of the
// experimental V2 UI template switch.
var readingListPageTemplates = template.Must(template.New("reading-lists").
	Delims("$$", "$$").
	Funcs(template.FuncMap{
		"add": func(a, b int) int { return a + b },
	}).
	ParseFS(views.Templates,
		"reading_lists_index.html",
		"reading_list.html",
		"reading_list_manage.html",
	))

func renderReadingListPage(c model.WebContext, name string, data map[string]any) {
	c.ResponseWriter().Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := readingListPageTemplates.ExecuteTemplate(c.ResponseWriter(), name, data); err != nil {
		// The response may already be partially written; log via the caller's
		// logger is not available here, so fall back to the standard error.
		http.Error(c.ResponseWriter(), "failed to render page", http.StatusInternalServerError)
	}
}

// HandleReadingListsIndexPage renders the public index of reading lists.
func HandleReadingListsIndexPage(deps model.Dependencies, c model.WebContext) {
	lists, err := deps.Domains().ReadingLists().ListPublicSummaries(c.Request().Context())
	if err != nil {
		deps.Logger().WithError(err).Error("failed to render reading lists index")
		response.SendInternalServerError(c)
		return
	}

	renderReadingListPage(c, "reading_lists_index.html", map[string]any{
		"RootPath": deps.Config().Http.RootPath,
		"Lists":    lists,
	})
}

// HandleReadingListPage renders a single public reading list with only the
// bookmarks that are still public. The server-side projection is the privacy
// boundary; the template never sees private or deleted entries.
func HandleReadingListPage(deps model.Dependencies, c model.WebContext) {
	slug := c.Request().PathValue("slug")

	list, err := deps.Domains().ReadingLists().GetPublicBySlug(c.Request().Context(), slug)
	if err != nil {
		if errors.Is(err, model.ErrReadingListNotFound) {
			response.NotFound(c)
			return
		}
		deps.Logger().WithError(err).Error("failed to render reading list page")
		response.SendInternalServerError(c)
		return
	}

	renderReadingListPage(c, "reading_list.html", map[string]any{
		"RootPath": deps.Config().Http.RootPath,
		"List":     list,
	})
}

// HandleReadingListsManagePage renders the editor shell. All data and mutations
// go through the versioned JSON API by the embedded management script.
func HandleReadingListsManagePage(deps model.Dependencies, c model.WebContext) {
	renderReadingListPage(c, "reading_list_manage.html", map[string]any{
		"RootPath": deps.Config().Http.RootPath,
	})
}
