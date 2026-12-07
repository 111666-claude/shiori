package database

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/go-shiori/shiori/internal/model"
	"github.com/huandu/go-sqlbuilder"
	"github.com/jmoiron/sqlx"
)

// CreateAutoTagRule creates a new auto tag rule in the database.
func (db *dbbase) CreateAutoTagRule(ctx context.Context, rule model.AutoTagRule) (model.AutoTagRule, error) {
	sb := db.Flavor().NewInsertBuilder()
	sb.InsertInto("auto_tag_rule")
	sb.Cols("domain", "path_prefix", "tag_id")
	sb.Values(rule.Domain, rule.PathPrefix, rule.TagID)

	query, args := sb.Build()
	query = db.WriterDB().Rebind(query)

	if db.Flavor() == sqlbuilder.PostgreSQL {
		query += " RETURNING id, version"
		err := db.WriterDB().QueryRowContext(ctx, query, args...).Scan(&rule.ID, &rule.Version)
		if err != nil {
			return rule, fmt.Errorf("failed to create auto tag rule: %w", err)
		}
		return rule, nil
	}

	res, err := db.WriterDB().ExecContext(ctx, query, args...)
	if err != nil {
		return rule, fmt.Errorf("failed to create auto tag rule: %w", err)
	}

	id, err := res.LastInsertId()
	if err != nil {
		return rule, fmt.Errorf("failed to get auto tag rule ID: %w", err)
	}
	rule.ID = int(id)
	rule.Version = 1

	return rule, nil
}

// GetAutoTagRule fetches an auto tag rule (with its tag name) by ID.
func (db *dbbase) GetAutoTagRule(ctx context.Context, id int) (model.AutoTagRuleDTO, bool, error) {
	sb := db.Flavor().NewSelectBuilder()
	sb.Select("r.id", "r.domain", "r.path_prefix", "r.tag_id", "r.version", "t.name AS tag_name")
	sb.From("auto_tag_rule r")
	sb.JoinWithOption(sqlbuilder.InnerJoin, "tag t", "t.id = r.tag_id")
	sb.Where(sb.Equal("r.id", id))

	query, args := sb.Build()
	query = db.ReaderDB().Rebind(query)

	var rule model.AutoTagRuleDTO
	err := db.ReaderDB().GetContext(ctx, &rule, query, args...)
	if err != nil {
		if err == sql.ErrNoRows {
			return rule, false, nil
		}
		return rule, false, fmt.Errorf("failed to get auto tag rule: %w", err)
	}

	return rule, true, nil
}

// ListAutoTagRules fetches all auto tag rules (with their tag names).
func (db *dbbase) ListAutoTagRules(ctx context.Context) ([]model.AutoTagRuleDTO, error) {
	sb := db.Flavor().NewSelectBuilder()
	sb.Select("r.id", "r.domain", "r.path_prefix", "r.tag_id", "r.version", "t.name AS tag_name")
	sb.From("auto_tag_rule r")
	sb.JoinWithOption(sqlbuilder.InnerJoin, "tag t", "t.id = r.tag_id")
	sb.OrderBy("r.id")

	query, args := sb.Build()
	query = db.ReaderDB().Rebind(query)

	rules := []model.AutoTagRuleDTO{}
	err := db.ReaderDB().SelectContext(ctx, &rules, query, args...)
	if err != nil && err != sql.ErrNoRows {
		return nil, fmt.Errorf("failed to list auto tag rules: %w", err)
	}

	return rules, nil
}

