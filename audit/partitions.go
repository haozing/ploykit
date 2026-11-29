package audit

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/haozing/ploykit/platform/pgpart"
)

// RetentionTable is the pgpart descriptor for audit_event's monthly
// partitions — the one object products need to start
// audit/adapters/workers.RetentionWorker without hand-assembling the parent
// name (a wrong parent string fails silently at the NEXT hourly tick, not at
// boot).
func RetentionTable(pool *pgxpool.Pool) *pgpart.Table {
	return &pgpart.Table{Pool: pool, Parent: "audit_event"}
}

// EnsurePartitions is the boot-time, worker-free form of partition
// maintenance: it backfills every missing month partition between the
// earliest attached one and now+2, absorbs any rows the 054 DEFAULT
// partition caught, and prunes past-retention months. Call it once at boot
// (after migrations, before the first audit write) when the retention worker
// is not wired — the write path itself never creates partitions.
//
// veilgateai issue 4 background: 035 provisioned partitions only to
// migration-month+2. Without EITHER the worker or this call, every
// audit_event INSERT failed with "no partition of relation found for row"
// about two months after first migration — and RecordTx is fail-closed, so
// the business transaction rolled back with it. The 054 default partition
// now prevents the outright failure; this call restores tidy month
// partitions on top.
func EnsurePartitions(ctx context.Context, pool *pgxpool.Pool) error {
	_, err := RetentionTable(pool).Maintain(ctx, time.Now().UTC())
	return err
}
