package server

import (
	"context"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/y0f/gophling/v2/internal/platform/problem"
)

// Health answers liveness and readiness probes. Readiness is switched off at
// the start of graceful shutdown so load balancers stop routing before
// in-flight requests are drained.
type Health struct {
	ready atomic.Bool
	pool  *pgxpool.Pool
}

func NewHealth(pool *pgxpool.Pool) *Health {
	h := &Health{pool: pool}
	h.ready.Store(true)
	return h
}

func (h *Health) SetReady(ready bool) { h.ready.Store(ready) }

// Livez reports process liveness independent of dependencies.
func (h *Health) Livez(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok"))
}

// Readyz requires the ready flag and a database that answers a ping.
func (h *Health) Readyz(w http.ResponseWriter, r *http.Request) {
	if !h.ready.Load() {
		problem.Status(w, r, http.StatusServiceUnavailable, "draining")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := h.pool.Ping(ctx); err != nil {
		problem.Status(w, r, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ready"))
}
