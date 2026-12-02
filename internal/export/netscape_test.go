package export

import (
	"bytes"
	"strings"
	"testing"

	"github.com/PuerkitoBio/goquery"
	"github.com/go-shiori/shiori/internal/model"
	"github.com/stretchr/testify/require"
)

// netscapeEntry is the subset of a parsed <DT><A> entry needed for
// round-trip assertions.
type netscapeEntry struct {
	Title string
	URL   string
	Tags  []string
}

// parseNetscape mimics the entry extraction in internal/cmd/import.go so the
// tests verify the exported document is consumable by the real importer's
// parsing logic.
func parseNetscape(t *testing.T, doc []byte) []netscapeEntry {
	t.Helper()

	parsed, err := goquery.NewDocumentFromReader(bytes.NewReader(doc))
	require.NoError(t, err)

	entries := []netscapeEntry{}
	parsed.Find("dt>a").Each(func(_ int, a *goquery.Selection) {
		tagsAttr, _ := a.Attr("tags")
		tags := []string{}
		for _, tag := range strings.Split(tagsAttr, ",") {
			if tag != "" {
				tags = append(tags, tag)
			}
		}
		url, _ := a.Attr("href")
		entries = append(entries, netscapeEntry{
			Title: a.Text(),
			URL:   url,
			Tags:  tags,
		})
	})
	return entries
}

func specialCharBookmarks() []model.BookmarkDTO {
	return []model.BookmarkDTO{
		{
			Bookmark: model.Bookmark{
				ID:         1,
				URL:        "https://example.com/search?a=1&b=2",
				Title:      `A & B <C> "D" 'E'`,
				ModifiedAt: "2024-01-02 03:04:05",
			},
			Tags: []model.TagDTO{{Tag: model.Tag{Name: "tag&co"}}, {Tag: model.Tag{Name: `"quoted"`}}},
		},
		{
			Bookmark: model.Bookmark{
				ID:         2,
				URL:        `https://evil.example/x"y=<z>`,
				Title:      `</A><DT><A HREF="https://injected.example/extra">INJECTED</A>`,
				ModifiedAt: "2024-02-03 04:05:06",
			},
			Tags: []model.TagDTO{{Tag: model.Tag{Name: `"><script>alert(1)</script>`}}},
		},
		{
			Bookmark: model.Bookmark{
				ID:         3,
				URL:        "https://example.com/unicode/书签",
				Title:      "中文标题 ☃ & <ok>",
				ModifiedAt: "2024-03-04 05:06:07",
			},
			Tags: []model.TagDTO{{Tag: model.Tag{Name: "中文标签"}}},
		},
	}
}

func TestWriteDocument_HeaderAndFooter(t *testing.T) {
	var buf bytes.Buffer
	require.NoError(t, WriteDocument(&buf, nil))

	out := buf.String()
	require.True(t, strings.HasPrefix(out, "<!DOCTYPE NETSCAPE-Bookmark-file-1>"))
	require.Contains(t, out, `<META HTTP-EQUIV="Content-Type" CONTENT="text/html; charset=UTF-8">`)
	require.Contains(t, out, "<TITLE>Bookmarks</TITLE>")
	require.Contains(t, out, "<H1>Bookmarks</H1>")
	require.Contains(t, out, "<DL>")
	require.True(t, strings.HasSuffix(out, "</DL>\n"))
}

func TestWriteDocument_EscapesSpecialCharacters(t *testing.T) {
	var buf bytes.Buffer
	require.NoError(t, WriteDocument(&buf, specialCharBookmarks()))
	out := buf.String()

	// Every HTML-special character in dynamic values must be entity-encoded.
	require.Contains(t, out, "A &amp; B &lt;C&gt; &#34;D&#34; &#39;E&#39;")
	require.Contains(t, out, "?a=1&amp;b=2")
	require.Contains(t, out, "tag&amp;co")
	require.Contains(t, out, "&#34;quoted&#34;")
	require.Contains(t, out, "&#34;&gt;&lt;script&gt;alert(1)&lt;/script&gt;")

	// The injection payload must never appear as live markup: the forged
	// anchor must not exist in the raw document.
	require.NotContains(t, out, `<A HREF="https://injected.example/extra">`)
	require.NotContains(t, out, "<script>alert(1)</script>")
	require.Contains(t, out, `&lt;/A&gt;&lt;DT&gt;&lt;A HREF=&#34;https://injected.example/extra&#34;&gt;INJECTED&lt;/A&gt;`)
}

