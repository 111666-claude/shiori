package model

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// ReadingList is a curated, stable and publicly shareable ordered collection
// of bookmarks maintained by editors.
type ReadingList struct {
	ID          int    `db:"id"               json:"id"`
	Slug        string `db:"slug"             json:"slug"`
	Title       string `db:"title"            json:"title"`
	Description string `db:"description"      json:"description"`
	// Version is the optimistic concurrency token. Every metadata or membership
	// update increments it; edits submitted with a stale version are rejected.
	Version   int    `db:"version"   json:"version"`
	CreatedAt string `db:"created_at" json:"createdAt"`
	UpdatedAt string `db:"updated_at" json:"updatedAt"`
}

// ReadingListItemRow is the database join row between a reading list and a
// bookmark. Position is the zero-based curation order.
type ReadingListItemRow struct {
	ListID     int `db:"list_id"     json:"listId"`
	BookmarkID int `db:"bookmark_id" json:"bookmarkId"`
	Position   int `db:"position"    json:"position"`
}

// ReadingListItem is one entry of a reading list in the editor view.
// Unlike the public projection, it carries the full bookmark so editors can
// curate lists that currently contain private bookmarks.
type ReadingListItem struct {
	Position int         `json:"position"`
	Bookmark BookmarkDTO `json:"bookmark"`
}

// ReadingListDetail is the full editor representation of a reading list,
// including every selected bookmark regardless of its public flag.
type ReadingListDetail struct {
	ReadingList
	Items []ReadingListItem `json:"items"`
}

// ReadingListSummary is the list representation returned by the collection
// endpoints, with the number of entries currently visible to anonymous users.
type ReadingListSummary struct {
	ReadingList
	ItemCount       int `json:"itemCount"`
	PublicItemCount int `json:"publicItemCount"`
}

// PublicReadingListItem is the anonymous-safe projection of one list entry.
// It is built exclusively from bookmarks whose public flag is set, so a
// bookmark that was made private or deleted never contributes its title,
// URL, excerpt, archive or thumbnail information to the payload.
type PublicReadingListItem struct {
	Position     int    `json:"position"`
	ID           int    `json:"id"`
	URL          string `json:"url"`
	Title        string `json:"title"`
	Excerpt      string `json:"excerpt"`
	ImageURL     string `json:"imageURL,omitempty"`
	HasThumbnail bool   `json:"hasThumbnail"`
	HasArchive   bool   `json:"hasArchive"`
	HasEbook     bool   `json:"hasEbook"`
}

// PublicReadingList is the anonymous-safe representation of a reading list.
type PublicReadingList struct {
	ID          int                     `json:"id"`
	Slug        string                  `json:"slug"`
	Title       string                  `json:"title"`
	Description string                  `json:"description"`
	Version     int                     `json:"version"`
	UpdatedAt   string                  `json:"updatedAt"`
	Items       []PublicReadingListItem `json:"items"`
}

// PublicReadingListSummary is the anonymous-safe list index entry.
type PublicReadingListSummary struct {
	ID              int    `json:"id"`
	Slug            string `json:"slug"`
	Title           string `json:"title"`
	Description     string `json:"description"`
	Version         int    `json:"version"`
	UpdatedAt       string `json:"updatedAt"`
	PublicItemCount int    `json:"publicItemCount"`
}

// ReadingListCreateInput is the editor payload for creating a reading list.
// BookmarkIDs is the initial curated order; it may be empty and edited later.
type ReadingListCreateInput struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	Slug        string `json:"slug"`
	BookmarkIDs []int  `json:"bookmark_ids"`
}

// Reading list domain errors.
var (
	ErrReadingListNotFound        = fmt.Errorf("reading list not found")
	ErrReadingListSlugTaken       = fmt.Errorf("reading list slug already exists")
	ErrReadingListBookmarkMissing = fmt.Errorf("one or more bookmarks do not exist")
)

// ReadingListVersionConflictError is returned when an edit carries a version
// that no longer matches the current list version (someone else edited the
// list first).
type ReadingListVersionConflictError struct {
	ListID          int
	ExpectedVersion int
	CurrentVersion  int
}

func (e *ReadingListVersionConflictError) Error() string {
	return fmt.Sprintf("reading list %d version conflict: expected version %d, current version %d",
		e.ListID, e.ExpectedVersion, e.CurrentVersion)
}

// IsVersionConflict reports whether err is a ReadingListVersionConflictError.
func IsReadingListVersionConflict(err error) bool {
	var conflict *ReadingListVersionConflictError
	return errors.As(err, &conflict)
}

// slugPattern restricts public slugs to lowercase letters, digits and single
// hyphens between segments.
var slugPattern = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)

// NormalizeReadingListSlug validates and normalizes a slug supplied by an
// editor. An empty slug is returned as-is so callers can derive one.
func NormalizeReadingListSlug(slug string) (string, error) {
	slug = strings.TrimSpace(strings.ToLower(slug))
	if slug == "" {
		return "", nil
	}
	if !slugPattern.MatchString(slug) || len(slug) > 191 {
		return "", fmt.Errorf("slug must contain only lowercase letters, digits and hyphens and must not start or end with a hyphen")
	}
	return slug, nil
}

// SlugifyReadingListTitle derives a stable URL slug from a list title.
func SlugifyReadingListTitle(title string) string {
	s := strings.ToLower(strings.TrimSpace(title))
	var b strings.Builder
	prevHyphen := false
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			prevHyphen = false
		default:
			if !prevHyphen && b.Len() > 0 {
				b.WriteByte('-')
				prevHyphen = true
			}
		}
	}
	return strings.Trim(b.String(), "-")
}
