package webx

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// aifengkong #3: DecodeJSONKnown keeps strict typing while capturing unknown
// field names for the handler to act on (shadow-field rollout), instead of a
// blind 400.
type knownProbe struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

func TestDecodeJSONKnown(t *testing.T) {
	do := func(body string) ([]string, bool) {
		r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		w := httptest.NewRecorder()
		v, ok := DecodeJSONKnown(w, r, &knownProbe{})
		return v, ok
	}
	t.Run("全部已知字段：unknown 空", func(t *testing.T) {
		v, ok := do(`{"name":"a","count":1}`)
		assert.True(t, ok)
		assert.Empty(t, v)
	})
	t.Run("未知字段被捕获而非 400，排序稳定", func(t *testing.T) {
		v, ok := do(`{"name":"a","extra_z":1,"extra_a":2}`)
		assert.True(t, ok)
		assert.Equal(t, []string{"extra_a", "extra_z"}, v)
	})
	t.Run("类型错误仍然 400（strict 解码先行）", func(t *testing.T) {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"count":"not-an-int"}`))
		v, ok := DecodeJSONKnown(w, r, &knownProbe{})
		assert.False(t, ok)
		assert.Empty(t, v)
		assert.Equal(t, http.StatusBadRequest, w.Code)
	})
	t.Run("坏 JSON 仍然 400", func(t *testing.T) {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{`))
		_, ok := DecodeJSONKnown(w, r, &knownProbe{})
		assert.False(t, ok)
		assert.Equal(t, http.StatusBadRequest, w.Code)
	})
	t.Run("尾随数据仍然 400", func(t *testing.T) {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"name":"a"} {"x":1}`))
		_, ok := DecodeJSONKnown(w, r, &knownProbe{})
		assert.False(t, ok)
		assert.Equal(t, http.StatusBadRequest, w.Code)
	})
}

// loginRequest stands in for any handler's request struct: its Go type name
// is exactly what the raw encoding/json error used to expose.
type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
	Items    []struct {
		Count int `json:"count"`
	} `json:"items"`
}

// failingReader fails on the first read, with an error that carries an
// internal address — the kind of text that must never reach the client.
type failingReader struct{}

func (failingReader) Read([]byte) (int, error) {
	return 0, errors.New("read tcp 10.0.0.5:8090->10.0.0.9:51000: connection reset by peer")
}

// The decode error detail is client-facing (@ploykit/ui renders `details`
// verbatim) and used to be encoding/json's raw error, which is assembled from
// the destination's Go type names — every malformed request doubled as a probe
// for server internals (zhanoo.com walkthrough, 2026-12-13: POST /auth/login
// answered "cannot unmarshal number into Go struct field .password"). The
// detail must describe the mistake in JSON terms only.
func TestDecodeErrorDetailIsClientSafe(t *testing.T) {
	cases := []struct {
		name   string
		body   string
		status int
		code   string
		detail string
	}{
		{
			name:   "number into string field",
			body:   `{"email":"a@b.c","password":12345}`,
			status: http.StatusBadRequest,
			code:   "E_BAD_JSON",
			detail: `field "password": expected string, got number`,
		},
		{
			name:   "string into number field",
			body:   `{"items":[{"count":"not-an-int"}]}`,
			status: http.StatusBadRequest,
			code:   "E_BAD_JSON",
			detail: `expected number, got string`, // asserted as a suffix: the path format is the decoder's
		},
		{
			name:   "array into object",
			body:   `[{"email":"a@b.c"}]`,
			status: http.StatusBadRequest,
			code:   "E_BAD_JSON",
			detail: `expected object, got array`,
		},
		{
			name:   "unknown field (strict decoding)",
			body:   `{"email":"a@b.c","extra":1}`,
			status: http.StatusBadRequest,
			code:   "E_BAD_JSON",
			detail: `unknown field "extra"`,
		},
		{
			name:   "truncated body",
			body:   `{"email":`,
			status: http.StatusBadRequest,
			code:   "E_BAD_JSON",
			detail: "unexpected end of JSON input",
		},
		{
			name:   "syntax error keeps the position message",
			body:   `{x`,
			status: http.StatusBadRequest,
			code:   "E_BAD_JSON",
			detail: "invalid character 'x' looking for beginning of object key string",
		},
		{
			name:   "empty body",
			body:   ``,
			status: http.StatusBadRequest,
			code:   "E_BAD_JSON",
			detail: "empty request body",
		},
		{
			name:   "trailing data",
			body:   `{"email":"a@b.c"} {"x":1}`,
			status: http.StatusBadRequest,
			code:   "E_BAD_JSON",
			detail: "trailing data",
		},
	}

	decode := func(t *testing.T, body string) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/auth/login", strings.NewReader(body))
		assert.False(t, DecodeJSON(w, r, &loginRequest{}))
		return w
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := decode(t, tc.body)
			assert.Equal(t, tc.status, w.Code)

			var body ErrorBody
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
			assert.Equal(t, tc.code, body.Code)
			detail, _ := body.Details.(string)
			if strings.HasPrefix(tc.detail, "expected ") && !strings.HasPrefix(tc.detail, "field ") {
				// No top-level field name: compare the kind words only.
				assert.True(t, strings.HasSuffix(detail, tc.detail), "detail %q should end with %q", detail, tc.detail)
			} else {
				assert.Equal(t, tc.detail, detail)
			}
		})
	}

	t.Run("nested path names the JSON keys the client sent", func(t *testing.T) {
		w := decode(t, `{"items":[{"count":"not-an-int"}]}`)
		var body ErrorBody
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
		detail, _ := body.Details.(string)
		assert.Contains(t, detail, "items")
		assert.Contains(t, detail, "count")
	})

	t.Run("no Go type name or package-qualified type reaches the client", func(t *testing.T) {
		for _, tc := range cases {
			w := decode(t, tc.body)
			raw := w.Body.String()
			for _, leak := range []string{"Go struct field", "loginRequest", "of type", `"json:`} {
				assert.NotContains(t, raw, leak, "%s: response leaks %q: %s", tc.name, leak, raw)
			}
		}
	})

	t.Run("DecodeJSONKnown reports the same client-safe detail", func(t *testing.T) {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"name":"a","count":"not-an-int"}`))
		unknown, ok := DecodeJSONKnown(w, r, &knownProbe{})
		assert.False(t, ok)
		assert.Empty(t, unknown)
		var body ErrorBody
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
		assert.Equal(t, "E_BAD_JSON", body.Code)
		assert.Equal(t, `field "count": expected number, got string`, body.Details)
	})
}

func TestDecodeErrorDetail_RedactedEdgeCases(t *testing.T) {
	t.Run("body read failure: fixed sentence, never the transport error", func(t *testing.T) {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/", failingReader{})
		assert.False(t, DecodeJSON(w, r, &loginRequest{}))

		var body ErrorBody
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
		assert.Equal(t, http.StatusBadRequest, w.Code)
		assert.Equal(t, "E_BAD_JSON", body.Code)
		assert.Equal(t, "request body could not be read", body.Details)
		assert.NotContains(t, w.Body.String(), "10.0.0.5")
	})

	t.Run("over the body limit: 413 names the limit in bytes", func(t *testing.T) {
		h := BodyLimit(1 << 10)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var p loginRequest
			if !DecodeJSON(w, r, &p) {
				return
			}
			WriteJSON(w, http.StatusOK, p)
		}))
		big := `{"email":"` + strings.Repeat("x", 4<<10) + `"}`
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(big)))

		var body ErrorBody
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
		assert.Equal(t, http.StatusRequestEntityTooLarge, rec.Code)
		assert.Equal(t, CodePayloadTooLarge, body.Code)
		assert.Equal(t, "request body too large (limit 1024 bytes)", body.Details)
	})
}
