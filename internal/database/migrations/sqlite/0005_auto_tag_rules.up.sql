CREATE TABLE IF NOT EXISTS auto_tag_rule(
    id INTEGER NOT NULL,
    domain TEXT NOT NULL,
    path_prefix TEXT NOT NULL DEFAULT '',
    tag_id INTEGER NOT NULL,
    version INTEGER NOT NULL DEFAULT 1,
    CONSTRAINT auto_tag_rule_PK PRIMARY KEY(id),
    CONSTRAINT auto_tag_rule_tag_id_FK FOREIGN KEY(tag_id) REFERENCES tag(id) ON DELETE CASCADE
);

CREATE INDEX idx_auto_tag_rule_tag_id ON auto_tag_rule(tag_id);
