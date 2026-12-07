-- Public curated reading lists maintained by editors.
CREATE TABLE IF NOT EXISTS reading_list (
    id          SERIAL       PRIMARY KEY,
    slug        VARCHAR(191) NOT NULL UNIQUE,
    title       TEXT         NOT NULL,
    description TEXT         NOT NULL DEFAULT '',
    version     INTEGER      NOT NULL DEFAULT 1,
    created_at  TIMESTAMP(0) NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at  TIMESTAMP(0) NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS reading_list_item (
    id          SERIAL      PRIMARY KEY,
    list_id     INTEGER     NOT NULL,
    bookmark_id INTEGER     NOT NULL,
    position    INTEGER     NOT NULL,
    created_at  TIMESTAMP(0) NOT NULL DEFAULT CURRENT_TIMESTAMP,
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
