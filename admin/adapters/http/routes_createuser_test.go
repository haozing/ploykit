package http

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/admin/app"
	"github.com/haozing/ploykit/platform/webx"
)

type fakeUserCreator struct {
	called      bool
	gotActor    *webx.Principal
	gotEmail    string
	gotDisplay  string
	gotPassword string
	user        app.AdminUser
	err         error
}

func (f *fakeUserCreator) CreateUser(_ context.Context, actor *webx.Principal, email, displayName, password string) (app.AdminUser, error) {
	f.called = true
	f.gotActor = actor
	f.gotEmail = email
	f.gotDisplay = displayName
	f.gotPassword = password
	return f.user, f.err
}

func newCreateUserMux(creator app.UserCreator, ops *app.UserOpsService) *http.ServeMux {
	mux := http.NewServeMux()
	adminSvc := app.NewAdminService(nil, func() time.Time { return time.Now() })
	MountUserOps(mux, UserOpsDeps{Deps: Deps{Svc: adminSvc}, Ops: ops, UserCreator: creator})
	return mux
}

func adminCreateReq(mux *http.ServeMux, principal *webx.Principal, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "/api/admin/users", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	if principal != nil {
		r = r.WithContext(webx.WithPrincipal(r.Context(), principal))
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w
}

func TestCreateUser_HTTP(t *testing.T) {
	adminP := &webx.Principal{UserID: "op", Email: "op@example.com", IsPlatformAdmin: true, Source: webx.SourceSession}

	t.Run("匿名 401", func(t *testing.T) {
		creator := &fakeUserCreator{}
		w := adminCreateReq(newCreateUserMux(creator, nil), nil, `{"email":"a@example.com","password":"StrongPass123!","display_name":"A"}`)
		assert.Equal(t, http.StatusUnauthorized, w.Code)
		assert.False(t, creator.called)
	})

	t.Run("非平台管理员 403", func(t *testing.T) {
		creator := &fakeUserCreator{}
		p := &webx.Principal{UserID: "u1", IsPlatformAdmin: false, Source: webx.SourceSession}
		w := adminCreateReq(newCreateUserMux(creator, nil), p, `{"email":"a@example.com","password":"StrongPass123!","display_name":"A"}`)
		assert.Equal(t, http.StatusForbidden, w.Code)
		assert.Contains(t, w.Body.String(), "E_FORBIDDEN")
		assert.False(t, creator.called)
	})

	t.Run("空 body / 未知字段 → 400 E_BAD_JSON", func(t *testing.T) {
		creator := &fakeUserCreator{}
		mux := newCreateUserMux(creator, nil)
		w := adminCreateReq(mux, adminP, ``)
		assert.Equal(t, http.StatusBadRequest, w.Code)
		assert.Contains(t, w.Body.String(), "E_BAD_JSON")

		w = adminCreateReq(mux, adminP, `{"email":"a@example.com","password":"StrongPass123!","display_name":"A","extra":true}`)
		assert.Equal(t, http.StatusBadRequest, w.Code)
		assert.Contains(t, w.Body.String(), "E_BAD_JSON")
		assert.Contains(t, w.Body.String(), "unknown field")
		assert.Contains(t, w.Body.String(), "extra")
		assert.False(t, creator.called)
	})

	t.Run("缺少必填字段 → 400 E_VALIDATION 且不调 port", func(t *testing.T) {
		cases := []struct{ name, body, want string }{
			{"missing email", `{"email":"  ","password":"StrongPass123!","display_name":"A"}`, "email is required"},
			{"missing password", `{"email":"a@example.com","password":"","display_name":"A"}`, "password is required"},
			{"missing display_name", `{"email":"a@example.com","password":"StrongPass123!","display_name":"  "}`, "display_name is required"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				creator := &fakeUserCreator{}
				w := adminCreateReq(newCreateUserMux(creator, nil), adminP, tc.body)
				assert.Equal(t, http.StatusBadRequest, w.Code)
				assert.Contains(t, w.Body.String(), "E_VALIDATION")
				assert.Contains(t, w.Body.String(), tc.want)
				assert.False(t, creator.called)
			})
		}
	})

	t.Run("弱密码（身份层校验）→ 400", func(t *testing.T) {
		creator := &fakeUserCreator{err: webx.NewValidation("password too weak (need 10+ chars, 3 of 4 character kinds)")}
		w := adminCreateReq(newCreateUserMux(creator, nil), adminP,
			`{"email":"a@example.com","password":"weak","display_name":"A"}`)
		assert.Equal(t, http.StatusBadRequest, w.Code)
		assert.Contains(t, w.Body.String(), "E_VALIDATION")
		assert.Contains(t, w.Body.String(), "password too weak")
	})

	t.Run("重复邮箱 → 409 E_CONFLICT", func(t *testing.T) {
		creator := &fakeUserCreator{err: webx.NewConflict("email already registered")}
		w := adminCreateReq(newCreateUserMux(creator, nil), adminP,
			`{"email":"dup@example.com","password":"StrongPass123!","display_name":"Dup"}`)
		assert.Equal(t, http.StatusConflict, w.Code)
		assert.Contains(t, w.Body.String(), "E_CONFLICT")
	})

	t.Run("成功 → 201 + AdminUser JSON，port 收到 actor 与原始字段", func(t *testing.T) {
		created := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
		creator := &fakeUserCreator{user: app.AdminUser{
			ID: "u-new", Email: "new@example.com", DisplayName: "New User",
			Status: "active", IsPlatformAdmin: false, EmailVerified: false, CreatedAt: created,
		}}
		w := adminCreateReq(newCreateUserMux(creator, nil), adminP,
			`{"email":" new@example.com ","password":"StrongPass123!","display_name":" New User "}`)
		require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
		assert.True(t, creator.called)
		assert.Equal(t, adminP, creator.gotActor)
		assert.Equal(t, "new@example.com", creator.gotEmail, "email trimmed")
		assert.Equal(t, "New User", creator.gotDisplay, "display_name trimmed")
		assert.Equal(t, "StrongPass123!", creator.gotPassword, "password forwarded verbatim")
		var body app.AdminUser
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
		assert.Equal(t, "u-new", body.ID)
		assert.Equal(t, "new@example.com", body.Email)
		assert.Equal(t, "active", body.Status)
		assert.True(t, body.CreatedAt.Equal(created))
	})

	t.Run("经 UserOpsService.WithUserCreator 端口成功 → 201", func(t *testing.T) {
		creator := &fakeUserCreator{user: app.AdminUser{ID: "u-via-svc", Email: "svc@example.com", Status: "active"}}
		ops := app.NewUserOpsService(app.NewAdminService(nil, nil)).WithUserCreator(creator)
		w := adminCreateReq(newCreateUserMux(nil, ops), adminP,
			`{"email":"svc@example.com","password":"StrongPass123!","display_name":"Svc"}`)
		require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
		assert.True(t, creator.called)
		assert.Contains(t, w.Body.String(), `"id":"u-via-svc"`)
	})

	t.Run("端口未接线 → 503 E_UNAVAILABLE", func(t *testing.T) {
		w := adminCreateReq(newCreateUserMux(nil, nil), adminP,
			`{"email":"a@example.com","password":"StrongPass123!","display_name":"A"}`)
		assert.Equal(t, http.StatusServiceUnavailable, w.Code)
		assert.Contains(t, w.Body.String(), "E_UNAVAILABLE")
	})
}
