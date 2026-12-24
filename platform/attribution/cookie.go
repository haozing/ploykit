package attribution

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

const (
	// DefaultCookieName is the first-touch cookie name.
	DefaultCookieName = "pk_first_touch"
	// DefaultTTL is how long a first-touch cookie remains valid.
	DefaultTTL = 30 * 24 * time.Hour
	// DefaultPath makes the cookie visible to both document and /auth/ routes.
	DefaultPath = "/"
	// DefaultPrivateCacheControl replaces the handler's Cache-Control when
	// Capture emits Set-Cookie, keeping the response out of shared caches.
	DefaultPrivateCacheControl = "private, no-store"
	// MaxCookieBytes caps the serialized (encoded) cookie value.
	MaxCookieBytes = 3800
	// clockSkew tolerates small clock differences when validating
	// first_seen_at against the current time.
	clockSkew = 5 * time.Minute

	// cookieFormatVersion is the version byte at the start of the signed
	// payload (and mirrored by cookieVersionPrefix in the cookie value).
	cookieFormatVersion byte = 1
	// cookieVersionPrefix is the readable format prefix on the cookie value.
	cookieVersionPrefix = "v1"
	// signKeyDomain separates the first-touch cookie signing key from other
	// keys derived from the same server authentication secret.
	signKeyDomain = "ploykit-first-touch-cookie-v1"
)

// ErrInvalidCookie reports a malformed, expired or tampered cookie value.
var ErrInvalidCookie = errors.New("attribution: invalid first-touch cookie")

// ErrMissingSignKey reports a codec or middleware call without a cookie
// signing key. Such calls fail closed: no value is encoded and no cookie is
// accepted.
var ErrMissingSignKey = errors.New("attribution: cookie signing key is required")

// ErrCookieTooLarge reports a first-touch record whose signed encoding would
// exceed MaxCookieBytes.
var ErrCookieTooLarge = errors.New("attribution: first-touch cookie too large")

// firstTouchFitsCookie reports whether the signed cookie encoding of t fits in
// MaxCookieBytes. Validate uses it so a value accepted by validation can
// always be encoded (the per-field rune limits alone do not imply a byte
// budget for CJK-filled fields).
func firstTouchFitsCookie(t FirstTouch) bool {
	raw, err := json.Marshal(t)
	if err != nil {
		return false
	}
	payloadLen := 1 + len(raw)
	total := len(cookieVersionPrefix) + 1 + base64.RawURLEncoding.EncodedLen(payloadLen) +
		1 + base64.RawURLEncoding.EncodedLen(sha256.Size)
	return total <= MaxCookieBytes
}

// Config configures cookie serialization, the Capture document middleware and
// RequestContext. The zero value resolves to the framework defaults, except
// SignKey which has no default and must be supplied.
type Config struct {
	CookieName string
	Path       string
	Domain     string
	TTL        time.Duration
	Secure     bool
	SameSite   http.SameSite
	Now        func() time.Time
	// PrivateCacheControl is written to Cache-Control when Capture emits
	// Set-Cookie on a document response. Empty uses
	// DefaultPrivateCacheControl.
	PrivateCacheControl string
	// SignKey authenticates the first-touch cookie with HMAC-SHA256. Derive it
	// from the server authentication secret via DeriveKey — never pass the raw
	// secret. An empty (or blank) key fails closed: EncodeCookie/WriteCookie
	// return ErrMissingSignKey, DecodeCookie/ReadCookie reject every cookie,
	// and Capture/RequestContext become pass-through middlewares.
	SignKey []byte
}

// DefaultConfig returns the normalized default configuration.
func DefaultConfig() Config { return Config{}.normalized() }

func (c Config) normalized() Config {
	if c.CookieName == "" {
		c.CookieName = DefaultCookieName
	}
	if c.Path == "" {
		c.Path = DefaultPath
	}
	if c.TTL <= 0 {
		c.TTL = DefaultTTL
	}
	if c.SameSite == 0 {
		c.SameSite = http.SameSiteLaxMode
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.PrivateCacheControl == "" {
		c.PrivateCacheControl = DefaultPrivateCacheControl
	}
	return c
}

func (c Config) now() time.Time {
	if c.Now == nil {
		return time.Now().UTC()
	}
	return c.Now().UTC()
}

// DeriveKey returns the domain-separated HMAC-SHA256 signing key for the
// first-touch cookie, derived from the server authentication secret. The
// output is independent from the secret itself (never use the raw secret as a
// MAC key) and from other keys derived from the same secret (CSRF, credential
// sealing). An empty or blank secret returns nil so callers fail closed: no
// cookie is emitted or accepted.
func DeriveKey(authSecret string) []byte {
	if strings.TrimSpace(authSecret) == "" {
		return nil
	}
	mac := hmac.New(sha256.New, []byte(authSecret))
	mac.Write([]byte(signKeyDomain))
	return mac.Sum(nil)
}

func signPayload(key, payload []byte) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write(payload)
	return mac.Sum(nil)
}

