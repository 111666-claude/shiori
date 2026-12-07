package api_v1

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/go-shiori/shiori/internal/http/middleware"
	"github.com/go-shiori/shiori/internal/http/response"
	"github.com/go-shiori/shiori/internal/model"
)

// createReadingListPayload is the editor request body for creating a list.
type createReadingListPayload struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	Slug        string `json:"slug"`
	BookmarkIDs []int  `json:"bookmark_ids"`
}

// updateReadingListPayload is the editor request body for renaming a list.
// Version is the optimistic concurrency token fetched with the list.
type updateReadingListPayload struct {
	Version     int    `json:"version"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Slug        string `json:"slug"`
}

// reorderReadingListItemsPayload is the atomic full-order replacement request.
// bookmark_ids is the complete desired ordered membership; version must match
// the list's current version or the edit is rejected with 409.
type reorderReadingListItemsPayload struct {
	Version     int   `json:"version"`
	BookmarkIDs []int `json:"bookmark_ids"`
}

// HandleListReadingLists returns all reading lists for editors.
//
//	@Summary		List public reading lists (editor view)
//	@Tags			reading-lists
//	@securityDefinitions.apikey	ApiKeyAuth
//	@Produce		json
//	@Success		200	{object}	map[string][]model.ReadingListSummary
//	@Failure		401	{object}	nil	"Authentication required"
//	@Router			/api/v1/reading-lists [get]
func HandleListReadingLists(deps model.Dependencies, c model.WebContext) {
	if err := middleware.RequireLoggedInUser(deps, c); err != nil {
		return
	}

	lists, err := deps.Domains().ReadingLists().ListSummaries(c.Request().Context())
	if err != nil {
		deps.Logger().WithError(err).Error("failed to list reading lists")
		response.SendInternalServerError(c)
		return
	}

	response.SendJSON(c, http.StatusOK, map[string]any{"lists": lists})
}

// HandleCreateReadingList creates a reading list from existing bookmarks.
//
//	@Summary		Create a public reading list
//	@Tags			reading-lists
//	@securityDefinitions.apikey	ApiKeyAuth
//	@Accept			json
//	@Produce		json
//	@Param			payload	body	createReadingListPayload	true	"Reading list payload"
//	@Success		201	{object}	model.ReadingListDetail
//	@Failure		400	{object}	nil	"Invalid payload"
//	@Failure		401	{object}	nil	"Authentication required"
//	@Failure		409	{object}	nil	"Slug already exists"
//	@Router			/api/v1/reading-lists [post]
func HandleCreateReadingList(deps model.Dependencies, c model.WebContext) {
	if err := middleware.RequireLoggedInUser(deps, c); err != nil {
		return
	}

	var payload createReadingListPayload
	if err := json.NewDecoder(c.Request().Body).Decode(&payload); err != nil {
		response.SendError(c, http.StatusBadRequest, "Invalid request payload")
		return
	}

	detail, err := deps.Domains().ReadingLists().CreateList(c.Request().Context(), model.ReadingListCreateInput{
		Title:       payload.Title,
		Description: payload.Description,
		Slug:        payload.Slug,
		BookmarkIDs: payload.BookmarkIDs,
	})
	if err != nil {
		sendReadingListError(deps, c, err)
		return
	}

	response.SendJSON(c, http.StatusCreated, detail)
}

// HandleGetReadingList returns the editor detail of a reading list.
//
//	@Summary		Get a reading list (editor view)
//	@Tags			reading-lists
//	@securityDefinitions.apikey	ApiKeyAuth
//	@Produce		json
//	@Param			id	path		int	true	"Reading list ID"
//	@Success		200	{object}	model.ReadingListDetail
//	@Failure		401	{object}	nil	"Authentication required"
//	@Failure		404	{object}	nil	"Reading list not found"
//	@Router			/api/v1/reading-lists/{id} [get]
func HandleGetReadingList(deps model.Dependencies, c model.WebContext) {
	if err := middleware.RequireLoggedInUser(deps, c); err != nil {
		return
	}

	id, err := strconv.Atoi(c.Request().PathValue("id"))
	if err != nil || id <= 0 {
		response.SendError(c, http.StatusBadRequest, "Invalid reading list ID")
		return
	}

	detail, err := deps.Domains().ReadingLists().GetDetail(c.Request().Context(), id)
	if err != nil {
		sendReadingListError(deps, c, err)
		return
	}

	response.SendJSON(c, http.StatusOK, detail)
}

// HandleUpdateReadingList updates a list's metadata with a version condition.
//
//	@Summary		Update reading list metadata
//	@Tags			reading-lists
//	@securityDefinitions.apikey	ApiKeyAuth
//	@Accept			json
//	@Produce		json
//	@Param			id		path		int							true	"Reading list ID"
//	@Param			payload	body		updateReadingListPayload	true	"Update payload"
//	@Success		200		{object}	model.ReadingListDetail
//	@Failure		400		{object}	nil	"Invalid payload or version"
//	@Failure		401		{object}	nil	"Authentication required"
//	@Failure		404		{object}	nil	"Reading list not found"
//	@Failure		409		{object}	nil	"Stale version or slug conflict"
//	@Router			/api/v1/reading-lists/{id} [patch]
func HandleUpdateReadingList(deps model.Dependencies, c model.WebContext) {
	if err := middleware.RequireLoggedInUser(deps, c); err != nil {
		return
	}

	id, err := strconv.Atoi(c.Request().PathValue("id"))
	if err != nil || id <= 0 {
		response.SendError(c, http.StatusBadRequest, "Invalid reading list ID")
		return
	}

	var payload updateReadingListPayload
	if err := json.NewDecoder(c.Request().Body).Decode(&payload); err != nil {
		response.SendError(c, http.StatusBadRequest, "Invalid request payload")
		return
	}

	detail, err := deps.Domains().ReadingLists().UpdateMetadata(
		c.Request().Context(), id, payload.Version, payload.Title, payload.Description, payload.Slug,
	)
	if err != nil {
		sendReadingListError(deps, c, err)
		return
	}

	response.SendJSON(c, http.StatusOK, detail)
}

// HandleReorderReadingListItems atomically replaces the ordered membership of
// a list and rejects stale versions with 409.
//
//	@Summary		Atomically reorder reading list items
//	@Description	Replaces the full ordered bookmark membership. The request must carry the list version the editor last loaded; a mismatch returns 409 with the current version.
//	@Tags			reading-lists
//	@securityDefinitions.apikey	ApiKeyAuth
//	@Accept			json
//	@Produce		json
//	@Param			id		path		int								true	"Reading list ID"
//	@Param			payload	body		reorderReadingListItemsPayload	true	"Reorder payload"
//	@Success		200		{object}	model.ReadingListDetail
//	@Failure		400		{object}	nil	"Invalid payload"
//	@Failure		401		{object}	nil	"Authentication required"
//	@Failure		404		{object}	nil	"Reading list not found"
//	@Failure		409		{object}	nil	"Version conflict"
//	@Router			/api/v1/reading-lists/{id}/items [put]
func HandleReorderReadingListItems(deps model.Dependencies, c model.WebContext) {
	if err := middleware.RequireLoggedInUser(deps, c); err != nil {
		return
	}

	id, err := strconv.Atoi(c.Request().PathValue("id"))
	if err != nil || id <= 0 {
		response.SendError(c, http.StatusBadRequest, "Invalid reading list ID")
		return
	}

	var payload reorderReadingListItemsPayload
	if err := json.NewDecoder(c.Request().Body).Decode(&payload); err != nil {
		response.SendError(c, http.StatusBadRequest, "Invalid request payload")
		return
	}

	detail, err := deps.Domains().ReadingLists().ReplaceItems(
		c.Request().Context(), id, payload.Version, payload.BookmarkIDs,
	)
	if err != nil {
		sendReadingListError(deps, c, err)
		return
	}

	response.SendJSON(c, http.StatusOK, detail)
}

// HandleDeleteReadingList deletes a reading list.
//
//	@Summary		Delete a reading list
//	@Tags			reading-lists
//	@securityDefinitions.apikey	ApiKeyAuth
//	@Param			id	path	int	true	"Reading list ID"
//	@Success		204	{object}	nil	"Deleted"
//	@Failure		401	{object}	nil	"Authentication required"
//	@Failure		404	{object}	nil	"Reading list not found"
//	@Router			/api/v1/reading-lists/{id} [delete]
func HandleDeleteReadingList(deps model.Dependencies, c model.WebContext) {
	if err := middleware.RequireLoggedInUser(deps, c); err != nil {
		return
	}

	id, err := strconv.Atoi(c.Request().PathValue("id"))
	if err != nil || id <= 0 {
		response.SendError(c, http.StatusBadRequest, "Invalid reading list ID")
		return
	}

	if err := deps.Domains().ReadingLists().Delete(c.Request().Context(), id); err != nil {
		sendReadingListError(deps, c, err)
		return
	}

	c.ResponseWriter().WriteHeader(http.StatusNoContent)
}

// HandleListPublicReadingLists returns the anonymous index of public lists.
//
//	@Summary		List public reading lists (anonymous)
//	@Tags			reading-lists-public
//	@Produce		json
//	@Success		200	{object}	map[string][]model.PublicReadingListSummary
//	@Router			/api/v1/public/reading-lists [get]
func HandleListPublicReadingLists(deps model.Dependencies, c model.WebContext) {
	lists, err := deps.Domains().ReadingLists().ListPublicSummaries(c.Request().Context())
	if err != nil {
		deps.Logger().WithError(err).Error("failed to list public reading lists")
		response.SendInternalServerError(c)
		return
	}

	response.SendJSON(c, http.StatusOK, map[string]any{"lists": lists})
}

// HandleGetPublicReadingList returns the anonymous-safe curated list page data:
// only bookmarks that are still public are included.
//
//	@Summary		Get a public reading list (anonymous)
//	@Tags			reading-lists-public
//	@Produce		json
//	@Param			slug	path	string	true	"Reading list slug"
//	@Success		200		{object}	model.PublicReadingList
//	@Failure		404		{object}	nil	"Reading list not found"
//	@Router			/api/v1/public/reading-lists/{slug} [get]
func HandleGetPublicReadingList(deps model.Dependencies, c model.WebContext) {
	slug := c.Request().PathValue("slug")

	list, err := deps.Domains().ReadingLists().GetPublicBySlug(c.Request().Context(), slug)
	if err != nil {
		sendReadingListError(deps, c, err)
		return
	}

	response.SendJSON(c, http.StatusOK, list)
}

// sendReadingListError maps domain errors to HTTP responses. Version conflicts
// include the current version so editors can reload and retry.
func sendReadingListError(deps model.Dependencies, c model.WebContext, err error) {
	var conflict *model.ReadingListVersionConflictError
	if errors.As(err, &conflict) {
		response.SendJSON(c, http.StatusConflict, map[string]any{
			"error":           err.Error(),
			"listId":          conflict.ListID,
			"expectedVersion": conflict.ExpectedVersion,
			"currentVersion":  conflict.CurrentVersion,
		})
		return
	}

	var validationErr model.ValidationError
	if errors.As(err, &validationErr) {
		response.SendError(c, http.StatusBadRequest, validationErr.Message)
		return
	}

	switch {
	case errors.Is(err, model.ErrReadingListNotFound):
		response.SendError(c, http.StatusNotFound, "Reading list not found")
	case errors.Is(err, model.ErrReadingListSlugTaken):
		response.SendError(c, http.StatusConflict, "Reading list slug already exists")
	case errors.Is(err, model.ErrReadingListBookmarkMissing):
		response.SendError(c, http.StatusBadRequest, "One or more bookmarks do not exist")
	default:
		deps.Logger().WithError(err).Error("reading list request failed")
		response.SendInternalServerError(c)
	}
}
