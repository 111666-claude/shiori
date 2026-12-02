package database

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/go-shiori/shiori/internal/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// intPtr returns a pointer to v.
func intPtr(v int) *int { return &v }

// testBookmarkOptimisticVersioning exercises the optional version precondition
// for single-bookmark updates through the shared SaveBookmarks path. Because it
// is registered in the testDatabase case map, it runs against SQLite as well as
// PostgreSQL, MySQL and MariaDB whenever their test URLs are configured.
func testBookmarkOptimisticVersioning(t *testing.T, db model.DB) {
	ctx := context.TODO()
	unique := fmt.Sprintf("%d", time.Now().UnixNano())

	createBookmark := func(suffix, title, tagName string) model.BookmarkDTO {
		book := model.BookmarkDTO{
			Bookmark: model.Bookmark{
				URL:   fmt.Sprintf("https://example.com/version-%s-%s", unique, suffix),
				Title: title,
			},
		}
		if tagName != "" {
			book.Tags = []model.TagDTO{{Tag: model.Tag{Name: tagName}}}
		}
		res, err := db.SaveBookmarks(ctx, true, book)
		require.NoError(t, err, "creating bookmark must succeed")
		require.Len(t, res, 1)
		return res[0]
	}

	reload := func(id int) model.BookmarkDTO {
		book, exists, err := db.GetBookmark(ctx, id, "")
		require.NoError(t, err)
		require.True(t, exists, "bookmark %d must exist", id)
		return book
	}

	t.Run("new bookmark starts at version 1", func(t *testing.T) {
		created := createBookmark("initial", "Initial", "initial-tag")
		assert.Equal(t, 1, created.Version, "created bookmark must report version 1")

		stored := reload(created.ID)
		assert.Equal(t, 1, stored.Version)
		assert.Len(t, stored.Tags, 1)
		assert.Equal(t, "initial-tag", stored.Tags[0].Name)
	})

	t.Run("consecutive updates advance and return the new version", func(t *testing.T) {
		created := createBookmark("chain", "Chain One", "chain-tag")
		currentVersion := created.Version

		// Rapid successive updates (no sleep between them) must each advance
		// the integer version exactly once, independent of timestamp precision.
		for step := 2; step <= 5; step++ {
			clientRead := reload(created.ID)
			require.Equal(t, currentVersion, clientRead.Version)

			update := clientRead
			update.Title = fmt.Sprintf("Chain Step %d", step)
			update.ExpectedVersion = intPtr(clientRead.Version)

			res, err := db.SaveBookmarks(ctx, false, update)
			require.NoError(t, err, "version-matched update %d must succeed", step)
			require.Len(t, res, 1)
			assert.Equal(t, step, res[0].Version, "success response must carry the new version")

			currentVersion = res[0].Version
		}

		stored := reload(created.ID)
		assert.Equal(t, 5, stored.Version)
		assert.Equal(t, "Chain Step 5", stored.Title)
	})

	t.Run("update changing title and tags together succeeds and bumps version", func(t *testing.T) {
		created := createBookmark("combined", "Combined Original", "old-tag")
		require.Equal(t, 1, created.Version)

		// Simulate a client that read version 1 and submits new title plus a
		// full tag reconciliation using the Deleted marker for the removed
		// association and a name-only new tag.
		current := reload(created.ID)
		require.Len(t, current.Tags, 1)
		oldTagID := current.Tags[0].ID

		update := current
		update.Title = "Combined Updated"
		update.Tags = []model.TagDTO{
			{Tag: model.Tag{ID: oldTagID, Name: "old-tag"}, Deleted: true},
			{Tag: model.Tag{Name: "brand-new-tag"}},
		}
		update.ExpectedVersion = intPtr(1)

		res, err := db.SaveBookmarks(ctx, false, update)
		require.NoError(t, err, "combined title+tags update with matching version must succeed")
		assert.Equal(t, 2, res[0].Version)

		stored := reload(created.ID)
		assert.Equal(t, 2, stored.Version)
		assert.Equal(t, "Combined Updated", stored.Title)
		require.Len(t, stored.Tags, 1, "old tag association must be replaced")
		assert.Equal(t, "brand-new-tag", stored.Tags[0].Name)
	})

	t.Run("stale version conflict changes neither bookmark nor tags", func(t *testing.T) {
		created := createBookmark("conflict", "Conflict Original", "keep-tag")

		// First editor commits version 1 -> 2, replacing keep-tag with first-tag.
		current := reload(created.ID)
		require.Len(t, current.Tags, 1)
		keepTagID := current.Tags[0].ID

		first := current
		first.Title = "First Editor Wins"
		first.Tags = []model.TagDTO{
			{Tag: model.Tag{ID: keepTagID, Name: "keep-tag"}, Deleted: true},
			{Tag: model.Tag{Name: "first-tag"}},
		}
		first.ExpectedVersion = intPtr(1)
		firstRes, err := db.SaveBookmarks(ctx, false, first)
		require.NoError(t, err)
		require.Equal(t, 2, firstRes[0].Version)

		// Second editor read version 1 and submits a title + tag change based
		// on that stale snapshot.
		now := reload(created.ID)
		require.Len(t, now.Tags, 1)
		require.Equal(t, "first-tag", now.Tags[0].Name)
		firstTagID := now.Tags[0].ID

		stale := now
		stale.Title = "Second Editor Overwrite"
		stale.Tags = []model.TagDTO{
			{Tag: model.Tag{ID: firstTagID, Name: "first-tag"}, Deleted: true},
			{Tag: model.Tag{Name: "second-intruder-tag"}},
		}
		stale.ExpectedVersion = intPtr(1)

		_, err = db.SaveBookmarks(ctx, false, stale)
		require.Error(t, err)
		assert.True(t, errors.Is(err, model.ErrBookmarkVersionConflict),
			"expected ErrBookmarkVersionConflict, got %v", err)

		// Nothing from the losing update must be persisted.
		stored := reload(created.ID)
		assert.Equal(t, 2, stored.Version, "version must not advance on conflict")
		assert.Equal(t, "First Editor Wins", stored.Title, "title must not be overwritten")
		require.Len(t, stored.Tags, 1, "tags must not change on conflict")
		assert.Equal(t, "first-tag", stored.Tags[0].Name)
	})

	t.Run("update after deletion returns not found and does not resurrect", func(t *testing.T) {
		created := createBookmark("deleted", "Deleted Bookmark", "doomed-tag")
		deletedID := created.ID

		require.NoError(t, db.DeleteBookmarks(ctx, deletedID))

		// A client still holding version 1 submits an update after deletion.
		stale := model.BookmarkDTO{
			Bookmark: model.Bookmark{
				ID:    deletedID,
				URL:   fmt.Sprintf("https://example.com/version-%s-deleted", unique),
				Title: "Zombie Update",
			},
			Tags:            []model.TagDTO{{Tag: model.Tag{Name: "zombie-tag"}}},
			ExpectedVersion: intPtr(1),
		}
		_, err := db.SaveBookmarks(ctx, false, stale)
		require.Error(t, err)
		assert.True(t, errors.Is(err, model.ErrBookmarkNotFound),
			"expected ErrBookmarkNotFound for deleted bookmark, got %v", err)

		_, exists, err := db.GetBookmark(ctx, deletedID, "")
		require.NoError(t, err)
		assert.False(t, exists, "deleted bookmark must not be resurrected by a stale update")

		// Tag associations must have been removed with the bookmark.
		tags, err := db.GetTags(ctx, model.DBListTagsOptions{BookmarkID: deletedID})
		require.NoError(t, err)
		assert.Empty(t, tags)
	})

	t.Run("concurrent same-version updates have exactly one winner", func(t *testing.T) {
		created := createBookmark("race", "Race Original", "race-tag")
		const racers = 8

		var wg sync.WaitGroup
		errs := make(chan error, racers)
		for i := 0; i < racers; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				// Every racer acts on the same read version 1.
				racer := model.BookmarkDTO{
					Bookmark: model.Bookmark{
						ID:    created.ID,
						URL:   created.URL,
						Title: fmt.Sprintf("Racer %d", i),
					},
					ExpectedVersion: intPtr(1),
				}
				_, err := db.SaveBookmarks(ctx, false, racer)
				errs <- err
			}(i)
		}
		wg.Wait()
		close(errs)

		successes, conflicts := 0, 0
		for err := range errs {
			if err == nil {
				successes++
			} else if errors.Is(err, model.ErrBookmarkVersionConflict) {
				conflicts++
			} else {
				t.Errorf("unexpected concurrent update error: %v", err)
			}
		}
		assert.Equal(t, 1, successes, "exactly one concurrent update must win")
		assert.Equal(t, racers-1, conflicts, "all stale concurrent updates must conflict")

		stored := reload(created.ID)
		assert.Equal(t, 2, stored.Version, "the winner must advance the version exactly once")
		assert.Contains(t, []string{"Racer 0", "Racer 1", "Racer 2", "Racer 3", "Racer 4", "Racer 5", "Racer 6", "Racer 7"}, stored.Title)
		require.Len(t, stored.Tags, 1, "pre-existing tags must survive the race")
		assert.Equal(t, "race-tag", stored.Tags[0].Name)
	})

	t.Run("update without precondition stays compatible and still bumps version", func(t *testing.T) {
		created := createBookmark("legacy", "Legacy Original", "legacy-tag")
		assert.Equal(t, 1, created.Version)

		// Old clients do not send a version precondition; the DTO carries no
		// ExpectedVersion and the save must behave as last-write-wins.
		legacy := created
		legacy.Title = "Legacy Overwrite"
		legacy.ExpectedVersion = nil

		res, err := db.SaveBookmarks(ctx, false, legacy)
		require.NoError(t, err, "updates without a precondition must remain compatible")
		require.Len(t, res, 1)
		assert.Equal(t, 2, res[0].Version, "unconditional update must still return the new version")

		stored := reload(created.ID)
		assert.Equal(t, "Legacy Overwrite", stored.Title)
		assert.Equal(t, 2, stored.Version)
	})
}
