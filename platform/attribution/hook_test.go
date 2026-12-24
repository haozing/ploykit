package attribution_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/attribution"
)

type fakeStore struct {
	rows        map[string]attribution.FirstTouch
	recordCalls int
	getCalls    int
	recordErr   error
	getErr      error
}

func newFakeStore() *fakeStore {
	return &fakeStore{rows: map[string]attribution.FirstTouch{}}
}

func (f *fakeStore) RecordFirstTouch(_ context.Context, userID string, t attribution.FirstTouch) error {
	f.recordCalls++
	if f.recordErr != nil {
		return f.recordErr
	}
	if _, ok := f.rows[userID]; ok {
		return nil
	}
	f.rows[userID] = t
	return nil
}

func (f *fakeStore) GetFirstTouch(_ context.Context, userID string) (attribution.FirstTouch, bool, error) {
	f.getCalls++
	if f.getErr != nil {
		return attribution.FirstTouch{}, false, f.getErr
	}
	t, ok := f.rows[userID]
	return t, ok, nil
}

func touchAt(t time.Time) attribution.FirstTouch {
	return attribution.FirstTouch{Source: "chatgpt.com", Medium: "ai", LandingPath: "/pricing", FirstSeenAt: t}
}

func TestHook_AfterRegister_SuccessAndDuplicateIdempotent(t *testing.T) {
	store := newFakeStore()
	h := attribution.NewHook(attribution.HookConfig{Store: store})
	ctx := attribution.WithFirstTouch(context.Background(), touchAt(fixedNow))

	require.NoError(t, h.AfterRegister(ctx, "user-1"))
	require.Len(t, store.rows, 1)
	assert.Equal(t, "chatgpt.com", store.rows["user-1"].Source)
	assert.Equal(t, 1, store.recordCalls)

	// Repeat with another touch: store keeps the first row (no overwrite).
	later := touchAt(fixedNow.Add(time.Hour))
	later.Source = "google.com"
	require.NoError(t, h.AfterRegister(attribution.WithFirstTouch(context.Background(), later), "user-1"))
	assert.Equal(t, "chatgpt.com", store.rows["user-1"].Source)
	assert.Equal(t, 2, store.recordCalls)
}

func TestHook_AfterRegister_NoTouchSkipped(t *testing.T) {
	store := newFakeStore()
	h := attribution.NewHook(attribution.HookConfig{Store: store})
	require.NoError(t, h.AfterRegister(context.Background(), "user-1"))
	assert.Zero(t, store.recordCalls)

	// Landing-only / empty attribution is not attributable.
	ctx := attribution.WithFirstTouch(context.Background(), attribution.FirstTouch{LandingPath: "/", FirstSeenAt: fixedNow})
	require.NoError(t, h.AfterRegister(ctx, "user-1"))
	assert.Zero(t, store.recordCalls)
}

func TestHook_AfterRegister_FailureSwallowedAndReported(t *testing.T) {
	store := newFakeStore()
	store.recordErr = errors.New("db write failed")
	var ops []string
	h := attribution.NewHook(attribution.HookConfig{
		Store:   store,
		OnError: func(operation string, err error) { ops = append(ops, operation) },
	})
	ctx := attribution.WithFirstTouch(context.Background(), touchAt(fixedNow))

	err := h.AfterRegister(ctx, "user-1")
	require.NoError(t, err, "AfterRegister must never return errors (provisioning pollution)")
	assert.Equal(t, []string{attribution.OperationAfterRegister}, ops)
	assert.Empty(t, store.rows)

	// The request/cookie still exists for retry: a later login can backfill.
	store.recordErr = nil
	created := fixedNow.Add(time.Minute)
	h = attribution.NewHook(attribution.HookConfig{
		Store:         store,
		UserCreatedAt: func(context.Context, string) (time.Time, error) { return created, nil },
	})
	require.NoError(t, h.AfterLogin(ctx, "user-1", "session-1"))
	require.Len(t, store.rows, 1)
	assert.Equal(t, "chatgpt.com", store.rows["user-1"].Source)
}