// UpdateAutoTagRule updates an auto tag rule, bumping its version so that
// in-flight or already-generated previews are invalidated.
func (db *dbbase) UpdateAutoTagRule(ctx context.Context, rule model.AutoTagRule) error {
	sb := db.Flavor().NewUpdateBuilder()
	sb.Update("auto_tag_rule")
	sb.Set(
		sb.Assign("domain", rule.Domain),
		sb.Assign("path_prefix", rule.PathPrefix),
		sb.Assign("tag_id", rule.TagID),
		"version = version + 1",
	)
	sb.Where(sb.Equal("id", rule.ID))

	query, args := sb.Build()
	query = db.WriterDB().Rebind(query)

	return db.withTx(ctx, func(tx *sqlx.Tx) error {
		res, err := tx.ExecContext(ctx, query, args...)
		if err != nil {
			return fmt.Errorf("failed to update auto tag rule: %w", err)
		}

		rows, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("failed to get rows affected: %w", err)
		}
		if rows == 0 {
			return ErrNotFound
		}

		return nil
	})
}

// DeleteAutoTagRule removes an auto tag rule from the database.
func (db *dbbase) DeleteAutoTagRule(ctx context.Context, id int) error {
	sb := db.Flavor().NewDeleteBuilder()
	sb.DeleteFrom("auto_tag_rule")
	sb.Where(sb.Equal("id", id))

	query, args := sb.Build()
	query = db.WriterDB().Rebind(query)

	return db.withTx(ctx, func(tx *sqlx.Tx) error {
		res, err := tx.ExecContext(ctx, query, args...)
		if err != nil {
			return fmt.Errorf("failed to delete auto tag rule: %w", err)
		}

		rows, err := res.RowsAffected()
		if err != nil {
			return fmt.Errorf("failed to get rows affected: %w", err)
		}
		if rows == 0 {
			return ErrNotFound
		}

		return nil
	})
}

// ListBookmarkURLs fetches the ID, URL and title of every bookmark.
func (db *dbbase) ListBookmarkURLs(ctx context.Context) ([]model.BookmarkURL, error) {
	sb := db.Flavor().NewSelectBuilder()
	sb.Select("id", "url", "title")
	sb.From("bookmark")
	sb.OrderBy("id")

	query, args := sb.Build()
	query = db.ReaderDB().Rebind(query)

	bookmarks := []model.BookmarkURL{}
	err := db.ReaderDB().SelectContext(ctx, &bookmarks, query, args...)
	if err != nil && err != sql.ErrNoRows {
		return nil, fmt.Errorf("failed to list bookmark URLs: %w", err)
	}

	return bookmarks, nil
}

// GetBookmarkIDsWithTag returns the subset of bookmarkIDs that already have
// the given tag associated.
func (db *dbbase) GetBookmarkIDsWithTag(ctx context.Context, tagID int, bookmarkIDs []int) ([]int, error) {
	if len(bookmarkIDs) == 0 {
		return []int{}, nil
	}

	idsIface := make([]any, len(bookmarkIDs))
	for i, id := range bookmarkIDs {
		idsIface[i] = id
	}

	sb := db.Flavor().NewSelectBuilder()
	sb.Select("bookmark_id")
	sb.From("bookmark_tag")
	sb.Where(
		sb.Equal("tag_id", tagID),
		sb.In("bookmark_id", idsIface...),
	)

	query, args := sb.Build()
	query = db.ReaderDB().Rebind(query)

	ids := []int{}
	err := db.ReaderDB().SelectContext(ctx, &ids, query, args...)
	if err != nil && err != sql.ErrNoRows {
		return nil, fmt.Errorf("failed to get bookmarks with tag: %w", err)
	}

	return ids, nil
}

