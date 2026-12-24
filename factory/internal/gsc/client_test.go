package gsc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakeTokenSource struct {
	mu    sync.Mutex
	token string
	err   error
	calls int
}

func (f *fakeTokenSource) Token(context.Context) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.err != nil {
		return "", f.err
	}
	return f.token, nil
}

func TestQueryWithMockServerAndPagination(t *testing.T) {
	type recordedReq struct {
		requestURI string
		auth       string
		ct         string
		body       QueryRequest
	}
	var mu sync.Mutex
	var recorded []recordedReq

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %s", r.Method)
		}
		var qr QueryRequest
		body, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(body, &qr); err != nil {
			t.Errorf("decode request body: %v", err)
		}
		mu.Lock()
		recorded = append(recorded, recordedReq{
			requestURI: r.RequestURI,
			auth:       r.Header.Get("Authorization"),
			ct:         r.Header.Get("Content-Type"),
			body:       qr,
		})
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if qr.StartRow == 0 {
			_ = json.NewEncoder(w).Encode(QueryResponse{Rows: []ApiRow{
				{Keys: []string{"a", "https://example.com/a", "2026-12-01"}, Clicks: 2, Impressions: 20, CTR: 0.1, Position: 8.5},
				{Keys: []string{"b", "https://example.com/b", "2026-12-01"}, Clicks: 1, Impressions: 10, CTR: 0.1, Position: 12},
			}})
			return
		}
		if qr.StartRow == 2 {
			_ = json.NewEncoder(w).Encode(QueryResponse{Rows: []ApiRow{
				{Keys: []string{"a", "https://example.com/a", "2026-12-02"}, Clicks: 1, Impressions: 5, CTR: 0.2, Position: 9},
			}})
			return
		}
		_ = json.NewEncoder(w).Encode(QueryResponse{Rows: []ApiRow{}})
	}))
	defer srv.Close()

	tokens := &fakeTokenSource{token: "tok-abc"}
	client := NewClient(tokens, srv.Client(), srv.URL+"/webmasters/v3", nil)
	rows, err := client.Query(context.Background(), "sc-domain:example.com", QueryRequest{
		StartDate:  "2026-12-01",
		EndDate:    "2026-12-07",
		Dimensions: []string{"query", "page", "date"},
		RowLimit:   2,
	})
	if err != nil {
		t.Fatalf("Query: %v", err)
	}
	if len(rows) != 3 {
		t.Fatalf("got %d rows, want 3", len(rows))
	}
	if rows[0].Keys[0] != "a" || rows[2].Position != 9 {
		t.Fatalf("rows = %+v", rows)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(recorded) != 2 {
		t.Fatalf("requests = %d, want 2", len(recorded))
	}
	for i, rec := range recorded {
		if rec.auth != "Bearer tok-abc" {
			t.Fatalf("request %d auth = %q", i, rec.auth)
		}
		if rec.ct != "application/json" {
			t.Fatalf("request %d content-type = %q", i, rec.ct)
		}
		if !strings.Contains(rec.requestURI, "/sites/sc-domain%3Aexample.com/searchAnalytics/query") {
			t.Fatalf("request %d URI = %q (property must be percent-encoded)", i, rec.requestURI)
		}
		if rec.body.StartDate != "2026-12-01" || rec.body.EndDate != "2026-12-07" {
			t.Fatalf("request %d dates = %q..%q", i, rec.body.StartDate, rec.body.EndDate)
		}
		if rec.body.DataState != "final" {
			t.Fatalf("request %d dataState = %q", i, rec.body.DataState)
		}
		if len(rec.body.Dimensions) != 3 || rec.body.Dimensions[0] != "query" {
			t.Fatalf("request %d dimensions = %v", i, rec.body.Dimensions)
		}
		if rec.body.RowLimit != 2 {
			t.Fatalf("request %d rowLimit = %d", i, rec.body.RowLimit)
		}
	}
	if recorded[0].body.StartRow != 0 || recorded[1].body.StartRow != 2 {
		t.Fatalf("startRow = %d, %d", recorded[0].body.StartRow, recorded[1].body.StartRow)
	}
	if tokens.calls != 2 {
		t.Fatalf("token source calls = %d, want 2 (one per page)", tokens.calls)
	}
}

