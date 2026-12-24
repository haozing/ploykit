package gsc

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultTokenEndpoint is the Google OAuth2 token endpoint.
	DefaultTokenEndpoint = "https://oauth2.googleapis.com/token"
	// ScopeReadonly is the read-only Search Console scope.
	ScopeReadonly = "https://www.googleapis.com/auth/webmasters.readonly"
	// DefaultBaseURL is the standard webmasters/v3 API root.
	DefaultBaseURL = "https://www.googleapis.com/webmasters/v3"
)

// ServiceAccount is the subset of a Google service account JSON key the
// factory needs. The key file path is supplied via GSC_SERVICE_ACCOUNT_JSON
// and is never stored in the repository.
type ServiceAccount struct {
	Type        string `json:"type"`
	ClientEmail string `json:"client_email"`
	PrivateKey  string `json:"private_key"`
	TokenURI    string `json:"token_uri"`
}

// ParseServiceAccount parses and validates service account JSON.
func ParseServiceAccount(data []byte) (*ServiceAccount, error) {
	var sa ServiceAccount
	if err := json.Unmarshal(data, &sa); err != nil {
		return nil, fmt.Errorf("parse service account JSON: %w", err)
	}
	sa.ClientEmail = strings.TrimSpace(sa.ClientEmail)
	sa.TokenURI = strings.TrimSpace(sa.TokenURI)
	if sa.ClientEmail == "" {
		return nil, errors.New("service account JSON: client_email is required")
	}
	if strings.TrimSpace(sa.PrivateKey) == "" {
		return nil, errors.New("service account JSON: private_key is required")
	}
	if _, err := parsePrivateKey(sa.PrivateKey); err != nil {
		return nil, fmt.Errorf("service account JSON: private_key: %w", err)
	}
	return &sa, nil
}

// LoadServiceAccount reads and parses a service account JSON key file.
func LoadServiceAccount(path string) (*ServiceAccount, error) {
	if strings.TrimSpace(path) == "" {
		return nil, fmt.Errorf("service account key path is empty (set %s)", "GSC_SERVICE_ACCOUNT_JSON")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read service account key %s: %w", path, err)
	}
	sa, err := ParseServiceAccount(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return sa, nil
}

func parsePrivateKey(pemStr string) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode([]byte(pemStr))
	if block == nil {
		return nil, errors.New("no PEM block found")
	}
	if key, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		rsaKey, ok := key.(*rsa.PrivateKey)
		if !ok {
			return nil, fmt.Errorf("PKCS#8 key is %T, want RSA", key)
		}
		return rsaKey, nil
	}
	if key, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return key, nil
	}
	return nil, errors.New("unsupported private key format (want PKCS#8 or PKCS#1 RSA)")
}

// TokenSource supplies OAuth2 access tokens.
type TokenSource interface {
	Token(ctx context.Context) (string, error)
}

// TokenError is returned when the OAuth2 token endpoint cannot be reached or
// answers with a non-2xx status. Retryable reports whether the failure is
// transient (network error, HTTP 429 or 5xx).
type TokenError struct {
	StatusCode int
	Body       string
	Err        error
}

func (e *TokenError) Error() string {
	if e.StatusCode > 0 {
		msg := sanitizeTokenErrorBody(e.Body)
		if msg == "" {
			return fmt.Sprintf("token endpoint returned HTTP %d", e.StatusCode)
		}
		return fmt.Sprintf("token endpoint returned HTTP %d: %s", e.StatusCode, msg)
	}
	if e.Err != nil {
		return fmt.Sprintf("token request: %v", e.Err)
	}
	return "token request failed"
}

// Unwrap exposes the underlying network error to errors.Is/As.
func (e *TokenError) Unwrap() error { return e.Err }

// Retryable reports whether retrying the token request may succeed.
func (e *TokenError) Retryable() bool {
	return e.Err != nil || e.StatusCode == http.StatusTooManyRequests || e.StatusCode >= 500
}

func sanitizeTokenErrorBody(s string) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\r' || r == '\t':
			return ' '
		case r < 0x20 || r == 0x7f:
			return -1
		default:
			return r
		}
	}, s))
	if len(s) > 512 {
		s = s[:512] + "..."
	}
	return s
}

