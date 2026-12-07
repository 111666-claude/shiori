CREATE TABLE IF NOT EXISTS auto_tag_rule(
		id          INT(11)       NOT NULL AUTO_INCREMENT,
		domain      VARCHAR(255)  NOT NULL,
		path_prefix VARCHAR(1024) NOT NULL DEFAULT '',
		tag_id      INT(11)       NOT NULL,
		version     INT(11)       NOT NULL DEFAULT 1,
		PRIMARY KEY (id),
		KEY auto_tag_rule_tag_id_FK (tag_id),
		CONSTRAINT auto_tag_rule_tag_id_FK FOREIGN KEY (tag_id) REFERENCES tag (id) ON DELETE CASCADE)
	CHARACTER SET utf8mb4;
