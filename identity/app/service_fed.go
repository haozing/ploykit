package app

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/haozing/ploykit/identity/domain"
	"github.com/haozing/ploykit/platform/webx"
)

const FedLoginCookie = "tk_fed_oauth"

const fedCookieTTL = 10 * time.Minute

const FedProviderPrefix = "oidc_fed:"

const FedSecretMask = "***"

const fedDefaultScopes = "openid email profile"

type WorkspaceSlugLookup func(ctx context.Context, slug string) (string, bool, error)

type FedService struct {
	repo       Repo
	slugLookup WorkspaceSlugLookup
	resolver   FedResolver
	now        Clock
	secrets    Secrets

	secureCookie bool
	publicURL    string
}

func (s *FedService) WithSecureCookie(secure bool) *FedService {
	s.secureCookie = secure
	return s
}

// WithPublicURL pins the public origin used to build the OAuth redirect_uri
// instead of deriving it from untrusted request headers (C-029). Empty keeps
// the derived-from-request fallback (validated; Host allow-listing is still
// the deployment's responsibility).
func (s *FedService) WithPublicURL(origin string) *FedService {
	s.publicURL = normalizePublicOrigin(origin)
	return s
}

type FedOption func(*FedService)

func WithSecrets(s Secrets) FedOption {
	return func(f *FedService) {
		if s != nil {
			f.secrets = s
		}
	}
}

func NewFedService(repo Repo, slugLookup WorkspaceSlugLookup, resolver FedResolver, now Clock, opts ...FedOption) *FedService {
	f := &FedService{repo: repo, slugLookup: slugLookup, resolver: resolver, now: now, secrets: noneSecrets{}}
	for _, opt := range opts {
		opt(f)
	}
	return f
}

func FedProviderKey(workspaceID string) string { return FedProviderPrefix + workspaceID }

type fedLoginCookie struct {
	S string `json:"s"`
	V string `json:"v"`
	W string `json:"w"`
}

func newFedVerifier() (string, error) {
	buf := make([]byte, 48)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func (s *FedService) redirectURI(r *http.Request) (string, error) {
	origin, err := s.origin(r)
	if err != nil {
		return "", err
	}
	return origin + "/auth/fed/callback", nil
}

// ClearLoginCookie expires tk_fed_oauth with attributes mirroring the one
// Start wrote (specifically Secure) (C-021).
func (s *FedService) ClearLoginCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     FedLoginCookie,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   s.secureCookie,
	})
}

func (s *FedService) origin(r *http.Request) (string, error) {
	if s.publicURL != "" {
		return s.publicURL, nil
	}
	return requestOrigin(r)
}

// fedCookieKey derives the HMAC key for tk_fed_oauth from the workspace's
// client_secret (a secret the tenant admin and the IdP share, never the
// browser). The cookie carries the state, PKCE verifier and workspace id; an
// unsigned cookie lets anyone who can write it forge all three at once
// (C-018).
func fedCookieKey(clientSecret string) []byte {
	sum := sha256.Sum256([]byte("ploykit-fed-login-cookie\x00" + clientSecret))
	return sum[:]
}

