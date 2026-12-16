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
