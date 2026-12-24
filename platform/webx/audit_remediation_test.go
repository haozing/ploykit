package webx

import (
	"bufio"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// --- 24-webx-1-04 / 24-webx-1-05: gzip Content-Type sniff, status gating, Hijack ---

func TestGzipSniffWritesContentType(t *testing.T) {
	body := "<html><body>" + strings.Repeat("hello ", 100) + "</body></html>"
	w := gzipRoundtrip(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, body)
	}), "gzip")
	assert.Equal(t, "gzip", w.Header().Get("Content-Encoding"))
	assert.NotEmpty(t, w.Header().Get("Content-Type"), "sniffed Content-Type must be written before CE skips stdlib sniffing")
	assert.True(t, strings.HasPrefix(w.Header().Get("Content-Type"), "text/html"))
}

func TestGzipSkipsNoBodyStatuses(t *testing.T) {
	for _, code := range []int{http.StatusNoContent, http.StatusNotModified} {
		w := gzipRoundtrip(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(code)
		}), "gzip")
		assert.Empty(t, w.Header().Get("Content-Encoding"), "status %d must not be gzip-encoded", code)
		assert.Contains(t, w.Header().Get("Vary"), "Accept-Encoding")
	}
}

type fakeHijacker struct {
	http.ResponseWriter
	hijacked bool
}

func (f *fakeHijacker) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	f.hijacked = true
	return nil, nil, nil
}

func TestGzipImplementsHijacker(t *testing.T) {
	var _ http.Hijacker = (*gzipResponseWriter)(nil)
	fw := &fakeHijacker{ResponseWriter: httptest.NewRecorder()}
	gw := &gzipResponseWriter{ResponseWriter: fw}
	_, _, err := gw.Hijack()
	require.NoError(t, err)
	assert.True(t, fw.hijacked)

	gw.on = true // encoding already started: refuse
	_, _, err = gw.Hijack()
	assert.Error(t, err)
}

// --- 24-webx-1-06 / 24-webx-1-07: CSRF MaxAge, key fail-fast, empty prefix ---

func TestCSRFNegativeMaxAgeIsSessionCookie(t *testing.T) {
	key := make([]byte, 32)
	h := CSRFConditional(&CSRFConfig{Key: key, MaxAge: -1}, false)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/config", nil))
	var cookie *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == "ploykit_csrf" {
			cookie = c
		}
	}
	require.NotNil(t, cookie)
	assert.Equal(t, 0, cookie.MaxAge, "negative MaxAge must produce a session cookie")
	assert.True(t, cookie.Expires.IsZero())
}

func TestCSRFEmptyKeyAndNilConfigPanic(t *testing.T) {
	assert.Panics(t, func() { CSRFConditional(nil, false) })
	assert.Panics(t, func() { CSRFConditional(&CSRFConfig{}, false) })
	assert.Panics(t, func() { CSRFConditional(&CSRFConfig{Key: make([]byte, 16)}, false) })
}

func TestCSRFEmptyExemptPrefixDoesNotBypass(t *testing.T) {
	key := make([]byte, 32)
	reached := false
	h := CSRFConditional(&CSRFConfig{Key: key, ExemptPrefixes: []string{""}}, false)(
		http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			reached = true
			w.WriteHeader(http.StatusOK)
		}))
	req := httptest.NewRequest(http.MethodPost, "/api/write", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	assert.False(t, reached, "empty exempt prefix must not skip CSRF")
	assert.Equal(t, http.StatusForbidden, rec.Code)
}

// --- 24-webx-1-08: client metadata bounded/sanitized ---

func TestClientMetadataSanitizesHeaders(t *testing.T) {
	var platform, version, osName string
	h := ClientMetadata()(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		platform, version, osName = ClientMetadataFrom(r.Context())
		w.WriteHeader(http.StatusOK)
	}))
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set(HeaderClientPlatform, strings.Repeat("p", 200))
	req.Header.Set(HeaderClientVersion, "1.0\x00\nmalicious")
	req.Header.Set(HeaderClientOS, strings.Repeat("os", 200))
	h.ServeHTTP(httptest.NewRecorder(), req)

	assert.Len(t, platform, maxClientPlatformLen)
	assert.Len(t, osName, maxClientOSLen)
	assert.Equal(t, "1.0malicious", version, "control characters must be stripped")
}

// --- 24-webx-1-09: Authenticate nil store + stable error message ---

