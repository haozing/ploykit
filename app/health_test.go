package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/webx"
)

func TestNewHealthProbes(t *testing.T) {
	ok := func(context.Context) error { return nil }
	fail := func(context.Context) error { return assert.AnError }

	cases := []struct {
		name       string
		ping       func(context.Context) error
		workersOK  bool
		readyCode  int
		wantFailed []string
	}{
		{"all healthy", ok, true, http.StatusOK, nil},
		{"database down", fail, true, http.StatusServiceUnavailable, []string{"db"}},
		{"workers down", ok, false, http.StatusServiceUnavailable, []string{"workers"}},
		{"both down", fail, false, http.StatusServiceUnavailable, []string{"db", "workers"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mux := webx.NewMux()
			mountHealthRoutes(mux, newHealth(tc.ping, func() bool { return tc.workersOK }))

			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
			assert.Equal(t, http.StatusOK, rec.Code, "liveness is always a trivial 200")
			assert.Contains(t, rec.Body.String(), `"ok"`)

			rec = httptest.NewRecorder()
			mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
			assert.Equal(t, tc.readyCode, rec.Code)
			for _, name := range tc.wantFailed {
				assert.Contains(t, rec.Body.String(), `"`+name+`"`)
			}
			if len(tc.wantFailed) == 0 {
				assert.Contains(t, rec.Body.String(), `"ready"`)
			}
		})
	}
}

func TestHealthRoutesRegistered(t *testing.T) {
	mux := webx.NewMux()
	mountHealthRoutes(mux, newHealth(func(context.Context) error { return nil }, func() bool { return true }))
	var paths []string
	for _, r := range mux.Routes() {
		require.NotEmpty(t, r.Method)
		paths = append(paths, r.Method+" "+r.Path)
	}
	assert.ElementsMatch(t, []string{"GET /healthz", "GET /readyz"}, paths)
}
