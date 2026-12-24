package attribution_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/attribution"
)

var fixedNow = time.Date(2026, 12, 17, 10, 30, 0, 0, time.UTC)

func TestParseRequest_UTMAndReferrer(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet,
		"https://example.com/landing?utm_source=chatgpt.com&utm_medium=ai&utm_campaign=spring%20sale&utm_term=geo&utm_content=cta&gclid=abc_123",
		nil)
	r.Header.Set("Referer", "https://www.google.com/search?q=secret-query&token=xyz")

	touch, ok := attribution.ParseRequest(r, fixedNow)
	require.True(t, ok)
	assert.Equal(t, "chatgpt.com", touch.Source)
	assert.Equal(t, "ai", touch.Medium)
	assert.Equal(t, "spring sale", touch.Campaign)
	assert.Equal(t, "geo", touch.Term)
	assert.Equal(t, "cta", touch.Content)
	assert.Equal(t, "abc_123", touch.GCLID)
	assert.Equal(t, "/landing", touch.LandingPath)
	assert.Equal(t, "www.google.com", touch.ReferrerHost)
	assert.True(t, touch.FirstSeenAt.Equal(fixedNow))
	assert.False(t, touch.IsEmpty())
	// Only the referrer hostname is kept, never its path/query.
	assert.NotContains(t, touch.ReferrerHost, "secret-query")
	assert.NotContains(t, touch.LandingPath, "utm_source")
}

func TestParseRequest_ChatGPTSourceWithoutReferer(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "https://example.com/pricing?utm_source=chatgpt.com&utm_medium=referral", nil)
	touch, ok := attribution.ParseRequest(r, fixedNow)
	require.True(t, ok, "utm_source=chatgpt.com with no Referer must be captured")
	assert.Equal(t, "chatgpt.com", touch.Source)
	assert.Equal(t, "referral", touch.Medium)
	assert.Empty(t, touch.ReferrerHost)
	assert.Equal(t, "/pricing", touch.LandingPath)
}

func TestParseRequest_RefererOnly(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "https://example.com/posts/1", nil)
	r.Header.Set("Referer", "https://news.ycombinator.com/item?id=123")

	touch, ok := attribution.ParseRequest(r, fixedNow)
	require.True(t, ok)
	assert.Empty(t, touch.Source)
	assert.Equal(t, "news.ycombinator.com", touch.ReferrerHost)
	assert.Equal(t, "/posts/1", touch.LandingPath)
}

func TestParseRequest_SameOriginRefererIgnored(t *testing.T) {
	// Internal navigation must not be recorded as an external referrer.
	r := httptest.NewRequest(http.MethodGet, "https://example.com/signup", nil)
	r.Header.Set("Referer", "https://example.com/pricing")
	_, ok := attribution.ParseRequest(r, fixedNow)
	assert.False(t, ok)

	r = httptest.NewRequest(http.MethodGet, "https://example.com/signup?utm_source=chatgpt.com", nil)
	r.Header.Set("Referer", "https://example.com/pricing")
	touch, ok := attribution.ParseRequest(r, fixedNow)
	require.True(t, ok)
	assert.Equal(t, "chatgpt.com", touch.Source)
	assert.Empty(t, touch.ReferrerHost)
}

func TestParseRequest_Encoding(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet,
		"https://example.com/p?utm_source=chat%67pt.com&utm_campaign=spring+launch&utm_term=a%2Fb", nil)
	touch, ok := attribution.ParseRequest(r, fixedNow)
	require.True(t, ok)
	assert.Equal(t, "chatgpt.com", touch.Source, "percent-encoded value must be decoded")
	assert.Equal(t, "spring launch", touch.Campaign, "plus sign decodes as space in queries")
	assert.Equal(t, "a/b", touch.Term)
}

func TestParseRequest_Empty(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "https://example.com/", nil)
	touch, ok := attribution.ParseRequest(r, fixedNow)
	assert.False(t, ok)
	assert.True(t, touch.IsEmpty())
	assert.True(t, touch.FirstSeenAt.IsZero())
}

