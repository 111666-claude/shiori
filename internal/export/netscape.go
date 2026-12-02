// Package export contains the shared logic for exporting bookmarks in the
// Netscape Bookmark File Format (the format understood by the import command
// and by most browsers).
//
// The writer is used by both the command-line export command and the
// authenticated HTTP export endpoint, so both surfaces produce identical,
// safely escaped documents.
package export

import (
	"fmt"
	"html"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/go-shiori/shiori/internal/model"
)

// Filename is the suggested file name for HTTP download responses.
const Filename = "shiori-bookmarks.html"

// Document header and footer, matching the historical CLI export output so
// existing tooling and the import command keep working unchanged.
const (
	header = `<!DOCTYPE NETSCAPE-Bookmark-file-1>` +
		`<META HTTP-EQUIV="Content-Type" CONTENT="text/html; charset=UTF-8">` +
		`<TITLE>Bookmarks</TITLE>` +
		`<H1>Bookmarks</H1>` +
		`<DL>` + "\n"
	footer = `</DL>` + "\n"
)

// Exporter streams a Netscape Bookmark HTML document to an io.Writer, one
// bookmark at a time.
//
// Every dynamic value (title, URL and tag names) is HTML-escaped before being
// written. This guarantees that untrusted bookmark data cannot break out of
// an attribute or an anchor element and inject additional entries into the
// exported document.
//
// All write errors are propagated to the caller; a failed write means the
// document is incomplete and must not be reported as a successful export.
type Exporter struct {
	w io.Writer
}

// NewExporter creates an Exporter that writes to w.
func NewExporter(w io.Writer) *Exporter {
	return &Exporter{w: w}
}

// WriteHeader writes the Netscape document preamble.
func (e *Exporter) WriteHeader() error {
	if _, err := io.WriteString(e.w, header); err != nil {
		return fmt.Errorf("write Netscape header: %w", err)
	}
	return nil
}

// WriteBookmark writes a single <DT><A> entry for book.
func (e *Exporter) WriteBookmark(book model.BookmarkDTO) error {
	tags := make([]string, 0, len(book.Tags))
	for _, tag := range book.Tags {
		tags = append(tags, EscapeValue(tag.Name))
	}

	// The legacy CLI used the modified timestamp for both ADD_DATE and
	// LAST_MODIFIED; keep the same semantics for compatibility.
	unixTimestamp := strconv.FormatInt(BookmarkTimestamp(book), 10)

	line := fmt.Sprintf(
		`<DT><A HREF="%s" ADD_DATE="%s" LAST_MODIFIED="%s" TAGS="%s">%s</A>`+"\n",
		EscapeValue(book.URL),
		unixTimestamp,
		unixTimestamp,
		strings.Join(tags, ","),
		EscapeValue(book.Title),
	)

	if _, err := io.WriteString(e.w, line); err != nil {
		return fmt.Errorf("write bookmark %d: %w", book.ID, err)
	}
	return nil
}

// WriteFooter writes the closing </DL> tag. It must be called only after all
// entries have been written successfully.
func (e *Exporter) WriteFooter() error {
	if _, err := io.WriteString(e.w, footer); err != nil {
		return fmt.Errorf("write Netscape footer: %w", err)
	}
	return nil
}

// WriteDocument writes a complete Netscape document containing every bookmark.
// It is a convenience wrapper around Exporter for callers that already have
// the full result set.
func WriteDocument(w io.Writer, bookmarks []model.BookmarkDTO) error {
	exporter := NewExporter(w)
	if err := exporter.WriteHeader(); err != nil {
		return err
	}
	for i := range bookmarks {
		if err := exporter.WriteBookmark(bookmarks[i]); err != nil {
			return err
		}
	}
	if err := exporter.WriteFooter(); err != nil {
		return err
	}
	return nil
}

// EscapeValue escapes a value destined for either an HTML text node or a
// double-quoted attribute. html.EscapeString escapes &, <, >, ' and ",
// which prevents attribute breakout and markup injection in both positions.
func EscapeValue(value string) string {
	return html.EscapeString(value)
}

// BookmarkTimestamp returns the Unix timestamp used for the ADD_DATE and
// LAST_MODIFIED attributes. It parses the database date format and falls back
// to the current time when the stored value cannot be parsed, mirroring the
// historical CLI export behavior.
func BookmarkTimestamp(book model.BookmarkDTO) int64 {
	if modifiedTime, err := time.Parse(model.DatabaseDateFormat, book.ModifiedAt); err == nil {
		return modifiedTime.Unix()
	}
	return time.Now().Unix()
}
