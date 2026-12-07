package domains

import (
	"context"
	"errors"
	"fmt"
	"path"
	"strconv"
	"strings"

	"github.com/go-shiori/shiori/internal/model"
)

// ReadingListsDomain implements curation logic for public reading lists.
type ReadingListsDomain struct {
	deps model.Dependencies
}

// NewReadingListsDomain creates a new ReadingListsDomain.
func NewReadingListsDomain(deps model.Dependencies) *ReadingListsDomain {
	return &ReadingListsDomain{deps: deps}
}

var _ model.ReadingListsDomain = (*ReadingListsDomain)(nil)

// CreateList creates a reading list with the given title and initial ordered
// bookmarks. The slug is derived from the title when not provided and made
// unique. All bookmarks are validated by the database transaction.
func (d *ReadingListsDomain) CreateList(ctx context.Context, input model.ReadingListCreateInput) (*model.ReadingListDetail, error) {
	title := normalizeListText(input.Title)
	if title == "" {
		return nil, model.NewValidationError("title", "title should not be empty")
	}
	if len(title) > 255 {
		return nil, model.NewValidationError("title", "title should not be longer than 255 characters")
	}

	bookmarkIDs, err := normalizeBookmarkIDs(input.BookmarkIDs)
	if err != nil {
		return nil, err
	}

	slug, err := d.resolveSlug(ctx, input.Slug, title)
	if err != nil {
		return nil, err
	}

	list, err := d.deps.Database().CreateReadingList(ctx, model.ReadingList{
		Slug:        slug,
		Title:       title,
		Description: normalizeListText(input.Description),
	}, bookmarkIDs)
	if err != nil {
		return nil, err
	}

	return d.GetDetail(ctx, list.ID)
}

// GetDetail returns the editor view of a list: every selected bookmark with
// its full data, including bookmarks that are currently private.
func (d *ReadingListsDomain) GetDetail(ctx context.Context, id int) (*model.ReadingListDetail, error) {
	list, exists, err := d.deps.Database().GetReadingList(ctx, id)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, model.ErrReadingListNotFound
	}

	rows, err := d.deps.Database().GetReadingListItems(ctx, id)
	if err != nil {
		return nil, err
	}

	items, err := d.buildEditorItems(ctx, rows)
	if err != nil {
		return nil, err
	}

	return &model.ReadingListDetail{
		ReadingList: list,
		Items:       items,
	}, nil
}

// ListSummaries returns all lists with total and publicly-visible item counts.
func (d *ReadingListsDomain) ListSummaries(ctx context.Context) ([]model.ReadingListSummary, error) {
	lists, err := d.deps.Database().ListReadingLists(ctx)
	if err != nil {
		return nil, err
	}

	summaries := make([]model.ReadingListSummary, 0, len(lists))
	for _, list := range lists {
		rows, err := d.deps.Database().GetReadingListItems(ctx, list.ID)
		if err != nil {
			return nil, err
		}
		publicCount, err := d.deps.Database().CountPublicReadingListItems(ctx, list.ID)
		if err != nil {
			return nil, err
		}
		summaries = append(summaries, model.ReadingListSummary{
			ReadingList:     list,
			ItemCount:       len(rows),
			PublicItemCount: publicCount,
		})
	}
	return summaries, nil
}

// GetPublicBySlug returns the anonymous-safe view of a list. Only bookmarks
// that still exist and are public are projected; private or deleted bookmarks
// leave no trace in the response. Their curated positions are preserved as
// ordering anchors for the visible entries.
func (d *ReadingListsDomain) GetPublicBySlug(ctx context.Context, slug string) (*model.PublicReadingList, error) {
	slug = strings.TrimSpace(strings.ToLower(slug))
	if slug == "" {
		return nil, model.ErrReadingListNotFound
	}

	list, exists, err := d.deps.Database().GetReadingListBySlug(ctx, slug)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, model.ErrReadingListNotFound
	}

	rows, err := d.deps.Database().GetReadingListItems(ctx, list.ID)
	if err != nil {
		return nil, err
	}

	bookmarks, err := d.bookmarksByID(ctx, rows)
	if err != nil {
		return nil, err
	}

	items := make([]model.PublicReadingListItem, 0, len(rows))
	for _, row := range rows {
		bookmark, ok := bookmarks[row.BookmarkID]
		if !ok || bookmark.Public != 1 {
			// Privacy gate: skip the entry entirely. No title, URL, excerpt
			// or asset URLs from this bookmark are copied into the payload.
			continue
		}

		d.enrichBookmarkAssets(&bookmark)

		items = append(items, model.PublicReadingListItem{
			Position:     row.Position,
			ID:           bookmark.ID,
			URL:          bookmark.URL,
			Title:        bookmark.Title,
			Excerpt:      bookmark.Excerpt,
			ImageURL:     bookmark.ImageURL,
			HasThumbnail: bookmark.ImageURL != "",
			HasArchive:   bookmark.HasArchive,
			HasEbook:     bookmark.HasEbook,
		})
	}

	return &model.PublicReadingList{
		ID:          list.ID,
		Slug:        list.Slug,
		Title:       list.Title,
		Description: list.Description,
		Version:     list.Version,
		UpdatedAt:   list.UpdatedAt,
		Items:       items,
	}, nil
}

