-- Public curated reading lists maintained by editors.
CREATE TABLE IF NOT EXISTS reading_list (
    id          INT(11)      NOT NULL AUTO_INCREMENT,
    slug        VARCHAR(191) NOT NULL,
    title       TEXT         NOT NULL,
    description TEXT         NOT NULL,
    version     INT(11)      NOT NULL DEFAULT 1,
    created_at  TIMESTAMP    NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at  TIMESTAMP    NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (id),
    UNIQUE KEY reading_list_slug_UNIQUE (slug),
    KEY idx_reading_list_updated_at (updated_at)
) CHARACTER SET utf8mb4;
