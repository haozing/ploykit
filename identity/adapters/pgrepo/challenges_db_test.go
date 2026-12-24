package pgrepo

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/identity/app"
)

func TestCreateChallenge_ReplacesPendingAndConsumeRetiresAll(t *testing.T) {
	repo, pool, closeDB := delTestDB(t)
	defer closeDB()
	ctx := context.Background()
	email := "chal-" + time.Now().UTC().Format("150405.000000") + "@test.dev"
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM auth_challenge WHERE email = $1`, email) })

	require.NoError(t, repo.CreateChallenge(ctx, email, "reset_link", "hash-1", time.Now().Add(time.Hour)))
	require.NoError(t, repo.CreateChallenge(ctx, email, "reset_link", "hash-2", time.Now().Add(time.Hour)))

	var pending int
	require.NoError(t, pool.QueryRow(ctx, `
		SELECT count(*) FROM auth_challenge WHERE email = $1 AND kind = 'reset_link' AND consumed_at IS NULL`, email).Scan(&pending))
	assert.Equal(t, 1, pending, "a new challenge must invalidate earlier pending challenges of the same kind")

	latest, err := repo.LatestPendingChallenge(ctx, email, "reset_link")
	require.NoError(t, err)
	require.NotNil(t, latest)
	assert.Equal(t, "hash-2", latest.SecretHash)

	// Simulate a second concurrent pending row inserted outside CreateChallenge:
	// consuming the target must retire both.
	_, err = pool.Exec(ctx, `
		INSERT INTO auth_challenge (email, kind, secret_hash, expires_at) VALUES ($1, 'reset_link', 'hash-old', $2)`,
		email, time.Now().Add(time.Hour))
	require.NoError(t, err)
	require.NoError(t, repo.ConsumeChallenge(ctx, latest.ID))
	require.NoError(t, pool.QueryRow(ctx, `
		SELECT count(*) FROM auth_challenge WHERE email = $1 AND kind = 'reset_link' AND consumed_at IS NULL`, email).Scan(&pending))
	assert.Zero(t, pending, "consume must retire every pending challenge of that kind")
	assert.ErrorIs(t, repo.ConsumeChallenge(ctx, latest.ID), app.ErrNotFound)
}

func TestReserveChallengeAttempt_AtomicCeiling(t *testing.T) {
	repo, _, closeDB := delTestDB(t)
	defer closeDB()
	ctx := context.Background()
	email := "chal-lim-" + time.Now().UTC().Format("150405.000000") + "@test.dev"
	require.NoError(t, repo.CreateChallenge(ctx, email, "login_code", "hash-x", time.Now().Add(time.Hour)))
	ch, err := repo.LatestPendingChallenge(ctx, email, "login_code")
	require.NoError(t, err)
	require.NotNil(t, ch)

	for i := 0; i < 3; i++ {
		ok, err := repo.ReserveChallengeAttempt(ctx, ch.ID, 3)
		require.NoError(t, err)
		assert.True(t, ok, "attempt %d under cap", i+1)
	}
	ok, err := repo.ReserveChallengeAttempt(ctx, ch.ID, 3)
	require.NoError(t, err)
	assert.False(t, ok, "attempt past cap must be denied atomically")
}
