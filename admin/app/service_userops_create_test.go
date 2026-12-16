package app_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/admin/app"
	"github.com/haozing/ploykit/platform/webx"
)

type fakeUserCreator struct {
	called                      bool
	gotActor                    *webx.Principal
	gotEmail, gotDisplay, gotPW string
	user                        app.AdminUser
	err                         error
}

func (f *fakeUserCreator) CreateUser(_ context.Context, actor *webx.Principal, email, displayName, password string) (app.AdminUser, error) {
	f.called = true
	f.gotActor = actor
	f.gotEmail, f.gotDisplay, f.gotPW = email, displayName, password
	return f.user, f.err
}

func TestUserOpsService_CreateUser(t *testing.T) {
	p := &webx.Principal{UserID: "op", IsPlatformAdmin: true}

	t.Run("端口未接线 → 503", func(t *testing.T) {
		svc := app.NewUserOpsService(app.NewAdminService(nil, nil))
		_, err := svc.CreateUser(context.Background(), p, "a@example.com", "A", "StrongPass123!")
		var we *webx.Error
		require.ErrorAs(t, err, &we)
		assert.Equal(t, http.StatusServiceUnavailable, we.Status)
	})

	t.Run("WithUserCreator → 透传 actor/参数并返回映射结果", func(t *testing.T) {
		creator := &fakeUserCreator{user: app.AdminUser{ID: "u-1", Email: "a@example.com"}}
		svc := app.NewUserOpsService(app.NewAdminService(nil, nil)).WithUserCreator(creator)
		u, err := svc.CreateUser(context.Background(), p, "a@example.com", "A", "StrongPass123!")
		require.NoError(t, err)
		assert.Equal(t, "u-1", u.ID)
		assert.True(t, creator.called)
		assert.Equal(t, p, creator.gotActor)
		assert.Equal(t, "a@example.com", creator.gotEmail)
		assert.Equal(t, "A", creator.gotDisplay)
		assert.Equal(t, "StrongPass123!", creator.gotPW)
	})
}
