package http

import (
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/haozing/ploykit/identity/app"
	"github.com/haozing/ploykit/platform/webx"
)

type Deps struct {
	AuthCfg     webx.AuthConfig
	Sessions    webx.SessionStore
	PATs        webx.PATLookup
	SessionsSvc *app.SessionService
	Tokens      *app.TokenService

	Account *app.AccountService

	OAuth *app.OAuthService

	Fed *app.FedService

	// FedAdminGuard wraps the tenant SSO admin routes (PUT/GET/DELETE
	// /api/workspaces/{workspaceId}/sso) in the product's workspace:update
	// gate. The guard MUST authenticate the caller and resolve authorization
	// against the workspace named by the path's {workspaceId}, setting
	// Principal.WorkspaceID to that workspace — MountFedAdmin rejects any
	// request whose Principal.WorkspaceID differs from the path value, so a
	// header-keyed guard (X-Workspace-Id: A on a path naming B) fails closed.
	// Nil = MountFedAdmin panics (fail-fast wiring; nil would expose tenant
	// SSO secrets).
	FedAdminGuard func(http.Handler) http.Handler

	// MFA, when non-nil, mounts the TOTP flows (ADR 0013 batch 2):
	// /auth/mfa/* + POST /auth/verify-mfa. Nil = the capability is absent,
	// not degraded — MFA cannot half-exist.
	MFA *app.MFAService

	// MFAChangeGuard wraps the MFA settings-mutating routes (disable /
	// regenerate-backup-codes) in the product's step-up policy — e.g.
	// webx.RequireRecentAuth(15 * time.Minute), mirroring GitHub's
	// sudo-guarded 2FA settings. The window is product policy (no package
	// default). Nil = no guard (dev convenience; production should set it).
	// enroll / enable deliberately remain under RequireHuman only: passwordless
	// accounts (OAuth / code login) cannot pass confirm-password step-up and
	// must still be able to enroll a second factor.
	MFAChangeGuard func(http.Handler) http.Handler

	// PATCreateGuard, when non-nil, wraps POST /api/tokens — the product's
	// gate for PAT creation (GitHub guards token generation behind sudo /
	// AAL2 step-up; the strong-profile road mounts its catalog middleware
	// here, the simple road webx.RequireRecentAuth / RequireRecentMFA).
	// Nil = creation needs only a human session.
	PATCreateGuard func(http.Handler) http.Handler

	// BotGuard, when non-nil, wraps the bot-facing auth routes (register /
	// send-code / forgot-password / send-verification) in the product's
	// human verification — e.g. webx.Turnstile (Cloudflare). On
	// send-verification it sits OUTSIDE RequireHuman: a bot must be judged
	// before it can elicit a session-verdict. login / verify-code /
	// reset-password stay unguarded by it (per-IP rate limiting is their
	// defense; the password door has its own seam, LoginGuard). Nil = the
	// capability is absent, behavior unchanged.
	BotGuard func(http.Handler) http.Handler

	// LoginGuard, when non-nil, wraps POST /auth/login in the product's human
	// verification. It is a seam of its own rather than a BotGuard extension:
	// BotGuard predates it, and every product that already configured
	// BotGuard would otherwise wake up to a login route demanding a token its
	// password form never sends. The seam exists for password-only products
	// (admin-provisioned accounts, no SMTP), where /auth/login is the ONLY
	// door and the per-(IP, account) limiter does not see one password
	// sprayed across many accounts (zhanoo.com walkthrough, 2026-12-13: the
	// widget, the error code and the i18n were all shipped, but nothing could
	// guard the one route an outsider can reach). The UI half is SignInForm's
	// turnstileOnPassword prop, which makes the password form send
	// X-Turnstile-Token; wire both or neither. Nil = unguarded, behavior
	// unchanged.
	LoginGuard func(http.Handler) http.Handler

	// PasswordOnly is the admin-provisioned, no-SMTP wiring switch: when
	// true, Mount does not register the self-service email/third-party auth
	// routes (register, send-code, verify-code, forgot-password,
	// reset-password, send-verification, verify-email, OAuth start/callback,
	// federated start/callback) — those URLs fall through to the router's
	// 404 instead of answering a half-configured handler. The password door
	// (/auth/login), session/me, change-password, confirm-password, MFA,
	// sessions and PAT routes stay mounted. Pair it with the UI's
	// `passwordOnly` LoginPage (registerPath/resetPath empty, no OAuth
	// providers) so no link advertises an unmounted route. Zero value keeps
	// every route mounted (historical behavior). Boundary: example does not
	// wire it (example keeps signup + the dev verification code).
	PasswordOnly bool

	// OAuthAppURL is where OAuth success/failure 302s land (the product's
	// public origin). When OAuth is wired and this still points at loopback,
	// Mount logs a warning — the shuijing 2026-10-31 deployment enabled
	// Google login in production without setting it, sending successful
	// logins to a dead localhost:5173 (the dev default had never been
	// exercised because OAuth had never been enabled before).
	OAuthAppURL string

	TrustedProxies []*net.IPNet
}

func Routes(d Deps) http.Handler {
	mux := http.NewServeMux()
	Mount(mux, d)
	return webx.Authenticate(&d.AuthCfg, d.Sessions, d.PATs)(mux)
}

// botGuard applies d.BotGuard when the capability is present; nil passes the
// handler through untouched — products that mount no human verification must
// observe zero difference (the framework compatibility floor).
func (d Deps) botGuard(h http.Handler) http.Handler {
	if d.BotGuard == nil {
		return h
	}
	return d.BotGuard(h)
}

// loginGuard is botGuard's counterpart for the password door (Deps.LoginGuard):
// same nil contract, a separate seam so BotGuard keeps its exact route set.
func (d Deps) loginGuard(h http.Handler) http.Handler {
	if d.LoginGuard == nil {
		return h
	}
	return d.LoginGuard(h)
}

