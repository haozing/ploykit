package metrics

import (
	"crypto/subtle"
	"net/http"
	"strings"

	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// Handler returns the Prometheus scrape handler for this registry (open, no
// token gate — use HandlerWithToken or the Mount for a gated endpoint).
func (r *Registry) Handler() http.Handler {
	return promhttp.HandlerFor(r.promReg, promhttp.HandlerOpts{})
}

// HandlerWithToken gates the scrape handler on a constant-time token check.
// An empty token returns the handler un-gated. The token is accepted from
// Authorization: Bearer <token> (scheme compared case-insensitively) or the
// ?token= query parameter (kept for header-less scrapers; see Config.Token
// for the logging exposure warning). Failures answer 404.
func (r *Registry) HandlerWithToken(token string) http.Handler {
	h := r.Handler()
	if token == "" {
		return h
	}
	want := []byte(token)
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if !tokenMatches(req, want) {
			http.NotFound(w, req)
			return
		}
		h.ServeHTTP(w, req)
	})
}

func tokenMatches(req *http.Request, want []byte) bool {
	if subtle.ConstantTimeCompare([]byte(bearerToken(req.Header.Get("Authorization"))), want) == 1 {
		return true
	}
	return subtle.ConstantTimeCompare([]byte(req.URL.Query().Get("token")), want) == 1
}

func bearerToken(auth string) string {
	scheme, token, ok := strings.Cut(auth, " ")
	if !ok || token == "" {
		return ""
	}
	if !strings.EqualFold(scheme, "Bearer") {
		return ""
	}
	return token
}