func decodeCookiePart(part string) ([]byte, error) {
	b, err := base64.RawURLEncoding.Strict().DecodeString(part)
	if err != nil {
		return nil, err
	}
	if base64.RawURLEncoding.EncodeToString(b) != part {
		return nil, errors.New("non-canonical base64url")
	}
	return b, nil
}

// EncodeCookie serializes and signs a FirstTouch into a URL-safe cookie value:
//
//	v1.<base64url(version byte || canonical JSON payload)>.<base64url(hmac-sha256)>
//
// The version byte and payload are signed together with Config.SignKey. The
// JSON payload is base64url-encoded so the cookie value stays within the
// RFC 6265 allowed charset and does not expose raw query text in logs.
func EncodeCookie(t FirstTouch, cfg Config) (string, error) {
	if err := t.Validate(); err != nil {
		return "", err
	}
	if len(cfg.SignKey) == 0 {
		return "", ErrMissingSignKey
	}
	raw, err := json.Marshal(t)
	if err != nil {
		return "", fmt.Errorf("attribution: encode cookie: %w", err)
	}
	payload := make([]byte, 1+len(raw))
	payload[0] = cookieFormatVersion
	copy(payload[1:], raw)
	sig := signPayload(cfg.SignKey, payload)
	val := cookieVersionPrefix + "." +
		base64.RawURLEncoding.EncodeToString(payload) + "." +
		base64.RawURLEncoding.EncodeToString(sig)
	if len(val) > MaxCookieBytes {
		return "", fmt.Errorf("%w: %w: cookie value too large", ErrInvalidCookie, ErrCookieTooLarge)
	}
	return val, nil
}

// Encode is an alias for EncodeCookie.
//
// Deprecated: use EncodeCookie.
func Encode(t FirstTouch, cfg Config) (string, error) { return EncodeCookie(t, cfg) }

// DecodeCookie verifies and parses a signed cookie value produced by
// EncodeCookie. Unsigned/legacy Base64-JSON values, wrong-format or wrong-
// version values, a missing or mismatched signature (constant-time check) and
// whitelist-violating payloads all return an error.
func DecodeCookie(value string, cfg Config) (FirstTouch, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return FirstTouch{}, fmt.Errorf("%w: empty value", ErrInvalidCookie)
	}
	if len(value) > MaxCookieBytes {
		return FirstTouch{}, fmt.Errorf("%w: cookie value too large", ErrInvalidCookie)
	}
	if len(cfg.SignKey) == 0 {
		return FirstTouch{}, ErrMissingSignKey
	}
	parts := strings.Split(value, ".")
	if len(parts) != 3 || parts[0] != cookieVersionPrefix || parts[1] == "" || parts[2] == "" {
		return FirstTouch{}, fmt.Errorf("%w: unsupported cookie format", ErrInvalidCookie)
	}
	payload, err := decodeCookiePart(parts[1])
	if err != nil {
		return FirstTouch{}, fmt.Errorf("%w: payload encoding: %v", ErrInvalidCookie, err)
	}
	sig, err := decodeCookiePart(parts[2])
	if err != nil {
		return FirstTouch{}, fmt.Errorf("%w: signature encoding: %v", ErrInvalidCookie, err)
	}
	if len(sig) != sha256.Size {
		return FirstTouch{}, fmt.Errorf("%w: signature length", ErrInvalidCookie)
	}
	// Constant-time MAC check before touching the untrusted payload.
	if !hmac.Equal(sig, signPayload(cfg.SignKey, payload)) {
		return FirstTouch{}, fmt.Errorf("%w: signature mismatch", ErrInvalidCookie)
	}
	if len(payload) < 2 || payload[0] != cookieFormatVersion {
		return FirstTouch{}, fmt.Errorf("%w: unsupported payload version", ErrInvalidCookie)
	}
	var t FirstTouch
	if err := json.Unmarshal(payload[1:], &t); err != nil {
		return FirstTouch{}, fmt.Errorf("%w: %v", ErrInvalidCookie, err)
	}
	if err := t.Validate(); err != nil {
		return FirstTouch{}, fmt.Errorf("%w: %v", ErrInvalidCookie, err)
	}
	return t, nil
}

// Decode is an alias for DecodeCookie.
//
// Deprecated: use DecodeCookie.
func Decode(value string, cfg Config) (FirstTouch, error) { return DecodeCookie(value, cfg) }

// ReadCookie reads and validates the first-touch cookie with cfg.
//
// Deprecated: use ReadCookieWithConfig (identical behavior; the "WithConfig"
// name is kept as the primary spelling).
func ReadCookie(r *http.Request, cfg Config) (FirstTouch, bool) {
	return ReadCookieWithConfig(r, cfg)
}

