package gsc

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func generateTestKey(t *testing.T) (*rsa.PrivateKey, string, string) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate RSA key: %v", err)
	}
	pkcs8, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatalf("marshal PKCS8: %v", err)
	}
	pkcs8PEM := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8}))
	pkcs1PEM := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))
	return key, pkcs8PEM, pkcs1PEM
}

func testServiceAccount(t *testing.T, tokenEndpoint string) (*ServiceAccount, *rsa.PrivateKey) {
	t.Helper()
	key, pkcs8PEM, _ := generateTestKey(t)
	return &ServiceAccount{
		Type:        "service_account",
		ClientEmail: "factory@test.iam.gserviceaccount.com",
		PrivateKey:  pkcs8PEM,
		TokenURI:    tokenEndpoint,
	}, key
}

func TestParsePrivateKeyPKCS1AndPKCS8(t *testing.T) {
	_, pkcs8PEM, pkcs1PEM := generateTestKey(t)
	for name, pemStr := range map[string]string{"pkcs8": pkcs8PEM, "pkcs1": pkcs1PEM} {
		if _, err := parsePrivateKey(pemStr); err != nil {
			t.Fatalf("%s key: %v", name, err)
		}
	}
	if _, err := parsePrivateKey("not a key"); err == nil {
		t.Fatal("expected error for non-PEM input")
	}
}

func TestBuildAssertionClaimsAndSignature(t *testing.T) {
	const endpoint = "https://oauth2.googleapis.com/token"
	sa, key := testServiceAccount(t, endpoint)
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	assertion, err := buildAssertion(sa, endpoint, now)
	if err != nil {
		t.Fatalf("buildAssertion: %v", err)
	}
	parts := strings.Split(assertion, ".")
	if len(parts) != 3 {
		t.Fatalf("assertion has %d parts, want 3", len(parts))
	}
	headerJSON, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		t.Fatal(err)
	}
	claimsJSON, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatal(err)
	}
	var header map[string]string
	if err := json.Unmarshal(headerJSON, &header); err != nil {
		t.Fatal(err)
	}
	if header["alg"] != "RS256" || header["typ"] != "JWT" {
		t.Fatalf("header = %v", header)
	}
	var claims map[string]any
	if err := json.Unmarshal(claimsJSON, &claims); err != nil {
		t.Fatal(err)
	}
	if claims["iss"] != sa.ClientEmail {
		t.Fatalf("iss = %v", claims["iss"])
	}
	if claims["scope"] != ScopeReadonly {
		t.Fatalf("scope = %v", claims["scope"])
	}
	if claims["aud"] != endpoint {
		t.Fatalf("aud = %v", claims["aud"])
	}
	if int64(claims["iat"].(float64)) != now.Unix() {
		t.Fatalf("iat = %v, want %d", claims["iat"], now.Unix())
	}
	if int64(claims["exp"].(float64)) != now.Add(time.Hour).Unix() {
		t.Fatalf("exp = %v, want %d", claims["exp"], now.Add(time.Hour).Unix())
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(&key.PublicKey, crypto.SHA256, digest[:], sig); err != nil {
		t.Fatalf("RS256 signature verification failed: %v", err)
	}
}

func TestParseServiceAccountErrors(t *testing.T) {
	_, pkcs8PEM, _ := generateTestKey(t)
	validJSON, _ := json.Marshal(map[string]string{
		"client_email": "x@test.iam.gserviceaccount.com",
		"private_key":  pkcs8PEM,
	})
	if sa, err := ParseServiceAccount(validJSON); err != nil || sa.ClientEmail == "" {
		t.Fatalf("valid JSON failed: %v %v", sa, err)
	}
	cases := []struct {
		name string
		data string
		want string
	}{
		{"invalid json", "{", "parse service account JSON"},
		{"missing email", `{"private_key": "x"}`, "client_email is required"},
		{"missing key", `{"client_email": "x@y"}`, "private_key is required"},
		{"bad key", `{"client_email": "x@y", "private_key": "nope"}`, "private_key"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseServiceAccount([]byte(tc.data))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want containing %q", err, tc.want)
			}
		})
	}
}

func TestLoadServiceAccount(t *testing.T) {
	_, pkcs8PEM, _ := generateTestKey(t)
	data, _ := json.Marshal(map[string]string{
		"client_email": "svc@test.iam.gserviceaccount.com",
		"private_key":  pkcs8PEM,
	})
	path := filepath.Join(t.TempDir(), "sa.json")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	sa, err := LoadServiceAccount(path)
	if err != nil {
		t.Fatalf("LoadServiceAccount: %v", err)
	}
	if sa.ClientEmail != "svc@test.iam.gserviceaccount.com" {
		t.Fatalf("client email = %q", sa.ClientEmail)
	}
	if _, err := LoadServiceAccount(""); err == nil {
		t.Fatal("expected error for empty path")
	}
	if _, err := LoadServiceAccount(filepath.Join(t.TempDir(), "nope.json")); err == nil {
		t.Fatal("expected error for missing file")
	}
}