// ApplyAutoTagRuleBatch associates the rule's tag with the given bookmarks
// inside a single transaction. The version condition is re-checked inside
// the transaction; any failure rolls the whole batch back, so a failed batch
// never leaves a partial set of tags behind.
func (db *dbbase) ApplyAutoTagRuleBatch(ctx context.Context, ruleID int, expectedVersion int, bookmarkIDs []int) error {
	if len(bookmarkIDs) == 0 {
		return nil
	}

	return db.withTx(ctx, func(tx *sqlx.Tx) error {
		// Lock in the rule's current tag and version for this batch.
		var rule model.AutoTagRule
		err := tx.GetContext(ctx, &rule,
			db.WriterDB().Rebind("SELECT id, domain, path_prefix, tag_id, version FROM auto_tag_rule WHERE id = ?"),
			ruleID)
		if err != nil {
			if err == sql.ErrNoRows {
				return ErrNotFound
			}
			return fmt.Errorf("failed to get auto tag rule: %w", err)
		}

		if rule.Version != expectedVersion {
			return model.ErrAutoTagRuleVersionConflict
		}

		stmtSelect, err := tx.PreparexContext(ctx,
			db.WriterDB().Rebind("SELECT 1 FROM bookmark_tag WHERE bookmark_id = ? AND tag_id = ?"))
		if err != nil {
			return fmt.Errorf("failed to prepare bookmark tag check: %w", err)
		}
		defer stmtSelect.Close()

		stmtInsert, err := tx.PreparexContext(ctx,
			db.WriterDB().Rebind("INSERT INTO bookmark_tag (bookmark_id, tag_id) VALUES (?, ?)"))
		if err != nil {
			return fmt.Errorf("failed to prepare bookmark tag insert: %w", err)
		}
		defer stmtInsert.Close()

		for _, bookmarkID := range bookmarkIDs {
			var exists int
			err := stmtSelect.QueryRowContext(ctx, bookmarkID, rule.TagID).Scan(&exists)
			if err != nil && err != sql.ErrNoRows {
				return fmt.Errorf("failed to check bookmark tag: %w", err)
			}
			if err == nil {
				continue
			}

			if _, err := stmtInsert.ExecContext(ctx, bookmarkID, rule.TagID); err != nil {
				return fmt.Errorf("failed to apply auto tag to bookmark %d: %w", bookmarkID, err)
			}
		}

		return nil
	})
}

// autoTagRuleWithName is a rule joined with its tag name, used when applying
// rules during bookmark saves.
type autoTagRuleWithName struct {
	model.AutoTagRule
	TagName string `db:"tag_name"`
}

// appendAutoTags appends the tags of every auto tag rule matching the
// bookmark's URL to the bookmark, so the regular tag-saving logic picks them
// up. It runs inside the caller's transaction, so a failure aborts the whole
// bookmark save instead of leaving a partial set of tags. Manually assigned
// tags are never touched: names already present on the bookmark (including
// names explicitly marked as deleted in this save) are skipped.
func (db *dbbase) appendAutoTags(ctx context.Context, tx *sqlx.Tx, book *model.BookmarkDTO) error {
	sb := db.Flavor().NewSelectBuilder()
	sb.Select("r.id", "r.domain", "r.path_prefix", "r.tag_id", "r.version", "t.name AS tag_name")
	sb.From("auto_tag_rule r")
	sb.JoinWithOption(sqlbuilder.InnerJoin, "tag t", "t.id = r.tag_id")

	query, args := sb.Build()
	query = tx.Rebind(query)

	rules := []autoTagRuleWithName{}
	if err := tx.SelectContext(ctx, &rules, query, args...); err != nil {
		return fmt.Errorf("failed to load auto tag rules: %w", err)
	}
	if len(rules) == 0 {
		return nil
	}

	// Index the bookmark's current tags by normalized name. Tags marked as
	// deleted are included so an explicit manual removal in this same save is
	// not silently undone.
	existing := make(map[string]struct{}, len(book.Tags))
	for _, tag := range book.Tags {
		name := strings.ToLower(tag.Name)
		name = strings.Join(strings.Fields(name), " ")
		existing[name] = struct{}{}
	}

	for _, rule := range rules {
		if !rule.MatchesURL(book.URL) {
			continue
		}
		name := strings.ToLower(rule.TagName)
		name = strings.Join(strings.Fields(name), " ")
		if _, ok := existing[name]; ok {
			continue
		}
		existing[name] = struct{}{}
		// ID 0 makes the save logic resolve (or create) the tag by name and
		// associate it with the bookmark.
		book.Tags = append(book.Tags, model.TagDTO{Tag: model.Tag{Name: name}})
	}

	return nil
}
