package gsc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// APIError is returned for non-2xx Search Console API responses.
type APIError struct {
	StatusCode int
	Body       string
	Endpoint   string
	RetryAfter time.Duration
}

func (e *APIError) Error() string {
	msg := strings.TrimSpace(e.Body)
	if len(msg) > 500 {
		msg = msg[:500] + "..."
	}
	if msg == "" {
		return fmt.Sprintf("gsc api: HTTP %d from %s", e.StatusCode, e.Endpoint)
	}
	return fmt.Sprintf("gsc api: HTTP %d from %s: %s", e.StatusCode, e.Endpoint, msg)
}

func (e *APIError) retryable() bool {
	return e.StatusCode == http.StatusTooManyRequests || e.StatusCode >= 500
}

// QueryRequest is the Search Analytics query payload.
type QueryRequest struct {
	StartDate  string   `json:"startDate"`
	EndDate    string   `json:"endDate"`
	Dimensions []string `json:"dimensions"`
	RowLimit   int      `json:"rowLimit,omitempty"`
	StartRow   int      `json:"startRow,omitempty"`
	DataState  string   `json:"dataState,omitempty"`
}

// ApiRow is one row returned by the Search Analytics API. Keys align with the
// request's Dimensions order.
type ApiRow struct {
	Keys        []string `json:"keys"`
	Clicks      float64  `json:"clicks"`
	Impressions float64  `json:"impressions"`
	CTR         float64  `json:"ctr"`
	Position    float64  `json:"position"`
}

// QueryResponse is the Search Analytics response envelope.
type QueryResponse struct {
	Rows                    []ApiRow `json:"rows"`
	ResponseAggregationType string   `json:"responseAggregationType"`
}

// Client talks to the Search Console Search Analytics API.
type Client struct {
	BaseURL        string
	HTTPClient     *http.Client
	Tokens         TokenSource
	MaxAttempts    int
	MaxResultPages int
	RetryBaseDelay time.Duration
	Logger         *slog.Logger
	sleep          func(ctx context.Context, d time.Duration) error

	maxResponseBytes int64 // test override; <=0 means maxResponseBytes
}

const (
	defaultMaxAttempts    = 4
	defaultRetryBaseDelay = 500 * time.Millisecond
	defaultRowLimit       = 25000
	defaultMaxResultPages = 100
	maxResponseBytes      = 32 << 20
)

// errResponseTooLarge marks a response body that exceeded maxResponseBytes so
// the retry loop does not treat the deterministic truncation as transient.
var errResponseTooLarge = errors.New("gsc: response too large")

// NewClient builds a client with explicit dependencies (useful for tests: a
// fake TokenSource and an httptest server BaseURL).
func NewClient(tokens TokenSource, httpClient *http.Client, baseURL string, logger *slog.Logger) *Client {
	base := strings.TrimSpace(baseURL)
	if base == "" {
		base = DefaultBaseURL
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 60 * time.Second}
	}
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return &Client{
		BaseURL:        strings.TrimRight(base, "/"),
		HTTPClient:     httpClient,
		Tokens:         tokens,
		MaxAttempts:    defaultMaxAttempts,
		RetryBaseDelay: defaultRetryBaseDelay,
		Logger:         logger,
	}
}

// NewServiceAccountClient builds a client that authenticates with the service
// account JWT flow.
func NewServiceAccountClient(sa *ServiceAccount, httpClient *http.Client, tokenEndpoint string, now func() time.Time, logger *slog.Logger) *Client {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 60 * time.Second}
	}
	tokens := NewTokenSource(sa, httpClient, tokenEndpoint, now)
	return NewClient(tokens, httpClient, DefaultBaseURL, logger)
}

