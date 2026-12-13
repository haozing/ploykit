package pgrepo

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The cross-account half of the login limiter (SessionConfig.MaxFailuresPerIP):
// one password sprayed across many accounts never crosses the per-(IP,
// account) threshold, so the per-IP pair of queries must see every failure
// from an address whatever identity it named (zhanoo.com walkthrough,
// 2026-12-13).
func TestRecentFailuresByIP_SeesAcrossAccounts(t *testing.T) {
	repo, closeDB := fedTestDB(t)
	defer closeDB()
	ctx := context.Background()

	ipA, ipB := "sprayA-"+uuid.NewString()[:8], "sprayB-"+uuid.NewString()[:8]
	t.Cleanup(func() {
		_, _ = repo.pool.Exec(ctx, `DELETE FROM login_attempt WHERE ip_hash = ANY($1)`, []string{ipA, ipB})
	})

	now := time.Now().UTC()
	windowStart := now.Add(-15 * time.Minute)
	require.NoError(t, repo.RecordAttempt(ctx, ipA, "old@example.com", false, now.Add(-2*time.Hour)), "failure outside the window")
	require.NoError(t, repo.RecordAttempt(ctx, ipA, "ok@example.com", true, now.Add(-9*time.Minute)), "success inside the window")
	// Three different accounts from one address, each well under the
	// per-(IP, account) threshold of ten.
	for i, email := range []string{"a@example.com", "b@example.com", "c@example.com"} {
		require.NoError(t, repo.RecordAttempt(ctx, ipA, email, false, now.Add(-time.Duration(8-i)*time.Minute)))
	}
	require.NoError(t, repo.RecordAttempt(ctx, ipB, "a@example.com", false, now))

	t.Run("counts every failure from the address, across accounts, inside the window only", func(t *testing.T) {
		n, err := repo.CountRecentFailuresByIP(ctx, ipA, windowStart)
		require.NoError(t, err)
		assert.Equal(t, 3, n, "two out-of-window/failed-to-count rows excluded, three spray failures counted")

		// The pair view this ceiling complements: no single account is near
		// its own limit.
		n, err = repo.CountRecentAttempts(ctx, ipA, "a@example.com", windowStart)
		require.NoError(t, err)
		assert.Equal(t, 1, n)

		n, err = repo.CountRecentFailuresByIP(ctx, ipB, windowStart)
		require.NoError(t, err)
		assert.Equal(t, 1, n, "the ceiling is per address")
	})

	t.Run("earliest failure in the window drives the retry hint", func(t *testing.T) {
		at, found, err := repo.EarliestRecentFailureByIP(ctx, ipA, windowStart)
		require.NoError(t, err)
		require.True(t, found)
		want := now.Add(-8 * time.Minute) // the first sprayed account
		assert.WithinDuration(t, want, at, 2*time.Second)

		_, found, err = repo.EarliestRecentFailureByIP(ctx, fmt.Sprintf("nobody-%s", ipA), windowStart)
		require.NoError(t, err)
		assert.False(t, found, "an address with no failures has nothing to wait out")
	})
}
