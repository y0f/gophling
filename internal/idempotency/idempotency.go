// Package idempotency stores and replays create responses keyed by an
// Idempotency-Key. The key is written in the transaction it guards, which makes
// concurrent retries safe as well as sequential ones.
package idempotency

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	db "github.com/y0f/gophling/v2/internal/gen/db"
)

// ErrConflict means the key was reused for a different request (HTTP 409).
var ErrConflict = errors.New("idempotency key reused with a different request")

type Record struct {
	Status int
	Body   []byte
}

type Store struct {
	pool *pgxpool.Pool
	ttl  time.Duration
}

func NewStore(pool *pgxpool.Pool, ttl time.Duration) *Store {
	return &Store{pool: pool, ttl: ttl}
}

// Hash fingerprints a request. Parts are length-prefixed so their boundaries
// cannot alias.
func Hash(parts ...[]byte) string {
	h := sha256.New()
	var length [8]byte
	for _, p := range parts {
		binary.BigEndian.PutUint64(length[:], uint64(len(p)))
		h.Write(length[:])
		h.Write(p)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Lookup returns the stored response for key, nil if there is none, or
// ErrConflict if it was stored for a different request.
func (s *Store) Lookup(ctx context.Context, key, requestHash string) (*Record, error) {
	row, err := db.New(s.pool).GetIdempotencyKey(ctx, key)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("lookup idempotency key: %w", err)
	}
	if row.RequestHash != requestHash {
		return nil, ErrConflict
	}
	return &Record{Status: int(row.ResponseStatus), Body: row.ResponseBody}, nil
}

// PurgeExpired deletes expired keys and returns how many were removed.
func (s *Store) PurgeExpired(ctx context.Context) (int64, error) {
	n, err := db.New(s.pool).PurgeExpiredIdempotencyKeys(ctx)
	if err != nil {
		return 0, fmt.Errorf("purge expired idempotency keys: %w", err)
	}
	return n, nil
}
