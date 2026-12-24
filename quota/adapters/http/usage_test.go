package quotahttp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/authz"
	"github.com/haozing/ploykit/platform/webx"
	"github.com/haozing/ploykit/quota"
)

func withPrincipal(p *webx.Principal) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if p == nil {
				next.ServeHTTP(w, r)
				return
			}
			next.ServeHTTP(w, r.WithContext(webx.WithPrincipal(r.Context(), p)))
		})
	}
}

func do(t *testing.T, mux *http.ServeMux, p *webx.Principal) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, "/api/usage", nil)
	if p != nil {
		r = r.WithContext(webx.WithPrincipal(r.Context(), p))
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	return w
}

func TestUsageRoute_Auth(t *testing.T) {
	newMux := func(wsMW func(http.Handler) http.Handler, authzOn bool) *http.ServeMux {
		var a *authz.Authorizer
		if authzOn {
			a = authz.New(nil, nil)
		}
		mux := http.NewServeMux()
		Mount(mux, Deps{Svc: quota.NewService(nil), WsMW: wsMW, Authz: a})
		return mux
	}

	t.Run("未认证 401", func(t *testing.T) {
		w := do(t, newMux(withPrincipal(nil), true), nil)
		assert.Equal(t, http.StatusUnauthorized, w.Code)
		assert.Contains(t, w.Body.String(), "E_UNAUTHENTICATED")
	})
	t.Run("无工作区上下文 401", func(t *testing.T) {
		mux := newMux(withPrincipal(&webx.Principal{UserID: "alice"}), true)
		w := do(t, mux, &webx.Principal{UserID: "alice"})
		assert.Equal(t, http.StatusUnauthorized, w.Code)
	})
	t.Run("角色非三档且无权限点 403", func(t *testing.T) {
		mux := newMux(withPrincipal(&webx.Principal{UserID: "eve", WorkspaceID: "ws-1", Role: "outsider"}), true)
		w := do(t, mux, &webx.Principal{UserID: "eve", WorkspaceID: "ws-1", Role: "outsider"})
		assert.Equal(t, http.StatusForbidden, w.Code)
		assert.Contains(t, w.Body.String(), "E_FORBIDDEN")
	})
}

func TestUsageRoute_Integration(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set, skipping integration test")
	}
	pool, err := pgxpool.New(context.Background(), dsn)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	ctx := context.Background()

	var uid string
	email := fmt.Sprintf("ws3u-%s@test.local", uuid.NewString()[:12])
	require.NoError(t, pool.QueryRow(ctx,
		`INSERT INTO "user" (email, display_name) VALUES ($1, 'ws3 usage') RETURNING id`, email).Scan(&uid))
	t.Cleanup(func() { _, _ = pool.Exec(ctx, `DELETE FROM "user" WHERE id = $1`, uid) })
	var wsID string
	slug := "ws3u-" + uuid.NewString()[:8]
	require.NoError(t, pool.QueryRow(ctx,
		`INSERT INTO workspace (slug, name, created_by) VALUES ($1, 'WS3 Usage', $2) RETURNING id`, slug, uid).Scan(&wsID))
	t.Cleanup(func() { _, _ = pool.Exec(ctx, `DELETE FROM workspace WHERE id = $1`, wsID) })

	period := quota.Period(time.Now().UTC())
	_, err = pool.Exec(ctx,
		`INSERT INTO quota_counter (workspace_id, period, counter_key, used) VALUES ($1, $2, 'tasks_monthly', 40)`,
		wsID, period)
	require.NoError(t, err)

	mux := http.NewServeMux()
	Mount(mux, Deps{
		Svc:   quota.NewService(pool),
		WsMW:  withPrincipal(&webx.Principal{UserID: uid, WorkspaceID: wsID, Role: "member"}),
		Authz: authz.New(nil, nil),
	})

	w := do(t, mux, &webx.Principal{UserID: uid, WorkspaceID: wsID, Role: "member"})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	var body struct {
		WorkspaceID string          `json:"workspace_id"`
		PlanCode    string          `json:"plan_code"`
		Period      string          `json:"period"`
		Items       []usageItemResp `json:"items"`
	}
	require.NoError(t, json.NewDecoder(w.Body).Decode(&body))
	assert.Equal(t, wsID, body.WorkspaceID)
	assert.Equal(t, "free", body.PlanCode)
	assert.Equal(t, period, body.Period)
	// The framework's own free-tier dimensions must be present with the right
	// values. Neither the count nor the position is asserted: products extend
	// plan.limits with their own keys (example migration 1008 adds
	// video_renders_monthly), so an exact-length or fixed-index assertion made
	// this test fail the moment a product declared a quota. Look the items up
	// by key instead.
	byKey := map[string]usageItemResp{}
	for _, it := range body.Items {
		byKey[it.Key] = it
	}
	require.Contains(t, byKey, "tasks_monthly")
	require.Contains(t, byKey, "workspaces")
	tm := byKey["tasks_monthly"]
	assert.Equal(t, int64(50), tm.Limit)
	assert.Equal(t, int64(40), tm.Used)
	assert.Equal(t, int64(0), tm.Granted)
	assert.Equal(t, period, tm.Period)
	assert.Equal(t, int64(10), tm.Remaining.Available, "available = limit 50 - used 40")
	assert.Equal(t, quota.LimitModeHard, tm.Remaining.Mode)
	assert.False(t, tm.Remaining.Exhausted)
	wsItem := byKey["workspaces"]
	assert.Equal(t, int64(1), wsItem.Limit)
	assert.Equal(t, int64(0), wsItem.Used)
	assert.Equal(t, int64(1), wsItem.Remaining.Available)
	assert.Equal(t, quota.LimitModeHard, wsItem.Remaining.Mode)
}

