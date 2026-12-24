package oidcfed

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/haozing/ploykit/identity/app"
	"github.com/haozing/ploykit/platform/egressx"
)

const defaultScopes = "openid email profile"

const discoveryTTL = time.Hour

// maxDiscoveryCache bounds the per-issuer discovery cache; stale entries are
// pruned on insert and new issuers above the cap are simply not cached.
const maxDiscoveryCache = 256

// maxResponseBytes caps discovery/userinfo/token response bodies (tenant-
// configured IdPs are untrusted input).
const maxResponseBytes = 1 << 20

const EnvAllowPrivateIDP = "FED_ALLOW_PRIVATE_IDP"

func envAllowsPrivateIDP() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(EnvAllowPrivateIDP))) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

type Resolver struct {
	mu    sync.Mutex
	cache map[string]cachedEndpoints
	hc    *http.Client
	now   func() time.Time
	sf    singleflight.Group
}

type cachedEndpoints struct {
	authorization, token, userinfo string
	expiresAt                      time.Time
}

func NewResolver() *Resolver {
	var allowCIDRs []string
	if envAllowsPrivateIDP() {
		allowCIDRs = egressx.PrivateAllowCIDRs()
	}
	hc, err := egressx.NewHTTPClient(egressx.Opts{Timeout: 10 * time.Second, AllowCIDRs: allowCIDRs})
	if err != nil {

		panic("oidcfed: egress client: " + err.Error())
	}
	return &Resolver{
		cache: map[string]cachedEndpoints{},
		hc:    hc,
		now:   time.Now,
	}
}

func (r *Resolver) WithHTTPClient(hc *http.Client) *Resolver {
	if hc != nil {
		r.hc = hc
	}
	return r
}

var _ app.FedResolver = (*Resolver)(nil)

func (r *Resolver) Resolve(ctx context.Context, issuerURL, clientID, clientSecret, scopes string) (app.FedOIDCProvider, error) {
	issuer := strings.TrimRight(issuerURL, "/")
	if u, err := url.Parse(issuer); err != nil || u.Host == "" ||
		(u.Scheme != "https" && !(u.Scheme == "http" && (envAllowsPrivateIDP() || isLoopbackHost(u.Hostname())))) {
		return nil, fmt.Errorf("oidcfed: issuer must be an absolute https URL (plain http only for loopback development issuers)")
	}
	eps, err := r.endpoints(ctx, issuer)
	if err != nil {
		return nil, err
	}
	if scopes == "" {
		scopes = defaultScopes
	}
	return &Provider{
		clientID: clientID, clientSecret: clientSecret, scopes: scopes,
		authorizeEndpoint: eps.authorization, tokenEndpoint: eps.token, userinfoEndpoint: eps.userinfo,
		hc: r.hc,
	}, nil
}

func (r *Resolver) endpoints(ctx context.Context, issuer string) (cachedEndpoints, error) {
	r.mu.Lock()
	if eps, ok := r.cache[issuer]; ok && r.now().Before(eps.expiresAt) {
		r.mu.Unlock()
		return eps, nil
	}
	r.mu.Unlock()

	v, err, _ := r.sf.Do(issuer, func() (any, error) {
		// Re-check: a concurrent caller may have populated the cache while
		// this call waited for the singleflight slot.
		r.mu.Lock()
		if eps, ok := r.cache[issuer]; ok && r.now().Before(eps.expiresAt) {
			r.mu.Unlock()
			return eps, nil
		}
		r.mu.Unlock()
		return r.fetchEndpoints(ctx, issuer)
	})
	if err != nil {
		return cachedEndpoints{}, err
	}
	return v.(cachedEndpoints), nil
}

