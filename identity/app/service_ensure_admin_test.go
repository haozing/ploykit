package app_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/identity/app"
	"github.com/haozing/ploykit/platform/webx"
)

func TestEnsurePlatformAdmin_Outcomes(t *testing.T) {
	ctx := context.Background()
	const pw = "strong-password-1A"

	t.Run("fresh database creates and promotes the first platform admin", func(t *testing.T) {
		f := newFakeRepo()
		svc := newAccountSvc(f, &fakeMail{})

		u, outcome, err := svc.EnsurePlatformAdmin(ctx, nil, "Admin@Example.com", " ops ", pw)
		require.NoError(t, err)
		assert.Equal(t, app.EnsureAdminCreated, outcome)
		assert.True(t, u.IsPlatformAdmin)
		assert.Equal(t, "admin@example.com", u.Email)
		assert.Equal(t, "ops", u.DisplayName)
		assert.Equal(t, 1, f.firstAdminLocks)
		stored, ok, err := f.GetUserByEmail(ctx, "admin@example.com")
		require.NoError(t, err)
		require.True(t, ok)
		assert.True(t, stored.IsPlatformAdmin)
		assert.True(t, app.VerifyPassword(pw, stored.PasswordHash))

		// Re-running with the same email is idempotent and does not reset the
		// password or create another account.
		hashBefore := stored.PasswordHash
		u2, outcome2, err := svc.EnsurePlatformAdmin(ctx, nil, "admin@example.com", "", pw+"-other")
		require.NoError(t, err)
		assert.Equal(t, app.EnsureAdminAlreadyAdmin, outcome2)
		assert.Equal(t, u.ID, u2.ID)
		assert.Equal(t, hashBefore, u2.PasswordHash, "existing admin password untouched")
		assert.Len(t, f.byID, 1)
	})

	t.Run("different email with an existing admin creates nothing", func(t *testing.T) {
		f := newFakeRepo()
		svc := newAccountSvc(f, &fakeMail{})
		_, outcome, err := svc.EnsurePlatformAdmin(ctx, nil, "first@example.com", "First", pw)
		require.NoError(t, err)
		require.Equal(t, app.EnsureAdminCreated, outcome)

		_, outcome2, err := svc.EnsurePlatformAdmin(ctx, nil, "second@example.com", "Second", pw)
		require.NoError(t, err)
		assert.Equal(t, app.EnsureAdminOtherAdminExists, outcome2)
		_, ok, err := f.GetUserByEmail(ctx, "second@example.com")
		require.NoError(t, err)
		assert.False(t, ok, "must not create an ordinary user when another admin exists")
		assert.Len(t, f.byID, 1)
	})

	t.Run("existing ordinary user is reported, never promoted or rewritten", func(t *testing.T) {
		ordinary := seedUser("u-member", "member@example.com", false)
		ordinary.PasswordHash = "original-hash"
		f := newFakeRepo(ordinary)
		svc := newAccountSvc(f, &fakeMail{})

		u, outcome, err := svc.EnsurePlatformAdmin(ctx, nil, "member@example.com", "Member", pw)
		require.NoError(t, err)
		assert.Equal(t, app.EnsureAdminExistingUser, outcome)
		assert.False(t, u.IsPlatformAdmin)
		assert.Equal(t, "original-hash", u.PasswordHash, "existing password untouched")
		assert.Equal(t, 0, f.firstAdminLocks, "existing-account fast path does not take the bootstrap lock")
		stored, ok, err := f.GetUserByEmail(ctx, "member@example.com")
		require.NoError(t, err)
		require.True(t, ok)
		assert.False(t, stored.IsPlatformAdmin)
	})

	t.Run("validation applies before creating a missing account", func(t *testing.T) {
		f := newFakeRepo()
		svc := newAccountSvc(f, &fakeMail{})
		_, _, err := svc.EnsurePlatformAdmin(ctx, nil, "not-an-email", "", pw)
		require.Error(t, err)
		assertErrCode(t, err, 400, webx.CodeValidation)
		_, _, err = svc.EnsurePlatformAdmin(ctx, nil, "weak@example.com", "", "short")
		require.Error(t, err)
		assertErrCode(t, err, 400, webx.CodeValidation)
		assert.Empty(t, f.byID)
	})
}
