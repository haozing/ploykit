package app

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/metrics"
	"github.com/haozing/ploykit/platform/webx"
)

func TestPathGateGzipAPIOnly(t *testing.T) {
	payload := `{"items":[` + strings.Repeat(`"repeated-row",`, 200) + `"end"]}`
	h := pathGate(webx.Gzip, "/api/")(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = io.WriteString(w, payload)
	}))

	get := func(path, acceptEncoding string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		if acceptEncoding != "" {
			r.Header.Set("Accept-Encoding", acceptEncoding)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}

	t.Run("gzip client on /api/ is compressed", func(t *testing.T) {
		w := get("/api/tasks", "gzip")
		require.Equal(t, "gzip", w.Header().Get("Content-Encoding"))
		assert.Contains(t, w.Header().Get("Vary"), "Accept-Encoding")
		assert.Empty(t, w.Header().Get("Content-Length"))
		zr, err := gzip.NewReader(w.Body)
		require.NoError(t, err)
		body, err := io.ReadAll(zr)
		require.NoError(t, err)
		assert.Equal(t, payload, string(body))
	})

	t.Run("outside /api/ nothing is compressed", func(t *testing.T) {
		for _, path := range []string{"/ws", "/mcp", "/auth/login", "/"} {
			w := get(path, "gzip")
			assert.Empty(t, w.Header().Get("Content-Encoding"), path)
			assert.Equal(t, payload, w.Body.String(), path)
		}
	})
}

