CREATE TABLE IF NOT EXISTS auto_tag_rule(
		id          SERIAL,
		domain      VARCHAR(255)  NOT NULL,
		path_prefix VARCHAR(1024) NOT NULL DEFAULT '',
		tag_id      INTEGER       NOT NULL,
		version     INTEGER       NOT NULL DEFAULT 1,
		PRIMARY KEY (id),
		CONSTRAINT auto_tag_rule_tag_id_FK FOREIGN KEY (tag_id) REFERENCES tag (id) ON DELETE CASCADE);

CREATE INDEX IF NOT EXISTS idx_auto_tag_rule_tag_id ON auto_tag_rule(tag_id);
