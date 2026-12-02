-- Optimistic-concurrency version for bookmarks.
-- Existing rows start at version 1; every successful update increments it.
ALTER TABLE bookmark
ADD COLUMN version INT NOT NULL DEFAULT 1;
