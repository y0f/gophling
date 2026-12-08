// Package outbox implements the transactional outbox: events are written in
// the transaction that produced them, then a relay publishes them at least once.
package outbox

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	db "github.com/y0f/gophling/v2/internal/gen/db"
	"github.com/y0f/gophling/v2/internal/platform/database"
)

type Message struct {
	ID          int64
	AggregateID uuid.UUID
	EventType   string
	Payload     []byte
}

// Publisher delivers a message to a broker or webhook. Delivery is at least
// once, so consumers must be idempotent.
type Publisher interface {
	Publish(ctx context.Context, msg Message) error
}

// LogPublisher only logs the event; replace it with a real broker.
type LogPublisher struct{ Logger *slog.Logger }

func (p LogPublisher) Publish(ctx context.Context, msg Message) error {
	p.Logger.InfoContext(ctx, "outbox event published",
		slog.String("event_type", msg.EventType),
		slog.String("aggregate_id", msg.AggregateID.String()),
	)
	return nil
}

// Enqueue writes an event in the transaction that persists the change.
func Enqueue(ctx context.Context, tx pgx.Tx, aggregateID uuid.UUID, eventType string, payload []byte) error {
	return db.New(tx).EnqueueOutboxMessage(ctx, aggregateID, eventType, payload)
}

type Relay struct {
	pool      *pgxpool.Pool
	publisher Publisher
	logger    *slog.Logger
	batchSize int32
	interval  time.Duration
}

func NewRelay(pool *pgxpool.Pool, publisher Publisher, logger *slog.Logger, batchSize int32, interval time.Duration) *Relay {
	return &Relay{pool: pool, publisher: publisher, logger: logger, batchSize: batchSize, interval: interval}
}

const maxErrorBytes = 2048

// storableError strips what a TEXT column rejects (NUL, invalid UTF-8). If
// recording the failure failed, the whole batch would roll back and its
// published messages would be resent on every tick.
func storableError(err error) string {
	msg := strings.ReplaceAll(err.Error(), "\x00", "")
	if len(msg) > maxErrorBytes {
		msg = msg[:maxErrorBytes]
	}
	return strings.ToValidUTF8(msg, "?")
}

// purgeBatchSize keeps each delete transaction, its locks and WAL short.
const purgeBatchSize = 5000

// Run polls until ctx is cancelled. Each tick drains the backlog rather than
// one batch, so throughput is not capped at a batch per interval.
func (r *Relay) Run(ctx context.Context) error {
	ticker := time.NewTicker(r.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			r.drain(ctx)
		}
	}
}

func (r *Relay) drain(ctx context.Context) {
	total := 0
	for ctx.Err() == nil {
		n, err := r.ProcessBatch(ctx)
		total += n
		if err != nil {
			r.logger.ErrorContext(ctx, "outbox relay batch failed", slog.Any("error", err))
			break
		}
		// n == 0 also stops a non-positive batchSize from spinning.
		if n == 0 || n < int(r.batchSize) {
			break
		}
	}
	if total > 0 {
		r.logger.DebugContext(ctx, "outbox relay published", slog.Int("count", total))
	}
}

// PurgePublished deletes published messages older than retention, in batches,
// and returns how many were removed.
func (r *Relay) PurgePublished(ctx context.Context, retention time.Duration) (int64, error) {
	before := time.Now().Add(-retention)
	queries := db.New(r.pool)
	var total int64
	for {
		n, err := queries.DeletePublishedOutboxBefore(ctx, before, purgeBatchSize)
		total += n
		if err != nil {
			return total, fmt.Errorf("purge published outbox messages: %w", err)
		}
		if n < purgeBatchSize {
			return total, nil
		}
	}
}

// ProcessBatch publishes one batch and returns how many it published. Rows are
// locked FOR UPDATE SKIP LOCKED so relays do not collide, and Publish runs
// while they are locked inside the transaction, so a Publisher must bound its
// own time. A rejected message is recorded and backs off without stopping the
// batch, so delivery order is not guaranteed; rejections are returned joined.
func (r *Relay) ProcessBatch(ctx context.Context) (int, error) {
	var (
		published int
		failures  []error
	)
	err := database.WithinTx(ctx, r.pool, func(tx pgx.Tx) error {
		published, failures = 0, nil
		queries := db.New(tx)
		rows, err := queries.FetchUnpublishedOutbox(ctx, r.batchSize)
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			return nil
		}
		ids := make([]int64, 0, len(rows))
		for _, row := range rows {
			pubErr := r.publisher.Publish(ctx, Message{
				ID:          row.ID,
				AggregateID: row.AggregateID,
				EventType:   row.EventType,
				Payload:     row.Payload,
			})
			if pubErr == nil {
				ids = append(ids, row.ID)
				continue
			}
			if ctxErr := ctx.Err(); ctxErr != nil {
				// Shutting down: the rejection says nothing about the message.
				return ctxErr
			}
			attempts, err := queries.RecordOutboxFailure(ctx, storableError(pubErr), row.ID)
			if err != nil {
				return err
			}
			failures = append(failures, fmt.Errorf("publish outbox message %d (attempt %d): %w", row.ID, attempts, pubErr))
		}
		published = len(ids)
		if published == 0 {
			return nil
		}
		return queries.MarkOutboxPublished(ctx, ids)
	})
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return 0, nil
		}
		return 0, err
	}
	return published, errors.Join(failures...)
}
