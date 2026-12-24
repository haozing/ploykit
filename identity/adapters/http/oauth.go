package http

import (
	"log/slog"
	"net/http"
	"strings"

	"github.com/haozing/ploykit/platform/webx"
)

func (d Deps) handleOAuthStart(w http.ResponseWriter, r *http.Request) {
	if d.OAuth == nil {
		webx.ErrUnavailable(w, "oauth not configured")
		return
	}
	if err := d.OAuth.Start(w, r, r.PathValue("provider")); err != nil {
		webx.WriteErr(w, err)
	}
}

func (d Deps) handleOAuthCallback(w http.ResponseWriter, r *http.Request) {
	if d.OAuth == nil {
		webx.ErrUnavailable(w, "oauth not configured")
		return
	}
	provider := r.PathValue("provider")
	appURL := strings.TrimRight(d.OAuthAppURL, "/")
	fail := func() {
		http.Redirect(w, r, appURL+"/login?error=oauth", http.StatusFound)
	}
	// A user denial or provider error arrives as ?error=... without a code.
	// Answer it before calling Exchange (no pointless token request / timeout
	// wait), and log the reason (never code/state) for diagnosis (C-052).
	if perr := r.URL.Query().Get("error"); perr != "" {
		slog.Warn("identity: oauth provider returned error", "provider", provider, "error", truncateLog(perr, 128))
		d.OAuth.ClearStateCookie(w)
		fail()
		return
	}

	res, err := d.OAuth.Callback(r.Context(), r, provider,
		r.URL.Query().Get("code"), r.URL.Query().Get("state"), d.thirdPartySignupGate())
	d.OAuth.ClearStateCookie(w)
	if err != nil {
		slog.Warn("identity: oauth callback failed", "provider", provider, "err", err)
		d.fireThirdPartyFailed(r, res.Email)
		fail()
		return
	}
	if !d.completeThirdPartySession(w, r, res) {
		fail()
		return
	}
	http.Redirect(w, r, appURL+"/app", http.StatusFound)
}

// truncateLog bounds attacker-controlled log fields (e.g. provider error
// codes) so a hostile query string cannot bloat log records.
func truncateLog(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max] + "..."
}
