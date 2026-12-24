package app

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/attribution"
	"github.com/haozing/ploykit/platform/webx"
)

type attrFakeRepo struct {
	rows        map[string]attribution.FirstTouch
	recordCalls int
	lastNow     time.Time
	since       time.Time
	aggregate   []FirstTouchAggregate
}

func (f *attrFakeRepo) Track(context.Context, Event, time.Time) {}
func (f *attrFakeRepo) RecentByType(context.Context, string, int) ([]EventRow, error) {
	return nil, nil
}
func (f *attrFakeRepo) Recent(context.Context, time.Time, int) ([]EventRow, error) { return nil, nil }
func (f *attrFakeRepo) CountByType(context.Context, string, time.Time) (int, error) {
	return 0, nil
}
func (f *attrFakeRepo) CountByTypeInWorkspace(context.Context, string, string, time.Time) (int, error) {
	return 0, nil
}
func (f *attrFakeRepo) RecordFirstTouch(_ context.Context, userID string, touch attribution.FirstTouch, now time.Time) error {
	f.recordCalls++
	f.lastNow = now
	if _, ok := f.rows[userID]; ok {
		return nil
	}
	f.rows[userID] = touch
	return nil
}
func (f *attrFakeRepo) GetFirstTouch(_ context.Context, userID string) (attribution.FirstTouch, bool, error) {
	t, ok := f.rows[userID]
	return t, ok, nil
}
func (f *attrFakeRepo) AggregateFirstTouch(_ context.Context, since time.Time) ([]FirstTouchAggregate, error) {
	f.since = since
	return f.aggregate, nil
}

type trackOnlyRepo struct{}

type rangeFakeRepo struct {
	attrFakeRepo
	from, to time.Time
	rangeHit bool
}

func (f *rangeFakeRepo) AggregateFirstTouchRange(_ context.Context, from, to time.Time) ([]FirstTouchAggregate, error) {
	f.from, f.to, f.rangeHit = from, to, true
	return f.aggregate, nil
}

func (trackOnlyRepo) Track(context.Context, Event, time.Time) {}
func (trackOnlyRepo) RecentByType(context.Context, string, int) ([]EventRow, error) {
	return nil, nil
}
func (trackOnlyRepo) Recent(context.Context, time.Time, int) ([]EventRow, error) { return nil, nil }
func (trackOnlyRepo) CountByType(context.Context, string, time.Time) (int, error) {
	return 0, nil
}
func (trackOnlyRepo) CountByTypeInWorkspace(context.Context, string, string, time.Time) (int, error) {
	return 0, nil
}

func TestRecordFirstTouch_IdempotentAndDefaults(t *testing.T) {
	repo := &attrFakeRepo{rows: map[string]attribution.FirstTouch{}}
	svc := NewTrackService(repo, nil)
	clock := time.Date(2026, 12, 17, 12, 0, 0, 0, time.FixedZone("CST", 8*3600))
	svc.now = func() time.Time { return clock }

	userID := uuid.NewString()
	touch := attribution.FirstTouch{Source: "chatgpt.com", Medium: "ai", LandingPath: "/pricing"}
	err := svc.RecordFirstTouch(context.Background(), userID, touch)
	require.NoError(t, err)
	require.Len(t, repo.rows, 1)
	stored := repo.rows[userID]
	assert.Equal(t, "chatgpt.com", stored.Source)
	assert.True(t, stored.FirstSeenAt.Equal(clock.UTC()), "zero first_seen_at defaults to service clock in UTC")
	assert.True(t, repo.lastNow.Equal(clock.UTC()))

	// Duplicate call with a later/different touch must not overwrite.
	later := attribution.FirstTouch{Source: "google.com", Medium: "cpc", FirstSeenAt: clock.Add(time.Hour)}
	err = svc.RecordFirstTouch(context.Background(), userID, later)
	require.NoError(t, err)
	assert.Equal(t, "chatgpt.com", repo.rows[userID].Source)
	assert.Equal(t, 2, repo.recordCalls)
}

func TestRecordFirstTouch_Validation(t *testing.T) {
	repo := &attrFakeRepo{rows: map[string]attribution.FirstTouch{}}
	svc := NewTrackService(repo, nil)
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)

	cases := []struct {
		name    string
		userID  string
		touch   attribution.FirstTouch
		wantErr bool
	}{
		{"valid", uuid.NewString(), attribution.FirstTouch{Source: "chatgpt.com", FirstSeenAt: now}, false},
		{"invalid user id", "not-a-uuid", attribution.FirstTouch{Source: "chatgpt.com", FirstSeenAt: now}, true},
		{"empty touch", uuid.NewString(), attribution.FirstTouch{LandingPath: "/", FirstSeenAt: now}, true},
		{"malicious source", uuid.NewString(), attribution.FirstTouch{Source: "<script>", FirstSeenAt: now}, true},
		{"overlong source", uuid.NewString(), attribution.FirstTouch{Source: strings.Repeat("a", attribution.MaxValueLen+1), FirstSeenAt: now}, true},
		{"overlong gclid", uuid.NewString(), attribution.FirstTouch{GCLID: strings.Repeat("g", attribution.MaxGCLIDLen+1), FirstSeenAt: now}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := svc.RecordFirstTouch(context.Background(), tc.userID, tc.touch)
			if tc.wantErr {
				require.Error(t, err)
				var we *webx.Error
				require.ErrorAs(t, err, &we)
				assert.Equal(t, http.StatusBadRequest, we.Status)
				assert.Equal(t, webx.CodeValidation, we.Code)
				return
			}
			require.NoError(t, err)
		})
	}
	assert.Equal(t, 1, repo.recordCalls, "validation failures must not reach the repo")
}

