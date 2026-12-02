package testutil

import "github.com/go-shiori/shiori/internal/model"

// FixedExportBookmarks is the deterministic bookmark set used by the
// Netscape export/import acceptance tests.
//
// It mixes ordinary Unicode data with values containing every character that
// is special in HTML text or double-quoted attributes (&, <, >, " and ') and
// with markup-injection payloads. A correct exporter must HTML-escape all of
// them, so re-parsing the exported document must yield exactly these entries
// instead of the injected extra anchors.
//
// Note that SaveBookmarks normalizes tag names (lower-casing and collapsing
// whitespace), so acceptance comparisons must read tags back from the
// database rather than comparing against the raw input.
func FixedExportBookmarks() []model.BookmarkDTO {
	return []model.BookmarkDTO{
		{
			Bookmark: model.Bookmark{
				URL:        "https://example.com/normal-bookmark",
				Title:      "Normal Bookmark — 你好世界 ☃",
				ModifiedAt: "2024-01-02 03:04:05",
			},
			Tags: []model.TagDTO{
				{Tag: model.Tag{Name: "Go"}},
				{Tag: model.Tag{Name: "Reference"}},
			},
		},
		{
			Bookmark: model.Bookmark{
				URL:        "https://example.com/search?a=1&b=2&c=3",
				Title:      `Query &amp; Stuff <tag> "double" 'single'`,
				ModifiedAt: "2024-02-03 04:05:06",
			},
			Tags: []model.TagDTO{
				{Tag: model.Tag{Name: "web"}},
				{Tag: model.Tag{Name: "api and co"}},
			},
		},
		{
			Bookmark: model.Bookmark{
				URL:        `https://evil.example/escape?q="x"&y=1`,
				Title:      `</A><DT><A HREF="https://injected.example/extra">INJECTED-ENTRY</A>`,
				ModifiedAt: "2024-03-04 05:06:07",
			},
			Tags: []model.TagDTO{
				{Tag: model.Tag{Name: `"><script>alert(1)</script>`}},
				{Tag: model.Tag{Name: "injection-test"}},
			},
		},
		{
			Bookmark: model.Bookmark{
				URL:        "https://example.com/unicode/书签?x=1",
				Title:      "Mixed 中文 & <b>bold</b> \"quotes\"",
				ModifiedAt: "2024-04-05 06:07:08",
			},
			Tags: []model.TagDTO{
				{Tag: model.Tag{Name: "中文标签"}},
				{Tag: model.Tag{Name: "escape-me"}},
			},
		},
	}
}

// FixedExportFilterBookmarks is a small deterministic set used to verify that
// the export endpoint applies the same keyword/tag/exclude filters as the
// bookmarks list API.
func FixedExportFilterBookmarks() []model.BookmarkDTO {
	return []model.BookmarkDTO{
		{
			Bookmark: model.Bookmark{
				URL:   "https://example.com/alpha-page",
				Title: "Alpha filter target",
			},
			Tags: []model.TagDTO{{Tag: model.Tag{Name: "alpha"}}},
		},
		{
			Bookmark: model.Bookmark{
				URL:   "https://example.com/beta-page",
				Title: "Beta filter target",
			},
			Tags: []model.TagDTO{{Tag: model.Tag{Name: "beta"}}},
		},
		{
			Bookmark: model.Bookmark{
				URL:   "https://example.com/alpha-beta-page",
				Title: "Alpha and beta",
			},
			Tags: []model.TagDTO{
				{Tag: model.Tag{Name: "alpha"}},
				{Tag: model.Tag{Name: "beta"}},
			},
		},
		{
			Bookmark: model.Bookmark{
				URL:   "https://example.com/plain-page",
				Title: "Plain unmatched page",
			},
			Tags: []model.TagDTO{{Tag: model.Tag{Name: "other"}}},
		},
	}
}