func TestWriteDocument_RoundTripsThroughGoquery(t *testing.T) {
	bookmarks := specialCharBookmarks()

	var buf bytes.Buffer
	require.NoError(t, WriteDocument(&buf, bookmarks))

	entries := parseNetscape(t, buf.Bytes())
	require.Len(t, entries, len(bookmarks), "no extra entries may be injected")

	for i, book := range bookmarks {
		got := entries[i]
		require.Equal(t, book.Title, got.Title, "title mismatch for bookmark %d", book.ID)
		require.Equal(t, book.URL, got.URL, "url mismatch for bookmark %d", book.ID)

		wantTags := make([]string, 0, len(book.Tags))
		for _, tag := range book.Tags {
			wantTags = append(wantTags, tag.Name)
		}
		require.Equal(t, wantTags, got.Tags, "tags mismatch for bookmark %d", book.ID)
	}
}

func TestWriteDocument_PreservesOrder(t *testing.T) {
	bookmarks := specialCharBookmarks()
	// Reverse the input order; the writer must preserve the order it is
	// given (the handler supplies database id-ascending order).
	reversed := []model.BookmarkDTO{bookmarks[2], bookmarks[1], bookmarks[0]}

	var buf bytes.Buffer
	require.NoError(t, WriteDocument(&buf, reversed))

	entries := parseNetscape(t, buf.Bytes())
	require.Len(t, entries, 3)
	require.Equal(t, reversed[0].URL, entries[0].URL)
	require.Equal(t, reversed[1].URL, entries[1].URL)
	require.Equal(t, reversed[2].URL, entries[2].URL)
}

func TestWriteDocument_Timestamps(t *testing.T) {
	var buf bytes.Buffer
	book := model.BookmarkDTO{
		Bookmark: model.Bookmark{ID: 7, URL: "https://example.com/ts", Title: "ts", ModifiedAt: "2024-01-02 03:04:05"},
	}
	require.NoError(t, WriteDocument(&buf, []model.BookmarkDTO{book}))

	// 2024-01-02 03:04:05 UTC == 1704164645.
	require.Contains(t, buf.String(), `ADD_DATE="1704164645"`)
	require.Contains(t, buf.String(), `LAST_MODIFIED="1704164645"`)
}

// errWriter always fails writes.
type errWriter struct{}

func (errWriter) Write([]byte) (int, error) { return 0, bytes.ErrTooLarge }

func TestWriteDocument_WriteFailureIsPropagated(t *testing.T) {
	require.Error(t, WriteDocument(errWriter{}, specialCharBookmarks()))

	exporter := NewExporter(errWriter{})
	require.Error(t, exporter.WriteHeader())
	require.Error(t, exporter.WriteBookmark(specialCharBookmarks()[0]))
	require.Error(t, exporter.WriteFooter())
}

// failAfterWriter accepts up to budget bytes then fails, recording everything
// it received.
type failAfterWriter struct {
	budget int
	buf    bytes.Buffer
}

func (w *failAfterWriter) Write(p []byte) (int, error) {
	if w.budget <= 0 {
		return 0, bytes.ErrTooLarge
	}
	if len(p) > w.budget {
		n, _ := w.buf.Write(p[:w.budget])
		w.budget = 0
		return n, bytes.ErrTooLarge
	}
	_, _ = w.buf.Write(p)
	w.budget -= len(p)
	return len(p), nil
}

func TestWriteDocument_MidStreamFailureLeavesNoCompleteDocument(t *testing.T) {
	w := &failAfterWriter{budget: 300}
	err := WriteDocument(w, specialCharBookmarks())
	require.Error(t, err)

	// The footer must never be emitted after a mid-stream failure, so the
	// partial output cannot be mistaken for a complete backup.
	require.NotContains(t, w.buf.String(), "</DL>")
}

func TestEscapeValue(t *testing.T) {
	cases := map[string]string{
		"plain":              "plain",
		"a&b":                "a&amp;b",
		"<x>":                "&lt;x&gt;",
		`"q"`:                "&#34;q&#34;",
		"'s'":                "&#39;s&#39;",
		"中文":                 "中文",
		"":                   "",
		"</A><DT><A HREF=x>": "&lt;/A&gt;&lt;DT&gt;&lt;A HREF=x&gt;",
	}
	for input, want := range cases {
		require.Equal(t, want, EscapeValue(input), "EscapeValue(%q)", input)
	}
}
