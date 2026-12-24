package app

import (
	"context"
	"errors"
	"math"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/webx"
)

type extraFakeRepo struct {
	events       []Event
	ctxErrInCall error
	hasDeadline  bool
	deadline     time.Time
	lastErr      error
	recentSince  time.Time
	recentWS     string
	recentTypes  []string
	recentCalls  int
}

func (f *extraFakeRepo) Track(context.Context, Event, time.Time) {}

func (f *extraFakeRepo) TrackErr(ctx context.Context, e Event, _ time.Time) error {
	f.ctxErrInCall = ctx.Err()
	f.deadline, f.hasDeadline = ctx.Deadline()
	f.events = append(f.events, e)
	return f.lastErr
}

func (f *extraFakeRepo) RecentByType(context.Context, string, int) ([]EventRow, error) {
	return nil, nil
}

func (f *extraFakeRepo) RecentByTypeSince(_ context.Context, eventType string, since time.Time, _ int) ([]EventRow, error) {
	f.recentSince = since
	f.recentTypes = append(f.recentTypes, eventType)
	f.recentCalls++
	return nil, nil
}

func (f *extraFakeRepo) Recent(context.Context, time.Time, int) ([]EventRow, error) {
	return nil, nil
}

func (f *extraFakeRepo) RecentInWorkspace(_ context.Context, workspaceID string, since time.Time, _ int) ([]EventRow, error) {
	f.recentWS = workspaceID
	f.recentSince = since
	f.recentCalls++
	return nil, nil
}

func (f *extraFakeRepo) RecentByTypeInWorkspace(_ context.Context, workspaceID, eventType string, since time.Time, _ int) ([]EventRow, error) {
	f.recentWS = workspaceID
	f.recentSince = since
	f.recentTypes = append(f.recentTypes, eventType)
	f.recentCalls++
	return nil, nil
}

func (f *extraFakeRepo) CountByType(context.Context, string, time.Time) (int, error) {
	return 0, nil
}

func (f *extraFakeRepo) CountByTypeInWorkspace(context.Context, string, string, time.Time) (int, error) {
	return 0, nil
}

func TestTrack_DetachedBoundedAndPropagatesStorageError(t *testing.T) {
	t.Run("canceled caller ctx still writes with a detached deadline", func(t *testing.T) {
		repo := &extraFakeRepo{}
		svc := NewTrackService(repo, nil)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		require.NoError(t, svc.Track(ctx, Event{Type: "page_view"}))
		require.Len(t, repo.events, 1)
		assert.NoError(t, repo.ctxErrInCall, "write ctx must be detached from caller cancellation")
		require.True(t, repo.hasDeadline, "write ctx must carry the service write timeout")
		assert.WithinDuration(t, time.Now().Add(DefaultTrackTimeout), repo.deadline, time.Second)
	})

	t.Run("slow repository is bounded by writeTimeout", func(t *testing.T) {
		blocking := &blockingTrackRepo{}
		svc := NewTrackService(blocking, nil)
		svc.SetWriteTimeout(30 * time.Millisecond)
		start := time.Now()
		err := svc.Track(context.Background(), Event{Type: "slow"})
		elapsed := time.Since(start)
		require.Error(t, err, "storage error/timeout must propagate")
		assert.Less(t, elapsed, 2*time.Second)
	})

	t.Run("storage error propagates instead of returning nil", func(t *testing.T) {
		repo := &extraFakeRepo{lastErr: errors.New("db down")}
		svc := NewTrackService(repo, nil)
		err := svc.Track(context.Background(), Event{Type: "page_view"})
		require.ErrorContains(t, err, "db down")
	})
}

type blockingTrackRepo struct{}

func (blockingTrackRepo) Track(context.Context, Event, time.Time) {}
func (blockingTrackRepo) RecentByType(context.Context, string, int) ([]EventRow, error) {
	return nil, nil
}
func (blockingTrackRepo) Recent(context.Context, time.Time, int) ([]EventRow, error) {
	return nil, nil
}
func (blockingTrackRepo) CountByType(context.Context, string, time.Time) (int, error) {
	return 0, nil
}
func (blockingTrackRepo) CountByTypeInWorkspace(context.Context, string, string, time.Time) (int, error) {
	return 0, nil
}
func (blockingTrackRepo) TrackErr(ctx context.Context, _ Event, _ time.Time) error {
	<-ctx.Done()
	return ctx.Err()
}