func TestQueryEscapesURLProperty(t *testing.T) {
	var gotURI string
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotURI = r.RequestURI
		mu.Unlock()
		_, _ = io.WriteString(w, `{"rows":[]}`)
	}))
	defer srv.Close()
	client := NewClient(&fakeTokenSource{token: "t"}, srv.Client(), srv.URL, nil)
	if _, err := client.Query(context.Background(), "https://example.com/", QueryRequest{
		StartDate: "2026-01-01", EndDate: "2026-01-02", Dimensions: []string{"query"},
	}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if !strings.Contains(gotURI, "/sites/https%3A%2F%2Fexample.com%2F/searchAnalytics/query") {
		t.Fatalf("request URI = %q", gotURI)
	}
}

func TestQueryRetriesTransientFailures(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) <= 2 {
			http.Error(w, "backend unavailable", http.StatusServiceUnavailable)
			return
		}
		_, _ = io.WriteString(w, `{"rows":[{"keys":["q","p","2026-12-01"],"clicks":1,"impressions":2,"ctr":0.5,"position":3}]}`)
	}))
	defer srv.Close()

	client := NewClient(&fakeTokenSource{token: "t"}, srv.Client(), srv.URL, nil)
	client.RetryBaseDelay = time.Millisecond
	var delays []time.Duration
	client.sleep = func(ctx context.Context, d time.Duration) error {
		delays = append(delays, d)
		return nil
	}
	rows, err := client.Query(context.Background(), "sc-domain:example.com", QueryRequest{
		StartDate: "2026-12-01", EndDate: "2026-12-01", Dimensions: []string{"query", "page", "date"}, RowLimit: 100,
	})
	if err != nil {
		t.Fatalf("Query: %v", err)
	}
	if len(rows) != 1 || calls.Load() != 3 {
		t.Fatalf("rows=%d calls=%d", len(rows), calls.Load())
	}
	if len(delays) != 2 || delays[0] != time.Millisecond || delays[1] != 2*time.Millisecond {
		t.Fatalf("delays = %v, want [1ms 2ms]", delays)
	}
}

func TestQueryRetryExhausted(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		http.Error(w, "still down", http.StatusBadGateway)
	}))
	defer srv.Close()

	client := NewClient(&fakeTokenSource{token: "t"}, srv.Client(), srv.URL, nil)
	client.MaxAttempts = 3
	client.RetryBaseDelay = time.Millisecond
	client.sleep = func(ctx context.Context, d time.Duration) error { return nil }
	_, err := client.Query(context.Background(), "sc-domain:example.com", QueryRequest{
		StartDate: "2026-12-01", EndDate: "2026-12-01", Dimensions: []string{"query"},
	})
	if err == nil || !strings.Contains(err.Error(), "HTTP 502") {
		t.Fatalf("err = %v, want HTTP 502", err)
	}
	if calls.Load() != 3 {
		t.Fatalf("calls = %d, want 3", calls.Load())
	}
}

