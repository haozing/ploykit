package attribution_test

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/attribution"
)

func testSignKey() []byte { return attribution.DeriveKey("test-auth-secret") }

func testCookieConfig() attribution.Config {
	return attribution.Config{
		Now:     func() time.Time { return fixedNow },
		SignKey: testSignKey(),
	}
}

func sampleTouch() attribution.FirstTouch {
	return attribution.FirstTouch{
		Source:       "chatgpt.com",
		Medium:       "referral",
		Campaign:     "geo launch",
		LandingPath:  "/pricing",
		ReferrerHost: "chatgpt.com",
		FirstSeenAt:  fixedNow,
	}
}

func TestDeriveKey(t *testing.T) {
	key := attribution.DeriveKey("server-auth-secret")
	require.Len(t, key, 32, "HMAC-SHA256 key")
	assert.Equal(t, key, attribution.DeriveKey("server-auth-secret"), "deterministic")
	assert.NotEqual(t, key, attribution.DeriveKey("another-auth-secret"), "secret separates keys")
	assert.NotEqual(t, []byte("server-auth-secret"), key, "never the raw secret")
	assert.Nil(t, attribution.DeriveKey(""), "empty secret fails closed")
	assert.Nil(t, attribution.DeriveKey("   "), "blank secret fails closed")
}

func TestCookieEncodeDecodeRoundTrip(t *testing.T) {
	cfg := testCookieConfig()
	touch := sampleTouch()
	val, err := attribution.EncodeCookie(touch, cfg)
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(val, "v1."), "cookie value is versioned")
	assert.Len(t, strings.Split(val, "."), 3, "v1.<payload>.<signature>")
	assert.NotContains(t, val, "chatgpt.com", "cookie payload is encoded, not raw text")

	got, err := attribution.DecodeCookie(val, cfg)
	require.NoError(t, err)
	assert.Equal(t, touch.Source, got.Source)
	assert.Equal(t, touch.Medium, got.Medium)
	assert.Equal(t, touch.Campaign, got.Campaign)
	assert.Equal(t, touch.LandingPath, got.LandingPath)
	assert.Equal(t, touch.ReferrerHost, got.ReferrerHost)
	assert.True(t, got.FirstSeenAt.Equal(touch.FirstSeenAt))

	// Landing-only touch still round-trips through the codec (hooks skip it).
	landingOnly := attribution.FirstTouch{LandingPath: "/", FirstSeenAt: fixedNow}
	val, err = attribution.EncodeCookie(landingOnly, cfg)
	require.NoError(t, err)
	got, err = attribution.DecodeCookie(val, cfg)
	require.NoError(t, err)
	assert.Equal(t, landingOnly.LandingPath, got.LandingPath)
}

