package app

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	analyticsapp "github.com/haozing/ploykit/analytics/app"
	"github.com/haozing/ploykit/identity"
	identitypg "github.com/haozing/ploykit/identity/adapters/pgrepo"
	"github.com/haozing/ploykit/platform/attribution"
	"github.com/haozing/ploykit/platform/webx"
)

// The Full profile wires these two concrete values; fail the build if the
// analytics service or the identity repo drifts from the adapter ports.
var (
	_ attribution.Store     = (*analyticsapp.TrackService)(nil)
	_ AttributionUserGetter = (*identitypg.Repo)(nil)
)

type wiringStore struct {
	rows      map[string]attribution.FirstTouch
	recordErr error
}

func (s *wiringStore) RecordFirstTouch(_ context.Context, userID string, t attribution.FirstTouch) error {
	if s.recordErr != nil {
		return s.recordErr
	}
	if s.rows == nil {
		s.rows = map[string]attribution.FirstTouch{}
	}
	if _, ok := s.rows[userID]; ok {
		return nil
	}
	s.rows[userID] = t
	return nil
}

func (s *wiringStore) GetFirstTouch(_ context.Context, userID string) (attribution.FirstTouch, bool, error) {
	t, ok := s.rows[userID]
	return t, ok, nil
}

func TestAttributionHooks_ErrorIsolationThroughChainHooks(t *testing.T) {
	store := &wiringStore{recordErr: errors.New("db down")}
	hooks := AttributionHooks(AttributionHooksOptions{Store: store})
	require.NotNil(t, hooks.AfterRegister)
	require.NotNil(t, hooks.AfterLogin)

	siblingRan := false
	chained := identity.ChainHooks(
		identity.IdentityHooks{AfterRegister: func(context.Context, string) error {
			siblingRan = true
			return nil
		}},
		hooks,
	)
	touch := attribution.FirstTouch{Source: "chatgpt.com", FirstSeenAt: time.Now().UTC()}
	ctx := attribution.WithFirstTouch(context.Background(), touch)

	err := chained.AfterRegister(ctx, "user-1")
	require.NoError(t, err, "attribution write failure must not return an error into ChainHooks")
	assert.True(t, siblingRan, "sibling hooks still run")
	assert.Empty(t, store.rows)
}

func TestAttributionHooks_AfterLoginBackfill(t *testing.T) {
	store := &wiringStore{}
	created := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	hooks := AttributionHooks(AttributionHooksOptions{
		Store: store,
		UserCreatedAt: func(context.Context, string) (time.Time, error) {
			return created, nil
		},
	})
	touch := attribution.FirstTouch{Source: "chatgpt.com", FirstSeenAt: created.Add(-time.Minute)}
	ctx := attribution.WithFirstTouch(context.Background(), touch)

	require.NoError(t, hooks.AfterLogin(ctx, "user-1", "session-1"))
	require.Len(t, store.rows, 1)
	assert.Equal(t, "chatgpt.com", store.rows["user-1"].Source)

	// Second login is a no-op (row exists). Forcing a write error proves the
	// hook never propagates failures.
	store.recordErr = errors.New("write failed")
	require.NoError(t, hooks.AfterLogin(ctx, "user-1", "session-2"))
	assert.Equal(t, "chatgpt.com", store.rows["user-1"].Source)
}

func TestAttributionCookieConfigFollowsSecureAndDerivesKey(t *testing.T) {
	authCfg := webx.DefaultAuthConfig()
	cfg := AttributionCookieConfig(authCfg, "test-auth-secret")
	assert.False(t, cfg.Secure)
	require.NotEmpty(t, cfg.SignKey, "signing key is derived from the auth secret")
	assert.Equal(t, attribution.DeriveKey("test-auth-secret"), cfg.SignKey)
	assert.NotEqual(t, []byte("test-auth-secret"), cfg.SignKey, "never reuse the raw secret directly")

	authCfg.Secure = true
	assert.True(t, AttributionCookieConfig(authCfg, "test-auth-secret").Secure)

	assert.Empty(t, AttributionCookieConfig(authCfg, "").SignKey, "empty secret fails closed")
	assert.Empty(t, AttributionCookieConfig(authCfg, "   ").SignKey, "blank secret fails closed")
}