func TestQueryDoesNotRetryForbidden(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		http.Error(w, `{"error":{"code":403,"message":"permission denied"}}`, http.StatusForbidden)
	}))
	defer srv.Close()

	client := NewClient(&fakeTokenSource{token: "t"}, srv.Client(), srv.URL, nil)
	client.RetryBaseDelay = time.Millisecond
	client.sleep = func(ctx context.Context, d time.Duration) error {
		t.Fatal("sleep must not be called for non-retryable errors")
		return nil
	}
	_, err := client.Query(context.Background(), "sc-domain:example.com", QueryRequest{
		StartDate: "2026-12-01", EndDate: "2026-12-01", Dimensions: []string{"query"},
	})
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != 403 {
		t.Fatalf("err = %v, want APIError 403", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("calls = %d, want 1", calls.Load())
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestQueryRetriesTransportErrors(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"rows":[]}`)
	}))
	defer srv.Close()
	base := srv.Client().Transport
	client := NewClient(&fakeTokenSource{token: "t"}, &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if calls.Add(1) == 1 {
				return nil, fmt.Errorf("connection reset")
			}
			return base.RoundTrip(r)
		}),
	}, srv.URL, nil)
	client.RetryBaseDelay = time.Millisecond
	client.sleep = func(ctx context.Context, d time.Duration) error { return nil }
	if _, err := client.Query(context.Background(), "sc-domain:example.com", QueryRequest{
		StartDate: "2026-12-01", EndDate: "2026-12-01", Dimensions: []string{"query"},
	}); err != nil {
		t.Fatalf("Query: %v", err)
	}
	if calls.Load() != 2 {
		t.Fatalf("transport calls = %d, want 2", calls.Load())
	}
}

func TestQueryTokenErrorNotRetried(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = io.WriteString(w, `{"rows":[]}`)
	}))
	defer srv.Close()
	client := NewClient(&fakeTokenSource{err: errors.New("token boom")}, srv.Client(), srv.URL, nil)
	_, err := client.Query(context.Background(), "sc-domain:example.com", QueryRequest{
		StartDate: "2026-12-01", EndDate: "2026-12-01", Dimensions: []string{"query"},
	})
	if err == nil || !strings.Contains(err.Error(), "token boom") {
		t.Fatalf("err = %v", err)
	}
	if calls.Load() != 0 {
		t.Fatalf("API calls = %d, want 0", calls.Load())
	}
}

type retryOnceTokenSource struct {
	mu    sync.Mutex
	calls int
}

func (f *retryOnceTokenSource) Token(context.Context) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.calls == 1 {
		return "", &TokenError{StatusCode: http.StatusServiceUnavailable}
	}
	return "tok", nil
}

func TestQueryRetriesTransientTokenErrors(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if got := r.Header.Get("Authorization"); got != "Bearer tok" {
			t.Errorf("Authorization = %q", got)
		}
		_, _ = io.WriteString(w, `{"rows":[]}`)
	}))
	defer srv.Close()
	tokens := &retryOnceTokenSource{}
	client := NewClient(tokens, srv.Client(), srv.URL, nil)
	client.RetryBaseDelay = time.Millisecond
	var delays []time.Duration
	client.sleep = func(ctx context.Context, d time.Duration) error {
		delays = append(delays, d)
		return nil
	}
	if _, err := client.Query(context.Background(), "sc-domain:example.com", QueryRequest{
		StartDate: "2026-12-01", EndDate: "2026-12-01", Dimensions: []string{"query"},
		RowLimit: 10,
	}); err != nil {
		t.Fatalf("Query: %v", err)
	}
	if tokens.calls != 2 || calls.Load() != 1 {
		t.Fatalf("token calls = %d, API calls = %d, want 2/1", tokens.calls, calls.Load())
	}
	if len(delays) != 1 || delays[0] != time.Millisecond {
		t.Fatalf("delays = %v, want [1ms]", delays)
	}
}

func TestQueryPaginationCapFailsInsteadOfTruncating(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(QueryResponse{Rows: []ApiRow{
			{Keys: []string{"q1", "p", "2026-12-01"}, Clicks: 1, Impressions: 2},
			{Keys: []string{"q2", "p", "2026-12-01"}, Clicks: 1, Impressions: 2},
		}})
	}))
	defer srv.Close()
	client := NewClient(&fakeTokenSource{token: "t"}, srv.Client(), srv.URL, nil)
	client.MaxResultPages = 2
	_, err := client.Query(context.Background(), "sc-domain:example.com", QueryRequest{
		StartDate: "2026-12-01", EndDate: "2026-12-01", Dimensions: []string{"query", "page", "date"},
		RowLimit: 2,
	})
	if err == nil || !strings.Contains(err.Error(), "truncated after 2 pages") {
		t.Fatalf("err = %v, want truncation error", err)
	}
	if calls.Load() != 2 {
		t.Fatalf("API calls = %d, want 2", calls.Load())
	}
}

func TestQueryResponseTooLargeNotRetried(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = io.WriteString(w, `{"rows":[{"keys":["q","p","2026-12-01"],"clicks":1,"impressions":2,"position":3}]}`)
	}))
	defer srv.Close()
	client := NewClient(&fakeTokenSource{token: "t"}, srv.Client(), srv.URL, nil)
	client.maxResponseBytes = 10
	client.sleep = func(ctx context.Context, d time.Duration) error {
		t.Fatal("sleep must not be called for oversized responses")
		return nil
	}
	_, err := client.Query(context.Background(), "sc-domain:example.com", QueryRequest{
		StartDate: "2026-12-01", EndDate: "2026-12-01", Dimensions: []string{"query"},
	})
	if err == nil || !errors.Is(err, errResponseTooLarge) {
		t.Fatalf("err = %v, want response too large", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("API calls = %d, want 1", calls.Load())
	}
}

func TestQueryHonorsRetryAfterHeader(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.Header().Set("Retry-After", "2")
			http.Error(w, "rate limited", http.StatusTooManyRequests)
			return
		}
		_, _ = io.WriteString(w, `{"rows":[]}`)
	}))
	defer srv.Close()
	client := NewClient(&fakeTokenSource{token: "t"}, srv.Client(), srv.URL, nil)
	client.RetryBaseDelay = time.Millisecond
	var delays []time.Duration
	client.sleep = func(ctx context.Context, d time.Duration) error {
		delays = append(delays, d)
		return nil
	}
	if _, err := client.Query(context.Background(), "sc-domain:example.com", QueryRequest{
		StartDate: "2026-12-01", EndDate: "2026-12-01", Dimensions: []string{"query"},
	}); err != nil {
		t.Fatalf("Query: %v", err)
	}
	if len(delays) != 1 || delays[0] != 2*time.Second {
		t.Fatalf("delays = %v, want [2s]", delays)
	}
}

func TestQueryValidation(t *testing.T) {
	client := NewClient(&fakeTokenSource{token: "t"}, nil, "http://127.0.0.1:1", nil)
	cases := []struct {
		site string
		req  QueryRequest
	}{
		{"", QueryRequest{StartDate: "2026-01-01", EndDate: "2026-01-02", Dimensions: []string{"query"}}},
		{"sc-domain:x.com", QueryRequest{StartDate: "", EndDate: "2026-01-02", Dimensions: []string{"query"}}},
		{"sc-domain:x.com", QueryRequest{StartDate: "2026-01-01", EndDate: "", Dimensions: []string{"query"}}},
		{"sc-domain:x.com", QueryRequest{StartDate: "2026-01-01", EndDate: "2026-01-02"}},
	}
	for i, tc := range cases {
		if _, err := client.Query(context.Background(), tc.site, tc.req); err == nil {
			t.Fatalf("case %d: expected validation error", i)
		}
	}
}

func TestQueryDecodeError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `not json`)
	}))
	defer srv.Close()
	client := NewClient(&fakeTokenSource{token: "t"}, srv.Client(), srv.URL, nil)
	_, err := client.Query(context.Background(), "sc-domain:x.com", QueryRequest{
		StartDate: "2026-01-01", EndDate: "2026-01-02", Dimensions: []string{"query"},
	})
	if err == nil || !strings.Contains(err.Error(), "decode response") {
		t.Fatalf("err = %v", err)
	}
}

// TestServiceAccountClientEndToEnd exercises the JWT token fetch and the
// Search Analytics POST against a single mock HTTP server.
func TestServiceAccountClientEndToEnd(t *testing.T) {
	_, pkcs8PEM, _ := generateTestKey(t)
	sa := &ServiceAccount{
		Type:        "service_account",
		ClientEmail: "svc@test.iam.gserviceaccount.com",
		PrivateKey:  pkcs8PEM,
	}
	var tokenCalls, queryCalls atomic.Int32
	var mu sync.Mutex
	var tokenEndpointUsed string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		tokenEndpointUsed = "http://" + r.Host + "/token"
		mu.Unlock()
		switch {
		case r.URL.Path == "/token":
			tokenCalls.Add(1)
			if err := r.ParseForm(); err != nil {
				t.Errorf("ParseForm: %v", err)
			}
			if r.Form.Get("assertion") == "" {
				t.Error("missing assertion")
			}
			_, _ = io.WriteString(w, `{"access_token":"sa-token","expires_in":3600,"token_type":"Bearer"}`)
		case strings.HasSuffix(r.URL.Path, "/searchAnalytics/query"):
			queryCalls.Add(1)
			if got := r.Header.Get("Authorization"); got != "Bearer sa-token" {
				t.Errorf("Authorization = %q", got)
			}
			_, _ = io.WriteString(w, `{"rows":[{"keys":["bead size","https://beadsize.com/","2026-12-01"],"clicks":4,"impressions":100,"ctr":0.04,"position":9.5}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	sa.TokenURI = srv.URL + "/token"

	now := time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)
	client := NewClient(NewTokenSource(sa, srv.Client(), "", func() time.Time { return now }), srv.Client(), srv.URL+"/webmasters/v3", nil)
	rows, err := client.Query(context.Background(), "sc-domain:beadsize.com", QueryRequest{
		StartDate:  "2026-12-01",
		EndDate:    "2026-12-01",
		Dimensions: []string{"query", "page", "date"},
	})
	if err != nil {
		t.Fatalf("Query: %v", err)
	}
	if len(rows) != 1 || rows[0].Clicks != 4 || rows[0].Position != 9.5 {
		t.Fatalf("rows = %+v", rows)
	}
	if tokenCalls.Load() != 1 || queryCalls.Load() != 1 {
		t.Fatalf("tokenCalls=%d queryCalls=%d", tokenCalls.Load(), queryCalls.Load())
	}
	mu.Lock()
	if tokenEndpointUsed != srv.URL+"/token" {
		t.Logf("token endpoint host used = %s", tokenEndpointUsed)
	}
	mu.Unlock()
}