func TestUsageRoute_AccountScopedDims(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set, skipping integration test")
	}
	pool, err := pgxpool.New(context.Background(), dsn)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	ctx := context.Background()

	var uid string
	email := fmt.Sprintf("ws3a-%s@test.local", uuid.NewString()[:12])
	require.NoError(t, pool.QueryRow(ctx,
		`INSERT INTO "user" (email, display_name) VALUES ($1, 'ws3 acct') RETURNING id`, email).Scan(&uid))
	t.Cleanup(func() { _, _ = pool.Exec(ctx, `DELETE FROM "user" WHERE id = $1`, uid) })

	var wsIDs [2]string
	for i, nm := range []string{"acct-a", "acct-b"} {
		slug := "ws3a-" + uuid.NewString()[:8]
		require.NoError(t, pool.QueryRow(ctx,
			`INSERT INTO workspace (slug, name, created_by) VALUES ($1, $2, $3) RETURNING id`, slug, nm, uid).Scan(&wsIDs[i]))
		_, err = pool.Exec(ctx,
			`INSERT INTO member (workspace_id, user_id, role, created_by) VALUES ($1, $2, 'owner', $2)`, wsIDs[i], uid)
		require.NoError(t, err)
	}
	t.Cleanup(func() {
		for _, id := range wsIDs {
			_, _ = pool.Exec(ctx, `DELETE FROM workspace WHERE id = $1`, id)
		}
	})

	period := quota.Period(time.Now().UTC())
	_, err = pool.Exec(ctx,
		`INSERT INTO quota_counter (workspace_id, period, counter_key, used) VALUES ($1, $2, 'workspaces', 1)`,
		wsIDs[0], period)
	require.NoError(t, err)
	_, err = pool.Exec(ctx,
		`INSERT INTO quota_grant (workspace_id, period, counter_key, amount, reason, ref_id)
		 VALUES ($1, $2, 'workspaces', 5, 'test', $3)`, wsIDs[0], period, "usage-test-grant-"+uuid.NewString())
	require.NoError(t, err)

	countUserWorkspaces := func(ctx context.Context, userID string) (int64, error) {
		var n int64
		err := pool.QueryRow(ctx, `
			SELECT count(DISTINCT m.workspace_id) FROM member m
			JOIN workspace w ON w.id = m.workspace_id
			WHERE m.user_id = $1 AND m.removed_at IS NULL`, userID).Scan(&n)
		return n, err
	}

	mux := http.NewServeMux()
	Mount(mux, Deps{
		Svc:  quota.NewService(pool),
		WsMW: withPrincipal(&webx.Principal{UserID: uid, WorkspaceID: wsIDs[0], Role: "member"}),
		AccountScopedDims: map[string]AccountUsageFunc{
			"workspaces": countUserWorkspaces,
		},
	})

	w := do(t, mux, &webx.Principal{UserID: uid, WorkspaceID: wsIDs[0], Role: "member"})
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	var body struct {
		Items []usageItemResp `json:"items"`
	}
	require.NoError(t, json.NewDecoder(w.Body).Decode(&body))
	byKey := map[string]usageItemResp{}
	for _, it := range body.Items {
		byKey[it.Key] = it
	}

	wsItem := byKey["workspaces"]
	assert.Equal(t, int64(2), wsItem.Used, "账号实时计数应压过工作区桶历史行")
	assert.Equal(t, int64(1), wsItem.Limit)
	assert.Equal(t, int64(5), wsItem.Granted, "account-scoped item must keep workspace Granted")
	assert.Equal(t, int64(4), wsItem.Remaining.Available, "1 + 5 granted - 2 used")
	assert.Equal(t, quota.LimitModeHard, wsItem.Remaining.Mode)

	assert.Equal(t, int64(0), byKey["tasks_monthly"].Used)
}

