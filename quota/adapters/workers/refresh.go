package workers

import (
	"context"
	"log/slog"
	"time"

	"github.com/haozing/ploykit/quota"
)

// RefreshWorker periodically materializes monthly periodic grants. It runs
// one refresh immediately on start so a fresh month does not wait for the
// next tick (up to an hour) before periodic credit appears.
type RefreshWorker struct {
	Service *quota.Service

	Every time.Duration
}

func (w *RefreshWorker) Name() string { return "quota_grant_refresh" }

func (w *RefreshWorker) Run(ctx context.Context) error {
	every := w.Every
	if every <= 0 {
		every = time.Hour
	}
	runOnce := func() {
		if w.Service == nil || ctx.Err() != nil {
			return
		}
		issued, err := w.Service.RefreshPeriodicGrants(ctx, time.Now().UTC())
		if err != nil {
			if ctx.Err() == nil {
				slog.Warn("quota periodic grant refresh failed", "worker", w.Name(), "err", err)
			}
			return
		}
		if len(issued) > 0 {
			slog.Info("quota periodic grants refreshed", "worker", w.Name(), "issued", len(issued))
		}
	}
	runOnce()
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			runOnce()
		}
	}
}