func TestGetFirstTouch_MissingAndFound(t *testing.T) {
	repo := &attrFakeRepo{rows: map[string]attribution.FirstTouch{}}
	svc := NewTrackService(repo, nil)
	userID := uuid.NewString()

	got, found, err := svc.GetFirstTouch(context.Background(), userID)
	require.NoError(t, err)
	assert.False(t, found)
	assert.True(t, got.IsEmpty())

	repo.rows[userID] = attribution.FirstTouch{Source: "chatgpt.com", FirstSeenAt: time.Now().UTC()}
	got, found, err = svc.GetFirstTouch(context.Background(), userID)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "chatgpt.com", got.Source)

	_, _, err = svc.GetFirstTouch(context.Background(), "bad-id")
	require.Error(t, err)
}

func TestAggregateFirstTouch(t *testing.T) {
	repo := &attrFakeRepo{
		rows: map[string]attribution.FirstTouch{},
		aggregate: []FirstTouchAggregate{
			{Source: "chatgpt.com", Medium: "ai", Users: 2},
		},
	}
	svc := NewTrackService(repo, nil)
	since := time.Date(2026, 12, 1, 0, 0, 0, 0, time.FixedZone("CST", 8*3600))
	rows, err := svc.AggregateFirstTouch(context.Background(), since)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, "chatgpt.com", rows[0].Source)
	assert.Equal(t, 2, rows[0].Users)
	assert.True(t, repo.since.Equal(since.UTC()), "since is normalized to UTC")

	repo.aggregate = nil
	rows, err = svc.AggregateFirstTouch(context.Background(), time.Time{})
	require.NoError(t, err)
	assert.NotNil(t, rows)
	assert.Empty(t, rows)
	assert.True(t, repo.since.IsZero())
}

func TestAggregateFirstTouchRange(t *testing.T) {
	repo := &rangeFakeRepo{attrFakeRepo: attrFakeRepo{
		rows:      map[string]attribution.FirstTouch{},
		aggregate: []FirstTouchAggregate{{Source: "chatgpt.com", Medium: "ai", Users: 2}},
	}}
	svc := NewTrackService(repo, nil)
	from := time.Date(2026, 12, 1, 0, 0, 0, 0, time.FixedZone("CST", 8*3600))
	to := time.Date(2026, 12, 8, 0, 0, 0, 0, time.FixedZone("CST", 8*3600))

	rows, err := svc.AggregateFirstTouchRange(context.Background(), from, to)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.True(t, repo.rangeHit, "range-capable repo must be used")
	assert.True(t, repo.from.Equal(from.UTC()))
	assert.True(t, repo.to.Equal(to.UTC()))

	_, err = svc.AggregateFirstTouchRange(context.Background(), to, from)
	require.Error(t, err)
	var we *webx.Error
	require.ErrorAs(t, err, &we)
	assert.Equal(t, webx.CodeValidation, we.Code)

	// Legacy repo cannot express an upper bound; open-ended still works.
	legacy := &attrFakeRepo{rows: map[string]attribution.FirstTouch{}}
	legacySvc := NewTrackService(legacy, nil)
	_, err = legacySvc.AggregateFirstTouchRange(context.Background(), time.Time{}, to)
	require.Error(t, err)
	require.ErrorAs(t, err, &we)
	assert.Equal(t, http.StatusServiceUnavailable, we.Status)
	_, err = legacySvc.AggregateFirstTouchRange(context.Background(), from, time.Time{})
	require.NoError(t, err)
	assert.True(t, legacy.since.Equal(from.UTC()))
}

func TestAttribution_UnavailableWithoutAttributionRepo(t *testing.T) {
	svc := NewTrackService(trackOnlyRepo{}, nil)
	userID := uuid.NewString()
	touch := attribution.FirstTouch{Source: "chatgpt.com", FirstSeenAt: time.Now().UTC()}

	err := svc.RecordFirstTouch(context.Background(), userID, touch)
	require.Error(t, err)
	var we *webx.Error
	require.ErrorAs(t, err, &we)
	assert.Equal(t, http.StatusServiceUnavailable, we.Status)
	assert.Equal(t, webx.CodeUnavailable, we.Code)

	_, _, err = svc.GetFirstTouch(context.Background(), userID)
	require.Error(t, err)
	_, err = svc.AggregateFirstTouch(context.Background(), time.Time{})
	require.Error(t, err)
}