// ListPublicSummaries returns the public index of lists with visible counts.
func (d *ReadingListsDomain) ListPublicSummaries(ctx context.Context) ([]model.PublicReadingListSummary, error) {
	summaries, err := d.ListSummaries(ctx)
	if err != nil {
		return nil, err
	}

	public := make([]model.PublicReadingListSummary, 0, len(summaries))
	for _, summary := range summaries {
		public = append(public, model.PublicReadingListSummary{
			ID:              summary.ID,
			Slug:            summary.Slug,
			Title:           summary.Title,
			Description:     summary.Description,
			Version:         summary.Version,
			UpdatedAt:       summary.UpdatedAt,
			PublicItemCount: summary.PublicItemCount,
		})
	}
	return public, nil
}

// UpdateMetadata updates a list's metadata with a version condition.
func (d *ReadingListsDomain) UpdateMetadata(ctx context.Context, id, expectedVersion int, title, description, slug string) (*model.ReadingListDetail, error) {
	if expectedVersion <= 0 {
		return nil, model.NewValidationError("version", "version is required for optimistic concurrency")
	}

	title = normalizeListText(title)
	if title == "" {
		return nil, model.NewValidationError("title", "title should not be empty")
	}
	if len(title) > 255 {
		return nil, model.NewValidationError("title", "title should not be longer than 255 characters")
	}

	current, exists, err := d.deps.Database().GetReadingList(ctx, id)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, model.ErrReadingListNotFound
	}

	newSlug := current.Slug
	if strings.TrimSpace(slug) != "" {
		normalized, err := model.NormalizeReadingListSlug(slug)
		if err != nil {
			return nil, model.NewValidationError("slug", err.Error())
		}
		other, exists, err := d.deps.Database().GetReadingListBySlug(ctx, normalized)
		if err != nil {
			return nil, err
		}
		if exists && other.ID != id {
			return nil, model.ErrReadingListSlugTaken
		}
		newSlug = normalized
	}

	if _, err := d.deps.Database().UpdateReadingListMetadata(
		ctx, id, expectedVersion, title, normalizeListText(description), newSlug,
	); err != nil {
		return nil, mapReadingListDomainError(err)
	}

	return d.GetDetail(ctx, id)
}

// ReplaceItems atomically replaces the ordered membership of a list with a
// version condition. Stale edits are rejected with a version conflict.
func (d *ReadingListsDomain) ReplaceItems(ctx context.Context, id, expectedVersion int, bookmarkIDs []int) (*model.ReadingListDetail, error) {
	if expectedVersion <= 0 {
		return nil, model.NewValidationError("version", "version is required for optimistic concurrency")
	}

	ids, err := normalizeBookmarkIDs(bookmarkIDs)
	if err != nil {
		return nil, err
	}

	if _, err := d.deps.Database().ReplaceReadingListItems(ctx, id, expectedVersion, ids); err != nil {
		return nil, mapReadingListDomainError(err)
	}

	return d.GetDetail(ctx, id)
}

// Delete removes a list.
func (d *ReadingListsDomain) Delete(ctx context.Context, id int) error {
	return d.deps.Database().DeleteReadingList(ctx, id)
}