func (c *Client) sleepCtx(ctx context.Context, d time.Duration) error {
	if c.sleep != nil {
		return c.sleep(ctx, d)
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (c *Client) attempts() int {
	if c.MaxAttempts <= 0 {
		return defaultMaxAttempts
	}
	return c.MaxAttempts
}

func (c *Client) resultPages() int {
	if c.MaxResultPages <= 0 {
		return defaultMaxResultPages
	}
	return c.MaxResultPages
}

func (c *Client) responseLimit() int64 {
	if c.maxResponseBytes > 0 {
		return c.maxResponseBytes
	}
	return maxResponseBytes
}

func (c *Client) retryDelay(attempt int) time.Duration {
	base := c.RetryBaseDelay
	if base <= 0 {
		base = defaultRetryBaseDelay
	}
	// attempt is 1-based: first retry waits base, then base*2, base*4...
	if attempt < 1 {
		attempt = 1
	}
	shift := attempt - 1
	if shift > 6 {
		shift = 6
	}
	return base << shift
}

// Query executes a Search Analytics query, following pagination until all rows
// are returned or the row limit is reached. Transient failures (network
// errors, HTTP 429, HTTP 5xx, transient token endpoint errors) are retried with
// exponential backoff. If pagination reaches MaxResultPages the query fails
// instead of silently returning a truncated result.
func (c *Client) Query(ctx context.Context, siteURL string, req QueryRequest) ([]ApiRow, error) {
	if strings.TrimSpace(siteURL) == "" {
		return nil, errors.New("gsc: site URL (property) is required")
	}
	if req.StartDate == "" || req.EndDate == "" {
		return nil, errors.New("gsc: startDate and endDate are required")
	}
	if len(req.Dimensions) == 0 {
		return nil, errors.New("gsc: at least one dimension is required")
	}
	if req.DataState == "" {
		req.DataState = "final"
	}
	if req.RowLimit <= 0 {
		req.RowLimit = defaultRowLimit
	}
	if req.StartRow < 0 {
		req.StartRow = 0
	}

	maxPages := c.resultPages()
	var all []ApiRow
	startRow := req.StartRow
	for page := 0; page < maxPages; page++ {
		pageReq := req
		pageReq.StartRow = startRow
		resp, err := c.queryPage(ctx, siteURL, pageReq)
		if err != nil {
			return all, err
		}
		all = append(all, resp.Rows...)
		if len(resp.Rows) < req.RowLimit {
			return all, nil
		}
		startRow += len(resp.Rows)
	}
	return all, fmt.Errorf("gsc: query result truncated after %d pages (%d rows); lower defaults.row_limit or defaults.chunk_days to keep each query complete", maxPages, len(all))
}

func (c *Client) queryPage(ctx context.Context, siteURL string, req QueryRequest) (*QueryResponse, error) {
	endpoint := c.BaseURL + "/sites/" + escapeSiteURL(siteURL) + "/searchAnalytics/query"
	body, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("gsc: encode query: %w", err)
	}
	attempts := c.attempts()
	var lastErr error
	for attempt := 1; attempt <= attempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		token, err := c.Tokens.Token(ctx)
		if err != nil {
			wrapped := fmt.Errorf("gsc: obtain access token: %w", err)
			var tokenErr *TokenError
			if !errors.As(err, &tokenErr) || !tokenErr.Retryable() || attempt == attempts {
				return nil, wrapped
			}
			lastErr = wrapped
			delay := c.retryDelay(attempt)
			c.Logger.Warn("gsc token request failed; retrying",
				"attempt", attempt,
				"max_attempts", attempts,
				"delay", delay.String(),
				"error", err.Error())
			if sleepErr := c.sleepCtx(ctx, delay); sleepErr != nil {
				return nil, sleepErr
			}
			continue
		}
		resp, err := c.doQuery(ctx, endpoint, token, body)
		if err == nil {
			return resp, nil
		}
		lastErr = err
		retryable := false
		var apiErr *APIError
		switch {
		case errors.As(err, &apiErr):
			retryable = apiErr.retryable()
		case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
			return nil, err
		case errors.Is(err, errResponseTooLarge):
			retryable = false
		default:
			// Transport error (DNS, connection reset, timeout) is transient.
			retryable = true
		}
		if !retryable || attempt == attempts {
			return nil, err
		}
		delay := c.retryDelay(attempt)
		if apiErr != nil && apiErr.RetryAfter > 0 {
			delay = apiErr.RetryAfter
		}
		c.Logger.Warn("gsc query failed; retrying",
			"endpoint", endpoint,
			"attempt", attempt,
			"max_attempts", attempts,
			"delay", delay.String(),
			"error", err.Error())
		if err := c.sleepCtx(ctx, delay); err != nil {
			return nil, err
		}
	}
	return nil, lastErr
}

// escapeSiteURL encodes a Search Console property as one URL path segment.
// url.PathEscape leaves ":" unescaped (it is legal in a path segment), but
// Google's documented form percent-encodes it (%3A), so encode it explicitly.
func escapeSiteURL(siteURL string) string {
	return strings.ReplaceAll(url.PathEscape(siteURL), ":", "%3A")
}

func (c *Client) doQuery(ctx context.Context, endpoint, token string, body []byte) (*QueryResponse, error) {
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("gsc: build request: %w", err)
	}
	httpReq.Header.Set("Authorization", "Bearer "+token)
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")
	httpReq.Header.Set("User-Agent", "ploykit-factory/0.1")

	resp, err := c.HTTPClient.Do(httpReq)
	if err != nil {
		return nil, fmt.Errorf("gsc: request %s: %w", endpoint, err)
	}
	defer resp.Body.Close()
	limit := c.responseLimit()
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("gsc: read response: %w", err)
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%w: response from %s exceeds %d bytes", errResponseTooLarge, endpoint, limit)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &APIError{
			StatusCode: resp.StatusCode,
			Body:       string(data),
			Endpoint:   endpoint,
			RetryAfter: parseRetryAfter(resp.Header.Get("Retry-After"), time.Now()),
		}
	}
	var out QueryResponse
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("gsc: decode response: %w", err)
	}
	return &out, nil
}

// parseRetryAfter parses an HTTP Retry-After header (delta seconds or an
// HTTP-date) into a positive duration; invalid values yield zero.
func parseRetryAfter(value string, now time.Time) time.Duration {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0
	}
	if secs, err := strconv.Atoi(value); err == nil {
		if secs > 0 {
			return time.Duration(secs) * time.Second
		}
		return 0
	}
	if t, err := http.ParseTime(value); err == nil {
		if d := t.Sub(now); d > 0 {
			return d
		}
	}
	return 0
}