// buildAssertion creates the RS256-signed JWT used by Google's service
// account flow.
func buildAssertion(sa *ServiceAccount, tokenEndpoint string, now time.Time) (string, error) {
	key, err := parsePrivateKey(sa.PrivateKey)
	if err != nil {
		return "", fmt.Errorf("parse private key: %w", err)
	}
	header := map[string]string{"alg": "RS256", "typ": "JWT"}
	claims := map[string]any{
		"iss":   sa.ClientEmail,
		"scope": ScopeReadonly,
		"aud":   tokenEndpoint,
		"iat":   now.Unix(),
		"exp":   now.Add(time.Hour).Unix(),
	}
	headerJSON, err := json.Marshal(header)
	if err != nil {
		return "", err
	}
	claimsJSON, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	enc := base64.RawURLEncoding
	signingInput := enc.EncodeToString(headerJSON) + "." + enc.EncodeToString(claimsJSON)
	digest := sha256.Sum256([]byte(signingInput))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		return "", fmt.Errorf("sign JWT: %w", err)
	}
	return signingInput + "." + enc.EncodeToString(sig), nil
}

type tokenResponse struct {
	AccessToken string `json:"access_token"`
	ExpiresIn   int64  `json:"expires_in"`
	TokenType   string `json:"token_type"`
	Error       string `json:"error"`
	ErrorDesc   string `json:"error_description"`
}

type jwtTokenSource struct {
	sa            *ServiceAccount
	tokenEndpoint string
	httpClient    *http.Client
	now           func() time.Time

	mu      sync.Mutex
	token   string
	expires time.Time
}

// NewTokenSource returns a caching OAuth2 token source backed by the service
// account JWT flow. tokenEndpoint defaults to the key's token_uri or
// DefaultTokenEndpoint; httpClient defaults to a 30s-timeout client; now
// defaults to time.Now.
func NewTokenSource(sa *ServiceAccount, httpClient *http.Client, tokenEndpoint string, now func() time.Time) TokenSource {
	endpoint := strings.TrimSpace(tokenEndpoint)
	if endpoint == "" && sa != nil {
		endpoint = strings.TrimSpace(sa.TokenURI)
	}
	if endpoint == "" {
		endpoint = DefaultTokenEndpoint
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	if now == nil {
		now = time.Now
	}
	return &jwtTokenSource{
		sa:            sa,
		tokenEndpoint: endpoint,
		httpClient:    httpClient,
		now:           now,
	}
}

func (t *jwtTokenSource) Token(ctx context.Context) (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	if t.token != "" && now.Before(t.expires) {
		return t.token, nil
	}
	if t.sa == nil {
		return "", errors.New("gsc: token source has no service account")
	}
	assertion, err := buildAssertion(t.sa, t.tokenEndpoint, now)
	if err != nil {
		return "", err
	}
	form := url.Values{}
	form.Set("grant_type", "urn:ietf:params:oauth:grant-type:jwt-bearer")
	form.Set("assertion", assertion)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.tokenEndpoint, bytes.NewBufferString(form.Encode()))
	if err != nil {
		return "", fmt.Errorf("build token request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := t.httpClient.Do(req)
	if err != nil {
		return "", &TokenError{Err: err}
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", fmt.Errorf("read token response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", &TokenError{StatusCode: resp.StatusCode, Body: string(body)}
	}
	var tr tokenResponse
	if err := json.Unmarshal(body, &tr); err != nil {
		return "", fmt.Errorf("decode token response: %w", err)
	}
	if tr.AccessToken == "" {
		if tr.Error != "" {
			return "", fmt.Errorf("token endpoint error: %s (%s)", tr.Error, tr.ErrorDesc)
		}
		return "", errors.New("token response did not contain access_token")
	}
	expiresIn := tr.ExpiresIn
	if expiresIn <= 0 {
		expiresIn = 3600
	}
	// Refresh a little early so in-flight requests do not race expiry.
	skew := int64(60)
	if expiresIn <= 120 {
		skew = expiresIn / 2
	}
	t.token = tr.AccessToken
	t.expires = now.Add(time.Duration(expiresIn-skew) * time.Second)
	return t.token, nil
}
