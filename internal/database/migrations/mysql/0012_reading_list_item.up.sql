-- Ordered membership of reading lists; entries reference existing bookmarks.
CREATE TABLE IF NOT EXISTS reading_list_item (
    id          INT(11)   NOT NULL AUTO_INCREMENT,
    list_id     INT(11)   NOT NULL,
    bookmark_id INT(11)   NOT NULL,
    position    INT(11)   NOT NULL,
    created_at  TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (id),
    UNIQUE KEY reading_list_item_list_bookmark_UNIQUE (list_id, bookmark_id),
    UNIQUE KEY reading_list_item_list_position_UNIQUE (list_id, position),
    KEY idx_reading_list_item_list_position (list_id, position),
    CONSTRAINT reading_list_item_list_FK FOREIGN KEY (list_id)
        REFERENCES reading_list (id) ON DELETE CASCADE,
    CONSTRAINT reading_list_item_bookmark_FK FOREIGN KEY (bookmark_id)
        REFERENCES bookmark (id) ON DELETE CASCADE
) CHARACTER SET utf8mb4;
