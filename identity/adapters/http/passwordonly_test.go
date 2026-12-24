package http_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	httplib "github.com/haozing/ploykit/identity/adapters/http"
	"github.com/haozing/ploykit/platform/webx"
)

var passwordOnlyMounted = []string{
	"POST /auth/login",
	"POST /auth/logout",
	"GET /auth/me",
	"PATCH /auth/me",
	"POST /auth/change-password",
	"POST /auth/confirm-password",
	"GET /auth/sessions",
	"GET /api/tokens",
	"POST /api/tokens",
}

var passwordOnlyDropped = []string{
	"POST /auth/register",
	"POST /auth/send-code",
	"POST /auth/verify-code",
	"POST /auth/forgot-password",
	"POST /auth/reset-password",
	"POST /auth/send-verification",
	"POST /auth/verify-email",
	"GET /auth/oauth/{provider}/start",
	"GET /auth/oauth/{provider}/callback",
	"GET /auth/fed/start",
	"GET /auth/fed/callback",
}

func mountedPatterns(d httplib.Deps) map[string]bool {
	mux := webx.NewMux()
	httplib.Mount(mux, d)
	out := make(map[string]bool, len(mux.Routes()))
	for _, r := range mux.Routes() {
		out[r.Pattern] = true
	}
	return out
}

// PasswordOnly drops the self-service email + third-party routes entirely so
// an admin-provisioned product no longer needs a hand-written blocking
// middleware; the password door and session/PAT surface stay mounted.
func TestMount_PasswordOnlyDropsSelfServiceRoutes(t *testing.T) {
	patterns := mountedPatterns(httplib.Deps{AuthCfg: webx.DefaultAuthConfig(), PasswordOnly: true})

	for _, want := range passwordOnlyMounted {
		assert.True(t, patterns[want], "PasswordOnly must keep %s", want)
	}
	for _, gone := range passwordOnlyDropped {
		assert.False(t, patterns[gone], "PasswordOnly must drop %s", gone)
	}
}

// Zero value keeps the historical route set (compatibility floor).
func TestMount_DefaultKeepsSelfServiceRoutes(t *testing.T) {
	patterns := mountedPatterns(httplib.Deps{AuthCfg: webx.DefaultAuthConfig()})

	for _, want := range append(passwordOnlyMounted, passwordOnlyDropped...) {
		assert.True(t, patterns[want], "default wiring must keep %s", want)
	}
}

// Unmounted email routes answer 404 (not a handler error) so a stale client
// learns the capability is absent instead of poking a half-configured flow.
func TestMount_PasswordOnlyRoutes404(t *testing.T) {
	mux := http.NewServeMux()
	httplib.Mount(mux, httplib.Deps{AuthCfg: webx.DefaultAuthConfig(), PasswordOnly: true})

	for _, path := range []string{
		"/auth/register", "/auth/send-code", "/auth/verify-code",
		"/auth/forgot-password", "/auth/reset-password",
		"/auth/send-verification", "/auth/verify-email",
		"/auth/oauth/google/start", "/auth/fed/start",
	} {
		r := httptest.NewRequest(http.MethodPost, path, strings.NewReader("{}"))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		assert.Equal(t, http.StatusNotFound, w.Code, path)
	}

	// The password door still reaches its handler (bad JSON → 400 before any
	// service dereference), proving the mounted surface is alive.
	r := httptest.NewRequest(http.MethodPost, "/auth/login", strings.NewReader("{"))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, r)
	require.Equal(t, http.StatusBadRequest, w.Code)
}