// resolveSlug normalizes the requested slug or derives one from the title,
// ensuring it is unique among existing lists.
func (d *ReadingListsDomain) resolveSlug(ctx context.Context, requested, title string) (string, error) {
	slug, err := model.NormalizeReadingListSlug(requested)
	if err != nil {
		return "", model.NewValidationError("slug", err.Error())
	}
	if slug == "" {
		slug = model.SlugifyReadingListTitle(title)
		if slug == "" {
			slug = "reading-list"
		}
	}

	base := slug
	for suffix := 2; ; suffix++ {
		_, exists, err := d.deps.Database().GetReadingListBySlug(ctx, slug)
		if err != nil {
			return "", err
		}
		if !exists {
			return slug, nil
		}
		candidate := fmt.Sprintf("%s-%d", base, suffix)
		if len(candidate) > 191 {
			candidate = fmt.Sprintf("%s-%d", base[:180], suffix)
		}
		slug = candidate
	}
}

// bookmarksByID loads the bookmarks referenced by the membership rows and
// returns them keyed by ID.
func (d *ReadingListsDomain) bookmarksByID(ctx context.Context, rows []model.ReadingListItemRow) (map[int]model.BookmarkDTO, error) {
	ids := make([]int, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.BookmarkID)
	}

	bookmarks, err := d.deps.Database().GetBookmarks(ctx, model.DBGetBookmarksOptions{IDs: ids})
	if err != nil {
		return nil, fmt.Errorf("failed to load reading list bookmarks: %w", err)
	}

	byID := make(map[int]model.BookmarkDTO, len(bookmarks))
	for _, bookmark := range bookmarks {
		byID[bookmark.ID] = bookmark
	}
	return byID, nil
}

// buildEditorItems assembles ordered bookmark DTOs for the management view.
func (d *ReadingListsDomain) buildEditorItems(ctx context.Context, rows []model.ReadingListItemRow) ([]model.ReadingListItem, error) {
	byID, err := d.bookmarksByID(ctx, rows)
	if err != nil {
		return nil, err
	}

	items := make([]model.ReadingListItem, 0, len(rows))
	for _, row := range rows {
		bookmark, ok := byID[row.BookmarkID]
		if !ok {
			// Defensive: the foreign key and delete cascade guarantee this
			// cannot happen, but never render a broken entry.
			continue
		}
		d.enrichBookmarkAssets(&bookmark)
		items = append(items, model.ReadingListItem{
			Position: row.Position,
			Bookmark: bookmark,
		})
	}
	return items, nil
}

// enrichBookmarkAssets fills the derived thumbnail URL and archive/ebook flags
// from the storage directory, mirroring the legacy bookmark list handler.
func (d *ReadingListsDomain) enrichBookmarkAssets(bookmark *model.BookmarkDTO) {
	storage := d.deps.Domains().Storage()
	if storage == nil {
		return
	}

	id := strconv.Itoa(bookmark.ID)
	if storage.FileExists(model.GetThumbnailPath(bookmark)) {
		bookmark.ImageURL = path.Join(d.deps.Config().Http.RootPath, "bookmark", id, "thumb")
	}
	bookmark.HasArchive = storage.FileExists(model.GetArchivePath(bookmark))
	bookmark.HasEbook = storage.FileExists(model.GetEbookPath(bookmark))
}

func normalizeListText(value string) string {
	return strings.Join(strings.Fields(strings.TrimSpace(value)), " ")
}

// normalizeBookmarkIDs validates the ordered selection: positive IDs only and
// no duplicates (a list maps a bookmark to exactly one position).
func normalizeBookmarkIDs(ids []int) ([]int, error) {
	if len(ids) == 0 {
		return []int{}, nil
	}

	seen := make(map[int]struct{}, len(ids))
	normalized := make([]int, 0, len(ids))
	for _, id := range ids {
		if id <= 0 {
			return nil, model.NewValidationError("bookmark_ids", "bookmark ids must be positive integers")
		}
		if _, dup := seen[id]; dup {
			return nil, model.NewValidationError("bookmark_ids", fmt.Sprintf("duplicate bookmark id %d in ordered list", id))
		}
		seen[id] = struct{}{}
		normalized = append(normalized, id)
	}
	return normalized, nil
}

// mapReadingListDomainError maps database/domain errors to the domain errors
// the HTTP handlers understand.
func mapReadingListDomainError(err error) error {
	var conflict *model.ReadingListVersionConflictError
	if errors.As(err, &conflict) {
		return conflict
	}
	if errors.Is(err, model.ErrReadingListNotFound) ||
		errors.Is(err, model.ErrReadingListSlugTaken) ||
		errors.Is(err, model.ErrReadingListBookmarkMissing) {
		return err
	}
	return err
}
