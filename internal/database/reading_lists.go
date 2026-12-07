package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/go-shiori/shiori/internal/model"
	"github.com/huandu/go-sqlbuilder"
	"github.com/jmoiron/sqlx"
)

// Compile-time assertions that the shared reading-list implementation on
// dbbase satisfies the model.DB interface for every supported dialect.
var (
	_ model.DB = (*SQLiteDatabase)(nil)
	_ model.DB = (*PGDatabase)(nil)
	_ model.DB = (*MySQLDatabase)(nil)
)

func readingListNow() string {
	return time.Now().UTC().Format(model.DatabaseDateFormat)
}

// readingListTx runs fn inside a transaction on the writer connection.
func (db *dbbase) readingListTx(ctx context.Context, fn func(tx *sqlx.Tx) error) error {
	tx, err := db.writer.BeginTxx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin reading list transaction: %w", err)
	}
	defer tx.Rollback() // no-op after a successful commit

	if err := fn(tx); err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit reading list transaction: %w", err)
	}
	return nil
}

// checkBookmarksExistInTx verifies that every bookmark ID exists. It runs in
// the caller's transaction so list membership and bookmark validation commit
// atomically.
func checkBookmarksExistInTx(ctx context.Context, tx *sqlx.Tx, bookmarkIDs []int) error {
	if len(bookmarkIDs) == 0 {
		return nil
	}

	query, args, err := sqlx.In(`SELECT id FROM bookmark WHERE id IN (?)`, bookmarkIDs)
	if err != nil {
		return fmt.Errorf("failed to expand bookmark id query: %w", err)
	}
	query = tx.Rebind(query)

	var existingIDs []int
	if err := tx.SelectContext(ctx, &existingIDs, query, args...); err != nil {
		return fmt.Errorf("failed to check bookmarks existence: %w", err)
	}

	if len(existingIDs) != len(bookmarkIDs) {
		missing := make([]int, 0)
		existing := make(map[int]struct{}, len(existingIDs))
		for _, id := range existingIDs {
			existing[id] = struct{}{}
		}
		for _, id := range bookmarkIDs {
			if _, ok := existing[id]; !ok {
				missing = append(missing, id)
			}
		}
		return fmt.Errorf("%w: missing bookmark ids %v", model.ErrReadingListBookmarkMissing, missing)
	}

	return nil
}

// mapReadingListWriteError translates dialect-specific constraint failures
// into domain errors the HTTP layer can map to status codes.
func mapReadingListWriteError(err error) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	if isSlugUniqueViolation(msg) {
		return fmt.Errorf("%w: %s", model.ErrReadingListSlugTaken, msg)
	}
	return err
}

func isSlugUniqueViolation(msg string) bool {
	// SQLite: "UNIQUE constraint failed: reading_list.slug"
	if strings.Contains(msg, "UNIQUE constraint failed: reading_list.slug") {
		return true
	}
	// PostgreSQL: duplicate key value violates unique constraint "reading_list_slug_UNIQUE"
	if strings.Contains(msg, "reading_list_slug") && strings.Contains(msg, "unique constraint") {
		return true
	}
	// MySQL/MariaDB: Duplicate entry '...' for key 'reading_list.reading_list_slug_UNIQUE'
	if strings.Contains(msg, "Duplicate entry") && strings.Contains(msg, "reading_list_slug") {
		return true
	}
	return false
}

const readingListColumns = `id, slug, title, description, version, created_at, updated_at`

// CreateReadingList creates a list with its ordered items atomically.
func (db *dbbase) CreateReadingList(ctx context.Context, list model.ReadingList, bookmarkIDs []int) (model.ReadingList, error) {
	now := readingListNow()
	list.CreatedAt = now
	list.UpdatedAt = now
	if list.Version <= 0 {
		list.Version = 1
	}

	err := db.readingListTx(ctx, func(tx *sqlx.Tx) error {
		if err := checkBookmarksExistInTx(ctx, tx, bookmarkIDs); err != nil {
			return err
		}

		insertList := tx.Rebind(`INSERT INTO reading_list
			(slug, title, description, version, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?)`)

		var listID int64
		if db.flavor == sqlbuilder.PostgreSQL {
			row := tx.QueryRowxContext(ctx, insertList+` RETURNING id`,
				list.Slug, list.Title, list.Description, list.Version, list.CreatedAt, list.UpdatedAt)
			if err := row.Scan(&listID); err != nil {
				return mapReadingListWriteError(err)
			}
		} else {
			res, err := tx.ExecContext(ctx, insertList,
				list.Slug, list.Title, list.Description, list.Version, list.CreatedAt, list.UpdatedAt)
			if err != nil {
				return mapReadingListWriteError(err)
			}
			listID, err = res.LastInsertId()
			if err != nil {
				return fmt.Errorf("failed to get new reading list id: %w", err)
			}
		}
		list.ID = int(listID)

		insertItem := tx.Rebind(`INSERT INTO reading_list_item
			(list_id, bookmark_id, position, created_at) VALUES (?, ?, ?, ?)`)
		for position, bookmarkID := range bookmarkIDs {
			if _, err := tx.ExecContext(ctx, insertItem, list.ID, bookmarkID, position, now); err != nil {
				return mapReadingListWriteError(err)
			}
		}

		return nil
	})
	if err != nil {
		return model.ReadingList{}, err
	}

	return list, nil
}

