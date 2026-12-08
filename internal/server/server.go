// Package server wires the HTTP listener, middleware, and graceful shutdown.
package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/y0f/gophling/v2/internal/config"
)

// Run serves until ctx is cancelled, then drains: readiness goes off so load
// balancers stop routing, and after DrainDelay in-flight requests finish.
func Run(ctx context.Context, cfg config.HTTPConfig, handler http.Handler, health *Health, logger *slog.Logger) error {
	srv := &http.Server{
		Addr:              net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port)),
		Handler:           handler,
		ReadHeaderTimeout: cfg.ReadHeaderTimeout,
		ReadTimeout:       cfg.ReadTimeout,
		WriteTimeout:      cfg.WriteTimeout,
		IdleTimeout:       cfg.IdleTimeout,
	}

	// Bind before logging, so "listening" is only reported once it is true and
	// a port conflict fails Run instead of surfacing from the goroutine.
	listener, err := net.Listen("tcp", srv.Addr)
	if err != nil {
		return fmt.Errorf("http listener: %w", err)
	}
	logger.Info("http server listening", slog.String("addr", listener.Addr().String()))

	serveErr := make(chan error, 1)
	go func() {
		if err := srv.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- err
		}
	}()

	select {
	case err := <-serveErr:
		return fmt.Errorf("http server: %w", err)
	case <-ctx.Done():
		logger.Info("shutdown signal received, draining", slog.Duration("drain_delay", cfg.DrainDelay))
		health.SetReady(false)
		time.Sleep(cfg.DrainDelay)

		shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
		defer cancel()
		if err := shutdownHTTPServer(shutdownCtx, srv); err != nil {
			return fmt.Errorf("graceful shutdown: %w", err)
		}
		logger.Info("http server stopped cleanly")
		return nil
	}
}

func shutdownHTTPServer(ctx context.Context, srv *http.Server) error {
	if err := srv.Shutdown(ctx); err != nil {
		// Shutdown leaves connections open past its deadline. Closing them
		// cancels request contexts, so database work stops before the pool
		// closes (which waits for acquired connections).
		if closeErr := srv.Close(); closeErr != nil {
			return errors.Join(err, fmt.Errorf("close active HTTP connections: %w", closeErr))
		}
		return err
	}
	return nil
}
