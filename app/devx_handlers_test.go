package app

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestIndexNowPushHandlerDoesNotLeakTransportError(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("dial tcp 10.1.2.3:443: upstream secret response body")
	})}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	h := indexNowPushHandler("https://example.com", "test-key", client, nil, log)

	r := httptest.NewRequest(http.MethodPost, "/dev/indexnow", strings.NewReader(`{"urls":["/x"]}`))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)

	require.Equal(t, http.StatusBadGateway, w.Code)
	body := w.Body.String()
	assert.Contains(t, body, "E_INDEXNOW_PUSH")
	assert.Contains(t, body, `"urls":1`)
	assert.NotContains(t, body, "dial tcp")
	assert.NotContains(t, body, "10.1.2.3")
	assert.NotContains(t, body, "upstream secret")
}

func TestRedactAttrKeyAware(t *testing.T) {
	assert.Equal(t, "[REDACTED]", redactAttr(nil, slog.String("password", "hunter2")).Value.String())
	assert.Equal(t, "[REDACTED]", redactAttr(nil, slog.String("api_key", "re_123")).Value.String())
	assert.Equal(t, "[REDACTED]", redactAttr(nil, slog.String("x_session_token", "abc")).Value.String())
	assert.Contains(t, redactAttr(nil, slog.String("err", "Bearer abcdefghijklmnopqrstuvwxyz")).Value.String(), "[REDACTED")
}
