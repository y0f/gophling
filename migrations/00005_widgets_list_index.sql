-- +goose NO TRANSACTION
-- Index in list order, built CONCURRENTLY beside the old one and swapped in by
-- name. The sequence can be re-run after a failure that left an invalid index.

-- +goose Up
DROP INDEX CONCURRENTLY IF EXISTS widgets_created_at_new_idx;
CREATE INDEX CONCURRENTLY widgets_created_at_new_idx ON widgets (created_at DESC, id DESC);
DROP INDEX CONCURRENTLY IF EXISTS widgets_created_at_idx;
ALTER INDEX widgets_created_at_new_idx RENAME TO widgets_created_at_idx;

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS widgets_created_at_new_idx;
CREATE INDEX CONCURRENTLY widgets_created_at_new_idx ON widgets (created_at DESC);
DROP INDEX CONCURRENTLY IF EXISTS widgets_created_at_idx;
ALTER INDEX widgets_created_at_new_idx RENAME TO widgets_created_at_idx;