func TestAuthenticateNilPATStoreDoesNotPanic(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "Bearer tk_abc")
	rec, reached := doAuth(t, &fakeSessions{}, nil, req)
	assert.False(t, reached)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
}

func TestAuthenticateBackendErrorMessageEnglish(t *testing.T) {
	w, _ := doAuth(t, &fakeSessions{verifyErr: errTest}, &fakePATs{}, reqWithCookie("tk_auth", "tok"))
	assert.Equal(t, http.StatusServiceUnavailable, w.Code)
	assert.Contains(t, w.Body.String(), "authentication service unavailable")
}

// --- 24-webx-1-12: Retry-After rounds up ---

func TestWriteErrRetryAfterRoundsUp(t *testing.T) {
	rec := httptest.NewRecorder()
	WriteErr(rec, NewRateLimitedRetry("slow down", 1500*time.Millisecond))
	assert.Equal(t, "2", rec.Header().Get("Retry-After"))

	rec = httptest.NewRecorder()
	WriteErr(rec, NewRateLimitedRetry("slow down", 90*time.Second))
	assert.Equal(t, "90", rec.Header().Get("Retry-After"))
}

// --- 25-webx-2-03: Svix empty key ---

func TestSvixEmptySecretCannotVerifyForgedSignature(t *testing.T) {
	msgID, ts := "msg_1", strconv.FormatInt(time.Now().Unix(), 10)
	body := []byte(`{"x":1}`)
	mac := hmac.New(sha256.New, []byte{})
	mac.Write([]byte(msgID + "." + ts + "."))
	mac.Write(body)
	forged := "v1," + base64.StdEncoding.EncodeToString(mac.Sum(nil))
	assert.False(t, svixVerifyAt("", msgID, ts, forged, body, time.Now()))
	assert.False(t, svixVerifyAt("whsec_", msgID, ts, forged, body, time.Now()))
}

// --- 25-webx-2-06: response encoding before status ---

func TestWriteJSONAndWriteErrorEncodeBeforeStatus(t *testing.T) {
	rec := httptest.NewRecorder()
	WriteJSON(rec, http.StatusOK, map[string]any{"bad": math.NaN()})
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	assert.Contains(t, rec.Body.String(), "E_INTERNAL")

	rec = httptest.NewRecorder()
	WriteError(rec, http.StatusBadRequest, "E_BAD", "bad", map[string]any{"bad": math.Inf(1)})
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	var body ErrorBody
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	assert.Equal(t, "E_BAD", body.Code)
}

// --- 25-webx-2-09: strict decoding edges ---

func TestDecodeJSONRejectsTrailingClosers(t *testing.T) {
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var dst map[string]string
		if !DecodeJSON(w, r, &dst) {
			return
		}
		WriteJSON(w, http.StatusOK, dst)
	})
	for _, body := range []string{`{"data":"a"}]`, `{"data":"a"}}`, `{"data":"a"}   ]`} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		h.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusBadRequest, rec.Code, "body %q", body)
		assert.Contains(t, rec.Body.String(), "trailing data")
	}
}

