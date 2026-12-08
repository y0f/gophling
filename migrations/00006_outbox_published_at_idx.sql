-- +goose NO TRANSACTION
-- +goose Up
-- Partial index for the retention purge, built CONCURRENTLY so writes keep
-- flowing. A failed build leaves an invalid index, so it is dropped first.
DROP INDEX CONCURRENTLY IF EXISTS outbox_published_at_idx;
CREATE INDEX CONCURRENTLY outbox_published_at_idx ON outbox_messages (published_at) WHERE published_at IS NOT NULL;

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS outbox_published_at_idx;
