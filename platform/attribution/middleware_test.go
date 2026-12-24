package attribution_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/attribution"
)

func captureConfig() attribution.Config {
	return attribution.Config{
		TTL:     24 * time.Hour,
		Now:     func() time.Time { return fixedNow },
		SignKey: testSignKey(),
	}
}

func TestCapture_SetsCookieAndPrivateCacheControl(t *testing.T) {
	cfg := captureConfig()
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "max-age=60, stale-while-revalidate=300")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("<html>pricing</html>"))
	})
	h := attribution.Capture(cfg)(handler)

	req := httptest.NewRequest(http.MethodGet, "https://example.com/pricing?utm_source=chatgpt.com&utm_medium=referral&token=secret", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	cookies := rec.Result().Cookies()
	require.Len(t, cookies, 1, "first landing must set the first-touch cookie")
	ck := cookies[0]
	assert.True(t, ck.HttpOnly)
	assert.Equal(t, http.SameSiteLaxMode, ck.SameSite)
	assert.True(t, ck.Secure, "HTTPS request implies Secure")
	assert.Equal(t, "/", ck.Path)
	assert.Equal(t, int(24*time.Hour/time.Second), ck.MaxAge)
	assert.True(t, strings.HasPrefix(ck.Value, "v1."), "capture writes a signed cookie")

	touch, err := attribution.DecodeCookie(ck.Value, cfg)
	require.NoError(t, err)
	assert.Equal(t, "chatgpt.com", touch.Source)
	assert.Equal(t, "referral", touch.Medium)
	assert.Equal(t, "/pricing", touch.LandingPath)
	assert.True(t, touch.FirstSeenAt.Equal(fixedNow))
	assert.NotContains(t, rec.Body.String(), "secret")

	cc := rec.Header().Get("Cache-Control")
	assert.Equal(t, attribution.DefaultPrivateCacheControl, cc,
		"a document response carrying Set-Cookie must not be shared-cacheable")
	assert.NotContains(t, cc, "public")
	assert.NotContains(t, cc, "max-age=60")
	assert.Contains(t, rec.Header().Get("Vary"), "Cookie")
}

func TestCapture_HTTPSecureFollowsConfigAndRequest(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<html></html>"))
	})

	// Plain HTTP + SecureCookie=false -> not Secure.
	rec := httptest.NewRecorder()
	attribution.Capture(captureConfig())(handler).ServeHTTP(rec,
		httptest.NewRequest(http.MethodGet, "http://example.com/?utm_source=chatgpt.com", nil))
	require.Len(t, rec.Result().Cookies(), 1)
	assert.False(t, rec.Result().Cookies()[0].Secure)

	// Plain HTTP (TLS terminated at proxy) + SecureCookie=true -> Secure.
	cfg := captureConfig()
	cfg.Secure = true
	rec = httptest.NewRecorder()
	attribution.Capture(cfg)(handler).ServeHTTP(rec,
		httptest.NewRequest(http.MethodGet, "http://example.com/?utm_source=chatgpt.com", nil))
	require.Len(t, rec.Result().Cookies(), 1)
	assert.True(t, rec.Result().Cookies()[0].Secure)
}

func TestCapture_ExistingCookieNeverOverwritten(t *testing.T) {
	var seen attribution.FirstTouch
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen, _ = attribution.FirstTouchFrom(r.Context())
		w.Header().Set("Content-Type", "text/html")
		w.Header().Set("Cache-Control", "max-age=60, stale-while-revalidate=300")
		_, _ = w.Write([]byte("<html></html>"))
	})
	cfg := captureConfig()
	h := attribution.Capture(cfg)(handler)

	original := attribution.FirstTouch{Source: "google.com", Medium: "cpc", LandingPath: "/old", FirstSeenAt: fixedNow.Add(-time.Hour)}
	val, err := attribution.EncodeCookie(original, cfg)
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodGet, "https://example.com/?utm_source=chatgpt.com&utm_medium=referral", nil)
	req.AddCookie(&http.Cookie{Name: attribution.DefaultCookieName, Value: val})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	assert.Empty(t, rec.Result().Cookies(), "existing first-touch cookie must not be overwritten")
	assert.Equal(t, "google.com", seen.Source, "handler sees the existing first touch in context")
	assert.Equal(t, "max-age=60, stale-while-revalidate=300", rec.Header().Get("Cache-Control"),
		"no Set-Cookie means the handler's cache policy is preserved")
}