// usageItemResp mirrors the GET /api/usage wire shape (legacy flat fields plus
// the nested remaining projection). Decoding into quota.Status silently drops
// the nested remaining object, which used to make these tests pass with zeros.
type usageItemResp struct {
	Key       string `json:"key"`
	Limit     int64  `json:"limit"`
	Used      int64  `json:"used"`
	Granted   int64  `json:"granted"`
	Reserved  int64  `json:"reserved"`
	Period    string `json:"period"`
	Remaining struct {
		Available int64  `json:"available"`
		Unlimited bool   `json:"unlimited"`
		Mode      string `json:"mode"`
		OverLimit bool   `json:"over_limit"`
		Exhausted bool   `json:"exhausted"`
	} `json:"remaining"`
}

type permsProvider struct{ perms []authz.Permission }

func (p permsProvider) PermsFor(context.Context, authz.RoleKey) ([]authz.Permission, error) {
	return p.perms, nil
}

func TestUsageRoute_PermissionGatesWithoutDB(t *testing.T) {
	t.Run("provider-narrowed owner/admin/member without usage:read → 403", func(t *testing.T) {
		a := authz.New(nil, nil, authz.WithProvider(permsProvider{perms: []authz.Permission{"tasks:read"}}), authz.WithCacheTTL(0))
		for _, role := range []string{"owner", "admin", "member"} {
			p := &webx.Principal{UserID: "u1", WorkspaceID: "ws-1", Role: role}
			mux := http.NewServeMux()
			Mount(mux, Deps{Svc: quota.NewService(nil), WsMW: withPrincipal(p), Authz: a})
			w := do(t, mux, p)
			assert.Equal(t, http.StatusForbidden, w.Code, "role=%s must be denied when the provider removes usage:read", role)
		}
	})

	t.Run("PAT scope without usage:read → 403 even for owner", func(t *testing.T) {
		p := &webx.Principal{
			UserID: "u1", WorkspaceID: "ws-1", Role: "owner",
			Scope: &webx.CredentialScope{Permissions: []string{"tasks:read"}},
		}
		mux := http.NewServeMux()
		Mount(mux, Deps{Svc: quota.NewService(nil), WsMW: withPrincipal(p), Authz: authz.New(nil, nil)})
		w := do(t, mux, p)
		assert.Equal(t, http.StatusForbidden, w.Code)
	})

	t.Run("Authz nil outsider → 403", func(t *testing.T) {
		p := &webx.Principal{UserID: "u1", WorkspaceID: "ws-1", Role: "outsider"}
		mux := http.NewServeMux()
		Mount(mux, Deps{Svc: quota.NewService(nil), WsMW: withPrincipal(p)})
		w := do(t, mux, p)
		assert.Equal(t, http.StatusForbidden, w.Code)
	})
}
