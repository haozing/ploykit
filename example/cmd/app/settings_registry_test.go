package main

// Product-registered settings keys, end to end against a real database
// (shuijing batch 2026-10-25): the generic admin PUT accepts a registered
// key, validates through the PRODUCTION KeySpec (exampleSettingsKeys), seals
// the sensitive one at rest (verified on the raw site_settings row, not
// through the API), and the list response merges it with masked read-back —
// the whole loop a product gets from settings.RegisterKeys with zero
// endpoints of its own. Runs against a unique scratch database so the shared
// dev/test database's real Resend configuration is never overwritten.

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	adminhttp "github.com/haozing/ploykit/admin/adapters/http"
	"github.com/haozing/ploykit/platform/sealx"
	"github.com/haozing/ploykit/platform/webx"
	"github.com/haozing/ploykit/settings"
	settingshttp "github.com/haozing/ploykit/settings/adapters/http"
)

func registryTestStore(t *testing.T, pool *pgxpool.Pool) *settings.Store {
	t.Helper()
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 1)
	}
	secrets, err := sealx.NewSecrets(key)
	require.NoError(t, err)
	s := settings.NewStore(pool).WithSealer(secrets)
	require.NoError(t, s.RegisterKeys(exampleSettingsKeys()...))
	return s
}

func settingsAdminRequest(method, target string, body io.Reader, p *webx.Principal) *http.Request {
	r := httptest.NewRequest(method, target, body)
	if p != nil {
		r = r.WithContext(webx.WithPrincipal(r.Context(), p))
	}
	return r
}

func TestRegisteredKeysFullLoop(t *testing.T) {
	pool := scratchDBPool(t, "example_settings")
	store := registryTestStore(t, pool)

	mux := http.NewServeMux()
	settingshttp.MountAdmin(mux, settingshttp.AdminDeps{
		Store: store,
		Guard: adminhttp.PlatformAdminGuard(),
		Log:   slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	admin := &webx.Principal{UserID: "admin-1", Source: webx.SourceSession, IsPlatformAdmin: true}
	put := func(key, value string) *httptest.ResponseRecorder {
		t.Helper()
		r := settingsAdminRequest(http.MethodPut, "/api/admin/settings/"+key,
			strings.NewReader(`{"value":`+jsonString(value)+`}`), admin)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}

	t.Run("非管理员 / 匿名 / PAT 被真实 Guard 拒绝", func(t *testing.T) {
		anon := httptest.NewRecorder()
		mux.ServeHTTP(anon, settingsAdminRequest(http.MethodGet, "/api/admin/settings", nil, nil))
		assert.Equal(t, http.StatusUnauthorized, anon.Code)

		member := httptest.NewRecorder()
		mux.ServeHTTP(member, settingsAdminRequest(http.MethodGet, "/api/admin/settings", nil,
			&webx.Principal{UserID: "u1", Source: webx.SourceSession}))
		assert.Equal(t, http.StatusForbidden, member.Code)

		pat := httptest.NewRecorder()
		mux.ServeHTTP(pat, settingsAdminRequest(http.MethodGet, "/api/admin/settings", nil,
			&webx.Principal{UserID: "admin-1", Source: webx.SourcePAT, IsPlatformAdmin: true}))
		assert.Equal(t, http.StatusForbidden, pat.Code)
	})

	t.Run("非法值被生产 spec Validate 拒绝", func(t *testing.T) {
		for _, bad := range []string{"not-re", "sk_live_abc"} {
			assert.Equal(t, http.StatusBadRequest, put("resend_api_key", bad).Code, "key=%q", bad)
		}
		for _, bad := range []string{"no-at-sign", "a@b@c", "@ ", "a b@example.com"} {
			assert.Equal(t, http.StatusBadRequest, put("resend_from", bad).Code, "from=%q", bad)
		}
		for _, bad := range []string{"not-a-ga4", "G-123"} {
			assert.Equal(t, http.StatusBadRequest, put("ga4_measurement_id", bad).Code, "ga4=%q", bad)
		}
	})

	t.Run("合法写入：敏感键掩码回显 + 原文密封落库", func(t *testing.T) {
		w := put("resend_api_key", "re_live_abc")
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		var resp map[string]string
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
		assert.Equal(t, "******", resp["value"], "敏感键响应体只回掩码")

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		var raw string
		require.NoError(t, pool.QueryRow(ctx,
			`SELECT value FROM site_settings WHERE key = 'resend_api_key'`).Scan(&raw))
		assert.True(t, strings.HasPrefix(raw, sealx.SealedPrefix),
			"落库必须是密封串，实际前缀 %q", raw[:min(12, len(raw))])
		assert.NotContains(t, raw, "re_live_abc", "密文不得包含明文")
	})

	t.Run("普通注册键明文落库 + 列表合并", func(t *testing.T) {
		w := put("resend_from", "no-reply@example.com")
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		w = put("ga4_measurement_id", "G-ABCD1234")
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())

		r := settingsAdminRequest(http.MethodGet, "/api/admin/settings", nil, admin)
		rw := httptest.NewRecorder()
		mux.ServeHTTP(rw, r)
		require.Equal(t, http.StatusOK, rw.Code)

		var list struct {
			Items        map[string]string `json:"items"`
			Effective    map[string]string `json:"effective"`
			Defaults     map[string]string `json:"defaults"`
			Descriptions map[string]string `json:"descriptions"`
		}
		require.NoError(t, json.Unmarshal(rw.Body.Bytes(), &list))
		assert.Equal(t, "no-reply@example.com", list.Effective["resend_from"])
		assert.Equal(t, "no-reply@example.com", list.Items["resend_from"])
		assert.Equal(t, "******", list.Effective["resend_api_key"], "敏感键 effective 掩码")
		assert.Equal(t, "******", list.Items["resend_api_key"], "敏感键 items（密封串）也掩码")
		assert.Contains(t, list.Descriptions, "resend_api_key", "注册键描述随信封下发")
		assert.Contains(t, list.Descriptions, "ga4_measurement_id", "GA4 注册键也在目录中")
		assert.Equal(t, "G-ABCD1234", list.Effective["ga4_measurement_id"], "GA4 是公开标识，不密封")
	})

	t.Run("掩码回显 = 不修改（未触碰存储）", func(t *testing.T) {
		w := put("resend_api_key", "******")
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		var raw string
		require.NoError(t, pool.QueryRow(ctx,
			`SELECT value FROM site_settings WHERE key = 'resend_api_key'`).Scan(&raw))
		assert.True(t, strings.HasPrefix(raw, sealx.SealedPrefix), "掩码提交不得改写密文")
	})

	t.Run("Effective 解封回明文（服务端读回）", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		eff, err := store.Effective(ctx)
		require.NoError(t, err)
		assert.Equal(t, "re_live_abc", eff["resend_api_key"], "服务端 Effective 解封敏感注册键")
	})
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