// GetReadingList fetches a list by ID.
func (db *dbbase) GetReadingList(ctx context.Context, id int) (model.ReadingList, bool, error) {
	var list model.ReadingList
	query := db.reader.Rebind(`SELECT ` + readingListColumns + ` FROM reading_list WHERE id = ?`)
	err := db.reader.GetContext(ctx, &list, query, id)
	if errors.Is(err, sql.ErrNoRows) {
		return model.ReadingList{}, false, nil
	}
	if err != nil {
		return model.ReadingList{}, false, fmt.Errorf("failed to get reading list %d: %w", id, err)
	}
	return list, true, nil
}

// GetReadingListBySlug fetches a list by its public slug.
func (db *dbbase) GetReadingListBySlug(ctx context.Context, slug string) (model.ReadingList, bool, error) {
	var list model.ReadingList
	query := db.reader.Rebind(`SELECT ` + readingListColumns + ` FROM reading_list WHERE slug = ?`)
	err := db.reader.GetContext(ctx, &list, query, slug)
	if errors.Is(err, sql.ErrNoRows) {
		return model.ReadingList{}, false, nil
	}
	if err != nil {
		return model.ReadingList{}, false, fmt.Errorf("failed to get reading list by slug %q: %w", slug, err)
	}
	return list, true, nil
}

// ListReadingLists returns all lists ordered by most recently updated first.
func (db *dbbase) ListReadingLists(ctx context.Context) ([]model.ReadingList, error) {
	lists := []model.ReadingList{}
	query := db.reader.Rebind(`SELECT ` + readingListColumns + ` FROM reading_list ORDER BY updated_at DESC, id DESC`)
	if err := db.reader.SelectContext(ctx, &lists, query); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("failed to list reading lists: %w", err)
	}
	return lists, nil
}

// GetReadingListItems returns the ordered membership rows of a list.
func (db *dbbase) GetReadingListItems(ctx context.Context, listID int) ([]model.ReadingListItemRow, error) {
	items := []model.ReadingListItemRow{}
	query := db.reader.Rebind(`SELECT list_id, bookmark_id, position
		FROM reading_list_item WHERE list_id = ? ORDER BY position ASC, id ASC`)
	if err := db.reader.SelectContext(ctx, &items, query, listID); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("failed to get reading list items for list %d: %w", listID, err)
	}
	return items, nil
}

// CountPublicReadingListItems counts entries referencing a public bookmark.
func (db *dbbase) CountPublicReadingListItems(ctx context.Context, listID int) (int, error) {
	var count int
	query := db.reader.Rebind(`SELECT COUNT(*)
		FROM reading_list_item rli
		JOIN bookmark b ON b.id = rli.bookmark_id
		WHERE rli.list_id = ? AND b.public = 1`)
	if err := db.reader.GetContext(ctx, &count, query, listID); err != nil {
		return 0, fmt.Errorf("failed to count public items for list %d: %w", listID, err)
	}
	return count, nil
}

// loadReadingListVersionInTx returns the current version of a list inside a tx.
func loadReadingListVersionInTx(ctx context.Context, tx *sqlx.Tx, listID int) (int, error) {
	var version int
	err := tx.GetContext(ctx, &version, tx.Rebind(`SELECT version FROM reading_list WHERE id = ?`), listID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, model.ErrReadingListNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("failed to read reading list version: %w", err)
	}
	return version, nil
}

