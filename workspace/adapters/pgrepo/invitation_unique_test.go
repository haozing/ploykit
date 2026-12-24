package pgrepo

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/migrations"
	"github.com/haozing/ploykit/platform/pgmigrate"
	"github.com/haozing/ploykit/workspace/app"
)

func TestCreateInvitation_DuplicatePending_DQ_DEF_4(t *testing.T) {
	pool := testPool(t)

	require.NoError(t, pgmigrate.Up(context.Background(), pool, migrations.FS, "."))
	repo := New(pool)
	ctx := context.Background()
	owner, _ := seedUser(t, pool)
	ws := seedWorkspace(t, repo, owner)
	expires := time.Now().UTC().Add(24 * time.Hour)

	_, err := repo.CreateInvitation(ctx, ws.ID, "dq4-seq@test.dev", "member", owner, expires)
	require.NoError(t, err)

	_, err = repo.CreateInvitation(ctx, ws.ID, "dq4-seq@test.dev", "admin", owner, expires)
	assert.ErrorIs(t, err, app.ErrDuplicate, "重复 pending 应映射 ErrDuplicate（服务层转 409）")

	require.NoError(t, repo.RevokeInvitation(ctx, ws.ID, mustFirstPendingInvitationID(t, repo, ws.ID), time.Now().UTC()))
	_, err = repo.CreateInvitation(ctx, ws.ID, "dq4-seq@test.dev", "member", owner, expires)
	assert.NoError(t, err, "revoked 后重发应放行")
}

func TestCreateInvitation_ConcurrentDuplicate_DQ_DEF_4(t *testing.T) {
	pool := testPool(t)
	require.NoError(t, pgmigrate.Up(context.Background(), pool, migrations.FS, "."))
	repo := New(pool)
	ctx := context.Background()
	owner, _ := seedUser(t, pool)
	ws := seedWorkspace(t, repo, owner)

	const n = 6
	expires := time.Now().UTC().Add(24 * time.Hour)
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, errs[i] = repo.CreateInvitation(ctx, ws.ID, "dq4-race@test.dev", "member", owner, expires)
		}(i)
	}
	wg.Wait()

	okCount, dupCount := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			okCount++
		case errors.Is(err, app.ErrDuplicate):
			dupCount++
		default:
			t.Errorf("unexpected error: %v", err)
		}
	}
	assert.Equal(t, 1, okCount, "并发邀请恰一条落库")
	assert.Equal(t, n-1, dupCount, "其余全部 ErrDuplicate（服务层转 409）")
	assert.Equal(t, 1, countRows(t, pool, "workspace_invitation", ws.ID))
}

func TestCreateInvitation_ExpiredPendingDoesNotBlockReinvite_DQ_DEF_4(t *testing.T) {
	pool := testPool(t)
	require.NoError(t, pgmigrate.Up(context.Background(), pool, migrations.FS, "."))
	repo := New(pool)
	ctx := context.Background()
	owner, _ := seedUser(t, pool)
	ws := seedWorkspace(t, repo, owner)
	now := time.Now().UTC()

	// Case 1: re-invite directly after expiry, without any list in between.
	_, err := repo.CreateInvitation(ctx, ws.ID, "expired-direct@test.dev", "member", owner, now.Add(-time.Hour))
	require.NoError(t, err)
	pending, err := repo.HasPendingInvitation(ctx, ws.ID, "expired-direct@test.dev")
	require.NoError(t, err)
	assert.False(t, pending, "expired invitation is not pending")

	reinvited, err := repo.CreateInvitation(ctx, ws.ID, "expired-direct@test.dev", "admin", owner, now.Add(24*time.Hour))
	require.NoError(t, err, "expired pending row must not deadlock re-invite")
	assert.Equal(t, "pending", reinvited.Status)
	assert.Equal(t, ws.ID, reinvited.WorkspaceID)

	var staleStatus string
	require.NoError(t, pool.QueryRow(ctx, `
		SELECT status FROM workspace_invitation
		WHERE workspace_id = $1 AND email = $2 AND id <> $3`,
		ws.ID, "expired-direct@test.dev", reinvited.ID).Scan(&staleStatus))
	assert.Equal(t, "revoked", staleStatus, "stale pending row is reconciled atomically with the new invite")

	// Case 2: list before re-invite converges stale rows and hides them.
	_, err = repo.CreateInvitation(ctx, ws.ID, "expired-list@test.dev", "member", owner, now.Add(-time.Hour))
	require.NoError(t, err)
	page, err := repo.ListInvitations(ctx, ws.ID, 1, 50)
	require.NoError(t, err)
	for _, inv := range page.Items {
		assert.NotEqual(t, "expired-list@test.dev", inv.Email, "expired invitation must not appear in the pending list")
	}
	require.NoError(t, pool.QueryRow(ctx, `
		SELECT status FROM workspace_invitation WHERE workspace_id = $1 AND email = $2`,
		ws.ID, "expired-list@test.dev").Scan(&staleStatus))
	assert.Equal(t, "revoked", staleStatus)

	_, err = repo.CreateInvitation(ctx, ws.ID, "expired-list@test.dev", "member", owner, now.Add(24*time.Hour))
	assert.NoError(t, err, "re-invite after list must succeed too")
}

func mustFirstPendingInvitationID(t *testing.T, repo *Repo, wsID string) string {
	t.Helper()
	invs, err := repo.ListInvitations(context.Background(), wsID, 1, 50)
	require.NoError(t, err)
	require.NotEmpty(t, invs.Items)
	return invs.Items[0].ID
}
