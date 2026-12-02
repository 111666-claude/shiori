package cmd

import (
	"fmt"
	"os"
	fp "path/filepath"

	"github.com/go-shiori/shiori/internal/export"
	"github.com/go-shiori/shiori/internal/model"
	"github.com/spf13/cobra"
)

func exportCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "export target-file",
		Short: "Export bookmarks into HTML file in Netscape Bookmark format",
		Args:  cobra.ExactArgs(1),
		Run:   exportHandler,
	}

	return cmd
}

func exportHandler(cmd *cobra.Command, args []string) {
	_, deps := initShiori(cmd.Context(), cmd)

	// Fetch bookmarks from database. No filter is applied: the CLI exports the
	// whole collection, ordered by id (the database default).
	bookmarks, err := deps.Database().GetBookmarks(cmd.Context(), model.DBGetBookmarksOptions{})
	if err != nil {
		cError.Printf("Failed to get bookmarks: %v\n", err)
		os.Exit(1)
	}

	if len(bookmarks) == 0 {
		cError.Println("No saved bookmarks yet")
		return
	}

	// Make sure destination directory exist
	dstDir := fp.Dir(args[0])
	if err := os.MkdirAll(dstDir, model.DataDirPerm); err != nil {
		cError.Printf("Error creating destination directory: %s\n", err)
		os.Exit(1)
	}

	// Create destination file
	dstFile, err := os.Create(args[0])
	if err != nil {
		cError.Printf("Failed to create destination file: %v\n", err)
		os.Exit(1)
	}
	defer dstFile.Close()

	// Write exported bookmark to file using the shared Netscape writer.
	// All dynamic values are HTML-escaped, so special characters in titles,
	// URLs and tags cannot inject extra entries. Write errors are checked so
	// a failed export never leaves a silently truncated file.
	exporter := export.NewExporter(dstFile)

	if err := exporter.WriteHeader(); err != nil {
		cError.Printf("Failed to write export header: %v\n", err)
		os.Exit(1)
	}

	for _, book := range bookmarks {
		// Make sure title is valid (normalize whitespace / invalid UTF-8 and
		// fall back to the URL when empty), preserving historical behavior.
		book.Title = validateTitle(book.Title, book.URL)

		if err := exporter.WriteBookmark(book); err != nil {
			cError.Printf("Failed to write bookmark %d: %v\n", book.ID, err)
			os.Exit(1)
		}
	}

	if err := exporter.WriteFooter(); err != nil {
		cError.Printf("Failed to write export footer: %v\n", err)
		os.Exit(1)
	}

	// Flush data to storage
	if err := dstFile.Sync(); err != nil {
		cError.Printf("Failed to export the bookmarks: %v\n", err)
		os.Exit(1)
	}

	if err := dstFile.Close(); err != nil {
		cError.Printf("Failed to close export file: %v\n", err)
		os.Exit(1)
	}

	fmt.Println("Export finished")
}
