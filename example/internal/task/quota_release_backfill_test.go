package task

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestMigration1019_BackfillsUnderForceRLS verifies the product migration 1019
// compensation SQL: run as a non-superuser NOBYPASSRLS role (ploykit_app), it
// must still mark pre-1018 soft-deleted task rows released (by looping the
// tenant GUC), leave post-1018 / combined-admission rows pending, and add back
// the extra current-period counter decrement the buggy sweep already applied.
func TestMigration1019_BackfillsUnderForceRLS(t *testing.T) {
	e := newRLSEnv(t)
	ctx := context.Background()
	admin := e.admin.Pool()

	now := time.Now().UTC()
	period := now.Format("2006-01")
	migrationSQL, err := os.ReadFile("../../cmd/app/migrations/1019_task_quota_release_rls_backfill.up.sql")
	require.NoError(t, err)

	// The migration role in production owns these tables; the shared test
	// role only has task grants, so widen it for this probe.
	_, err = admin.Exec(ctx, `
		GRANT SELECT ON workspace, schema_migrations TO `+rlsRole+`;
		GRANT SELECT, INSERT, UPDATE ON quota_counter, quota_credit_op TO `+rlsRole)
	require.NoError(t, err)

	cutoff := func() time.Time {
		var at time.Time
		require.NoError(t, admin.QueryRow(ctx, `
			SELECT applied_at FROM schema_migrations
			WHERE version LIKE '1018%' ORDER BY applied_at LIMIT 1`).Scan(&at))
		return at
	}()

	insertTaskRow := func(ws uuid.UUID, number int, removedAt time.Time, releasedAt *time.Time, combined bool) string {
		t.Helper()
		id := uuid.NewString()
		_, err := admin.Exec(ctx, `
			INSERT INTO task (id, workspace_id, number, title, created_by, removed_at, quota_released_at)
			VALUES ($1, $2, $3, 'mig1019', $4, $5, $6)`,
			id, ws, number, e.userID, removedAt, releasedAt)
		require.NoError(t, err)
		if combined {
			_, err = admin.Exec(ctx, `
				INSERT INTO quota_credit_op (workspace_id, idem_key, kind, quota_key, result)
				VALUES ($1, $2, 'combined', 'tasks_monthly', '{"plan_amount":1}'::jsonb)`,
				ws, "task_create:"+id)
			require.NoError(t, err)
		}
		return id
	}

	preDelete := cutoff.Add(-24 * time.Hour)
	postDelete := cutoff.Add(24 * time.Hour)

	// Workspace A:
	//  tPending: legacy pre-1018 delete (no combined admission) -> backfill marks released.
	//  tPolluted: legacy delete already processed by the buggy sweep -> release op present.
	//  tNewPending: deleted after 1018, combined create -> must stay pending for retry.
	//  tCombinedPre: pre-1018 delete but combined create -> must stay pending.
	tPending := insertTaskRow(e.wsA, 1001, preDelete, nil, false)
	tPolluted := insertTaskRow(e.wsA, 1002, preDelete, &now, false)
	tNewPending := insertTaskRow(e.wsA, 1003, postDelete, nil, true)
	tCombinedPre := insertTaskRow(e.wsA, 1004, preDelete, nil, true)
	// Workspace B proves the per-tenant GUC loop covers every workspace.
	tB := insertTaskRow(e.wsB, 2001, preDelete, nil, false)

	_, err = admin.Exec(ctx, `
		INSERT INTO quota_counter (workspace_id, period, counter_key, used)
		VALUES ($1, $2, 'tasks_monthly', 5)`, e.wsA, period)
	require.NoError(t, err)
	_, err = admin.Exec(ctx, `
		INSERT INTO quota_credit_op (workspace_id, idem_key, kind, quota_key, result)
		VALUES ($1, $2, 'combined_release', 'tasks_monthly', '{"plan_released":1,"wallet_released":0}'::jsonb)`,
		e.wsA, "task_create:"+tPolluted+":release")
	require.NoError(t, err)

	run1019 := func() {
		tx, err := e.appPool.Begin(ctx)
		require.NoError(t, err)
		_, err = tx.Exec(ctx, string(migrationSQL))
		if err != nil {
			_ = tx.Rollback(ctx)
			require.FailNowf(t, "migration 1019 failed under NOBYPASSRLS role", "%v", err)
		}
		require.NoError(t, tx.Commit(ctx))
	}
	releasedAt := func(id string) *time.Time {
		var at *time.Time
		require.NoError(t, admin.QueryRow(ctx,
			`SELECT quota_released_at FROM task WHERE id = $1`, id).Scan(&at))
		return at
	}

	run1019()

	assert.NotNil(t, releasedAt(tPending), "pre-1018 soft-deleted task must be backfilled under FORCE RLS")
	assert.Nil(t, releasedAt(tNewPending), "post-1018 deleted task must stay pending")
	assert.Nil(t, releasedAt(tCombinedPre), "pre-1018 row with combined admission must stay pending")
	assert.NotNil(t, releasedAt(tB), "second workspace must be covered by the tenant GUC loop")
	assert.NotNil(t, releasedAt(tPolluted), "already-marked polluted row stays marked")

	var used int64
	require.NoError(t, admin.QueryRow(ctx, `
		SELECT used FROM quota_counter
		WHERE workspace_id = $1 AND period = $2 AND counter_key = 'tasks_monthly'`,
		e.wsA, period).Scan(&used))
	assert.EqualValues(t, 6, used, "extra fallback decrement on current-period used must be compensated")

	var markerCount int
	require.NoError(t, admin.QueryRow(ctx, `
		SELECT count(*) FROM quota_credit_op
		WHERE workspace_id = $1 AND idem_key = $2`,
		e.wsA, fmt.Sprintf("migration:1019:task_release_compensation:%s", period)).Scan(&markerCount))
	assert.Equal(t, 1, markerCount)

	// Re-running the migration body is idempotent.
	run1019()
	require.NoError(t, admin.QueryRow(ctx, `
		SELECT used FROM quota_counter
		WHERE workspace_id = $1 AND period = $2 AND counter_key = 'tasks_monthly'`,
		e.wsA, period).Scan(&used))
	assert.EqualValues(t, 6, used, "compensation must not be applied twice")
	assert.Nil(t, releasedAt(tNewPending))
}