// isLoopbackURL reports whether the given absolute URL targets the local
// machine (localhost / 127.x / ::1 host). Unparseable or hostless input is
// NOT loopback — the warning is for the specific "dev default survived"
// misconfiguration, and a strange URL should not trip it.
func isLoopbackURL(raw string) bool {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return false
	}
	h := strings.ToLower(strings.Trim(u.Hostname(), "[]"))
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	if ip := net.ParseIP(h); ip != nil {
		return ip.IsLoopback()
	}
	return false
}

func Mount(mux webx.Router, d Deps) {
	// Boot-time sanity check (shuijing field report 2026-10-31): OAuth wired
	// but the 302 landing URL is still loopback is almost always the dev
	// default surviving into a real deployment — the FIRST OAuth login would
	// silently redirect to a dead localhost. One warning per boot; local dev
	// with OAuth credentials configured also sees it (harmless, and a fair
	// reminder of where callbacks land). Deliberately not tied to
	// OAuth.Names(): with a provider source the boot-time name list can be
	// empty and fill in 30s later, so names would under-report.
	if (d.OAuth != nil || d.Fed != nil) && isLoopbackURL(d.OAuthAppURL) {
		slog.Warn("identity: OAuth/Fed is enabled but OAuthAppURL points at loopback — "+
			"success/failure redirects will go there; if this is a production "+
			"deployment set APP_URL to the public origin (dev: safe to ignore)",
			"oauth_app_url", d.OAuthAppURL)
	}
	// Pin the callback origin to the configured public origin (SiteURL) so
	// OAuth/Fed redirect_uri values never trust request Host/X-Forwarded-Proto
	// headers (C-029).
	if d.OAuthAppURL != "" {
		if d.OAuth != nil {
			d.OAuth.WithPublicURL(d.OAuthAppURL)
		}
		if d.Fed != nil {
			d.Fed.WithPublicURL(d.OAuthAppURL)
		}
	}

	// Bot-facing entry points (register / send-code / forgot-password /
	// send-verification) take the product's human-verification guard via
	// Deps.BotGuard — OUTERMOST on send-verification (a bot is judged before
	// it can elicit a session verdict). Pattern literals stay inline: the
	// check_api route scanner greps them off these calls.
	//
	// PasswordOnly skips the email + third-party family entirely: an
	// admin-provisioned deployment has no mailer to send codes or reset
	// links, and those routes used to force products into a hand-written
	// blocking middleware that shadowed every path one by one.
	if !d.PasswordOnly {
		mux.Handle("POST /auth/send-code", d.botGuard(http.HandlerFunc(d.handleSendCode)))
		mux.HandleFunc("POST /auth/verify-code", d.handleVerifyCode)
		mux.Handle("POST /auth/register", d.botGuard(http.HandlerFunc(d.handleRegister)))

		mux.HandleFunc("GET /auth/oauth/{provider}/start", d.handleOAuthStart)
		mux.HandleFunc("GET /auth/oauth/{provider}/callback", d.handleOAuthCallback)

		mux.HandleFunc("GET /auth/fed/start", d.handleFedStart)
		mux.HandleFunc("GET /auth/fed/callback", d.handleFedCallback)

		mux.Handle("POST /auth/forgot-password", d.botGuard(http.HandlerFunc(d.handleForgotPassword)))
		mux.HandleFunc("POST /auth/reset-password", d.handleResetPassword)
		mux.Handle("POST /auth/send-verification", d.botGuard(webx.RequireHuman(d.handle(d.sendVerification))))
		mux.HandleFunc("POST /auth/verify-email", d.handleVerifyEmail)
	}
	mux.Handle("POST /auth/login", d.loginGuard(http.HandlerFunc(d.handleLogin)))

	mux.HandleFunc("POST /auth/logout", d.requireAuthFunc(d.logout))
	// GET /auth/me uses meOptional: anonymous 200 {authenticated:false} (see
	// the meOptional comment); mutating endpoints (PATCH/DELETE /auth/me)
	// stay 401.
	mux.HandleFunc("GET /auth/me", d.meOptional)
	mux.HandleFunc("PATCH /auth/me", d.requireAuthFunc(d.updateMe))
	mux.HandleFunc("DELETE /auth/me", webx.RequireHuman(d.handle(d.deleteMe)))
	mux.HandleFunc("POST /auth/change-password", webx.RequireHuman(d.handle(d.changePassword)))
	mux.HandleFunc("POST /auth/confirm-password", webx.RequireHuman(d.handle(d.confirmPassword)))
	if d.MFA != nil {
		MountMFA(mux, d)
	}
	mux.HandleFunc("GET /auth/sessions", webx.RequireHuman(d.handle(d.listSessions)))
	mux.HandleFunc("DELETE /auth/sessions", webx.RequireHuman(d.handle(d.revokeAllSessions)))
	mux.HandleFunc("DELETE /auth/sessions/{sessionId}", webx.RequireHuman(d.handle(d.revokeSession)))

	mux.HandleFunc("GET /api/tokens", webx.RequireHuman(d.handle(d.listPATs)))
	// PAT creation is the natural AAL2-grade operation (GitHub guards token
	// generation behind sudo): the product may mount its step-up gate via
	// PATCreateGuard (strong-profile middleware or static webx step-up).
	var patCreate http.Handler = webx.RequireHuman(d.handle(d.createPAT))
	if d.PATCreateGuard != nil {
		patCreate = d.PATCreateGuard(patCreate)
	}
	mux.Handle("POST /api/tokens", patCreate)
	mux.HandleFunc("DELETE /api/tokens/{id}", webx.RequireHuman(d.handle(d.revokePAT)))
}
