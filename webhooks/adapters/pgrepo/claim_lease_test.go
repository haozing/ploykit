package pgrepo

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/webhooks/app"
)

func TestRepo_ClaimPendingLeasePreventsDoubleClaim(t *testing.T) {
	pool := testPool(t)
	repo := New(pool)
	ctx := context.Background()
	ws := mkFixture(t, pool)
	sub := mkSub(t, repo, ws, []string{"task.created"})
	require.NoError(t, repo.EnqueuePing(ctx, ws, sub.ID))

	claimForSub := func() (app.PendingDelivery, bool) {
		pending, err := repo.ClaimPending(ctx, 100)
		require.NoError(t, err)
		for _, p := range pending {
			if p.SubscriptionID == sub.ID {
				return p, true
			}
		}
		return app.PendingDelivery{}, false
	}

	first, found := claimForSub()
	require.True(t, found, "pending delivery is claimable")
	assert.Equal(t, 1, first.Attempts)

	var nextAttempt time.Time
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT next_attempt_at FROM webhook_delivery WHERE id = $1`, first.DeliveryID).Scan(&nextAttempt))
	assert.True(t, nextAttempt.After(time.Now().Add(30*time.Second)),
		"claim must push next_attempt_at past the visibility lease, got %s", nextAttempt)

	_, found = claimForSub()
	assert.False(t, found, "another worker must not re-claim a delivery while its lease is active")

	// Simulate lease expiry: the row becomes claimable again with a new
	// attempt generation.
	_, err := pool.Exec(ctx,
		`UPDATE webhook_delivery SET next_attempt_at = now() - interval '1 minute' WHERE id = $1`,
		first.DeliveryID)
	require.NoError(t, err)
	second, found := claimForSub()
	require.True(t, found)
	assert.Equal(t, 2, second.Attempts)

	// A late result from the first (stale) claim must not overwrite the row.
	now := time.Now().UTC()
	applied, err := repo.MarkDelivered(ctx, first.DeliveryID, first.Attempts, 200, now)
	require.NoError(t, err)
	assert.False(t, applied, "stale attempt generation must not mark delivered")
	var status string
	var attempts int
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT status, attempts FROM webhook_delivery WHERE id = $1`, first.DeliveryID).Scan(&status, &attempts))
	assert.Equal(t, app.StatusPending, status)
	assert.Equal(t, 2, attempts)

	applied, err = repo.MarkRetry(ctx, first.DeliveryID, first.Attempts, 500, "stale failure", now, false)
	require.NoError(t, err)
	assert.False(t, applied, "stale attempt generation must not mark retry")
	ff, err := repo.FirstFailureAt(ctx, sub.ID)
	require.NoError(t, err)
	assert.Nil(t, ff, "stale MarkRetry must not open the failure window")

	applied, err = repo.MarkDelivered(ctx, first.DeliveryID, second.Attempts, 200, now)
	require.NoError(t, err)
	require.True(t, applied)
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT status FROM webhook_delivery WHERE id = $1`, first.DeliveryID).Scan(&status))
	assert.Equal(t, app.StatusDelivered, status)

	applied, err = repo.MarkDelivered(ctx, first.DeliveryID, second.Attempts, 200, now)
	require.NoError(t, err)
	assert.False(t, applied, "a finalized row rejects any late response")

	applied, err = repo.MarkRetry(ctx, first.DeliveryID, second.Attempts, 500, "late failure", now, false)
	require.NoError(t, err)
	assert.False(t, applied, "a delivered row is not reopened by a late retry")
	require.NoError(t, pool.QueryRow(ctx,
		`SELECT status FROM webhook_delivery WHERE id = $1`, first.DeliveryID).Scan(&status))
	assert.Equal(t, app.StatusDelivered, status)
}