func TestTrack_PayloadSanitizationAndSize(t *testing.T) {
	t.Run("nested string maps and slices plus sensitive keys are redacted", func(t *testing.T) {
		repo := &extraFakeRepo{}
		svc := NewTrackService(repo, nil)
		in := map[string]any{
			"password": "plain-password-123",
			"token":    "short-opaque-tok",
			"nested":   map[string]string{"api_key": "short-key", "note": "keep"},
			"list":     []string{"ghp_" + strings.Repeat("x1y2z3", 7), "plain"},
			"typed":    []map[string]any{{"api_key": "short-key"}},
			"url":      "https://app.test/cb?access_token=" + strings.Repeat("a", 24),
			"text":     "a\x00b",
		}
		require.NoError(t, svc.Track(context.Background(), Event{Type: "t", Payload: in}))
		got := repo.events[0].Payload
		assert.Equal(t, redactedSensitiveValue, got["password"])
		assert.Equal(t, redactedSensitiveValue, got["token"])
		nested := got["nested"].(map[string]string)
		assert.Equal(t, redactedSensitiveValue, nested["api_key"])
		assert.Equal(t, "keep", nested["note"])
		list := got["list"].([]string)
		assert.Contains(t, list[0], "[REDACTED:github_token]")
		assert.Equal(t, "plain", list[1])
		typed := got["typed"].([]any)
		assert.Equal(t, redactedSensitiveValue, typed[0].(map[string]any)["api_key"])
		assert.Contains(t, got["url"], "[REDACTED:query_secret]")
		assert.Equal(t, "ab", got["text"], "NUL must be stripped")
		assert.Equal(t, "plain-password-123", in["password"], "caller input is not mutated")
	})

	t.Run("error values are stringified before the size check", func(t *testing.T) {
		repo := &extraFakeRepo{}
		svc := NewTrackService(repo, nil)
		err := svc.Track(context.Background(), Event{Type: "t", Payload: map[string]any{
			"error": errors.New(strings.Repeat("z", maxPayloadBytes)),
		}})
		require.Error(t, err, "expanded error value must count toward the 16KiB limit")
		var we *webx.Error
		require.ErrorAs(t, err, &we)
		assert.Equal(t, http.StatusBadRequest, we.Status)
		assert.Equal(t, webx.CodeValidation, we.Code)
		assert.Empty(t, repo.events)
	})

	t.Run("unserializable payload is rejected as validation", func(t *testing.T) {
		repo := &extraFakeRepo{}
		svc := NewTrackService(repo, nil)
		err := svc.Track(context.Background(), Event{Type: "t", Payload: map[string]any{"n": math.NaN()}})
		require.Error(t, err)
		var we *webx.Error
		require.ErrorAs(t, err, &we)
		assert.Equal(t, webx.CodeValidation, we.Code)
		assert.Empty(t, repo.events)
	})
}

func TestRecentByType_UsesWindowWhenSupported(t *testing.T) {
	repo := &extraFakeRepo{}
	svc := NewTrackService(repo, nil)
	_, err := svc.RecentByType(context.Background(), "checkout_started", 10)
	require.NoError(t, err)
	require.Equal(t, 1, repo.recentCalls)
	assert.WithinDuration(t, time.Now().Add(-recentWindow), repo.recentSince, time.Minute)
	assert.Equal(t, []string{"checkout_started"}, repo.recentTypes)
}

func TestWorkspaceRecentReads(t *testing.T) {
	wsID := uuid.NewString()
	repo := &extraFakeRepo{}
	svc := NewTrackService(repo, nil)

	t.Run("RecentInWorkspace", func(t *testing.T) {
		_, err := svc.RecentInWorkspace(context.Background(), wsID, 10)
		require.NoError(t, err)
		assert.Equal(t, wsID, repo.recentWS)
		assert.WithinDuration(t, time.Now().Add(-recentWindow), repo.recentSince, time.Minute)
	})
	t.Run("RecentByTypeInWorkspace", func(t *testing.T) {
		_, err := svc.RecentByTypeInWorkspace(context.Background(), wsID, "task_created", 10)
		require.NoError(t, err)
		assert.Equal(t, wsID, repo.recentWS)
		assert.Contains(t, repo.recentTypes, "task_created")
	})
	t.Run("invalid workspace id rejected", func(t *testing.T) {
		_, err := svc.RecentInWorkspace(context.Background(), "nope", 10)
		require.Error(t, err)
		var we *webx.Error
		require.ErrorAs(t, err, &we)
		assert.Equal(t, webx.CodeValidation, we.Code)
	})
	t.Run("unavailable repository", func(t *testing.T) {
		trackOnly := NewTrackService(trackOnlyRepo{}, nil)
		_, err := trackOnly.RecentInWorkspace(context.Background(), wsID, 10)
		require.Error(t, err)
		var we *webx.Error
		require.ErrorAs(t, err, &we)
		assert.Equal(t, http.StatusServiceUnavailable, we.Status)
	})
}
