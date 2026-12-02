package cmd

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/PuerkitoBio/goquery"
	"github.com/go-shiori/shiori/internal/database"
	"github.com/go-shiori/shiori/internal/model"
	"github.com/go-shiori/shiori/internal/testutil"
	"github.com/stretchr/testify/require"
)

// TestExportCommand_NetscapeRoundTrip runs the actual `shiori export` cobra
// command against a database seeded with the fixed special-character set and
// verifies the produced Netscape file can be parsed back into the same
// bookmark set with all values correctly escaped.
func TestExportCommand_NetscapeRoundTrip(t *testing.T) {
	ctx := context.Background()

	storageDir := t.TempDir()
	dbPath := filepath.Join(storageDir, "shiori.db")

	// Seed the fixed bookmark set directly into the database the CLI will open.
	db, err := database.OpenSQLiteDatabase(ctx, dbPath)
	require.NoError(t, err)
	require.NoError(t, db.Migrate(ctx))

	fixed := testutil.FixedExportBookmarks()
	saved, err := db.SaveBookmarks(ctx, true, fixed...)
	require.NoError(t, err)
	require.Len(t, saved, len(fixed))

	wantBookmarks, err := db.GetBookmarks(ctx, model.DBGetBookmarksOptions{OrderMethod: model.DefaultOrder})
	require.NoError(t, err)
	wantSigs := exportSignatures(wantBookmarks)

	// Run the real export command, writing to a file inside the temp dir.
	outFile := filepath.Join(storageDir, "exported.html")
	root := ShioriCmd()
	root.SetArgs([]string{"export", outFile, "--storage-directory", storageDir})
	require.NoError(t, root.Execute())

	body, err := os.ReadFile(outFile)
	require.NoError(t, err)
	exported := string(body)

	require.Contains(t, exported, "<!DOCTYPE NETSCAPE-Bookmark-file-1>")
	require.True(t, bytes.HasSuffix(body, []byte("</DL>\n")))

	// Escaping / injection safety at the CLI surface. The fixture title
	// literally contains "&amp;" and "<tag>", so the exporter must escape
	// the ampersand once more ("&amp;amp;") and the angle brackets.
	require.Contains(t, exported, `Query &amp;amp; Stuff &lt;tag&gt;`)
	require.Contains(t, exported, `?a=1&amp;b=2&amp;c=3`)
	require.NotContains(t, exported, `<A HREF="https://injected.example/extra">`)
	require.NotContains(t, exported, "<script>alert(1)</script>")
	require.Contains(t, exported, `&lt;/A&gt;&lt;DT&gt;&lt;A HREF=&#34;https://injected.example/extra&#34;&gt;`)

	// Parse the file exactly like the import command does and compare.
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(body))
	require.NoError(t, err)

	got := []model.BookmarkDTO{}
	doc.Find("dt>a").Each(func(_ int, a *goquery.Selection) {
		url, _ := a.Attr("href")
		title := a.Text()
		strTags, _ := a.Attr("tags")
		tags := []model.TagDTO{}
		for _, tag := range splitCommaTags(strTags) {
			tags = append(tags, model.TagDTO{Tag: model.Tag{Name: tag}})
		}
		got = append(got, model.BookmarkDTO{
			Bookmark: model.Bookmark{URL: url, Title: title},
			Tags:     tags,
		})
	})

	require.Len(t, got, len(fixed), "CLI export must not inject extra entries")
	require.Equal(t, wantSigs, exportSignatures(got))

	require.NoError(t, db.ReaderDB().Close())
}

func exportSignatures(bookmarks []model.BookmarkDTO) []string {
	sigs := make([]string, 0, len(bookmarks))
	for _, b := range bookmarks {
		tags := make([]string, 0, len(b.Tags))
		for _, tag := range b.Tags {
			tags = append(tags, tag.Name)
		}
		sort.Strings(tags)
		sigs = append(sigs, b.URL+"\x00"+b.Title+"\x00"+joinComma(tags))
	}
	sort.Strings(sigs)
	return sigs
}

func splitCommaTags(raw string) []string {
	out := []string{}
	start := 0
	for i := 0; i <= len(raw); i++ {
		if i == len(raw) || raw[i] == ',' {
			tag := raw[start:i]
			if tag != "" {
				out = append(out, tag)
			}
			start = i + 1
		}
	}
	return out
}

func joinComma(parts []string) string {
	out := ""
	for i, p := range parts {
		if i > 0 {
			out += ","
		}
		out += p
	}
	return out
}