func signFedCookie(payload []byte, clientSecret string) string {
	mac := hmac.New(sha256.New, fedCookieKey(clientSecret))
	mac.Write(payload)
	return base64.RawURLEncoding.EncodeToString(payload) + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func splitFedCookie(value string) (payload, sig []byte, ok bool) {
	encodedPayload, encodedSig, found := strings.Cut(value, ".")
	if !found || encodedPayload == "" || encodedSig == "" {
		return nil, nil, false
	}
	payload, err := base64.RawURLEncoding.DecodeString(encodedPayload)
	if err != nil {
		return nil, nil, false
	}
	sig, err = base64.RawURLEncoding.DecodeString(encodedSig)
	if err != nil {
		return nil, nil, false
	}
	return payload, sig, true
}

func verifyFedCookieMAC(payload, sig []byte, clientSecret string) bool {
	mac := hmac.New(sha256.New, fedCookieKey(clientSecret))
	mac.Write(payload)
	return hmac.Equal(sig, mac.Sum(nil))
}

func (s *FedService) rowAndSecret(ctx context.Context, workspaceID string) (*FedProviderRow, string, error) {
	row, ok, err := s.repo.GetFedProvider(ctx, workspaceID)
	if err != nil {
		return nil, "", err
	}
	if !ok {
		return nil, "", webx.NewNotFound("workspace sso not configured")
	}
	clientSecret, err := s.secrets.Unseal(row.ClientSecret)
	if err != nil {
		var we *webx.Error
		if errors.As(err, &we) {
			// noneSecrets / sealx carry precise diagnostics (plaintext row,
			// missing PLOYKIT_SEAL_KEY); do not flatten them into a misleading
			// "key mismatch or corrupted ciphertext" message (C-011).
			return nil, "", we
		}
		slog.Error("identity: fed client_secret unseal failed", "err", err, "workspace_id", workspaceID)
		return nil, "", webx.NewError(http.StatusInternalServerError, CodeSealFailed, "client_secret unseal failed")
	}
	return row, clientSecret, nil
}

func (s *FedService) resolveProvider(ctx context.Context, row *FedProviderRow, clientSecret string) (FedOIDCProvider, error) {
	p, err := s.resolver.Resolve(ctx, row.IssuerURL, row.ClientID, clientSecret, row.Scopes)
	if err != nil {
		return nil, webx.NewError(http.StatusServiceUnavailable, webx.CodeUnavailable, "fed idp unavailable")
	}
	return p, nil
}

func (s *FedService) provider(ctx context.Context, workspaceID string) (FedOIDCProvider, string, error) {
	row, clientSecret, err := s.rowAndSecret(ctx, workspaceID)
	if err != nil {
		return nil, "", err
	}
	p, err := s.resolveProvider(ctx, row, clientSecret)
	if err != nil {
		return nil, "", err
	}
	return p, clientSecret, nil
}

func (s *FedService) Start(w http.ResponseWriter, r *http.Request, slug string) error {
	slug = strings.TrimSpace(slug)
	if slug == "" {
		return webx.NewValidation("workspace slug required")
	}
	wsID, ok, err := s.slugLookup(r.Context(), slug)
	if err != nil {
		return err
	}
	if !ok {
		return webx.NewNotFound("workspace not found")
	}
	p, clientSecret, err := s.provider(r.Context(), wsID)
	if err != nil {
		return err
	}
	state, err := domain.MintLinkToken()
	if err != nil {
		return err
	}
	verifier, err := newFedVerifier()
	if err != nil {
		return err
	}
	cv, err := json.Marshal(fedLoginCookie{S: state, V: verifier, W: wsID})
	if err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{
		Name:     FedLoginCookie,
		Value:    signFedCookie(cv, clientSecret),
		Path:     "/",
		MaxAge:   int(fedCookieTTL.Seconds()),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   s.secureCookie,
	})
	redirect, err := s.redirectURI(r)
	if err != nil {
		return err
	}
	http.Redirect(w, r, p.AuthURL(state, redirect, verifier), http.StatusFound)
	return nil
}