func TestCookieDecodeRejectsTamperedValues(t *testing.T) {
	cfg := testCookieConfig()
	val, err := attribution.EncodeCookie(sampleTouch(), cfg)
	require.NoError(t, err)

	for _, bad := range []string{
		"",
		"not-base64!!",
		"aGVsbG8",
		val + "x",
		"v1",
		"v1.",
		"v1..",
		strings.Repeat("A", attribution.MaxCookieBytes+1),
	} {
		_, err := attribution.DecodeCookie(bad, cfg)
		assert.Error(t, err, "value %q should be rejected", bad[:min(len(bad), 20)])
	}

	// Tampered source: payload modified, old signature kept.
	tamperedSource := rewriteSignedPayload(t, val, func(p []byte) []byte {
		return bytes.Replace(p, []byte(`"source":"chatgpt.com"`), []byte(`"source":"evil.com"`), 1)
	})
	require.NotEqual(t, val, tamperedSource)
	_, err = attribution.DecodeCookie(tamperedSource, cfg)
	assert.Error(t, err, "tampered source must fail MAC verification")

	// Tampered first_seen_at: backdating the proof must invalidate the cookie.
	tamperedTime := rewriteSignedPayload(t, val, func(p []byte) []byte {
		return bytes.Replace(p, []byte("2026-12-17T10:30:00Z"), []byte("2026-12-01T10:30:00Z"), 1)
	})
	require.NotEqual(t, val, tamperedTime)
	_, err = attribution.DecodeCookie(tamperedTime, cfg)
	assert.Error(t, err, "tampered first_seen_at must fail MAC verification")

	// Tampered signature bytes.
	parts := strings.Split(val, ".")
	require.Len(t, parts, 3)
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	require.NoError(t, err)
	sig[len(sig)-1] ^= 0x01
	tamperedSig := parts[0] + "." + parts[1] + "." + base64.RawURLEncoding.EncodeToString(sig)
	_, err = attribution.DecodeCookie(tamperedSig, cfg)
	assert.Error(t, err, "tampered signature must be rejected")

	// Tampered version byte with the original signature.
	tamperedVersionPayload := rewriteSignedPayload(t, val, func(p []byte) []byte {
		p[0] = 2
		return p
	})
	_, err = attribution.DecodeCookie(tamperedVersionPayload, cfg)
	assert.Error(t, err, "tampered version byte must be rejected")

	// Version 2 payload validly MAC'd with the right key is still rejected:
	// a version field that the codec does not understand is never accepted.
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	require.NoError(t, err)
	v2Payload := append([]byte(nil), payload...)
	v2Payload[0] = 2
	v2Val := "v1." + base64.RawURLEncoding.EncodeToString(v2Payload) + "." +
		base64.RawURLEncoding.EncodeToString(hmacSHA256(testSignKey(), v2Payload))
	_, err = attribution.DecodeCookie(v2Val, cfg)
	assert.Error(t, err, "unsupported signed payload version must be rejected")

	// Tampered format prefix even with an otherwise valid payload/signature.
	prefixTampered := "v2." + parts[1] + "." + parts[2]
	_, err = attribution.DecodeCookie(prefixTampered, cfg)
	assert.Error(t, err, "unknown format prefix must be rejected")

	// Wrong signing key: same payload/signature shape, different derived key.
	wrongKeyCfg := testCookieConfig()
	wrongKeyCfg.SignKey = attribution.DeriveKey("different-auth-secret")
	_, err = attribution.DecodeCookie(val, wrongKeyCfg)
	assert.Error(t, err, "cookie signed with another key must be rejected")

	// Unsigned legacy format (base64url JSON) is rejected; no fallback.
	legacyJSON, err := json.Marshal(sampleTouch())
	require.NoError(t, err)
	legacy := base64.RawURLEncoding.EncodeToString(legacyJSON)
	_, err = attribution.DecodeCookie(legacy, cfg)
	assert.Error(t, err, "unsigned legacy Base64 JSON cookie must be rejected")

	// A hand-crafted payload containing a disallowed character must fail.
	malicious := `{"source":"<script>alert(1)</script>","first_seen_at":"2026-12-17T10:30:00Z"}`
	encoded := encodeRaw(malicious)
	_, err = attribution.DecodeCookie(encoded, cfg)
	assert.Error(t, err)
}

func TestCookieCodecMissingSignKeyFailsClosed(t *testing.T) {
	noKey := attribution.Config{Now: func() time.Time { return fixedNow }}
	_, err := attribution.EncodeCookie(sampleTouch(), noKey)
	require.ErrorIs(t, err, attribution.ErrMissingSignKey)

	rec := httptest.NewRecorder()
	err = attribution.WriteCookie(rec, sampleTouch(), noKey)
	require.ErrorIs(t, err, attribution.ErrMissingSignKey)
	assert.Empty(t, rec.Result().Cookies(), "no unsigned cookie may be written")

	val, err := attribution.EncodeCookie(sampleTouch(), testCookieConfig())
	require.NoError(t, err)
	_, err = attribution.DecodeCookie(val, noKey)
	require.ErrorIs(t, err, attribution.ErrMissingSignKey)
}

func rewriteSignedPayload(t *testing.T, value string, mutate func([]byte) []byte) string {
	t.Helper()
	parts := strings.Split(value, ".")
	require.Len(t, parts, 3)
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	require.NoError(t, err)
	payload = mutate(append([]byte(nil), payload...))
	return parts[0] + "." + base64.RawURLEncoding.EncodeToString(payload) + "." + parts[2]
}