func (r *Resolver) fetchEndpoints(ctx context.Context, issuer string) (cachedEndpoints, error) {
	var doc struct {
		Issuer                string `json:"issuer"`
		AuthorizationEndpoint string `json:"authorization_endpoint"`
		TokenEndpoint         string `json:"token_endpoint"`
		UserinfoEndpoint      string `json:"userinfo_endpoint"`
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		issuer+"/.well-known/openid-configuration", nil)
	if err != nil {
		return cachedEndpoints{}, err
	}
	resp, err := r.hc.Do(req)
	if err != nil {
		return cachedEndpoints{}, fmt.Errorf("oidcfed: discovery %s: %w", issuer, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return cachedEndpoints{}, fmt.Errorf("oidcfed: discovery %s: http %d: %s", issuer, resp.StatusCode, body)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxResponseBytes)).Decode(&doc); err != nil {
		return cachedEndpoints{}, fmt.Errorf("oidcfed: discovery %s: %w", issuer, err)
	}
	if doc.AuthorizationEndpoint == "" || doc.TokenEndpoint == "" || doc.UserinfoEndpoint == "" {
		return cachedEndpoints{}, fmt.Errorf("oidcfed: discovery %s: missing endpoints (need authorization_endpoint/token_endpoint/userinfo_endpoint)", issuer)
	}
	if err := checkEndpointURL(issuer, "authorization_endpoint", doc.AuthorizationEndpoint); err != nil {
		return cachedEndpoints{}, err
	}
	if err := checkEndpointURL(issuer, "token_endpoint", doc.TokenEndpoint); err != nil {
		return cachedEndpoints{}, err
	}
	if err := checkEndpointURL(issuer, "userinfo_endpoint", doc.UserinfoEndpoint); err != nil {
		return cachedEndpoints{}, err
	}

	if doc.Issuer != "" && doc.Issuer != issuer {
		return cachedEndpoints{}, fmt.Errorf("oidcfed: discovery %s: issuer mismatch: document claims %q", issuer, doc.Issuer)
	}

	eps := cachedEndpoints{
		authorization: doc.AuthorizationEndpoint,
		token:         doc.TokenEndpoint,
		userinfo:      doc.UserinfoEndpoint,
		expiresAt:     r.now().Add(discoveryTTL),
	}
	r.mu.Lock()
	now := r.now()
	for key, cached := range r.cache {
		if !now.Before(cached.expiresAt) {
			delete(r.cache, key)
		}
	}
	if len(r.cache) < maxDiscoveryCache {
		r.cache[issuer] = eps
	}
	r.mu.Unlock()
	return eps, nil
}

// checkEndpointURL rejects non-absolute or insecure discovery endpoints: a
// tenant admin able to set authorization_endpoint to a non-http(s) or plain
// http URL turns /auth/fed/start into an open redirect / downgrade vector
// (C-020). Plain http is tolerated only for loopback development issuers or
// when FED_ALLOW_PRIVATE_IDP is enabled.
func checkEndpointURL(issuer, field, raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return fmt.Errorf("oidcfed: discovery %s: %s must be an absolute http(s) URL", issuer, field)
	}
	if u.Scheme == "https" || envAllowsPrivateIDP() || isLoopbackHost(u.Hostname()) {
		return nil
	}
	return fmt.Errorf("oidcfed: discovery %s: %s must use https", issuer, field)
}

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

type Provider struct {
	clientID     string
	clientSecret string
	scopes       string

	authorizeEndpoint string
	tokenEndpoint     string
	userinfoEndpoint  string

	hc *http.Client
}

func (p *Provider) Name() string { return "oidc_fed" }

func (p *Provider) AuthURL(state, redirectURI, verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	q := url.Values{}
	q.Set("response_type", "code")
	q.Set("scope", p.scopes)
	q.Set("client_id", p.clientID)
	q.Set("redirect_uri", redirectURI)
	q.Set("state", state)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	return p.authorizeEndpoint + "?" + q.Encode()
}

type tokenResp struct {
	AccessToken string `json:"access_token"`
}

type userinfoResp struct {
	Sub           string `json:"sub"`
	Email         string `json:"email"`
	EmailVerified bool   `json:"email_verified"`
	Name          string `json:"name"`
}

func (p *Provider) Exchange(ctx context.Context, code, redirectURI, verifier string) (app.OAuthIdentity, error) {
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"code_verifier": {verifier},
		"client_id":     {p.clientID},
		"client_secret": {p.clientSecret},
		"redirect_uri":  {redirectURI},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.tokenEndpoint,
		strings.NewReader(form.Encode()))
	if err != nil {
		return app.OAuthIdentity{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	var tok tokenResp
	if err := p.doJSON(req, &tok); err != nil {
		return app.OAuthIdentity{}, fmt.Errorf("oidcfed: exchange token: %w", err)
	}
	if tok.AccessToken == "" {
		return app.OAuthIdentity{}, fmt.Errorf("oidcfed: empty access token")
	}

	var ui userinfoResp
	req, err = http.NewRequestWithContext(ctx, http.MethodGet, p.userinfoEndpoint, nil)
	if err != nil {
		return app.OAuthIdentity{}, err
	}
	req.Header.Set("Authorization", "Bearer "+tok.AccessToken)
	if err := p.doJSON(req, &ui); err != nil {
		return app.OAuthIdentity{}, fmt.Errorf("oidcfed: fetch userinfo: %w", err)
	}
	if ui.Sub == "" {
		return app.OAuthIdentity{}, fmt.Errorf("oidcfed: userinfo missing sub")
	}
	if ui.Email == "" {
		return app.OAuthIdentity{}, fmt.Errorf("oidcfed: userinfo missing email")
	}

	return app.OAuthIdentity{
		Provider:      p.Name(),
		Subject:       ui.Sub,
		Email:         ui.Email,
		Name:          ui.Name,
		EmailVerified: ui.EmailVerified,
	}, nil
}

func (p *Provider) doJSON(req *http.Request, dst any) error {
	resp, err := p.hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return fmt.Errorf("http %d: %s", resp.StatusCode, body)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, maxResponseBytes)).Decode(dst)
}