func TestHook_AfterLogin_BackfillThenNoOp(t *testing.T) {
	store := newFakeStore()
	created := fixedNow.Add(time.Minute)
	h := attribution.NewHook(attribution.HookConfig{
		Store:         store,
		UserCreatedAt: func(context.Context, string) (time.Time, error) { return created, nil },
	})
	ctx := attribution.WithFirstTouch(context.Background(), touchAt(fixedNow))

	require.NoError(t, h.AfterLogin(ctx, "user-1", "s1"))
	require.Len(t, store.rows, 1)
	assert.Equal(t, "chatgpt.com", store.rows["user-1"].Source)
	assert.Equal(t, 1, store.recordCalls)

	// Second login: attribution exists -> no-op, never overwritten.
	require.NoError(t, h.AfterLogin(ctx, "user-1", "s2"))
	assert.Equal(t, 1, store.recordCalls)
	assert.Equal(t, "chatgpt.com", store.rows["user-1"].Source)
}

func TestHook_AfterLogin_ExistingAttributionNoOp(t *testing.T) {
	store := newFakeStore()
	store.rows["user-1"] = attribution.FirstTouch{Source: "original.com", FirstSeenAt: fixedNow.Add(-48 * time.Hour)}
	h := attribution.NewHook(attribution.HookConfig{
		Store:         store,
		UserCreatedAt: func(context.Context, string) (time.Time, error) { return fixedNow, nil },
	})
	ctx := attribution.WithFirstTouch(context.Background(), attribution.FirstTouch{Source: "late.com", FirstSeenAt: fixedNow})

	require.NoError(t, h.AfterLogin(ctx, "user-1", "s1"))
	assert.Equal(t, "original.com", store.rows["user-1"].Source)
	assert.Zero(t, store.recordCalls)
}

func TestHook_AfterLogin_ExistingUserNoRetroactiveBackfill(t *testing.T) {
	store := newFakeStore()
	created := fixedNow.Add(-30 * 24 * time.Hour) // account created long ago
	h := attribution.NewHook(attribution.HookConfig{
		Store:         store,
		UserCreatedAt: func(context.Context, string) (time.Time, error) { return created, nil },
	})
	// A first-touch cookie minted today proves nothing about registration 30
	// days ago: an existing user must not be retroactively attributed.
	ctx := attribution.WithFirstTouch(context.Background(), attribution.FirstTouch{Source: "chatgpt.com", FirstSeenAt: fixedNow})
	require.NoError(t, h.AfterLogin(ctx, "existing-user", "s1"))
	assert.Empty(t, store.rows)
	assert.Zero(t, store.recordCalls)
}

func TestHook_AfterLogin_EqualFirstSeenAtAllowed(t *testing.T) {
	store := newFakeStore()
	created := fixedNow
	h := attribution.NewHook(attribution.HookConfig{
		Store:         store,
		UserCreatedAt: func(context.Context, string) (time.Time, error) { return created, nil },
	})
	ctx := attribution.WithFirstTouch(context.Background(), touchAt(fixedNow))
	require.NoError(t, h.AfterLogin(ctx, "user-1", "s1"))
	assert.Len(t, store.rows, 1, "first_seen_at == created_at satisfies the <=")
}

func TestHook_AfterLogin_NoCookieSkipsAndErrorsSwallowed(t *testing.T) {
	store := newFakeStore()
	h := attribution.NewHook(attribution.HookConfig{
		Store:         store,
		UserCreatedAt: func(context.Context, string) (time.Time, error) { return fixedNow, nil },
	})
	require.NoError(t, h.AfterLogin(context.Background(), "user-1", "s1"))
	assert.Zero(t, store.getCalls)
	assert.Zero(t, store.recordCalls)

	ctx := attribution.WithFirstTouch(context.Background(), touchAt(fixedNow))
	store.getErr = errors.New("lookup failed")
	require.NoError(t, h.AfterLogin(ctx, "user-1", "s1"))
	assert.Zero(t, store.recordCalls)

	store.getErr = nil
	store.recordErr = errors.New("write failed")
	require.NoError(t, h.AfterLogin(ctx, "user-1", "s1"))
	assert.Empty(t, store.rows)

	// Missing/erroneous user lookup must also be non-blocking and skip write.
	store.recordErr = nil
	h = attribution.NewHook(attribution.HookConfig{
		Store:         store,
		UserCreatedAt: func(context.Context, string) (time.Time, error) { return time.Time{}, errors.New("user gone") },
	})
	require.NoError(t, h.AfterLogin(ctx, "user-1", "s1"))
	assert.Empty(t, store.rows)

	h = attribution.NewHook(attribution.HookConfig{Store: store})
	require.NoError(t, h.AfterLogin(ctx, "user-1", "s1"))
	assert.Empty(t, store.rows)
}

