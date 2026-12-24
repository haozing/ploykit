package acquisition

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/migrations"
	"github.com/haozing/ploykit/platform/pgmigrate"
)

// TestPostgresStore_ChatGPTAttributionChain is the DB-gated end-to-end chain
// for plan Task 4.3: first-touch -> user/PAT -> MCP observer event -> paid
// order, including the "registration write failed, AfterLogin backfilled the
// attribution later" shape (user_attribution.created_at > user.created_at,
// first_seen_at <= user.created_at). It also pins:
//   - window filtering for PAT, MCP events, and paid_at,
//   - revenue purposes (subscription + credit_pack count; metered_overage does not),
//   - status='paid' filtering (refunded/pending excluded),
//   - currency grouping (CNY + USD) and stable source/medium ordering,
//   - MCP analytics payload is never read or returned.
func TestPostgresStore_ChatGPTAttributionChain(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set, skipping integration test")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	require.NoError(t, pgmigrate.Up(ctx, pool, migrations.FS, "."), "framework migration chain 001-999")

	// Fixed far-future window so concurrently running DB tests (which seed
	// "now") cannot leak into these assertions. analytics_event has a default
	// partition (migration 055), so out-of-range timestamps are accepted.
	base := time.Date(2035, 6, 15, 12, 0, 0, 0, time.UTC)
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())

	var userIDs []string
	for i, user := range []struct {
		label     string
		createdAt time.Time
	}{
		{label: "u1", createdAt: base.Add(-150 * time.Minute)},
		{label: "u2", createdAt: base.Add(-3 * time.Hour)}, // backfill user
		{label: "u3", createdAt: base.Add(-50 * time.Minute)},
	} {
		var id string
		require.NoError(t, pool.QueryRow(ctx,
			`INSERT INTO "user" (email, display_name, created_at) VALUES ($1, $2, $3) RETURNING id`,
			fmt.Sprintf("acq-%s-%d-%d@test.local", suffix, i, time.Now().UnixNano()),
			"acquisition test", user.createdAt).Scan(&id))
		userIDs = append(userIDs, id)
	}
	u1, u2, u3 := userIDs[0], userIDs[1], userIDs[2]

	mkWS := func(owner, label string) string {
		var id string
		require.NoError(t, pool.QueryRow(ctx,
			`INSERT INTO workspace (slug, name, created_by) VALUES ($1, $2, $3) RETURNING id`,
			fmt.Sprintf("acq-%s-%s", suffix, label), "acq", owner).Scan(&id))
		return id
	}
	ws1 := mkWS(u1, "w1")
	ws3 := mkWS(u3, "w3")
	wsIDs := []string{ws1, ws3}

	t.Cleanup(func() {
		for _, u := range userIDs {
			_, _ = pool.Exec(ctx, `DELETE FROM analytics_event WHERE user_id = $1`, u)
			_, _ = pool.Exec(ctx, `DELETE FROM "order" WHERE user_id = $1`, u)
			_, _ = pool.Exec(ctx, `DELETE FROM personal_access_token WHERE user_id = $1`, u)
			_, _ = pool.Exec(ctx, `DELETE FROM user_attribution WHERE user_id = $1`, u)
		}
		for _, ws := range wsIDs {
			_, _ = pool.Exec(ctx, `DELETE FROM workspace WHERE id = $1`, ws)
		}
		for _, u := range userIDs {
			_, _ = pool.Exec(ctx, `DELETE FROM "user" WHERE id = $1`, u)
		}
	})

	insertAttribution := func(userID, source, medium string, firstSeen, createdAt time.Time) {
		_, err := pool.Exec(ctx, `
			INSERT INTO user_attribution (user_id, source, medium, first_seen_at, created_at)
			VALUES ($1, $2, $3, $4, $5)`,
			userID, source, medium, firstSeen, createdAt)
		require.NoError(t, err)
	}
	insertPAT := func(userID, label string, createdAt time.Time) {
		_, err := pool.Exec(ctx, `
			INSERT INTO personal_access_token (user_id, name, token_hash, prefix, created_at)
			VALUES ($1, $2, $3, 'pk_', $4)`,
			userID, "acq pat", "acq-hash-"+suffix+"-"+label, createdAt)
		require.NoError(t, err)
	}
	insertMCPEvent := func(userID, wsID string, createdAt time.Time, payload string) {
		_, err := pool.Exec(ctx, `
			INSERT INTO analytics_event (workspace_id, user_id, event_type, entity_type, payload, created_at)
			VALUES ($1, $2, 'mcp_tool_called', 'mcp_tool', $3::jsonb, $4)`,
			wsID, userID, payload, createdAt)
		require.NoError(t, err)
	}
	insertOrder := func(userID, wsID, purpose, status, currency string, amount int, paidAt *time.Time) {
		interval := "one_time"
		if purpose == "subscription" {
			interval = "monthly"
		}
		_, err := pool.Exec(ctx, `
			INSERT INTO "order" (workspace_id, user_id, plan_code, interval, purpose,
			                     amount_cents, currency, channel, status, paid_at)
			VALUES ($1, $2, 'free', $3, $4, $5, $6, 'sim', $7, $8)`,
			wsID, userID, interval, purpose, amount, currency, status, paidAt)
		require.NoError(t, err)
	}
	at := func(d time.Duration) *time.Time {
		t := base.Add(d)
		return &t
	}

	// --- ChatGPT source: u1 (complete chain) + u2 (late AfterLogin backfill) ---
	insertAttribution(u1, "chatgpt.com", "ai", base.Add(-2*time.Hour), base.Add(-150*time.Minute))
	insertPAT(u1, "u1", base.Add(-time.Hour))
	// Payload carries a canary: the funnel must never select or expose it.
	insertMCPEvent(u1, ws1, base.Add(-90*time.Minute),
		`{"tool":"video_validate","outcome":"ok","args":{"prompt":"TOP_SECRET_TOOL_ARGS"}}`)
	// Second in-window event keeps MCP active users = 1 (distinct user).
	insertMCPEvent(u1, ws1, base.Add(-80*time.Minute),
		`{"tool":"video_validate","outcome":"error","error_code":"E_VALIDATION"}`)
	// Revenue: subscription + credit_pack count; metered_overage/refunded/pending/old do not.
	insertOrder(u1, ws1, "subscription", "paid", "USD", 2999, at(-30*time.Minute))
	insertOrder(u1, ws1, "credit_pack", "paid", "USD", 1999, at(-20*time.Minute))
	insertOrder(u1, ws1, "metered_overage", "paid", "USD", 500, at(-10*time.Minute))
	insertOrder(u1, ws1, "credit_pack", "refunded", "USD", 9999, at(-25*time.Minute))
	insertOrder(u1, ws1, "credit_pack", "pending", "USD", 888, nil)
	insertOrder(u1, ws1, "subscription", "paid", "USD", 700, at(-40*24*time.Hour))

	// u2: registration write failed; AfterLogin converged the row later with
	// the original first_seen_at (<= user.created_at). Counted as a ChatGPT
	// registration, with no PAT/MCP/paid in the window.
	insertAttribution(u2, "chatgpt.com", "ai", base.Add(-4*time.Hour), base.Add(-time.Hour))
	// Out-of-window PAT must not count.
	insertPAT(u2, "u2-old", base.Add(-40*24*time.Hour))

	// --- Google source: currency grouping + out-of-window MCP filter ---
	insertAttribution(u3, "google.com", "cpc", base.Add(-time.Hour), base.Add(-50*time.Minute))
	insertPAT(u3, "u3", base.Add(-50*time.Minute))
	// Out-of-window MCP event must not make u3 active.
	insertMCPEvent(u3, ws3, base.Add(-40*24*time.Hour), `{"tool":"video_validate","outcome":"ok"}`)
	insertOrder(u3, ws3, "credit_pack", "paid", "USD", 1000, at(-30*time.Minute))
	insertOrder(u3, ws3, "subscription", "paid", "CNY", 2000, at(-25*time.Minute))

	store := NewPostgresStore(pool)
	h := &Handler{Querier: store, Now: func() time.Time { return base }}

	req := httptest.NewRequest(http.MethodGet, "/api/admin/acquisition?days=1", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.NotContains(t, rec.Body.String(), "TOP_SECRET_TOOL_ARGS", "MCP payload must never appear in the response")
	require.NotContains(t, rec.Body.String(), "video_validate", "MCP payload must never be read into the funnel")

	var report Report
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &report))

	assert.Equal(t, 1, report.Window.Days)
	assert.True(t, report.Window.End.Equal(base))
	assert.True(t, report.Window.Start.Equal(base.Add(-24*time.Hour)))

	require.Len(t, report.Rows, 2, "expected chatgpt.com and google.com rows")

	chatgpt := report.Rows[0]
	assert.Equal(t, "chatgpt.com", chatgpt.Source)
	assert.Equal(t, "ai", chatgpt.Medium)
	assert.Equal(t, int64(2), chatgpt.Registrations, "u1 + u2 (AfterLogin backfill)")
	assert.Equal(t, int64(1), chatgpt.PATUsers)
	assert.Equal(t, int64(1), chatgpt.MCPActiveUsers)
	assert.Equal(t, int64(1), chatgpt.PaidUsers)
	assert.Equal(t, []RevenueRow{{Currency: "USD", AmountMinor: 4998, PaidOrders: 2}}, chatgpt.Revenue,
		"subscription + credit_pack only; metered_overage excluded; refunded/pending/out-of-window excluded")

	google := report.Rows[1]
	assert.Equal(t, "google.com", google.Source)
	assert.Equal(t, "cpc", google.Medium)
	assert.Equal(t, int64(1), google.Registrations)
	assert.Equal(t, int64(1), google.PATUsers)
	assert.Equal(t, int64(0), google.MCPActiveUsers, "out-of-window MCP event must not count")
	assert.Equal(t, int64(1), google.PaidUsers)
	assert.Equal(t, []RevenueRow{
		{Currency: "CNY", AmountMinor: 2000, PaidOrders: 1},
		{Currency: "USD", AmountMinor: 1000, PaidOrders: 1},
	}, google.Revenue)

	assert.Equal(t, int64(3), report.Totals.Registrations)
	assert.Equal(t, int64(2), report.Totals.PATUsers)
	assert.Equal(t, int64(1), report.Totals.MCPActiveUsers)
	assert.Equal(t, int64(2), report.Totals.PaidUsers)
	assert.Equal(t, []RevenueRow{
		{Currency: "CNY", AmountMinor: 2000, PaidOrders: 1},
		{Currency: "USD", AmountMinor: 5998, PaidOrders: 3},
	}, report.Totals.Revenue)
}

func TestPostgresStore_NilPool(t *testing.T) {
	store := NewPostgresStore(nil)
	_, err := store.AcquisitionRows(context.Background(), NewWindow(time.Now(), 30))
	require.ErrorIs(t, err, ErrNoPool)
}
