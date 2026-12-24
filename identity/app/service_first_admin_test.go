package app_test

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/identity"
	"github.com/haozing/ploykit/identity/app"
	"github.com/haozing/ploykit/platform/webx"
)

func (f *fakeRepo) LockFirstAdminTx(_ context.Context, _ pgx.Tx) error {
	f.firstAdminLocks++
	return f.firstAdminLockErr
}

func (f *fakeRepo) CountPlatformAdminsTx(_ context.Context, _ pgx.Tx) (int, error) {
	n := 0
	for _, u := range f.byID {
		if u.IsPlatformAdmin {
			n++
		}
	}
	return n, nil
}

func (f *fakeRepo) SetPlatformAdminTx(_ context.Context, _ pgx.Tx, userID string) error {
	u, ok := f.byID[userID]
	if !ok {
		return app.ErrNotFound
	}
	u.IsPlatformAdmin = true
	f.byID[userID] = u
	f.users[u.Email] = u
	return nil
}

func TestCreateFirstAdmin_Unit(t *testing.T) {
	t.Run("首个调用晋升为平台管理员，后续调用建普通用户", func(t *testing.T) {
		f := newFakeRepo()
		svc := newAccountSvc(f, &fakeMail{})

		u1, promoted, err := svc.CreateFirstAdmin(context.Background(), nil, "Admin@Example.com", " ops ", "strong-password-1A")
		require.NoError(t, err)
		assert.True(t, promoted, "zero admins existed → this call promotes")
		assert.True(t, u1.IsPlatformAdmin)
		assert.Equal(t, "admin@example.com", u1.Email, "email normalized")
		assert.Equal(t, "ops", u1.DisplayName, "display name trimmed")
		assert.Equal(t, 1, f.firstAdminLocks, "advisory lock taken once")

		stored, ok, err := f.GetUserByEmail(context.Background(), "admin@example.com")
		require.NoError(t, err)
		require.True(t, ok)
		assert.True(t, stored.IsPlatformAdmin, "promotion persisted")
		assert.NotEqual(t, "strong-password-1A", stored.PasswordHash, "plaintext never stored")
		assert.True(t, app.VerifyPassword("strong-password-1A", stored.PasswordHash), "hash verifies")

		u2, promoted2, err := svc.CreateFirstAdmin(context.Background(), nil, "second@example.com", "two", "strong-password-1A")
		require.NoError(t, err)
		assert.False(t, promoted2, "admin already exists → ordinary user")
		assert.False(t, u2.IsPlatformAdmin)
		assert.NotEqual(t, u1.ID, u2.ID)
		assert.Equal(t, 2, f.firstAdminLocks)

		var admins int
		for _, u := range f.byID {
			if u.IsPlatformAdmin {
				admins++
			}
		}
		assert.Equal(t, 1, admins, "exactly one platform admin")
	})

	t.Run("已存在平台管理员 → promoted=false", func(t *testing.T) {
		f := newFakeRepo(app.User{ID: "a0", Email: "a0@example.com", Status: "active", IsPlatformAdmin: true})
		svc := newAccountSvc(f, &fakeMail{})
		u, promoted, err := svc.CreateFirstAdmin(context.Background(), nil, "new@example.com", "n", "strong-password-1A")
		require.NoError(t, err)
		assert.False(t, promoted)
		assert.False(t, u.IsPlatformAdmin)
	})

	t.Run("校验规则与 AdminCreateUser 一致：弱密码/非法邮箱/空显示名 → 400 且不进入事务", func(t *testing.T) {
		cases := []struct {
			name, email, display, pw string
		}{
			{"weak password", "a@example.com", "A", "short1A"},
			{"invalid email", "not-an-email", "A", "strong-password-1A"},
			{"empty display name", "a@example.com", "   ", "strong-password-1A"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				f := newFakeRepo()
				svc := newAccountSvc(f, &fakeMail{})
				_, promoted, err := svc.CreateFirstAdmin(context.Background(), nil, tc.email, tc.display, tc.pw)
				assertErrCode(t, err, http.StatusBadRequest, webx.CodeValidation)
				assert.False(t, promoted)
				assert.Zero(t, f.firstAdminLocks, "validation fails before opening the tx/lock")
				assert.Empty(t, f.users)
			})
		}
	})

	t.Run("重复邮箱 → 409 可识别错误", func(t *testing.T) {
		f := newFakeRepo()
		svc := newAccountSvc(f, &fakeMail{})
		_, _, err := svc.CreateFirstAdmin(context.Background(), nil, "dup@example.com", "d", "strong-password-1A")
		require.NoError(t, err)
		_, promoted, err := svc.CreateFirstAdmin(context.Background(), nil, "dup@example.com", "d", "strong-password-1A")
		assertErrCode(t, err, http.StatusConflict, webx.CodeConflict)
		assert.False(t, promoted)
	})

	t.Run("advisory lock 失败 → 上抛且不建用户", func(t *testing.T) {
		f := newFakeRepo()
		f.firstAdminLockErr = errors.New("lock unavailable")
		svc := newAccountSvc(f, &fakeMail{})
		_, _, err := svc.CreateFirstAdmin(context.Background(), nil, "a@example.com", "A", "strong-password-1A")
		require.ErrorIs(t, err, f.firstAdminLockErr)
		assert.Empty(t, f.users)
	})

	t.Run("OnRegisterTx 失败 → 用户与提权同事务回滚", func(t *testing.T) {
		f := newFakeRepo()
		hookErr := errors.New("role bind failed")
		var hookUserID string
		svc := app.NewAccountService(f, &fakeMail{}, app.AccountConfig{}, func() time.Time { return frozen }).
			WithIdentityHooks(identity.IdentityHooks{
				OnRegisterTx: func(_ context.Context, _ pgx.Tx, userID string) error {
					hookUserID = userID
					return hookErr
				},
			})
		_, promoted, err := svc.CreateFirstAdmin(context.Background(), nil, "hooked@example.com", "h", "strong-password-1A")
		require.ErrorIs(t, err, hookErr)
		assert.False(t, promoted)
		assert.NotEmpty(t, hookUserID, "hook ran inside tx after create")
		_, ok, _ := f.GetUserByEmail(context.Background(), "hooked@example.com")
		assert.False(t, ok, "failed hook leaves no user behind")
		assert.Empty(t, f.users, "promotion rolled back with the user")
	})

	t.Run("AfterRegister 提交后失败 → 用户仍在且不报错；审计仅 actor 非空时记录", func(t *testing.T) {
		f := newFakeRepo()
		aud := &adminOpsAuditor{}
		svc := app.NewAccountService(f, &fakeMail{}, app.AccountConfig{}, func() time.Time { return frozen }).
			WithIdentityHooks(identity.IdentityHooks{
				AfterRegister: func(context.Context, string) error { return errors.New("workspace upsert failed") },
			}).
			WithAuditor(aud)

		actor := &webx.Principal{UserID: "op", Email: "op@test.local", IsPlatformAdmin: true}
		u, promoted, err := svc.CreateFirstAdmin(context.Background(), actor, "prov-fail@example.com", "h", "strong-password-1A")
		require.NoError(t, err, "post-commit provisioning failure must not abort the create")
		assert.True(t, promoted)
		assert.True(t, u.IsPlatformAdmin)
		_, ok, _ := f.GetUserByEmail(context.Background(), "prov-fail@example.com")
		assert.True(t, ok, "post-commit provisioning failure leaves the user in place")
		require.Len(t, aud.actions, 1)
		assert.Equal(t, "admin.user_create", aud.actions[0])
		assert.Equal(t, actor, aud.actors[0])
		assert.Equal(t, map[string]any{"email": "prov-fail@example.com"}, aud.metas[0])

		// nil actor (CLI path) records no audit.
		aud2 := &adminOpsAuditor{}
		f2 := newFakeRepo()
		svc2 := newAccountSvc(f2, &fakeMail{}).WithAuditor(aud2)
		_, _, err = svc2.CreateFirstAdmin(context.Background(), nil, "cli@example.com", "c", "strong-password-1A")
		require.NoError(t, err)
		assert.Empty(t, aud2.actions)
	})
}
