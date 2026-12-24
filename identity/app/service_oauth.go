package app

import (
	"context"
	"crypto/subtle"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/haozing/ploykit/identity/domain"
	"github.com/haozing/ploykit/platform/webx"
)

const OAuthStateCookie = "tk_oauth_state"

const oauthStateTTL = 10 * time.Minute

// oauthSourceTTL is the cache window for the provider hot source (same 30s
// cadence as billing's AtomicRegistry): after credentials are saved in the
// admin surface, the server picks up the new provider set within 30s.
const oauthSourceTTL = 30 * time.Second

type OAuthService struct {
	repo Repo
	now  Clock

	secureCookie bool
	publicURL    string

	// Static set (the back-compat path when no hot source is set): fixed at
	// construction time, read-only.
	staticProviders []OAuthProvider
	staticByName    map[string]OAuthProvider

	// Hot source (v0.23.0): when set, the provider set is rebuilt from src
	// by TTL and all reads/writes go through mu. src must itself be safe for
	// concurrent use; a read failure inside src should be logged and return a
	// slice without that provider (the source signature has no error, so logs
	// are the only observability surface).
	src func() []OAuthProvider

	mu        sync.RWMutex
	hot       []OAuthProvider // current hot snapshot (nil = not built yet)
	hotByName map[string]OAuthProvider
	hotLoaded time.Time
	hotTTL    time.Duration // test seam: non-positive falls back to production TTL
}

func NewOAuthService(repo Repo, providers []OAuthProvider, now Clock) *OAuthService {
	byName := make(map[string]OAuthProvider, len(providers))
	for _, p := range providers {
		byName[p.Name()] = p
	}
	return &OAuthService{repo: repo, staticProviders: providers, staticByName: byName, now: now}
}

func (s *OAuthService) WithSecureCookie(secure bool) *OAuthService {
	s.secureCookie = secure
	return s
}

// WithPublicURL pins the public origin used to build OAuth redirect_uri
// values (C-029). The redirect_uri no longer has to trust the request's Host
// or X-Forwarded-Proto headers. An empty or malformed value keeps the
// validated request-derived fallback.
func (s *OAuthService) WithPublicURL(origin string) *OAuthService {
	s.publicURL = normalizePublicOrigin(origin)
	return s
}

// WithProviderSource switches the service to the provider hot source: the
// providers/byName pair becomes a 30s-TTL cached snapshot
// (oauth-admin-config-design-audit-2026-10-31 §2.3, mirroring billing's
// AtomicRegistry "source error keeps the previous set" spirit — this
// signature has no error, so src degrades internally). The static
// construction path is unaffected: a service without a hot source behaves
// byte-for-byte as before. Call only during boot wiring (same lifecycle
// convention as settings.RegisterKeys: switching sources under concurrent
// requests is unsupported); Names()/provider()/Start()/Callback() are
// concurrency-safe afterwards.
func (s *OAuthService) WithProviderSource(src func() []OAuthProvider) *OAuthService {
	s.mu.Lock()
	defer s.mu.Unlock()
	if src == nil {
		return s
	}
	s.src = src
	s.hot = nil // force a rebuild on the next read
	return s
}

// current returns the active provider set: static set when no hot source is
// configured; with a hot source, the cached snapshot within TTL, rebuilt
// synchronously (one src read) on expiry. An empty slice from src means all
// providers disabled and is a valid snapshot — a source read failure returns
// nil, which is exactly the disabled semantics.
func (s *OAuthService) current() ([]OAuthProvider, map[string]OAuthProvider) {
	if s.src == nil {
		return s.staticProviders, s.staticByName
	}
	s.mu.RLock()
	ttl := s.hotTTL
	if ttl <= 0 {
		ttl = oauthSourceTTL
	}
	if s.hot != nil && time.Now().Before(s.hotLoaded.Add(ttl)) {
		hot, byName := s.hot, s.hotByName
		s.mu.RUnlock()
		return hot, byName
	}
	s.mu.RUnlock()

	s.mu.Lock()
	defer s.mu.Unlock()
	// Double check: a concurrent reader may have rebuilt while we waited.
	if s.hot != nil && time.Now().Before(s.hotLoaded.Add(ttl)) {
		return s.hot, s.hotByName
	}
	providers := s.src()
	if providers == nil {
		// An empty set is a valid snapshot (all disabled); normalize nil to an
		// empty slice so it cannot be confused with the hot != nil "not built"
		// sentinel — otherwise every read would rebuild.
		providers = []OAuthProvider{}
	}
	byName := make(map[string]OAuthProvider, len(providers))
	for _, p := range providers {
		byName[p.Name()] = p
	}
	s.hot, s.hotByName, s.hotLoaded = providers, byName, time.Now()
	return s.hot, s.hotByName
}

func (s *OAuthService) Names() []string {
	providers, _ := s.current()
	out := make([]string, len(providers))
	for i, p := range providers {
		out[i] = p.Name()
	}
	return out
}