func TestHook_AdminCreateRequestIsSkippedByRequestContext(t *testing.T) {
	store := newFakeStore()
	h := attribution.NewHook(attribution.HookConfig{Store: store})
	cfg := captureConfig()
	val, err := attribution.EncodeCookie(touchAt(fixedNow), cfg)
	require.NoError(t, err)

	var hookErr error
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hookErr = h.AfterRegister(r.Context(), "new-user")
		w.WriteHeader(http.StatusOK)
	})
	mw := attribution.RequestContext(cfg)(handler)

	// /api/admin/users is not under /auth/: no touch enters ctx, so admin
	// create does not inherit the admin's browser attribution.
	req := httptest.NewRequest(http.MethodPost, "https://app.example.com/api/admin/users", nil)
	req.AddCookie(&http.Cookie{Name: attribution.DefaultCookieName, Value: val})
	mw.ServeHTTP(httptest.NewRecorder(), req)
	require.NoError(t, hookErr)
	assert.Empty(t, store.rows)

	// Self-service registration under /auth/ does carry the touch.
	req = httptest.NewRequest(http.MethodPost, "https://app.example.com/auth/register", nil)
	req.AddCookie(&http.Cookie{Name: attribution.DefaultCookieName, Value: val})
	mw.ServeHTTP(httptest.NewRecorder(), req)
	require.NoError(t, hookErr)
	assert.Len(t, store.rows, 1)
}

// A forged cookie must never satisfy the AfterLogin backfill proof: the
// request middleware verifies the signed payload before attaching a touch, so
// legacy unsigned JSON, cookies signed with another key, and tampered signed
// cookies are all ignored and no attribution row is written.
func TestHook_AfterLogin_ForgedCookieCannotBackfill(t *testing.T) {
	cfg := captureConfig()
	created := fixedNow.Add(time.Minute)
	newHook := func(store *fakeStore) *attribution.Hook {
		return attribution.NewHook(attribution.HookConfig{
			Store:         store,
			UserCreatedAt: func(context.Context, string) (time.Time, error) { return created, nil },
		})
	}
	serveLogin := func(store *fakeStore, cookieValue string) {
		h := newHook(store)
		var hookErr error
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hookErr = h.AfterLogin(r.Context(), "existing-user", "session-1")
			w.WriteHeader(http.StatusOK)
		})
		req := httptest.NewRequest(http.MethodPost, "https://app.example.com/auth/login", nil)
		req.AddCookie(&http.Cookie{Name: attribution.DefaultCookieName, Value: cookieValue})
		attribution.RequestContext(cfg)(handler).ServeHTTP(httptest.NewRecorder(), req)
		require.NoError(t, hookErr)
	}

	// 1. Unsigned legacy Base64 JSON cookie claiming a pre-registration touch.
	legacyJSON, err := json.Marshal(touchAt(fixedNow))
	require.NoError(t, err)
	store := newFakeStore()
	serveLogin(store, base64.RawURLEncoding.EncodeToString(legacyJSON))
	assert.Empty(t, store.rows, "unsigned legacy cookie must not backfill")
	assert.Zero(t, store.recordCalls)

	// 2. Cookie signed with a different key.
	wrongKeyCfg := cfg
	wrongKeyCfg.SignKey = attribution.DeriveKey("attacker-chosen-secret")
	wrongVal, err := attribution.EncodeCookie(touchAt(fixedNow), wrongKeyCfg)
	require.NoError(t, err)
	store = newFakeStore()
	serveLogin(store, wrongVal)
	assert.Empty(t, store.rows, "cookie signed with another key must not backfill")

	// 3. Validly signed cookie whose first_seen_at was tampered (old signature).
	validVal, err := attribution.EncodeCookie(touchAt(fixedNow), cfg)
	require.NoError(t, err)
	tampered := rewriteSignedPayload(t, validVal, func(p []byte) []byte {
		return []byte(strings.Replace(string(p), "2026-12-17T10:30:00Z", "2026-12-01T10:30:00Z", 1))
	})
	require.NotEqual(t, validVal, tampered)
	store = newFakeStore()
	serveLogin(store, tampered)
	assert.Empty(t, store.rows, "tampered signed cookie must not backfill")

	// 4. Sanity: the authentic signed cookie still backfills a missing row.
	store = newFakeStore()
	serveLogin(store, validVal)
	require.Len(t, store.rows, 1)
	assert.Equal(t, "chatgpt.com", store.rows["existing-user"].Source)
}
