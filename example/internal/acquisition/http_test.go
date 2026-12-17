package acquisition

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/webx"
)

type fakeQuerier struct {
	rows   []SourceRow
	err    error
	window Window
	calls  int
}

func (f *fakeQuerier) AcquisitionRows(_ context.Context, window Window) ([]SourceRow, error) {
	f.calls++
	f.window = window
	return f.rows, f.err
}

func newAcqRequest(t *testing.T, query string) *http.Request {
	t.Helper()
	target := "/api/admin/acquisition"
	if query != "" {
		target += "?" + query
	}
	return httptest.NewRequest(http.MethodGet, target, nil)
}

func TestHandler_DefaultDaysAndResponseMapping(t *testing.T) {
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	fake := &fakeQuerier{rows: []SourceRow{
		{Source: "google.com", Medium: "cpc", Registrations: 1},
		{
			Source: "chatgpt.com", Medium: "ai",
			Registrations: 2, PATUsers: 1, MCPActiveUsers: 1, PaidUsers: 1,
			Revenue: []RevenueRow{{Currency: "USD", AmountMinor: 4998, PaidOrders: 2}},
		},
	}}
	h := &Handler{Querier: fake, Now: func() time.Time { return now }}

	w := httptest.NewRecorder()
	h.ServeHTTP(w, newAcqRequest(t, ""))
	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "application/json; charset=utf-8", w.Header().Get("Content-Type"))

	// Default days = 30; window passed to the querier is rolling UTC.
	assert.Equal(t, 1, fake.calls)
	assert.Equal(t, DefaultDays, fake.window.Days)
	assert.Equal(t, now, fake.window.End)
	assert.Equal(t, now.Add(-30*24*time.Hour), fake.window.Start)

	var body struct {
		Window Window `json:"window"`
		Policy Policy `json:"policy"`
		Rows   []struct {
			Source         string       `json:"source"`
			Medium         string       `json:"medium"`
			Registrations  int64        `json:"registrations"`
			PATUsers       int64        `json:"pat_users"`
			MCPActiveUsers int64        `json:"mcp_active_users"`
			PaidUsers      int64        `json:"paid_users"`
			Revenue        []RevenueRow `json:"revenue"`
		} `json:"rows"`
		Totals Totals `json:"totals"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	assert.Equal(t, 30, body.Window.Days)
	assert.True(t, body.Window.Start.Equal(now.Add(-30*24*time.Hour)))
	assert.True(t, body.Window.End.Equal(now))

	require.Len(t, body.Rows, 2, "response rows must be sorted by source/medium")
	assert.Equal(t, "chatgpt.com", body.Rows[0].Source)
	assert.Equal(t, "ai", body.Rows[0].Medium)
	assert.Equal(t, int64(2), body.Rows[0].Registrations)
	assert.Equal(t, int64(1), body.Rows[0].PATUsers)
	assert.Equal(t, int64(1), body.Rows[0].MCPActiveUsers)
	assert.Equal(t, int64(1), body.Rows[0].PaidUsers)
	assert.Equal(t, []RevenueRow{{Currency: "USD", AmountMinor: 4998, PaidOrders: 2}}, body.Rows[0].Revenue)
	assert.JSONEq(t, `[]`, string(mustJSON(t, body.Rows[1].Revenue)), "missing revenue must serialize as []")

	assert.Equal(t, int64(3), body.Totals.Registrations)
	assert.Equal(t, int64(1), body.Totals.PATUsers)
	assert.Equal(t, []RevenueRow{{Currency: "USD", AmountMinor: 4998, PaidOrders: 2}}, body.Totals.Revenue)
	assert.Equal(t, []string{"subscription", "credit_pack"}, body.Policy.RevenueIncludedPurposes)
	assert.Equal(t, []string{"metered_overage"}, body.Policy.RevenueExcludedPurposes)
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	require.NoError(t, err)
	return b
}

func TestHandler_DaysValidation(t *testing.T) {
	for _, tc := range []struct {
		query string
		want  int
	}{
		{"days=1", 1},
		{"days=365", 365},
		{"days=30", 30},
	} {
		t.Run(tc.query, func(t *testing.T) {
			now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
			fake := &fakeQuerier{}
			h := &Handler{Querier: fake, Now: func() time.Time { return now }}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, newAcqRequest(t, tc.query))
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			assert.Equal(t, tc.want, fake.window.Days)
			assert.Equal(t, now.Add(-time.Duration(tc.want)*24*time.Hour), fake.window.Start)
			assert.Equal(t, now, fake.window.End)
		})
	}

	for _, tc := range []struct{ name, query string }{
		{"zero", "days=0"},
		{"negative", "days=-1"},
		{"too large", "days=366"},
		{"not integer", "days=abc"},
		{"fraction", "days=1.5"},
	} {
		t.Run("invalid "+tc.name, func(t *testing.T) {
			fake := &fakeQuerier{}
			h := &Handler{Querier: fake}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, newAcqRequest(t, tc.query))
			assert.Equal(t, http.StatusBadRequest, w.Code)
			assert.Equal(t, 0, fake.calls, "invalid days must not hit the database")

			var body webx.ErrorBody
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
			assert.Equal(t, webx.CodeValidation, body.Code)
			assert.Equal(t, ErrInvalidDays.Error(), body.Message)
		})
	}
}

func TestHandler_QueryErrorIsStableInternal(t *testing.T) {
	fake := &fakeQuerier{err: errors.New("pq: password authentication failed for secret-user")}
	h := &Handler{Querier: fake}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, newAcqRequest(t, "days=7"))
	assert.Equal(t, http.StatusInternalServerError, w.Code)
	assert.NotContains(t, w.Body.String(), "password", "query errors must not leak into the response body")
	assert.NotContains(t, w.Body.String(), "secret-user")

	var body webx.ErrorBody
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	assert.Equal(t, webx.CodeInternal, body.Code)
}

func TestHandler_NilQuerierUnavailable(t *testing.T) {
	h := &Handler{}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, newAcqRequest(t, "days=30"))
	assert.Equal(t, http.StatusServiceUnavailable, w.Code)
	var body webx.ErrorBody
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	assert.Equal(t, webx.CodeUnavailable, body.Code)
}