// UpdateReadingListMetadata applies a version-conditional metadata update.
func (db *dbbase) UpdateReadingListMetadata(ctx context.Context, id, expectedVersion int, title, description, slug string) (model.ReadingList, error) {
	now := readingListNow()
	var updated model.ReadingList

	err := db.readingListTx(ctx, func(tx *sqlx.Tx) error {
		result, err := tx.ExecContext(ctx, tx.Rebind(`UPDATE reading_list
			SET title = ?, description = ?, slug = ?, version = version + 1, updated_at = ?
			WHERE id = ? AND version = ?`),
			title, description, slug, now, id, expectedVersion)
		if err != nil {
			return mapReadingListWriteError(err)
		}

		affected, err := result.RowsAffected()
		if err != nil {
			return fmt.Errorf("failed to read rows affected: %w", err)
		}
		if affected == 0 {
			current, verr := loadReadingListVersionInTx(ctx, tx, id)
			if verr != nil {
				return verr
			}
			return &model.ReadingListVersionConflictError{
				ListID: id, ExpectedVersion: expectedVersion, CurrentVersion: current,
			}
		}

		if err := tx.GetContext(ctx, &updated, tx.Rebind(`SELECT `+readingListColumns+` FROM reading_list WHERE id = ?`), id); err != nil {
			return fmt.Errorf("failed to reload updated reading list: %w", err)
		}
		return nil
	})
	if err != nil {
		return model.ReadingList{}, err
	}
	return updated, nil
}

// ReplaceReadingListItems atomically replaces the ordered membership of a list
// after a version check. The conditional UPDATE takes the list row lock first,
// so two concurrent reorders based on the same version serialize: exactly one
// wins, the other gets a version conflict.
func (db *dbbase) ReplaceReadingListItems(ctx context.Context, listID, expectedVersion int, bookmarkIDs []int) (model.ReadingList, error) {
	now := readingListNow()
	var updated model.ReadingList

	err := db.readingListTx(ctx, func(tx *sqlx.Tx) error {
		// Version guard first: this is the optimistic concurrency check and
		// the serialization point for concurrent reorder requests.
		result, err := tx.ExecContext(ctx, tx.Rebind(`UPDATE reading_list
			SET version = version + 1, updated_at = ?
			WHERE id = ? AND version = ?`),
			now, listID, expectedVersion)
		if err != nil {
			return fmt.Errorf("failed to apply version check on reading list: %w", err)
		}

		affected, err := result.RowsAffected()
		if err != nil {
			return fmt.Errorf("failed to read rows affected: %w", err)
		}
		if affected == 0 {
			current, verr := loadReadingListVersionInTx(ctx, tx, listID)
			if verr != nil {
				return verr
			}
			return &model.ReadingListVersionConflictError{
				ListID: listID, ExpectedVersion: expectedVersion, CurrentVersion: current,
			}
		}

		// Validate the complete desired membership before touching rows.
		if err := checkBookmarksExistInTx(ctx, tx, bookmarkIDs); err != nil {
			return err
		}

		// Replace membership atomically with the new curated order.
		if _, err := tx.ExecContext(ctx, tx.Rebind(`DELETE FROM reading_list_item WHERE list_id = ?`), listID); err != nil {
			return fmt.Errorf("failed to clear reading list items: %w", err)
		}

		insertItem := tx.Rebind(`INSERT INTO reading_list_item
			(list_id, bookmark_id, position, created_at) VALUES (?, ?, ?, ?)`)
		stmt, err := tx.PreparexContext(ctx, insertItem)
		if err != nil {
			return fmt.Errorf("failed to prepare reading list item insert: %w", err)
		}
		defer stmt.Close()

		for position, bookmarkID := range bookmarkIDs {
			if _, err := stmt.ExecContext(ctx, listID, bookmarkID, position, now); err != nil {
				return mapReadingListWriteError(err)
			}
		}

		if err := tx.GetContext(ctx, &updated, tx.Rebind(`SELECT `+readingListColumns+` FROM reading_list WHERE id = ?`), listID); err != nil {
			return fmt.Errorf("failed to reload updated reading list: %w", err)
		}
		return nil
	})
	if err != nil {
		return model.ReadingList{}, err
	}
	return updated, nil
}

// DeleteReadingList removes a list; its items are removed by the foreign key
// ON DELETE CASCADE constraint.
func (db *dbbase) DeleteReadingList(ctx context.Context, id int) error {
	return db.readingListTx(ctx, func(tx *sqlx.Tx) error {
		result, err := tx.ExecContext(ctx, tx.Rebind(`DELETE FROM reading_list WHERE id = ?`), id)
		if err != nil {
			return fmt.Errorf("failed to delete reading list %d: %w", id, err)
		}
		affected, err := result.RowsAffected()
		if err != nil {
			return fmt.Errorf("failed to read rows affected: %w", err)
		}
		if affected == 0 {
			return model.ErrReadingListNotFound
		}
		return nil
	})
}