func TestDecodeJSONKnownArrayAndCaseInsensitiveFields(t *testing.T) {
	type probe struct {
		Name string `json:"name"`
	}
	t.Run("top-level array destination", func(t *testing.T) {
		var dst []string
		rec := httptest.NewRecorder()
		unknown, ok := DecodeJSONKnown(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`["a","b"]`)), &dst)
		require.True(t, ok, "valid array must decode: %s", rec.Body.String())
		assert.Equal(t, []string{"a", "b"}, dst)
		assert.Empty(t, unknown)
	})
	t.Run("case-variant known field not reported unknown", func(t *testing.T) {
		var dst probe
		rec := httptest.NewRecorder()
		unknown, ok := DecodeJSONKnown(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"Name":"applied","extra":1}`)), &dst)
		require.True(t, ok)
		assert.Equal(t, "applied", dst.Name)
		assert.Equal(t, []string{"extra"}, unknown)
	})
}

// --- 25-webx-2-10: pagination overflow ---

func TestPaginationOffsetCannotOverflow(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/items?pageNum="+strconv.Itoa(math.MaxInt)+"&pageSize=100", nil)
	p := ParsePagination(r, 0, 0)
	assert.Equal(t, MaxPageNum, p.PageNum)
	assert.GreaterOrEqual(t, p.Offset(), 0)
	assert.Equal(t, math.MaxInt, Pagination{PageNum: math.MaxInt, PageSize: 100}.Offset())
}

// --- 25-webx-2-12: Precompressed conditional GET + Accept-Encoding edge ---

func TestPrecompressedConditionalAndAcceptEncodingEdges(t *testing.T) {
	mod := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	fsys := fstest.MapFS{
		"assets/app.js":    {Data: []byte("plain"), ModTime: mod},
		"assets/app.js.br": {Data: []byte("BR"), ModTime: mod},
	}
	h := Precompressed(fsys)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	req := httptest.NewRequest(http.MethodGet, "/assets/app.js", nil)
	req.Header.Set("Accept-Encoding", "br")
	req.Header.Set("If-Modified-Since", mod.Add(time.Hour).Format(http.TimeFormat))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusNotModified, rec.Code)
	assert.Equal(t, "br", rec.Header().Get("Content-Encoding"))
	assert.Empty(t, rec.Body.String())

	assert.False(t, acceptsBrotli("br, br;q=0"))
	assert.False(t, acceptsBrotli("br;q=bogus"))
	assert.False(t, acceptsBrotli("br;q=2"))
	assert.True(t, acceptsBrotli("br;q=0.5"))
}

// --- 25-webx-2-13: bare IP trusted proxies ---

func TestParseTrustedProxiesBareIPAndCIDR(t *testing.T) {
	nets := ParseTrustedProxies("127.0.0.1, ::1, 10.0.0.0/8")
	require.Len(t, nets, 3)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "127.0.0.1:1234"
	req.Header.Set("X-Forwarded-For", "203.0.113.9")
	assert.Equal(t, "203.0.113.9", ClientIP(req, nets...))
}

// --- 25-webx-2-14: RequireTransportKind message and validation ---

func TestRequireTransportKindErrorNamesAllowedNotPresented(t *testing.T) {
	cfg := &AuthConfig{CookieName: "tk_auth"}
	h := RequireTransportKind(cfg, TransportBearer)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, reqWithCookie("tk_auth", "sess"))
	assert.Equal(t, http.StatusForbidden, rec.Code)
	assert.Contains(t, rec.Body.String(), "requires transport bearer; got session_cookie")

	assert.Panics(t, func() { RequireTransportKind(cfg, TransportNone) })
	assert.Panics(t, func() { RequireTransportKind(cfg, TransportMixed) })
	assert.Panics(t, func() { RequireTransportKind(cfg) })
}

// --- 25-webx-2-15: Request ID sanitization ---

func TestRequestIDRejectsOversizedAndControlValues(t *testing.T) {
	mw := RequestIDMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.True(t, validRequestID(RequestIDFromCtx(r.Context())))
		assert.True(t, validRequestID(w.Header().Get(HeaderRequestID)))
	}))
	for _, bad := range []string{strings.Repeat("a", 200), "bad\x01id", "has space"} {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Header.Set(HeaderRequestID, bad)
		rec := httptest.NewRecorder()
		mw.ServeHTTP(rec, req)
		assert.NotEqual(t, bad, rec.Header().Get(HeaderRequestID))
	}
}

// --- 25-webx-2-08: RequireWorkspaceScope target resolution ---

func TestRequireWorkspaceScopeTargetSources(t *testing.T) {
	h := RequireWorkspaceScope()(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	pat := patPrincipal(nil, []string{"ws-1"}, "")
	withPAT := func(r *http.Request) *http.Request {
		return r.WithContext(WithPrincipal(r.Context(), pat))
	}

	// Path value target in scope → 200.
	mux := http.NewServeMux()
	mux.Handle("GET /api/workspaces/{workspaceId}/items", h)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, withPAT(httptest.NewRequest(http.MethodGet, "/api/workspaces/ws-1/items", nil)))
	assert.Equal(t, http.StatusOK, rec.Code)

	// GET query target out of scope → 403.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, withPAT(httptest.NewRequest(http.MethodGet, "/api/items?workspace_id=ws-2", nil)))
	assert.Equal(t, http.StatusForbidden, rec.Code)

	// Explicit header target wins over an allowed Principal.WorkspaceID.
	pinned := patPrincipal(nil, []string{"ws-1"}, "ws-1")
	req := httptest.NewRequest(http.MethodPost, "/api/items", nil)
	req.Header.Set("X-Workspace-Id", "ws-2")
	req = req.WithContext(WithPrincipal(req.Context(), pinned))
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusForbidden, rec.Code)
}

var errTest = &testError{}

type testError struct{}

func (*testError) Error() string { return "db down" }