func TestCapture_SkipsNonDocumentAndErrors(t *testing.T) {
	cases := []struct {
		name   string
		method string
		status int
		ct     string
		want   bool
	}{
		{"json", http.MethodGet, http.StatusOK, "application/json", false},
		{"html 404", http.MethodGet, http.StatusNotFound, "text/html", false},
		{"html 200", http.MethodGet, http.StatusOK, "text/html; charset=utf-8", true},
		{"redirect", http.MethodGet, http.StatusFound, "", true},
		{"304", http.MethodGet, http.StatusNotModified, "text/html", false},
		{"POST document", http.MethodPost, http.StatusOK, "text/html", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.ct != "" {
					w.Header().Set("Content-Type", tc.ct)
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte("<html></html>"))
			})
			req := httptest.NewRequest(tc.method, "https://example.com/?utm_source=chatgpt.com", nil)
			rec := httptest.NewRecorder()
			attribution.Capture(captureConfig())(handler).ServeHTTP(rec, req)
			got := len(rec.Result().Cookies()) == 1
			assert.Equal(t, tc.want, got)
			if !tc.want {
				assert.Empty(t, rec.Header().Get("Cache-Control"))
			}
		})
	}
}

func TestCapture_NoAttributionNoCookie(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<html></html>"))
	})
	rec := httptest.NewRecorder()
	attribution.Capture(captureConfig())(handler).ServeHTTP(rec,
		httptest.NewRequest(http.MethodGet, "https://example.com/about", nil))
	assert.Empty(t, rec.Result().Cookies())
	assert.Empty(t, rec.Header().Get("Cache-Control"))
}

func TestCapture_CachedResponseDoesNotLeakCookies(t *testing.T) {
	// Minimal shared-cache simulation: stores headers/body only when a
	// response is shared-cacheable (no private/no-store).
	type entry struct {
		headers http.Header
		body    string
	}
	cache := map[string]entry{}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if e, ok := cache[r.URL.Path]; ok {
			for k, vs := range e.headers {
				w.Header()[k] = append([]string(nil), vs...)
			}
			_, _ = w.Write([]byte(e.body))
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "max-age=60, stale-while-revalidate=300")
		body := "<html>landing</html>"
		_, _ = w.Write([]byte(body))
		// A real shared cache honors private/no-store and Set-Cookie rules.
		cc := w.Header().Get("Cache-Control")
		if !strings.Contains(cc, "private") && !strings.Contains(cc, "no-store") && len(w.Header().Values("Set-Cookie")) == 0 {
			cache[r.URL.Path] = entry{headers: w.Header().Clone(), body: body}
		}
	})
	// Simulate a CDN in front of the middleware: it only sees the final
	// response headers produced by Capture.
	cdn := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if e, ok := cache[r.URL.Path]; ok {
			for k, vs := range e.headers {
				w.Header()[k] = append([]string(nil), vs...)
			}
			_, _ = w.Write([]byte(e.body))
			return
		}
		handler.ServeHTTP(w, r)
	})
	cfg := captureConfig()
	h := attribution.Capture(cfg)(cdn)

	recA := httptest.NewRecorder()
	h.ServeHTTP(recA, httptest.NewRequest(http.MethodGet, "https://example.com/?utm_source=chatgpt.com", nil))
	cookiesA := recA.Result().Cookies()
	require.Len(t, cookiesA, 1)
	touchA, err := attribution.DecodeCookie(cookiesA[0].Value, cfg)
	require.NoError(t, err)
	assert.Equal(t, "chatgpt.com", touchA.Source)
	assert.Equal(t, attribution.DefaultPrivateCacheControl, recA.Header().Get("Cache-Control"))
	assert.NotContains(t, recA.Header().Get("Cache-Control"), "public")

	// Second visitor (no cookie, different UTM): the first response must not
	// have been cached, and the second gets their own cookie, not user A's.
	recB := httptest.NewRecorder()
	h.ServeHTTP(recB, httptest.NewRequest(http.MethodGet, "https://example.com/?utm_source=google.com", nil))
	cookiesB := recB.Result().Cookies()
	require.Len(t, cookiesB, 1)
	touchB, err := attribution.DecodeCookie(cookiesB[0].Value, cfg)
	require.NoError(t, err)
	assert.Equal(t, "google.com", touchB.Source)
	assert.NotEqual(t, cookiesA[0].Value, cookiesB[0].Value)
	assert.Len(t, recB.Result().Cookies(), 1, "user B receives only its own cookie")
}