// ReadCookieWithConfig reads the named first-touch cookie, validates its
// payload and rejects cookies older than the configured TTL or dated too far
// in the future. Invalid or expired cookies are treated as absent.
func ReadCookieWithConfig(r *http.Request, cfg Config) (FirstTouch, bool) {
	if r == nil {
		return FirstTouch{}, false
	}
	cfg = cfg.normalized()
	if len(cfg.SignKey) == 0 {
		return FirstTouch{}, false
	}
	ck, err := r.Cookie(cfg.CookieName)
	if err != nil || ck == nil || ck.Value == "" {
		return FirstTouch{}, false
	}
	touch, err := DecodeCookie(ck.Value, cfg)
	if err != nil {
		return FirstTouch{}, false
	}
	now := cfg.now()
	if cfg.TTL > 0 && now.Sub(touch.FirstSeenAt) > cfg.TTL {
		return FirstTouch{}, false
	}
	if touch.FirstSeenAt.After(now.Add(clockSkew)) {
		return FirstTouch{}, false
	}
	return touch, true
}

// WriteCookie writes the first-touch cookie with HttpOnly, SameSite (Lax by
// default), Path and TTL from cfg. Secure is taken from cfg.Secure.
func WriteCookie(w http.ResponseWriter, t FirstTouch, cfg Config) error {
	cfg = cfg.normalized()
	return writeCookie(w, t, cfg, cfg.Secure)
}

func writeCookie(w http.ResponseWriter, t FirstTouch, cfg Config, secure bool) error {
	if w == nil {
		return errors.New("attribution: nil response writer")
	}
	cfg = cfg.normalized()
	val, err := EncodeCookie(t, cfg)
	if err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{
		Name:     cfg.CookieName,
		Value:    val,
		Path:     cfg.Path,
		Domain:   cfg.Domain,
		MaxAge:   int(cfg.TTL / time.Second),
		Expires:  cfg.now().Add(cfg.TTL),
		HttpOnly: true,
		Secure:   secure,
		SameSite: cfg.SameSite,
	})
	return nil
}

// ClearCookie expires the first-touch cookie. It is provided for products
// that need an explicit reset; normal capture/backfill never clears the cookie
// so a failed registration write can be retried on the next login.
func ClearCookie(w http.ResponseWriter, cfg Config) {
	if w == nil {
		return
	}
	cfg = cfg.normalized()
	http.SetCookie(w, &http.Cookie{
		Name:     cfg.CookieName,
		Value:    "",
		Path:     cfg.Path,
		Domain:   cfg.Domain,
		MaxAge:   -1,
		Expires:  time.Unix(1, 0).UTC(),
		HttpOnly: true,
		Secure:   cfg.Secure,
		SameSite: cfg.SameSite,
	})
}

type firstTouchCtxKey struct{}

// WithFirstTouch attaches a parsed first-touch record to ctx. The Capture
// middleware and RequestContext middleware are the normal writers; tests and
// non-HTTP callers can seed the same carrier.
func WithFirstTouch(ctx context.Context, t FirstTouch) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, firstTouchCtxKey{}, t)
}

// FirstTouchFrom reads the first-touch record attached to ctx. An empty or
// unattributable record reports false.
func FirstTouchFrom(ctx context.Context) (FirstTouch, bool) {
	if ctx == nil {
		return FirstTouch{}, false
	}
	t, ok := ctx.Value(firstTouchCtxKey{}).(FirstTouch)
	if !ok || t.IsEmpty() {
		return FirstTouch{}, false
	}
	return t, true
}

// RequestContext returns middleware that reads the first-touch cookie for
// matching request paths and attaches the parsed record to the request
// context. With no prefixes it matches /auth/ (the framework identity mount).
// This is how request-bound AfterRegister/AfterLogin hooks receive the
// cookie without any identity-domain changes; admin endpoints under /api/
// stay untouched so admin-created users are not attributed to the admin's
// browser cookie. Without a signing key the middleware is a pass-through: no
// cookie is accepted (fail closed).
func RequestContext(cfg Config, prefixes ...string) func(http.Handler) http.Handler {
	cfg = cfg.normalized()
	if len(cfg.SignKey) == 0 {
		return func(next http.Handler) http.Handler { return next }
	}
	if len(prefixes) == 0 {
		prefixes = []string{"/auth/"}
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r != nil && r.URL != nil && matchesAnyPrefix(r.URL.Path, prefixes) {
				if touch, ok := ReadCookieWithConfig(r, cfg); ok {
					r = r.WithContext(WithFirstTouch(r.Context(), touch))
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

func matchesAnyPrefix(path string, prefixes []string) bool {
	for _, prefix := range prefixes {
		if prefix == "" {
			continue
		}
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	return false
}
