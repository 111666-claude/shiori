-- Public curated reading lists maintained by editors.
CREATE TABLE IF NOT EXISTS reading_list (
    id          INTEGER NOT NULL PRIMARY KEY AUTOINCREMENT,
    slug        TEXT    NOT NULL UNIQUE,
    title       TEXT    NOT NULL,
    description TEXT    NOT NULL DEFAULT '',
    version     INTEGER NOT NULL DEFAULT 1,
    created_at  TEXT    NOT NULL,
    updated_at  TEXT    NOT NULL
);

CREATE TABLE IF NOT EXISTS reading_list_item (
    id          INTEGER NOT NULL PRIMARY KEY AUTOINCREMENT,
    list_id     INTEGER NOT NULL,
    bookmark_id INTEGER NOT NULL,
    position    INTEGER NOT NULL,
    created_at  TEXT    NOT NULL DEFAULT (datetime('now')),
    CONSTRAINT reading_list_item_list_FK FOREIGN KEY (list_id)
        REFERENCES reading_list (id) ON DELETE CASCADE,
    CONSTRAINT reading_list_item_bookmark_FK FOREIGN KEY (bookmark_id)
        REFERENCES bookmark (id) ON DELETE CASCADE,
    CONSTRAINT reading_list_item_list_bookmark_UNIQUE UNIQUE (list_id, bookmark_id),
    CONSTRAINT reading_list_item_list_position_UNIQUE UNIQUE (list_id, position)
);

CREATE INDEX IF NOT EXISTS idx_reading_list_item_list_position
    ON reading_list_item (list_id, position);

CREATE INDEX IF NOT EXISTS idx_reading_list_updated_at
    ON reading_list (updated_at DESC);