func TestCapture_ExpiredCookieReplacedByNewTouch(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<html></html>"))
	})
	cfg := attribution.Config{TTL: time.Hour, Now: func() time.Time { return fixedNow }, SignKey: testSignKey()}
	expired, err := attribution.EncodeCookie(attribution.FirstTouch{Source: "old.com", FirstSeenAt: fixedNow.Add(-2 * time.Hour)}, cfg)
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodGet, "https://example.com/?utm_source=chatgpt.com", nil)
	req.AddCookie(&http.Cookie{Name: attribution.DefaultCookieName, Value: expired})
	rec := httptest.NewRecorder()
	attribution.Capture(cfg)(handler).ServeHTTP(rec, req)

	cookies := rec.Result().Cookies()
	require.Len(t, cookies, 1)
	touch, err := attribution.DecodeCookie(cookies[0].Value, cfg)
	require.NoError(t, err)
	assert.Equal(t, "chatgpt.com", touch.Source)
}

func TestRequestContext_PrefixesAndAdminSkip(t *testing.T) {
	cfg := captureConfig()
	mw := attribution.RequestContext(cfg)
	var got attribution.FirstTouch
	var ok bool
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, ok = attribution.FirstTouchFrom(r.Context())
		w.WriteHeader(http.StatusOK)
	})
	h := mw(handler)
	val, err := attribution.EncodeCookie(attribution.FirstTouch{Source: "chatgpt.com", FirstSeenAt: fixedNow}, cfg)
	require.NoError(t, err)

	for _, tc := range []struct {
		path   string
		wantOK bool
	}{
		{"/auth/register", true},
		{"/auth/login", true},
		{"/auth/verify-code", true},
		{"/auth/oauth/github/callback", true},
		{"/api/admin/users", false}, // admin create must not inherit admin cookie
		{"/", false},
	} {
		got, ok = attribution.FirstTouch{}, false
		req := httptest.NewRequest(http.MethodPost, "https://example.com"+tc.path, nil)
		req.AddCookie(&http.Cookie{Name: attribution.DefaultCookieName, Value: val})
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		assert.Equal(t, tc.wantOK, ok, "path %s", tc.path)
		if tc.wantOK {
			assert.Equal(t, "chatgpt.com", got.Source)
		}
	}
}

func TestOAuthFlow_CookiePreservedAcrossRedirectCallback(t *testing.T) {
	cfg := captureConfig()
	// 1. First landing on a marketing page sets the cookie.
	landing := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte("<html>landing</html>"))
	})
	rec := httptest.NewRecorder()
	attribution.Capture(cfg)(landing).ServeHTTP(rec,
		httptest.NewRequest(http.MethodGet, "https://app.example.com/?utm_source=chatgpt.com&utm_medium=ai", nil))
	cookies := rec.Result().Cookies()
	require.Len(t, cookies, 1)
	first := cookies[0]
	require.Equal(t, http.SameSiteLaxMode, first.SameSite,
		"SameSite=Lax is required for the cookie to ride top-level OAuth redirects back")
	require.Equal(t, "/", first.Path)
	require.True(t, strings.HasPrefix(first.Value, "v1."), "capture emitted a signed cookie")

	// 2. OAuth start (server-side redirect to provider) carries the cookie;
	// the browser would receive the provider redirect and later come back on
	// a top-level GET navigation with the cookie attached.
	start := httptest.NewRecorder()
	oauthStart := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://provider.example.com/authorize", http.StatusFound)
	})
	startReq := httptest.NewRequest(http.MethodGet, "https://app.example.com/auth/oauth/github", nil)
	startReq.AddCookie(first)
	attribution.RequestContext(cfg)(oauthStart).ServeHTTP(start, startReq)
	assert.Equal(t, http.StatusFound, start.Code)
	assert.Empty(t, start.Result().Cookies(), "OAuth start must not clear the first-touch cookie")

	// 3. OAuth callback (top-level GET) carries the cookie into the request
	// context where AfterRegister/AfterLogin hooks can read it.
	var callbackTouch attribution.FirstTouch
	var callbackOK bool
	callback := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callbackTouch, callbackOK = attribution.FirstTouchFrom(r.Context())
		w.WriteHeader(http.StatusOK)
	})
	cbReq := httptest.NewRequest(http.MethodGet, "https://app.example.com/auth/oauth/github/callback?code=c&state=s", nil)
	cbReq.AddCookie(first)
	attribution.RequestContext(cfg)(callback).ServeHTTP(httptest.NewRecorder(), cbReq)
	require.True(t, callbackOK, "first-touch cookie must be visible on the OAuth callback")
	assert.Equal(t, "chatgpt.com", callbackTouch.Source)
	assert.Equal(t, "ai", callbackTouch.Medium)
}

