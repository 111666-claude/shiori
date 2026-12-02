package model

import (
	"path/filepath"
	"strconv"
	"strings"
)

// Bookmark is the database representation of a bookmark
type Bookmark struct {
	ID int `db:"id"`
	// Version is the optimistic-concurrency version of the bookmark.
	// It starts at 1 and is incremented on every successful update of the
	// bookmark row. Clients read it from bookmark representations and may
	// submit it back as an update precondition.
	Version    int    `db:"version"`
	URL        string `db:"url"`
	Title      string `db:"title"`
	Excerpt    string `db:"excerpt"`
	Author     string `db:"author"`
	Public     int    `db:"public"`
	CreatedAt  string `db:"created_at"`
	ModifiedAt string `db:"modified_at"`
	Content    string `db:"content" json:"-"`
	HTML       string `db:"html"    json:",omitempty"`
	HasContent bool   `db:"has_content"`
}

// BookmarkDTO is the data transfer object for bookmarks sent to/from clients
// It embeds the Bookmark struct and adds additional fields for API responses
type BookmarkDTO struct {
	Bookmark      `db:",inline"`
	Tags          []TagDTO
	ImageURL      string
	HasArchive    bool
	HasEbook      bool
	HasThumbnail  bool
	CreateArchive bool
	CreateEbook   bool

	// ExpectedVersion is an optional optimistic-concurrency precondition for
	// an update. When non-nil, the bookmark (and its tags) are updated only
	// when the stored Version equals this value; a mismatch aborts the whole
	// transaction with ErrBookmarkVersionConflict. It is never persisted as a
	// column and is not serialized to clients: the persisted/current version
	// travels in Bookmark.Version.
	ExpectedVersion *int `db:"-" json:"-"`
}

// PopulateImageURL sets the ImageURL field based on HasThumbnail
func (dto *BookmarkDTO) PopulateImageURL() {
	if dto.HasThumbnail {
		dto.ImageURL = GetThumbnailURL(dto)
	}
}

// ToBookmark extracts the embedded Bookmark from BookmarkDTO
func (dto *BookmarkDTO) ToBookmark() Bookmark {
	return dto.Bookmark
}

// ToDTO converts a Bookmark to a BookmarkDTO
func (b *Bookmark) ToDTO() BookmarkDTO {
	return BookmarkDTO{
		Bookmark: *b,
		Tags:     []TagDTO{},
	}
}

// GetTumnbailPath returns the relative path to the thumbnail of a bookmark in the filesystem
func GetThumbnailPath(bookmark *BookmarkDTO) string {
	return filepath.Join("thumb", strconv.Itoa(bookmark.ID))
}

// GetEbookPath returns the relative path to the ebook of a bookmark in the filesystem
func GetEbookPath(bookmark *BookmarkDTO) string {
	return filepath.Join("ebook", strconv.Itoa(bookmark.ID)+".epub")
}

// GetArchivePath returns the relative path to the archive of a bookmark in the filesystem
func GetArchivePath(bookmark *BookmarkDTO) string {
	return filepath.Join("archive", strconv.Itoa(bookmark.ID))
}

// GetThumbnailURL returns the URL path to the thumbnail of a bookmark
func GetThumbnailURL(bookmark *BookmarkDTO) string {
	return "/bookmark/" + strconv.Itoa(bookmark.ID) + "/thumb"
}

// GetEbookURL returns the URL path to the ebook of a bookmark
func GetEbookURL(bookmark *BookmarkDTO) string {
	return "/bookmark/" + strconv.Itoa(bookmark.ID) + "/ebook"
}

// GetArchiveURL returns the URL path to the archive of a bookmark
func GetArchiveURL(bookmark *BookmarkDTO) string {
	return "/bookmark/" + strconv.Itoa(bookmark.ID) + "/archive"
}

// ParseVersionPrecondition extracts a positive bookmark version from a client
// supplied concurrency precondition value. It accepts a plain integer ("3"),
// a quoted ETag ("\"3\""), a weak ETag (W/"3"), or the first entry of an
// If-Match list ("\"1\", \"2\""). Empty values and the wildcard "*" return
// nil, meaning no version precondition. Non-numeric or non-positive values
// also return nil so callers fall back to the compatible last-write-wins path.
func ParseVersionPrecondition(value string) *int {
	value = strings.TrimSpace(value)
	if value == "" || value == "*" {
		return nil
	}

	// If-Match may contain a comma-separated list of entity tags; the bookmark
	// version is a single value, so the first tag is the relevant one.
	if idx := strings.IndexByte(value, ','); idx >= 0 {
		value = value[:idx]
	}

	value = strings.TrimSpace(value)
	value = strings.TrimPrefix(value, "W/")
	value = strings.TrimSpace(value)
	value = strings.Trim(value, `"`)
	value = strings.TrimSpace(value)

	version, err := strconv.Atoi(value)
	if err != nil || version <= 0 {
		return nil
	}
	return &version
}