func (s *OAuthService) provider(name string) (OAuthProvider, bool) {
	_, byName := s.current()
	p, ok := byName[name]
	return p, ok
}

func errProviderUnavailable(name string) error {
	return webx.NewError(http.StatusServiceUnavailable, webx.CodeUnavailable, "oauth provider not available: "+name)
}

// normalizePublicOrigin accepts an absolute http(s) origin (no path, query,
// fragment or userinfo) and returns it without a trailing slash, or "" when
// the value is not a usable origin.
func normalizePublicOrigin(raw string) string {
	origin := strings.TrimRight(strings.TrimSpace(raw), "/")
	if origin == "" {
		return ""
	}
	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" ||
		u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return ""
	}
	return origin
}

func validHostHeader(host string) bool {
	if host == "" || strings.ContainsAny(host, " \t\r\n/\\@?#") {
		return false
	}
	u, err := url.Parse("http://" + host)
	if err != nil || u.Host != host || u.Hostname() == "" || u.User != nil {
		return false
	}
	return u.Path == "" && u.RawQuery == "" && u.Fragment == ""
}

// requestOrigin derives the callback origin from the request as a fallback
// for services without a configured public URL. X-Forwarded-Proto is honored
// only for the two legal values (an arbitrary value could inject a scheme
// into redirect_uri), and the Host must be a syntactically valid host[:port]
// (C-029). Deployments behind a proxy should pin the origin with
// WithPublicURL instead.
func requestOrigin(r *http.Request) (string, error) {
	scheme := "http"
	if p := strings.ToLower(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto"))); p != "" {
		if p != "http" && p != "https" {
			return "", webx.NewValidation("unable to determine request origin")
		}
		scheme = p
	} else if r.TLS != nil {
		scheme = "https"
	}
	host := strings.TrimSpace(r.Host)
	if !validHostHeader(host) {
		return "", webx.NewValidation("unable to determine request origin")
	}
	return scheme + "://" + host, nil
}

func (s *OAuthService) origin(r *http.Request) (string, error) {
	if s.publicURL != "" {
		return s.publicURL, nil
	}
	return requestOrigin(r)
}

// ClearStateCookie expires tk_oauth_state with attributes mirroring the one
// Start wrote (specifically Secure, which must match for browsers to accept
// the deletion over HTTPS) (C-021).
func (s *OAuthService) ClearStateCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     OAuthStateCookie,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   s.secureCookie,
	})
}

func (s *OAuthService) redirectURI(r *http.Request, provider string) (string, error) {
	origin, err := s.origin(r)
	if err != nil {
		return "", err
	}
	return origin + "/auth/oauth/" + provider + "/callback", nil
}

func (s *OAuthService) Start(w http.ResponseWriter, r *http.Request, providerName string) error {
	p, ok := s.provider(providerName)
	if !ok {
		return errProviderUnavailable(providerName)
	}
	redirect, err := s.redirectURI(r, providerName)
	if err != nil {
		return err
	}
	state, err := domain.MintLinkToken()
	if err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{
		Name:     OAuthStateCookie,
		Value:    state,
		Path:     "/",
		MaxAge:   int(oauthStateTTL.Seconds()),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   s.secureCookie,
	})
	http.Redirect(w, r, p.AuthURL(state, redirect), http.StatusFound)
	return nil
}

func (s *OAuthService) Callback(ctx context.Context, r *http.Request, providerName, code, state string, gate SignupGateCheck) (ThirdPartyLinkResult, error) {
	p, ok := s.provider(providerName)
	if !ok {
		return ThirdPartyLinkResult{}, errProviderUnavailable(providerName)
	}
	ck, err := r.Cookie(OAuthStateCookie)
	// Constant-time comparison (OA-4): state is a CSRF secret, so compare via
	// subtle.ConstantTimeCompare — unequal lengths return 0, and empty values
	// are rejected outright.
	if err != nil || ck.Value == "" || state == "" ||
		subtle.ConstantTimeCompare([]byte(ck.Value), []byte(state)) != 1 {
		return ThirdPartyLinkResult{}, webx.NewValidation("oauth state mismatch or expired")
	}
	redirect, err := s.redirectURI(r, providerName)
	if err != nil {
		return ThirdPartyLinkResult{}, err
	}
	id, err := p.Exchange(ctx, code, redirect)
	if err != nil {
		return ThirdPartyLinkResult{}, err
	}
	return s.link(ctx, id, gate)
}

func (s *OAuthService) link(ctx context.Context, id OAuthIdentity, gate SignupGateCheck) (ThirdPartyLinkResult, error) {
	return linkOAuthIdentity(ctx, s.repo, s.now, id, gate)
}

type SignupGateCheck = func(email string) bool

type ThirdPartyLinkResult struct {
	UserID string
	Email  string
	JITNew bool
}

func linkOAuthIdentity(ctx context.Context, repo Repo, now Clock, id OAuthIdentity, gate SignupGateCheck) (ThirdPartyLinkResult, error) {
	return linkThirdPartyIdentity(ctx, repo, now, id, gate, true)
}