func TestTokenSourceCachingAndRefresh(t *testing.T) {
	var calls atomic.Int32
	var mu sync.Mutex
	var seenAssertion string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("token method = %s", r.Method)
		}
		if err := r.ParseForm(); err != nil {
			t.Errorf("ParseForm: %v", err)
		}
		mu.Lock()
		seenAssertion = r.Form.Get("assertion")
		mu.Unlock()
		if got := r.Form.Get("grant_type"); got != "urn:ietf:params:oauth:grant-type:jwt-bearer" {
			t.Errorf("grant_type = %q", got)
		}
		n := calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"access_token":"tok-`+string(rune('0'+n))+`","expires_in":3600,"token_type":"Bearer"}`)
	}))
	defer srv.Close()

	sa, _ := testServiceAccount(t, srv.URL)
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	var muNow sync.Mutex
	src := NewTokenSource(sa, srv.Client(), "", func() time.Time {
		muNow.Lock()
		defer muNow.Unlock()
		return now
	})

	tok1, err := src.Token(t.Context())
	if err != nil {
		t.Fatalf("Token: %v", err)
	}
	if tok1 != "tok-1" {
		t.Fatalf("token = %q, want tok-1", tok1)
	}
	mu.Lock()
	if strings.Count(seenAssertion, ".") != 2 {
		t.Fatalf("assertion is not a JWT: %q", seenAssertion)
	}
	mu.Unlock()

	// Cached within expiry (refresh skew is 60s, so +3500s is still valid).
	muNow.Lock()
	now = now.Add(3500 * time.Second)
	muNow.Unlock()
	tok2, err := src.Token(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if tok2 != tok1 || calls.Load() != 1 {
		t.Fatalf("expected cached token, got %q calls=%d", tok2, calls.Load())
	}

	// Past refresh skew -> new token fetched.
	muNow.Lock()
	now = now.Add(60 * time.Second)
	muNow.Unlock()
	tok3, err := src.Token(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if tok3 != "tok-2" || calls.Load() != 2 {
		t.Fatalf("expected refreshed token, got %q calls=%d", tok3, calls.Load())
	}
}

func TestTokenSourceErrors(t *testing.T) {
	_, pkcs8PEM, _ := generateTestKey(t)
	sa := &ServiceAccount{ClientEmail: "x@test.iam.gserviceaccount.com", PrivateKey: pkcs8PEM}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "invalid_grant", http.StatusBadRequest)
	}))
	defer srv.Close()
	src := NewTokenSource(sa, srv.Client(), srv.URL, time.Now)
	if _, err := src.Token(t.Context()); err == nil || !strings.Contains(err.Error(), "HTTP 400") {
		t.Fatalf("expected HTTP 400 error, got %v", err)
	}

	// Verify the token request carries the JWT assertion form field.
	var sawAssertion bool
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		sawAssertion = r.Form.Get("assertion") != ""
		_, _ = io.WriteString(w, `{}`)
	}))
	defer srv2.Close()
	src2 := NewTokenSource(sa, srv2.Client(), srv2.URL, time.Now)
	if _, err := src2.Token(t.Context()); err == nil || !strings.Contains(err.Error(), "access_token") {
		t.Fatalf("expected missing access_token error, got %v", err)
	}
	if !sawAssertion {
		t.Fatal("token request did not include assertion")
	}
}

func TestTokenSourceDefaults(t *testing.T) {
	sa := &ServiceAccount{TokenURI: "https://example.test/token"}
	src := NewTokenSource(sa, nil, "", nil).(*jwtTokenSource)
	if src.tokenEndpoint != "https://example.test/token" {
		t.Fatalf("endpoint = %q", src.tokenEndpoint)
	}
	src2 := NewTokenSource(&ServiceAccount{}, nil, "", nil).(*jwtTokenSource)
	if src2.tokenEndpoint != DefaultTokenEndpoint {
		t.Fatalf("default endpoint = %q", src2.tokenEndpoint)
	}
}

func TestTokenSourceErrorBodyTruncatedAndSanitized(t *testing.T) {
	_, pkcs8PEM, _ := generateTestKey(t)
	sa := &ServiceAccount{ClientEmail: "x@test.iam.gserviceaccount.com", PrivateKey: pkcs8PEM}
	longBody := "line one\nline two\r\n" + strings.Repeat("x", 2000)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, longBody, http.StatusInternalServerError)
	}))
	defer srv.Close()
	src := NewTokenSource(sa, srv.Client(), srv.URL, time.Now)
	_, err := src.Token(t.Context())
	if err == nil || !strings.Contains(err.Error(), "HTTP 500") {
		t.Fatalf("err = %v, want HTTP 500", err)
	}
	msg := err.Error()
	if len(msg) > 700 {
		t.Fatalf("error message not truncated: len=%d", len(msg))
	}
	if strings.Contains(msg, "\n") || strings.Contains(msg, "\r") {
		t.Fatalf("error message contains control characters: %q", msg)
	}
	var tokenErr *TokenError
	if !errors.As(err, &tokenErr) || !tokenErr.Retryable() {
		t.Fatalf("error = %T, want retryable *TokenError", err)
	}
}