func TestParseRequest_MaliciousInputRejected(t *testing.T) {
	cases := []struct {
		name   string
		target string
		ref    string
	}{
		{"script tag", "/?utm_source=%3Cscript%3Ealert(1)%3C/script%3E", ""},
		{"attribute break", `/?utm_source=%22%20onload=alert(1)&utm_campaign=%27%3B%20DROP%20TABLE%20x%3B--`, ""},
		{"javascript referer", "/", "javascript:alert(1)"},
		{"referer userinfo", "/", "https://evil.com@chatgpt.com/path"},
		{"control chars", "/?utm_source=chatgpt%0A.com", ""},
		{"overlong source", "/?utm_source=" + strings.Repeat("a", attribution.MaxValueLen+1), ""},
		{"overlong referer", "/", "https://" + strings.Repeat("a", attribution.MaxReferrerHostLen+1) + ".com/"},
		{"bad percent encoding", "/?utm_source=%ZZ&utm_medium=%ZZ", ""},
		{"backslash referer", "/", `https://example.com\evil`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "https://example.com"+tc.target, nil)
			if tc.ref != "" {
				r.Header.Set("Referer", tc.ref)
			}
			touch, ok := attribution.ParseRequest(r, fixedNow)
			assert.False(t, ok, "malicious input must not produce an attributable touch")
			assert.True(t, touch.IsEmpty())
		})
	}

	// Mixed request: invalid fields are dropped while a valid field survives.
	r := httptest.NewRequest(http.MethodGet,
		"https://example.com/p?utm_source=chatgpt.com&utm_campaign=%3Cscript%3E&utm_term="+strings.Repeat("x", attribution.MaxValueLen+5), nil)
	r.Header.Set("Referer", "javascript:alert(1)")
	touch, ok := attribution.ParseRequest(r, fixedNow)
	require.True(t, ok)
	assert.Equal(t, "chatgpt.com", touch.Source)
	assert.Empty(t, touch.Campaign, "invalid campaign must be dropped")
	assert.Empty(t, touch.Term, "overlong term must be dropped")
	assert.Empty(t, touch.ReferrerHost, "non-http referrer must be dropped")
}

func TestParseRequest_LandingPathDropsQueryAndFragment(t *testing.T) {
	q := url.Values{}
	q.Set("utm_source", "chatgpt.com")
	touch, ok := attribution.ParseValues(q, "", "/pricing?token=secret#frag", "example.com", fixedNow)
	require.True(t, ok)
	assert.Equal(t, "/pricing", touch.LandingPath)

	if _, ok := attribution.ParseValues(q, "", "relative/path", "example.com", fixedNow); !ok {
		t.Fatal("source should still be parsed")
	}
	touch, _ = attribution.ParseValues(q, "", "/pricing?secret=1", "example.com", fixedNow)
	assert.NotContains(t, touch.LandingPath, "secret")
}

func TestParseRequest_NormalizesRefererHostOnly(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "https://example.com/p?utm_source=x", nil)
	r.Header.Set("Referer", "HTTPS://WWW.Example.COM.:8443/path?q=1")
	touch, ok := attribution.ParseRequest(r, fixedNow)
	require.True(t, ok)
	assert.Equal(t, "www.example.com", touch.ReferrerHost)
}

func TestFirstTouchValidate(t *testing.T) {
	valid := attribution.FirstTouch{Source: "chatgpt.com", Medium: "referral", FirstSeenAt: fixedNow}
	require.NoError(t, valid.Validate())
	assert.NoError(t, (attribution.FirstTouch{LandingPath: "/pricing", FirstSeenAt: fixedNow}).Validate())

	bad := []attribution.FirstTouch{
		{Source: "bad<script>", FirstSeenAt: fixedNow},
		{Source: strings.Repeat("a", attribution.MaxValueLen+1), FirstSeenAt: fixedNow},
		{GCLID: strings.Repeat("g", attribution.MaxGCLIDLen+1), FirstSeenAt: fixedNow},
		{LandingPath: "no-leading-slash", FirstSeenAt: fixedNow},
		{LandingPath: "/has?query", FirstSeenAt: fixedNow},
		{ReferrerHost: "Bad Host", FirstSeenAt: fixedNow},
		{Source: "chatgpt.com"},
	}
	for i, tc := range bad {
		assert.Error(t, tc.Validate(), "case %d should fail validation", i)
	}
}
