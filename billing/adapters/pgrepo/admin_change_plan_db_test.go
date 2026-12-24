package pgrepo

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAdminChangeWorkspacePlan_ClearsExpiryAndSubscriptionBookkeeping(t *testing.T) {
	repo := subTestDB(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Microsecond)
	expires := now.Add(72 * time.Hour)
	ws := seedWS(t, repo, "free", "sub_admin_change", &expires)
	require.NoError(t, repo.SetWorkspaceCancelRequested(ctx, ws, now))

	var gotFrom string
	err := repo.AdminChangeWorkspacePlan(ctx, ws, "pro", "op@test.local", "admin manual", now,
		func(tx pgx.Tx, from string) error {
			gotFrom = from
			_, err := tx.Exec(ctx, `
				INSERT INTO subscription_event (workspace_id, from_plan, to_plan, reason, actor)
				VALUES ($1, 'free', 'pro', 'tx_probe', 'test')`, ws)
			return err
		})
	require.NoError(t, err)
	assert.Equal(t, "free", gotFrom, "inTx receives the locked previous plan")

	var plan string
	var planExpires *time.Time
	var subRef *string
	var cancelAt *time.Time
	require.NoError(t, repo.pool.QueryRow(ctx, `
		SELECT plan_code, plan_expires_at, subscription_ref, cancel_requested_at
		FROM workspace WHERE id = $1`, ws).Scan(&plan, &planExpires, &subRef, &cancelAt))
	assert.Equal(t, "pro", plan)
	assert.Nil(t, planExpires, "manual admin plan must not carry a paid expiry the expiry worker can downgrade")
	assert.Nil(t, subRef, "manual admin plan must detach from the old channel subscription")
	assert.Nil(t, cancelAt, "pending cancel request resolved by the manual override")

	var reason, actor string
	require.NoError(t, repo.pool.QueryRow(ctx, `
		SELECT reason, actor FROM subscription_event
		WHERE workspace_id = $1 AND to_plan = 'pro' AND reason = 'admin manual'`, ws).Scan(&reason, &actor))
	assert.Equal(t, "op@test.local", actor)

	expired, err := repo.ExpireDueWorkspaces(ctx, now.Add(96*time.Hour), 50)
	require.NoError(t, err)
	for _, e := range expired {
		assert.NotEqual(t, ws, e.WorkspaceID, "expiry sweep must not downgrade an admin-granted plan")
	}
}

func TestAdminChangeWorkspacePlan_RollsBackOnTxError(t *testing.T) {
	repo := subTestDB(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Microsecond)
	expires := now.Add(72 * time.Hour)
	ws := seedWS(t, repo, "free", "sub_admin_rollback", &expires)

	err := repo.AdminChangeWorkspacePlan(ctx, ws, "pro", "op@test.local", "admin manual", now,
		func(pgx.Tx, string) error { return errors.New("hook failed") })
	require.Error(t, err)

	var plan string
	var planExpires *time.Time
	var subRef *string
	require.NoError(t, repo.pool.QueryRow(ctx, `
		SELECT plan_code, plan_expires_at, subscription_ref FROM workspace WHERE id = $1`, ws).
		Scan(&plan, &planExpires, &subRef))
	assert.Equal(t, "free", plan)
	require.NotNil(t, planExpires)
	assert.WithinDuration(t, expires, *planExpires, time.Microsecond)
	require.NotNil(t, subRef)
	assert.Equal(t, "sub_admin_rollback", *subRef)
}
