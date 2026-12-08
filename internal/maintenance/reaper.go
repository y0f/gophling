// Package maintenance runs periodic cleanup so growing tables stay bounded.
package maintenance

import (
	"context"
	"log/slog"
	"time"
)

// Task is a named cleanup that returns how many rows it removed.
type Task struct {
	Name string
	Run  func(context.Context) (int64, error)
}

type Reaper struct {
	logger   *slog.Logger
	interval time.Duration
	tasks    []Task
}

func NewReaper(logger *slog.Logger, interval time.Duration, tasks ...Task) *Reaper {
	return &Reaper{logger: logger, interval: interval, tasks: tasks}
}

// Run blocks until ctx is cancelled. Tasks also run once at start, so a
// process that lives shorter than the interval still purges.
func (r *Reaper) Run(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.runTasks(ctx)
	ticker := time.NewTicker(r.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			r.runTasks(ctx)
		}
	}
}

func (r *Reaper) runTasks(ctx context.Context) {
	for _, task := range r.tasks {
		removed, err := task.Run(ctx)
		switch {
		case err != nil:
			r.logger.ErrorContext(ctx, "reaper task failed",
				slog.String("task", task.Name), slog.Any("error", err))
		case removed > 0:
			r.logger.DebugContext(ctx, "reaper removed rows",
				slog.String("task", task.Name), slog.Int64("count", removed))
		}
	}
}
