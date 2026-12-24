package workers

import (
	"context"
	"log/slog"
	"time"
)

// AgedPruner is the narrow port RetentionWorker needs from the bell repo
// (*bellpg.Repo satisfies it; tests can inject a fake).
type AgedPruner interface {
	DeleteAged(ctx context.Context, archivedTTL, readTTL time.Duration, batch int) (int64, error)
}

const (
	defaultRetentionEvery       = time.Hour
	defaultArchivedTTL          = 30 * 24 * time.Hour
	defaultReadTTL              = 90 * 24 * time.Hour
	defaultRetentionBatch       = 1000
	maxBatchesPerRetentionRound = 100
)

// RetentionWorker prunes aged notifications (F8-4, orkome): webhooks had a
// delivery sweeper from day one, notifications had none — the table grows
// unboundedly. Default retention: archived rows live 30 days, read rows 90,
// unread rows are never touched (they are still the user's pending signal).
type RetentionWorker struct {
	Repo AgedPruner

	Every time.Duration

	ArchivedTTL time.Duration
	ReadTTL     time.Duration

	Batch int

	// Log receives per-round warnings; nil falls back to slog.Default().
	Log *slog.Logger
}

func (w *RetentionWorker) Name() string { return "notification_retention" }

func (w *RetentionWorker) logger() *slog.Logger {
	if w.Log != nil {
		return w.Log
	}
	return slog.Default()
}

func (w *RetentionWorker) normalize() {
	if w.Every <= 0 {
		w.Every = defaultRetentionEvery
	}
	if w.ArchivedTTL <= 0 {
		w.ArchivedTTL = defaultArchivedTTL
	}
	if w.ReadTTL <= 0 {
		w.ReadTTL = defaultReadTTL
	}
	if w.Batch <= 0 {
		w.Batch = defaultRetentionBatch
	}
}

func (w *RetentionWorker) Run(ctx context.Context) error {
	w.normalize()
	// Run one round immediately so a restart does not leave a backlog waiting
	// a full interval (default: an hour).
	if err := w.round(ctx); err != nil {
		if ctx.Err() != nil {
			return nil
		}
		w.logger().Warn("worker round failed, will retry next tick", "worker", w.Name(), "err", err)
	}
	ticker := time.NewTicker(w.Every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if err := w.round(ctx); err != nil {
				if ctx.Err() != nil {
					return nil
				}
				w.logger().Warn("worker round failed, will retry next tick", "worker", w.Name(), "err", err)
			}
		}
	}
}

// round drains aged rows in DeleteAged calls until a batch comes back short
// (the backlog is exhausted) or maxBatchesPerRetentionRound bounds one round's
// work; a backlog larger than that budget continues on the next tick.
func (w *RetentionWorker) round(ctx context.Context) error {
	w.normalize()
	for i := 0; i < maxBatchesPerRetentionRound; i++ {
		n, err := w.Repo.DeleteAged(ctx, w.ArchivedTTL, w.ReadTTL, w.Batch)
		if err != nil {
			return err
		}
		if n < int64(w.Batch) {
			return nil
		}
	}
	return nil
}