func hmacSHA256(key, payload []byte) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write(payload)
	return mac.Sum(nil)
}

func encodeRaw(s string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(s))
}

func TestReadCookieWithConfig_ExpiryAndFuture(t *testing.T) {
	cfg := testCookieConfig()
	cfg.TTL = 2 * time.Hour

	val, err := attribution.EncodeCookie(attribution.FirstTouch{Source: "chatgpt.com", FirstSeenAt: fixedNow.Add(-time.Hour)}, cfg)
	require.NoError(t, err)
	r := httptest.NewRequest(http.MethodGet, "https://example.com/", nil)
	r.AddCookie(&http.Cookie{Name: attribution.DefaultCookieName, Value: val})
	got, ok := attribution.ReadCookieWithConfig(r, cfg)
	require.True(t, ok)
	assert.Equal(t, "chatgpt.com", got.Source)

	expiredVal, err := attribution.EncodeCookie(attribution.FirstTouch{Source: "chatgpt.com", FirstSeenAt: fixedNow.Add(-3 * time.Hour)}, cfg)
	require.NoError(t, err)
	r = httptest.NewRequest(http.MethodGet, "https://example.com/", nil)
	r.AddCookie(&http.Cookie{Name: attribution.DefaultCookieName, Value: expiredVal})
	_, ok = attribution.ReadCookieWithConfig(r, cfg)
	assert.False(t, ok, "cookie older than TTL is expired")

	futureVal, err := attribution.EncodeCookie(attribution.FirstTouch{Source: "chatgpt.com", FirstSeenAt: fixedNow.Add(time.Hour)}, cfg)
	require.NoError(t, err)
	r = httptest.NewRequest(http.MethodGet, "https://example.com/", nil)
	r.AddCookie(&http.Cookie{Name: attribution.DefaultCookieName, Value: futureVal})
	_, ok = attribution.ReadCookieWithConfig(r, cfg)
	assert.False(t, ok, "cookie dated far in the future is rejected")

	r = httptest.NewRequest(http.MethodGet, "https://example.com/", nil)
	r.AddCookie(&http.Cookie{Name: attribution.DefaultCookieName, Value: "garbage"})
	_, ok = attribution.ReadCookieWithConfig(r, cfg)
	assert.False(t, ok, "tampered cookie is ignored")
}

func TestWriteCookie_AttributesAndDefaults(t *testing.T) {
	rec := httptest.NewRecorder()
	cfg := attribution.Config{
		TTL:     48 * time.Hour,
		Secure:  true,
		Now:     func() time.Time { return fixedNow },
		SignKey: testSignKey(),
	}
	require.NoError(t, attribution.WriteCookie(rec, sampleTouch(), cfg))

	cookies := rec.Result().Cookies()
	require.Len(t, cookies, 1)
	ck := cookies[0]
	assert.Equal(t, attribution.DefaultCookieName, ck.Name)
	assert.True(t, ck.HttpOnly)
	assert.Equal(t, http.SameSiteLaxMode, ck.SameSite)
	assert.True(t, ck.Secure)
	assert.Equal(t, "/", ck.Path)
	assert.Equal(t, 48*60*60, ck.MaxAge)
	assert.WithinDuration(t, fixedNow.Add(48*time.Hour), ck.Expires, time.Second)

	got, err := attribution.DecodeCookie(ck.Value, cfg)
	require.NoError(t, err)
	assert.Equal(t, "chatgpt.com", got.Source)
}

func TestClearCookie(t *testing.T) {
	rec := httptest.NewRecorder()
	attribution.ClearCookie(rec, attribution.DefaultConfig())
	cookies := rec.Result().Cookies()
	require.Len(t, cookies, 1)
	assert.Equal(t, attribution.DefaultCookieName, cookies[0].Name)
	assert.Equal(t, -1, cookies[0].MaxAge)
	assert.True(t, cookies[0].HttpOnly)
	assert.Equal(t, http.SameSiteLaxMode, cookies[0].SameSite)
}
