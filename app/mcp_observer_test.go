package app

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	analyticspg "github.com/haozing/ploykit/analytics/adapters/pgrepo"
	analyticsapp "github.com/haozing/ploykit/analytics/app"
	"github.com/haozing/ploykit/migrations"
	"github.com/haozing/ploykit/platform/mcpx"
	"github.com/haozing/ploykit/platform/pgmigrate"
)

type observerFakeRepo struct {
	events    []analyticsapp.Event
	ctxErrs   []error
	deadlines []bool
}

func (r *observerFakeRepo) Track(ctx context.Context, e analyticsapp.Event, _ time.Time) {
	r.events = append(r.events, e)
	r.ctxErrs = append(r.ctxErrs, ctx.Err())
	_, ok := ctx.Deadline()
	r.deadlines = append(r.deadlines, ok)
}
func (r *observerFakeRepo) RecentByType(context.Context, string, int) ([]analyticsapp.EventRow, error) {
	return nil, nil
}
func (r *observerFakeRepo) Recent(context.Context, time.Time, int) ([]analyticsapp.EventRow, error) {
	return nil, nil
}
func (r *observerFakeRepo) CountByType(context.Context, string, time.Time) (int, error) {
	return 0, nil
}
func (r *observerFakeRepo) CountByTypeInWorkspace(context.Context, string, string, time.Time) (int, error) {
	return 0, nil
}

func TestMCPObserverWritesBoundedAnalyticsEventAndLog(t *testing.T) {
	repo := &observerFakeRepo{}
	track := analyticsapp.NewTrackService(repo, nil)
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	obs := newMCPObserver(track, log)
	require.NotNil(t, obs)

	uid, ws := uuid.NewString(), uuid.NewString()
	obs.ToolCalled(context.Background(), mcpx.ToolCall{
		Tool:            "video_render",
		Outcome:         mcpx.OutcomeOK,
		Duration:        42 * time.Millisecond,
		PrincipalSource: "pat",
		UserID:          uid,
		WorkspaceID:     ws,
		RequestID:       "req-123",
	})

	require.Len(t, repo.events, 1)
	ev := repo.events[0]
	assert.Equal(t, mcpToolCalledEvent, ev.Type)
	assert.Equal(t, "mcp_tool", ev.EntityType)
	assert.Equal(t, uid, ev.UserID)
	assert.Equal(t, ws, ev.WorkspaceID)
	assert.Equal(t, "video_render", ev.Payload["tool"])
	assert.Equal(t, mcpx.OutcomeOK, ev.Payload["outcome"])
	assert.Equal(t, int64(42), ev.Payload["duration_ms"])
	assert.Equal(t, "pat", ev.Payload["principal_source"])
	assert.Equal(t, "req-123", ev.Payload["request_id"])
	assert.Contains(t, logs.String(), "video_render")
	assert.NotContains(t, logs.String(), "arguments")
	assert.Nil(t, newMCPObserver(nil, nil))
}

func TestMCPObserverTracksDespiteCanceledRequestContext(t *testing.T) {
	repo := &observerFakeRepo{}
	track := analyticsapp.NewTrackService(repo, nil)
	obs := newMCPObserver(track, nil)
	require.NotNil(t, obs)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	require.ErrorIs(t, ctx.Err(), context.Canceled)

	obs.ToolCalled(ctx, mcpx.ToolCall{
		Tool:        "video_render",
		Outcome:     mcpx.OutcomeCancelled,
		WorkspaceID: uuid.NewString(),
		UserID:      uuid.NewString(),
		ErrorCode:   "E_CANCELLED",
	})

	require.Len(t, repo.events, 1, "cancelled request must still record the funnel event")
	assert.Equal(t, mcpToolCalledEvent, repo.events[0].Type)
	require.Len(t, repo.ctxErrs, 1)
	assert.NoError(t, repo.ctxErrs[0], "track context must be live (context.WithoutCancel)")
	assert.True(t, repo.deadlines[0], "track context must be bounded by the observer timeout")
}

func TestMCPObserverPersistsCanceledRequestWithRealDB(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set, skipping integration test")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	require.NoError(t, pgmigrate.Up(ctx, pool, migrations.FS, "."))

	repo := analyticspg.New(pool, nil)
	track := analyticsapp.NewTrackService(repo, nil)
	obs := newMCPObserver(track, nil)
	require.NotNil(t, obs)

	uid, ws := uuid.NewString(), uuid.NewString()
	reqID := "observer-cancel-" + uuid.NewString()
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(),
			`DELETE FROM analytics_event WHERE event_type = $1 AND user_id = $2`, mcpToolCalledEvent, uid)
	})

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	require.ErrorIs(t, canceled.Err(), context.Canceled)
	obs.ToolCalled(canceled, mcpx.ToolCall{
		Tool:        "get_account",
		Outcome:     mcpx.OutcomeCancelled,
		WorkspaceID: ws,
		UserID:      uid,
		RequestID:   reqID,
		ErrorCode:   "E_CANCELLED",
	})

	var count int
	require.NoError(t, pool.QueryRow(ctx, `
		SELECT count(*) FROM analytics_event
		WHERE event_type = $1 AND user_id = $2 AND workspace_id = $3
		  AND payload->>'request_id' = $4`,
		mcpToolCalledEvent, uid, ws, reqID).Scan(&count))
	assert.Equal(t, 1, count, "canceled MCP request must still persist its observer event")
}