func (s *FedService) Callback(ctx context.Context, r *http.Request, code, state string, gate SignupGateCheck) (ThirdPartyLinkResult, error) {
	ck, err := r.Cookie(FedLoginCookie)
	if err != nil || ck.Value == "" {
		return ThirdPartyLinkResult{}, webx.NewValidation("fed state missing or expired")
	}
	payload, sig, ok := splitFedCookie(ck.Value)
	if !ok {
		return ThirdPartyLinkResult{}, webx.NewValidation("fed state malformed")
	}
	var fc fedLoginCookie
	if err := json.Unmarshal(payload, &fc); err != nil || fc.S == "" || fc.V == "" || fc.W == "" {
		return ThirdPartyLinkResult{}, webx.NewValidation("fed state mismatch or expired")
	}
	// Resolve the workspace config first so the cookie MAC can be verified
	// with that workspace's client secret before the payload is trusted.
	row, clientSecret, err := s.rowAndSecret(ctx, fc.W)
	if err != nil {
		return ThirdPartyLinkResult{}, err
	}
	if !verifyFedCookieMAC(payload, sig, clientSecret) {
		return ThirdPartyLinkResult{}, webx.NewValidation("fed state mismatch or expired")
	}
	if subtle.ConstantTimeCompare([]byte(fc.S), []byte(state)) != 1 {
		return ThirdPartyLinkResult{}, webx.NewValidation("fed state mismatch or expired")
	}
	if code == "" {
		return ThirdPartyLinkResult{}, webx.NewValidation("authorization code required")
	}
	p, err := s.resolveProvider(ctx, row, clientSecret)
	if err != nil {
		return ThirdPartyLinkResult{}, err
	}
	redirect, err := s.redirectURI(r)
	if err != nil {
		return ThirdPartyLinkResult{}, err
	}
	id, err := p.Exchange(ctx, code, redirect, fc.V)
	if err != nil {
		return ThirdPartyLinkResult{}, err
	}

	id.Provider = FedProviderKey(fc.W)
	return linkFedOAuthIdentity(ctx, s.repo, s.now, id, gate)
}

func (s *FedService) UpsertProvider(ctx context.Context, workspaceID, issuerURL, clientID, clientSecret, scopes string) (*FedProviderRow, error) {
	issuer := strings.TrimRight(strings.TrimSpace(issuerURL), "/")
	u, perr := url.Parse(issuer)
	if perr != nil || u.Scheme != "http" && u.Scheme != "https" || u.Host == "" {
		return nil, webx.NewValidation("issuer_url must be an absolute http(s) URL")
	}
	if u.Scheme == "http" && !isLoopbackHost(u.Hostname()) {
		return nil, webx.NewValidation("issuer_url must use https (plain http is allowed only for loopback development issuers)")
	}
	clientID = strings.TrimSpace(clientID)
	clientSecret = strings.TrimSpace(clientSecret)
	if clientID == "" || clientSecret == "" {
		return nil, webx.NewValidation("client_id and client_secret required")
	}
	if strings.TrimSpace(scopes) == "" {
		scopes = fedDefaultScopes
	}

	sealed, err := s.secrets.Seal(clientSecret)
	if err != nil {
		var we *webx.Error
		if errors.As(err, &we) {
			return nil, we
		}
		// Never echo underlying seal errors (sealx internals) into the
		// response body; log the cause and return a stable message (C-010).
		slog.Error("identity: fed client_secret seal failed", "err", err, "workspace_id", workspaceID)
		return nil, webx.NewError(http.StatusInternalServerError, CodeSealFailed, "client_secret seal failed")
	}
	row := &FedProviderRow{
		WorkspaceID: workspaceID, IssuerURL: issuer,
		ClientID: clientID, ClientSecret: sealed, Scopes: scopes,
	}
	now := s.now()
	if err := s.repo.UpsertFedProvider(ctx, row, now); err != nil {
		return nil, err
	}
	row.UpdatedAt = now
	return row, nil
}

func (s *FedService) GetProvider(ctx context.Context, workspaceID string) (*FedProviderRow, bool, error) {
	return s.repo.GetFedProvider(ctx, workspaceID)
}

func (s *FedService) DeleteProvider(ctx context.Context, workspaceID string) error {
	if err := s.repo.DeleteFedProvider(ctx, workspaceID); err != nil {
		if errors.Is(err, ErrNotFound) {
			return webx.NewNotFound("workspace sso not configured")
		}
		return err
	}
	return nil
}

// isLoopbackHost reports whether host (no port) names the local machine; used
// to allow plain http issuer URLs only in local development.
func isLoopbackHost(host string) bool {
	h := strings.ToLower(strings.Trim(host, "[]"))
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	if ip := net.ParseIP(h); ip != nil {
		return ip.IsLoopback()
	}
	return false
}
