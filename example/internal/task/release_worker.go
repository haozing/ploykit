package task

import (
	"context"
	"log/slog"
	"time"
)

const quotaReleaseRetryInterval = 30 * time.Second

// quotaReleaseWorker periodically retries the quota refund of soft-deleted
// tasks whose immediate release failed (see RetryPendingQuotaReleases).
type quotaReleaseWorker struct {
	deps     Deps
	interval time.Duration
}

func newQuotaReleaseWorker(deps Deps) *quotaReleaseWorker {
	return &quotaReleaseWorker{deps: deps, interval: quotaReleaseRetryInterval}
}

func (w *quotaReleaseWorker) Name() string { return "task_quota_release" }

func (w *quotaReleaseWorker) Run(ctx context.Context) error {
	interval := w.interval
	if interval <= 0 {
		interval = quotaReleaseRetryInterval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if _, err := w.deps.RetryPendingQuotaReleases(ctx); err != nil {
				slog.Warn("task quota release retry round failed", "err", err)
			}
		}
	}
}