func TestAttributionWiring_SignedCookieFromCaptureVerifiesOnAuthPath(t *testing.T) {
	authCfg := webx.DefaultAuthConfig()
	cfg := AttributionCookieConfig(authCfg, "wiring-auth-secret")

	// 1. Document capture writes the first-touch cookie.
	doc := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte("<html>landing</html>"))
	})
	rec := httptest.NewRecorder()
	AttributionDocumentMiddleware(cfg)(doc).ServeHTTP(rec,
		httptest.NewRequest(http.MethodGet, "https://app.example.com/pricing?utm_source=chatgpt.com&utm_medium=ai", nil))
	cookies := rec.Result().Cookies()
	require.Len(t, cookies, 1)
	require.True(t, len(cookies[0].Value) > 3 && cookies[0].Value[:3] == "v1.",
		"capture emitted a signed, versioned cookie")

	// 2. The /auth/ request middleware decodes the same cookie with the key
	// derived from the same AuthSecret.
	var got attribution.FirstTouch
	var ok bool
	auth := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, ok = attribution.FirstTouchFrom(r.Context())
		w.WriteHeader(http.StatusOK)
	})
	req := httptest.NewRequest(http.MethodPost, "https://app.example.com/auth/login", nil)
	req.AddCookie(cookies[0])
	AttributionRequestMiddleware(cfg)(auth).ServeHTTP(httptest.NewRecorder(), req)
	require.True(t, ok, "cookie written by capture must decode on the auth path")
	assert.Equal(t, "chatgpt.com", got.Source)

	// 3. A different server secret must not verify the cookie.
	rotated := AttributionCookieConfig(authCfg, "rotated-auth-secret")
	ok = false
	req = httptest.NewRequest(http.MethodPost, "https://app.example.com/auth/login", nil)
	req.AddCookie(cookies[0])
	AttributionRequestMiddleware(rotated)(auth).ServeHTTP(httptest.NewRecorder(), req)
	assert.False(t, ok)
}

func TestAttributionWiring_EmptySecretFailsClosed(t *testing.T) {
	cfg := AttributionCookieConfig(webx.DefaultAuthConfig(), "")
	require.Empty(t, cfg.SignKey)

	doc := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<html></html>"))
	})
	rec := httptest.NewRecorder()
	AttributionDocumentMiddleware(cfg)(doc).ServeHTTP(rec,
		httptest.NewRequest(http.MethodGet, "https://app.example.com/?utm_source=chatgpt.com", nil))
	assert.Empty(t, rec.Result().Cookies(), "no cookie may be written without a signing key")

	// A cookie signed for another deployment is not accepted either.
	signedCfg := AttributionCookieConfig(webx.DefaultAuthConfig(), "some-secret")
	val, err := attribution.EncodeCookie(
		attribution.FirstTouch{Source: "chatgpt.com", FirstSeenAt: time.Now().UTC()}, signedCfg)
	require.NoError(t, err)
	got := false
	auth := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, got = attribution.FirstTouchFrom(r.Context())
		w.WriteHeader(http.StatusOK)
	})
	req := httptest.NewRequest(http.MethodPost, "https://app.example.com/auth/login", nil)
	req.AddCookie(&http.Cookie{Name: attribution.DefaultCookieName, Value: val})
	AttributionRequestMiddleware(cfg)(auth).ServeHTTP(httptest.NewRecorder(), req)
	assert.False(t, got, "no cookie may be accepted without a signing key")
}

func TestAttributionWiring_NormalizedDevAuthSecretIsUsable(t *testing.T) {
	normalized := normalizeConfig(Config{}, discardLogger())
	require.Equal(t, DevAuthSecretDefault, normalized.AuthSecret, "dev boots always resolve a non-empty auth secret")
	cfg := AttributionCookieConfig(webx.DefaultAuthConfig(), normalized.AuthSecret)
	require.NotEmpty(t, cfg.SignKey)

	touch := attribution.FirstTouch{Source: "chatgpt.com", FirstSeenAt: time.Now().UTC()}
	val, err := attribution.EncodeCookie(touch, cfg)
	require.NoError(t, err)
	got, err := attribution.DecodeCookie(val, cfg)
	require.NoError(t, err)
	assert.Equal(t, touch.Source, got.Source)
}
