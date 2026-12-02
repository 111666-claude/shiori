-- Revokes all JWT tokens issued before the last password change.
-- Every password change increments this value; tokens embed the version
-- they were issued with and are rejected when it no longer matches.
ALTER TABLE account ADD COLUMN token_version INTEGER NOT NULL DEFAULT 0;