// linkFedOAuthIdentity is linkOAuthIdentity for federated (tenant-configured
// OIDC IdP) logins. The workspace admin controls that IdP's assertions, so an
// email from it is not proof of ownership of the global account at that
// address: existing accounts are never auto-merged by email, only an
// already-linked (provider, subject) pair signs in, and a brand-new address
// is provisioned as an unverified JIT user.
func linkFedOAuthIdentity(ctx context.Context, repo Repo, now Clock, id OAuthIdentity, gate SignupGateCheck) (ThirdPartyLinkResult, error) {
	return linkThirdPartyIdentity(ctx, repo, now, id, gate, false)
}

func linkThirdPartyIdentity(ctx context.Context, repo Repo, now Clock, id OAuthIdentity, gate SignupGateCheck, allowEmailMerge bool) (ThirdPartyLinkResult, error) {
	email := domain.NormalizeEmail(id.Email)
	if !domain.EmailOK(email) {
		return ThirdPartyLinkResult{Email: email}, webx.NewValidation("oauth email invalid")
	}

	if !id.EmailVerified {
		return ThirdPartyLinkResult{Email: email}, webx.NewForbidden("oauth email not verified; use a verified email or code login")
	}

	if uid, ok, err := repo.FindOAuthAccount(ctx, id.Provider, id.Subject); err != nil {
		return ThirdPartyLinkResult{Email: email}, err
	} else if ok {
		if _, err := repo.GetUser(ctx, uid); err != nil {
			if errors.Is(err, ErrNotFound) {
				return ThirdPartyLinkResult{Email: email}, webx.NewForbidden("account disabled")
			}
			return ThirdPartyLinkResult{Email: email}, err
		}
		return ThirdPartyLinkResult{UserID: uid, Email: email}, nil
	}

	if u, ok, err := repo.GetUserByEmail(ctx, email); err != nil {
		return ThirdPartyLinkResult{Email: email}, err
	} else if ok {
		if u.Status != "active" {
			return ThirdPartyLinkResult{Email: email}, webx.NewForbidden("account disabled")
		}
		if !allowEmailMerge {
			return ThirdPartyLinkResult{Email: email}, webx.NewForbidden("an account with this email already exists; sign in with your existing method")
		}
		// Pre-hijacking guard (C-006): a local account whose email was never
		// verified may have been pre-registered by someone else. Auto-merge
		// only when the account's own verification flow confirmed the address.
		if !u.EmailVerified {
			return ThirdPartyLinkResult{Email: email}, webx.NewForbidden("an account with this email already exists but its email is not verified; sign in with your password to link this provider")
		}
		if err := repo.LinkOAuthAccount(ctx, id.Provider, id.Subject, u.ID, email, now()); err != nil {
			return ThirdPartyLinkResult{Email: email}, err
		}
		return ThirdPartyLinkResult{UserID: u.ID, Email: email}, nil
	}

	if gate != nil && gate(email) {
		return ThirdPartyLinkResult{Email: email}, webx.NewForbidden("signup is not open for this email")
	}

	if !allowEmailMerge {
		creator, ok := repo.(UnverifiedUserCreator)
		if !ok {
			return ThirdPartyLinkResult{Email: email}, webx.NewError(http.StatusServiceUnavailable, webx.CodeUnavailable, "federated signup is not available")
		}
		u, err := creator.CreateUnverifiedUserByEmail(ctx, email, now())
		if err != nil {
			if errors.Is(err, ErrDuplicate) {
				return ThirdPartyLinkResult{Email: email}, webx.NewForbidden("an account with this email already exists; sign in with your existing method")
			}
			return ThirdPartyLinkResult{Email: email}, err
		}
		if u.Status != "active" {
			return ThirdPartyLinkResult{Email: email}, webx.NewForbidden("account disabled")
		}
		if err := repo.LinkOAuthAccount(ctx, id.Provider, id.Subject, u.ID, email, now()); err != nil {
			return ThirdPartyLinkResult{Email: email}, err
		}
		return ThirdPartyLinkResult{UserID: u.ID, Email: email, JITNew: true}, nil
	}

	u, err := repo.UpsertUserByEmail(ctx, email, now())
	if err != nil {
		return ThirdPartyLinkResult{Email: email}, err
	}
	if u.Status != "active" {
		return ThirdPartyLinkResult{Email: email}, webx.NewForbidden("account disabled")
	}
	if err := repo.SetEmailVerified(ctx, u.ID, now()); err != nil {
		return ThirdPartyLinkResult{Email: email}, err
	}
	if err := repo.LinkOAuthAccount(ctx, id.Provider, id.Subject, u.ID, email, now()); err != nil {
		return ThirdPartyLinkResult{Email: email}, err
	}
	return ThirdPartyLinkResult{UserID: u.ID, Email: email, JITNew: true}, nil
}