func TestMiddlewareChainBehavior(t *testing.T) {
	var logBuf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logBuf, nil))
	authCfg := webx.DefaultAuthConfig()
	authCfg.Secure = false
	mux := http.NewServeMux()
	mux.HandleFunc("/config", webx.ConfigHandler(webx.ConfigDeps{}))
	mux.HandleFunc("/api/ping", func(w http.ResponseWriter, r *http.Request) {
		p := webx.PrincipalFromRequest(r)
		if p != nil {
			w.Header().Set("X-User", p.UserID)
		}
		_, _ = io.WriteString(w, `{"ok":true}`)
	})
	mux.HandleFunc("/auth/check", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "ok")
	})
	mux.HandleFunc("/slow", func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
		_, _ = io.WriteString(w, "late")
	})

	disabled := false
	mnt := metrics.NewMount(metrics.Config{Enabled: &disabled})
	limiter := webx.NewMemoryLimiter()
	sessions := &fakeSessions{tokens: map[string]*webx.Principal{"good": {UserID: "u1"}}}
	chain := newMiddlewareChain(chainConfig{
		log:              log,
		authCfg:          &authCfg,
		authSecret:       "test-secret",
		sessions:         sessions,
		pats:             unauthenticatedPATs{},
		frontendOrigin:   "http://localhost:5173",
		production:       false,
		timeoutBase:      5 * time.Second,
		timeoutOverrides: map[string]time.Duration{"/slow": 20 * time.Millisecond},
		bodyLimit:        1 << 20,
		limiter:          limiter,
		perIPRateLimit:   1,
		metrics:          mnt,
	}, mux)

	// Security headers + Request-ID are applied on every response.
	rec := httptest.NewRecorder()
	chain.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/ping", nil))
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))
	assert.Equal(t, "DENY", rec.Header().Get("X-Frame-Options"))
	assert.NotEmpty(t, rec.Header().Get(webx.HeaderRequestID))

	// CORS echoes the configured frontend origin.
	req := httptest.NewRequest(http.MethodGet, "/api/ping", nil)
	req.Header.Set("Origin", "http://localhost:5173")
	rec = httptest.NewRecorder()
	chain.ServeHTTP(rec, req)
	assert.Equal(t, "http://localhost:5173", rec.Header().Get("Access-Control-Allow-Origin"))

	// Authenticate populates the principal from the session cookie.
	req = httptest.NewRequest(http.MethodGet, "/api/ping", nil)
	req.AddCookie(&http.Cookie{Name: authCfg.CookieName, Value: "good"})
	rec = httptest.NewRecorder()
	chain.ServeHTTP(rec, req)
	assert.Equal(t, "u1", rec.Header().Get("X-User"))

	// CSRF: /config mints a masked token; POST without it is 403, with it 200.
	rec = httptest.NewRecorder()
	chain.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/config", nil))
	require.Equal(t, http.StatusOK, rec.Code)
	cookies := rec.Result().Cookies()
	var body struct {
		CSRFToken string `json:"csrf_token"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.NotEmpty(t, body.CSRFToken)

	req = httptest.NewRequest(http.MethodPost, "/api/ping", strings.NewReader("{}"))
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec = httptest.NewRecorder()
	chain.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusForbidden, rec.Code, "write without CSRF token must be rejected")

	req = httptest.NewRequest(http.MethodPost, "/api/ping", strings.NewReader("{}"))
	for _, c := range cookies {
		req.AddCookie(c)
	}
	req.Header.Set("X-CSRF-Token", body.CSRFToken)
	req.Header.Set("Origin", "http://localhost:5173")
	rec = httptest.NewRecorder()
	chain.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)

	// Timeout layer: a per-path override fires a 504 on the slow route.
	rec = httptest.NewRecorder()
	chain.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/slow", nil))
	assert.Equal(t, http.StatusGatewayTimeout, rec.Code)

	// Per-IP auth rate limit (1/min): the second /auth/ request is throttled.
	rec = httptest.NewRecorder()
	chain.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/auth/check", nil))
	assert.Equal(t, http.StatusOK, rec.Code)
	rec = httptest.NewRecorder()
	chain.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/auth/check", nil))
	assert.Equal(t, http.StatusTooManyRequests, rec.Code)
}

func testChainConfig(limiter webx.Limiter, log *slog.Logger) chainConfig {
	authCfg := webx.DefaultAuthConfig()
	authCfg.Secure = false
	if log == nil {
		log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return chainConfig{
		log:            log,
		authCfg:        &authCfg,
		authSecret:     "test-secret",
		sessions:       unauthenticatedSessions{},
		pats:           unauthenticatedPATs{},
		frontendOrigin: "http://localhost:5173",
		timeoutBase:    5 * time.Second,
		bodyLimit:      1 << 20,
		limiter:        limiter,
	}
}

func requestFrom(remote, xff string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/auth/check", nil)
	r.RemoteAddr = remote
	if xff != "" {
		r.Header.Set("X-Forwarded-For", xff)
	}
	return r
}

func okMux() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("/auth/check", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "ok")
	})
	return mux
}

func TestMiddlewareRateLimitUsesTrustedProxyClientIP(t *testing.T) {
	t.Run("trusted proxy keys the limit by X-Forwarded-For client", func(t *testing.T) {
		cfg := testChainConfig(webx.NewMemoryLimiter(), nil)
		cfg.perIPRateLimit = 1
		cfg.trustedProxies = webx.ParseTrustedProxies("10.0.0.0/8")
		chain := newMiddlewareChain(cfg, okMux())

		rec := httptest.NewRecorder()
		chain.ServeHTTP(rec, requestFrom("10.0.0.5:1111", "203.0.113.7"))
		assert.Equal(t, http.StatusOK, rec.Code)

		// Same XFF client through a different trusted proxy address shares the
		// client's bucket and is throttled.
		rec = httptest.NewRecorder()
		chain.ServeHTTP(rec, requestFrom("10.0.0.6:2222", "203.0.113.7"))
		assert.Equal(t, http.StatusTooManyRequests, rec.Code)

		// A different XFF client through the same proxy gets its own bucket.
		rec = httptest.NewRecorder()
		chain.ServeHTTP(rec, requestFrom("10.0.0.5:1111", "203.0.113.8"))
		assert.Equal(t, http.StatusOK, rec.Code)
	})

	t.Run("untrusted proxy ignores X-Forwarded-For", func(t *testing.T) {
		cfg := testChainConfig(webx.NewMemoryLimiter(), nil)
		cfg.perIPRateLimit = 1
		cfg.trustedProxies = nil
		chain := newMiddlewareChain(cfg, okMux())

		rec := httptest.NewRecorder()
		chain.ServeHTTP(rec, requestFrom("10.0.0.5:1111", "203.0.113.7"))
		assert.Equal(t, http.StatusOK, rec.Code)

		// Different forged XFF from the same socket address must still share
		// the RemoteAddr bucket and hit the limit.
		rec = httptest.NewRecorder()
		chain.ServeHTTP(rec, requestFrom("10.0.0.5:2222", "203.0.113.8"))
		assert.Equal(t, http.StatusTooManyRequests, rec.Code)

		// A different socket address gets its own bucket.
		rec = httptest.NewRecorder()
		chain.ServeHTTP(rec, requestFrom("10.0.0.6:1111", "203.0.113.7"))
		assert.Equal(t, http.StatusOK, rec.Code)
	})
}

func TestMiddlewareAllowlistUsesTrustedProxyClientIP(t *testing.T) {
	t.Run("allowlisted XFF behind trusted proxy bypasses the rate limit", func(t *testing.T) {
		cfg := testChainConfig(webx.NewMemoryLimiter(), nil)
		cfg.perIPRateLimit = 1
		cfg.allowIPs = map[string]bool{"203.0.113.7": true}
		cfg.trustedProxies = webx.ParseTrustedProxies("10.0.0.0/8")
		chain := newMiddlewareChain(cfg, okMux())

		for i := 0; i < 2; i++ {
			rec := httptest.NewRecorder()
			chain.ServeHTTP(rec, requestFrom("10.0.0.5:1111", "203.0.113.7"))
			assert.Equal(t, http.StatusOK, rec.Code, "request %d must bypass the limit", i+1)
		}
	})

	t.Run("without trusted proxy the allowlisted XFF does not match", func(t *testing.T) {
		cfg := testChainConfig(webx.NewMemoryLimiter(), nil)
		cfg.perIPRateLimit = 1
		cfg.allowIPs = map[string]bool{"203.0.113.7": true}
		cfg.trustedProxies = nil
		chain := newMiddlewareChain(cfg, okMux())

		rec := httptest.NewRecorder()
		chain.ServeHTTP(rec, requestFrom("10.0.0.5:1111", "203.0.113.7"))
		assert.Equal(t, http.StatusOK, rec.Code)

		rec = httptest.NewRecorder()
		chain.ServeHTTP(rec, requestFrom("10.0.0.5:1111", "203.0.113.7"))
		assert.Equal(t, http.StatusTooManyRequests, rec.Code)
	})
}

func TestMiddlewareClientMetadataAndAccessLogUseTrustedProxy(t *testing.T) {
	t.Run("trusted proxy resolves XFF client for ctx and access log", func(t *testing.T) {
		var logBuf bytes.Buffer
		log := slog.New(slog.NewTextHandler(&logBuf, nil))
		cfg := testChainConfig(webx.FailOpenLimiter{}, log)
		cfg.trustedProxies = webx.ParseTrustedProxies("10.0.0.0/8")
		mux := http.NewServeMux()
		mux.HandleFunc("/probe", func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, webx.ClientIPFrom(r.Context()))
		})
		chain := newMiddlewareChain(cfg, mux)

		req := httptest.NewRequest(http.MethodGet, "/probe", nil)
		req.RemoteAddr = "10.0.0.5:1234"
		req.Header.Set("X-Forwarded-For", "203.0.113.7")
		rec := httptest.NewRecorder()
		chain.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusOK, rec.Code)
		assert.Equal(t, "203.0.113.7", rec.Body.String(), "ClientMetadata must record the XFF client IP")
		assert.Contains(t, logBuf.String(), "ip=203.0.113.7", "access log must record the XFF client IP")
		assert.NotContains(t, logBuf.String(), "ip=10.0.0.5")
	})

	t.Run("without trusted proxy both use RemoteAddr", func(t *testing.T) {
		var logBuf bytes.Buffer
		log := slog.New(slog.NewTextHandler(&logBuf, nil))
		cfg := testChainConfig(webx.FailOpenLimiter{}, log)
		mux := http.NewServeMux()
		mux.HandleFunc("/probe", func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, webx.ClientIPFrom(r.Context()))
		})
		chain := newMiddlewareChain(cfg, mux)

		req := httptest.NewRequest(http.MethodGet, "/probe", nil)
		req.RemoteAddr = "10.0.0.5:1234"
		req.Header.Set("X-Forwarded-For", "203.0.113.7")
		rec := httptest.NewRecorder()
		chain.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusOK, rec.Code)
		assert.Equal(t, "10.0.0.5", rec.Body.String())
		assert.Contains(t, logBuf.String(), "ip=10.0.0.5")
		assert.NotContains(t, logBuf.String(), "ip=203.0.113.7")
	})
}

func TestMCPRegistrarDisabledDropsCallbacks(t *testing.T) {
	r := newMCPRegistrar(false)
	assert.False(t, r.Enabled())
	called := false
	r.OnMCP(func(*mcp.Server) { called = true })
	assert.False(t, called)
}

type fakeSessions struct {
	tokens map[string]*webx.Principal
}

func TestBodyLimitPrefixLimitsSingleReader(t *testing.T) {
	var o options
	WithBodyLimit(1 << 20)(&o)
	WithBodyLimitPrefixLimits(map[string]int64{
		"/api/upload/": 4 << 20,
	})(&o)

	cfg := testChainConfig(webx.FailOpenLimiter{}, nil)
	cfg.bodyLimit = o.bodyLimit
	cfg.bodyLimitExemptPrefixes = o.bodyLimitExempt

	mux := http.NewServeMux()
	readBody := func(w http.ResponseWriter, r *http.Request) {
		if _, err := io.ReadAll(r.Body); err != nil {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			return
		}
		w.WriteHeader(http.StatusOK)
	}
	mux.HandleFunc("/api/upload/cover", readBody)
	mux.HandleFunc("/api/other", readBody)
	chain := newMiddlewareChain(cfg, mux)

	do := func(path string, size int) int {
		r := httptest.NewRequest(http.MethodGet, path, bytes.NewReader(make([]byte, size)))
		rec := httptest.NewRecorder()
		chain.ServeHTTP(rec, r)
		return rec.Code
	}
	assert.Equal(t, http.StatusOK, do("/api/upload/cover", 3<<20), "per-prefix override raises the cap without nesting readers")
	assert.Equal(t, http.StatusRequestEntityTooLarge, do("/api/upload/cover", 5<<20))
	assert.Equal(t, http.StatusRequestEntityTooLarge, do("/api/other", 3<<20), "default cap still applies elsewhere")
}

func TestTimeoutWildcardOverrides(t *testing.T) {
	cfg := testChainConfig(webx.FailOpenLimiter{}, nil)
	cfg.timeoutBase = 300 * time.Millisecond
	cfg.timeoutOverrides = map[string]time.Duration{
		"/api/video/projects/*/compose": 150 * time.Millisecond,
		"/api/video/projects/":          20 * time.Millisecond,
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/video/projects/p1/compose", func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(60 * time.Millisecond)
		_, _ = io.WriteString(w, "composed")
	})
	mux.HandleFunc("/api/video/projects/p1/ir", func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
		_, _ = io.WriteString(w, "late")
	})
	chain := newMiddlewareChain(cfg, mux)

	rec := httptest.NewRecorder()
	chain.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/video/projects/p1/compose", nil))
	assert.Equal(t, http.StatusOK, rec.Code, "compose route must get its own budget")

	rec = httptest.NewRecorder()
	chain.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/video/projects/p1/ir", nil))
	assert.Equal(t, http.StatusGatewayTimeout, rec.Code, "sibling project route must not inherit the compose budget")
}

func (f *fakeSessions) CreateSession(context.Context, webx.SessionCreate) (string, time.Time, error) {
	return "sess", time.Now().Add(time.Hour), nil
}

func (f *fakeSessions) VerifySession(_ context.Context, token string, _ time.Time) (*webx.Principal, error) {
	return f.tokens[token], nil
}

func (f *fakeSessions) RenewSession(context.Context, string, time.Time) (time.Time, bool, error) {
	return time.Time{}, false, nil
}

func (f *fakeSessions) RevokeSession(context.Context, string) error { return nil }