func TestMiddleware_EmptySignKeyFailsClosed(t *testing.T) {
	noKey := attribution.Config{TTL: time.Hour, Now: func() time.Time { return fixedNow }}
	landed := false
	doc := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		landed = true
		if _, ok := attribution.FirstTouchFrom(r.Context()); ok {
			t.Error("capture without a signing key must not attach a touch")
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<html></html>"))
	})
	rec := httptest.NewRecorder()
	attribution.Capture(noKey)(doc).ServeHTTP(rec,
		httptest.NewRequest(http.MethodGet, "https://example.com/?utm_source=chatgpt.com", nil))
	assert.True(t, landed)
	assert.Empty(t, rec.Result().Cookies(), "capture without a signing key must emit no cookie")
	assert.Empty(t, rec.Header().Get("Cache-Control"))

	// Even a validly signed cookie from another config is rejected when the
	// request middleware has no key.
	signedVal, err := attribution.EncodeCookie(touchAt(fixedNow), captureConfig())
	require.NoError(t, err)
	got := false
	auth := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, got = attribution.FirstTouchFrom(r.Context())
		w.WriteHeader(http.StatusOK)
	})
	req := httptest.NewRequest(http.MethodPost, "https://example.com/auth/login", nil)
	req.AddCookie(&http.Cookie{Name: attribution.DefaultCookieName, Value: signedVal})
	attribution.RequestContext(noKey)(auth).ServeHTTP(httptest.NewRecorder(), req)
	assert.False(t, got, "request context without a signing key must accept no cookie")
}

func TestRequestContext_RejectsWrongKeyAndUntrustedCookies(t *testing.T) {
	validCfg := captureConfig()
	otherCfg := captureConfig()
	otherCfg.SignKey = attribution.DeriveKey("another-secret")
	val, err := attribution.EncodeCookie(touchAt(fixedNow), validCfg)
	require.NoError(t, err)

	legacyJSON, err := json.Marshal(touchAt(fixedNow))
	require.NoError(t, err)
	legacy := base64.RawURLEncoding.EncodeToString(legacyJSON)

	for name, tc := range map[string]struct {
		cfg   attribution.Config
		value string
	}{
		"wrong key":       {otherCfg, val},
		"legacy unsigned": {validCfg, legacy},
		"tampered": {validCfg, rewriteSignedPayload(t, val, func(p []byte) []byte {
			return bytes.Replace(p, []byte(`"source":"chatgpt.com"`), []byte(`"source":"evil.com"`), 1)
		})},
	} {
		t.Run(name, func(t *testing.T) {
			got := false
			handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, got = attribution.FirstTouchFrom(r.Context())
			})
			req := httptest.NewRequest(http.MethodPost, "https://example.com/auth/login", nil)
			req.AddCookie(&http.Cookie{Name: attribution.DefaultCookieName, Value: tc.value})
			attribution.RequestContext(tc.cfg)(handler).ServeHTTP(httptest.NewRecorder(), req)
			assert.False(t, got)
		})
	}
}
