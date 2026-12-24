package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/webx"
)

// TestMountAcquisitionAdmin verifies the wiring helper registers
// GET /api/admin/acquisition and applies the framework platform-admin guard
// (anonymous/non-admin/impersonated/PAT requests are rejected before the
// handler touches the database).
func TestMountAcquisitionAdmin(t *testing.T) {
	mux := webx.NewMux()
	mountAcquisitionAdmin(mux, nil, nil)

	var found bool
	for _, r := range mux.Routes() {
		if r.Method == http.MethodGet && r.Path == "/api/admin/acquisition" {
			found = true
		}
	}
	require.True(t, found, "GET /api/admin/acquisition must be mounted")

	cases := []struct {
		name       string
		principal  *webx.Principal
		wantStatus int
		wantMsg    string
	}{
		{
			name:       "anonymous 401",
			principal:  nil,
			wantStatus: http.StatusUnauthorized,
			wantMsg:    "authentication required",
		},
		{
			name:       "non-admin 403",
			principal:  &webx.Principal{UserID: "u1", Source: webx.SourceSession},
			wantStatus: http.StatusForbidden,
			wantMsg:    "platform admin required",
		},
		{
			name: "impersonated admin 403",
			principal: &webx.Principal{
				UserID: "u1", IsPlatformAdmin: true, Source: webx.SourceSession, ImpersonatedBy: "op",
			},
			wantStatus: http.StatusForbidden,
			wantMsg:    "admin API is not available to impersonated sessions",
		},
		{
			name: "admin PAT 403",
			principal: &webx.Principal{
				UserID: "op", IsPlatformAdmin: true, Source: webx.SourcePAT,
			},
			wantStatus: http.StatusForbidden,
			wantMsg:    "personal access tokens are not accepted on the admin API; use a browser session",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/api/admin/acquisition?days=30", nil)
			if tc.principal != nil {
				r = r.WithContext(webx.WithPrincipal(r.Context(), tc.principal))
			}
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, r)
			assert.Equal(t, tc.wantStatus, w.Code)
			var body webx.ErrorBody
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
			assert.Equal(t, tc.wantMsg, body.Message)
		})
	}

	t.Run("admin session reaches handler (nil pool degrades to 500, not 401/403)", func(t *testing.T) {
		r := httptest.NewRequest(http.MethodGet, "/api/admin/acquisition?days=30", nil)
		r = r.WithContext(webx.WithPrincipal(r.Context(), &webx.Principal{
			UserID: "op", IsPlatformAdmin: true, Source: webx.SourceSession,
		}))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		assert.Equal(t, http.StatusInternalServerError, w.Code)
	})
}
