package workers

import (
	"context"
	"log/slog"
	"time"

	"github.com/haozing/ploykit/quota"
)

// maxExpiryBatchesPerTick bounds the full-batch catch-up loop so one tick
// cannot run unbounded; large backlogs drain across ticks.
const maxExpiryBatchesPerTick = 20

// ExpiryWorker periodically expires due quota reservations, releasing their
// reserved capacity. It runs one sweep immediately on start and drains full
// batches (up to maxExpiryBatchesPerTick per tick).
type ExpiryWorker struct {
	Service *quota.Service

	Every time.Duration

	Batch int
}

func (w *ExpiryWorker) Name() string { return "quota_reservation_expiry" }

func (w *ExpiryWorker) Run(ctx context.Context) error {
	every := w.Every
	if every <= 0 {
		every = 5 * time.Minute
	}
	batch := w.Batch
	if batch <= 0 {
		batch = 100
	}
	runOnce := func() {
		if w.Service == nil || ctx.Err() != nil {
			return
		}
		for i := 0; i < maxExpiryBatchesPerTick; i++ {
			expired, err := w.Service.ExpireDueReservations(ctx, time.Now().UTC(), batch)
			if err != nil {
				if ctx.Err() == nil {
					slog.Warn("quota reservation expiry sweep failed", "worker", w.Name(), "err", err)
				}
				return
			}
			if len(expired) < batch {
				return
			}
		}
	}
	// Startup sweep: without it a restart-heavy process could starve the
	// worker for a whole interval (or forever when restarts are shorter than
	// Every), leaving expired reservations holding capacity.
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
