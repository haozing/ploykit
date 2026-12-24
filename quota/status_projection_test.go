package quota

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStatusProject_HardFinite(t *testing.T) {
	now := time.Date(2026, 12, 17, 10, 30, 0, 0, time.UTC)
	st := Status{Key: "tasks_monthly", Limit: 50, Used: 40, Granted: 0, Reserved: 0, Period: "2026-12"}
	st.Project(LimitModeHard, now)

	assert.Equal(t, int64(10), st.Available)
	assert.False(t, st.Unlimited)
	assert.Equal(t, LimitModeHard, st.Mode)
	assert.False(t, st.OverLimit)
	assert.False(t, st.Exhausted)
	require.NotNil(t, st.ResetsAt)
	assert.True(t, st.ResetsAt.Equal(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)), "resets at next UTC month")
	assert.False(t, st.Exceeded())
}

func TestStatusProject_ReservedDeductsAvailableAndExhausts(t *testing.T) {
	now := time.Date(2026, 2, 10, 0, 0, 0, 0, time.UTC)

	// Reserved consumes remaining capacity and blocks new work, but legacy
	// Exceeded() must still ignore Reserved (used is still below capacity).
	st := Status{Limit: 100, Used: 50, Reserved: 60}
	st.Project(LimitModeHard, now)
	assert.Equal(t, int64(0), st.Available, "available never goes negative")
	assert.False(t, st.OverLimit, "actual usage has not reached capacity")
	assert.True(t, st.Exhausted, "used+reserved >= capacity blocks new work")
	assert.False(t, st.Exceeded(), "Exceeded must keep its legacy used-only semantics")

	// Same fixture without reserved would leave capacity; adding reserved
	// reduces available by exactly that amount.
	st2 := Status{Limit: 100, Used: 50, Reserved: 20}
	st2.Project(LimitModeHard, now)
	assert.Equal(t, int64(30), st2.Available)
	assert.False(t, st2.Exhausted)

	// Hard full: used reached capacity => both OverLimit and Exhausted true.
	st3 := Status{Limit: 100, Used: 100, Reserved: 0}
	st3.Project(LimitModeHard, now)
	assert.Equal(t, int64(0), st3.Available)
	assert.True(t, st3.OverLimit)
	assert.True(t, st3.Exhausted)
	assert.True(t, st3.Exceeded())
}

func TestStatusProject_GrantedExtendsCapacity(t *testing.T) {
	now := time.Date(2026, 2, 10, 0, 0, 0, 0, time.UTC)
	st := Status{Limit: 50, Granted: 20, Used: 60, Reserved: 5}
	st.Project(LimitModeHard, now)

	assert.Equal(t, int64(5), st.Available, "limit 50 + granted 20 - used 60 - reserved 5 = 5")
	assert.False(t, st.OverLimit)
	assert.False(t, st.Exhausted)
	assert.False(t, st.Exceeded(), "legacy Exceeded also counts Granted")

	// Exhausted boundary with grants: used+reserved == limit+granted.
	st2 := Status{Limit: 50, Granted: 20, Used: 65, Reserved: 5}
	st2.Project(LimitModeHard, now)
	assert.Equal(t, int64(0), st2.Available)
	assert.False(t, st2.OverLimit, "used 65 < capacity 70")
	assert.True(t, st2.Exhausted, "used 65 + reserved 5 == capacity 70")
}

func TestStatusProject_Unlimited(t *testing.T) {
	now := time.Date(2026, 2, 10, 0, 0, 0, 0, time.UTC)
	for _, mode := range []string{LimitModeHard, LimitModeSoft} {
		st := Status{Limit: -1, Used: 1 << 60, Reserved: 100}
		st.Project(mode, now)
		assert.True(t, st.Unlimited, "mode=%s", mode)
		assert.Equal(t, int64(0), st.Available, "mode=%s", mode)
		assert.Equal(t, mode, st.Mode)
		assert.False(t, st.OverLimit, "mode=%s", mode)
		assert.False(t, st.Exhausted, "mode=%s", mode)
		assert.Nil(t, st.ResetsAt, "unlimited has no period reset (mode=%s)", mode)
		assert.False(t, st.Exceeded(), "mode=%s", mode)
	}
}

func TestStatusProject_SoftOverLimit(t *testing.T) {
	now := time.Date(2026, 2, 10, 0, 0, 0, 0, time.UTC)

	// Soft mode at exactly capacity: not over limit (needs >), not exhausted.
	atCap := Status{Limit: 50, Used: 50}
	atCap.Project(LimitModeSoft, now)
	assert.Equal(t, int64(0), atCap.Available)
	assert.False(t, atCap.OverLimit, "soft mode OverLimit requires actual overrun (> capacity)")
	assert.False(t, atCap.Exhausted, "soft mode never exhausts new work")
	assert.True(t, atCap.Exceeded(), "legacy Exceeded still true at >= capacity")

	// Soft mode past capacity: OverLimit true, Exhausted false.
	over := Status{Limit: 50, Used: 51}
	over.Project(LimitModeSoft, now)
	assert.Equal(t, int64(0), over.Available)
	assert.True(t, over.OverLimit)
	assert.False(t, over.Exhausted)
	assert.Equal(t, LimitModeSoft, over.Mode)
	assert.True(t, over.Exceeded())
	require.NotNil(t, over.ResetsAt, "finite quotas reset regardless of mode")

	// Reserved does not exhaust soft mode either.
	reserved := Status{Limit: 50, Used: 50, Reserved: 100}
	reserved.Project(LimitModeSoft, now)
	assert.Equal(t, int64(0), reserved.Available)
	assert.False(t, reserved.OverLimit)
	assert.False(t, reserved.Exhausted)
}

func TestStatusProject_DefaultModeAndResetsAt(t *testing.T) {
	now := time.Date(2026, 12, 31, 23, 59, 59, 0, time.UTC)
	st := Status{Limit: 10, Used: 1}
	st.Project("", now)
	assert.Equal(t, LimitModeHard, st.Mode, "empty/unknown mode defaults to hard")
	require.NotNil(t, st.ResetsAt)
	assert.True(t, st.ResetsAt.Equal(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)), "December rolls into next year")

	// Non-UTC input uses the UTC period boundary.
	cst := time.Date(2026, 11, 30, 23, 30, 0, 0, time.FixedZone("CST", -5*3600)) // 2026-12-01 04:30 UTC
	st2 := Status{Limit: 10}
	st2.Project(LimitModeHard, cst)
	require.NotNil(t, st2.ResetsAt)
	assert.True(t, st2.ResetsAt.Equal(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)))

	// Zero time has no reset boundary to derive.
	st3 := Status{Limit: 10}
	st3.Project(LimitModeHard, time.Time{})
	assert.Nil(t, st3.ResetsAt)
}

// TestStatusStruct_JSONFieldsAndLegacyDecode pins the Go struct JSON tags
// and legacy decoding; the HTTP wire shape (nested remaining) is covered by
// quota/adapters/http usage_projection_test.go.
func TestStatusStruct_JSONFieldsAndLegacyDecode(t *testing.T) {
	reset := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	st := Status{
		Key: "tasks_monthly", Limit: 50, Used: 20, Granted: 5, Reserved: 5, Period: "2026-12",
		Available: 30, Unlimited: false, Mode: LimitModeHard, OverLimit: false, Exhausted: false,
		ResetsAt: &reset,
	}
	raw, err := json.Marshal(st)
	require.NoError(t, err)

	var m map[string]any
	require.NoError(t, json.Unmarshal(raw, &m))
	for _, key := range []string{
		"key", "limit", "used", "granted", "reserved", "period",
		"available", "unlimited", "mode", "over_limit", "exhausted", "resets_at",
	} {
		assert.Contains(t, m, key)
	}
	assert.Equal(t, float64(30), m["available"])

	// Legacy payloads (without the new projection keys) still decode cleanly.
	var legacy Status
	require.NoError(t, json.Unmarshal([]byte(`{"key":"tasks_monthly","limit":50,"used":20,"granted":5,"reserved":5,"period":"2026-12"}`), &legacy))
	assert.Equal(t, int64(50), legacy.Limit)
	assert.Equal(t, int64(20), legacy.Used)
	assert.Equal(t, "", legacy.Mode)
	assert.Equal(t, int64(0), legacy.Available)
}

// TestRemaining_DBProjection exercises Check/Remaining against real quota rows
// (hard, soft overrun, unlimited, reserved and granted). DB-gated like the
// other integration tests in this package.
func TestRemaining_DBProjection(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	now := time.Now().UTC()

	t.Run("hard finite with grant and reservation", func(t *testing.T) {
		ws := seedPlanWS(t, pool, `{"tasks_monthly":50,"limit_mode":"hard"}`)
		svc := NewService(pool)
		unlocked, err := svc.Grant(ctx, ws, "tasks_monthly", "test", "rem-hard-"+ws, 10, now)
		require.NoError(t, err)
		require.True(t, unlocked)
		require.NoError(t, svc.Consume(ctx, ws, "tasks_monthly", 20, now))
		_, err = svc.Reserve(ctx, ws, "tasks_monthly", 5, "rem-hard-res-"+ws, ReserveOpts{})
		require.NoError(t, err)

		st, err := svc.Remaining(ctx, ws, "tasks_monthly", now)
		require.NoError(t, err)
		assert.Equal(t, int64(50), st.Limit)
		assert.Equal(t, int64(20), st.Used)
		assert.Equal(t, int64(10), st.Granted)
		assert.Equal(t, int64(5), st.Reserved)
		assert.Equal(t, int64(35), st.Available)
		assert.False(t, st.Unlimited)
		assert.Equal(t, LimitModeHard, st.Mode)
		assert.False(t, st.OverLimit)
		assert.False(t, st.Exhausted)
		require.NotNil(t, st.ResetsAt)
		assert.True(t, st.ResetsAt.Equal(*nextPeriodStart(now)))
	})

	t.Run("soft overrun", func(t *testing.T) {
		ws := seedPlanWS(t, pool, `{"tasks_monthly":50,"limit_mode":"soft"}`)
		svc := NewService(pool)
		require.NoError(t, svc.Consume(ctx, ws, "tasks_monthly", 51, now))

		st, err := svc.Remaining(ctx, ws, "tasks_monthly", now)
		require.NoError(t, err)
		assert.Equal(t, int64(0), st.Available)
		assert.Equal(t, LimitModeSoft, st.Mode)
		assert.True(t, st.OverLimit)
		assert.False(t, st.Exhausted)
		assert.True(t, st.Exceeded())
	})

	t.Run("unlimited", func(t *testing.T) {
		ws := seedPlanWS(t, pool, `{"tasks_monthly":-1,"limit_mode":"hard"}`)
		svc := NewService(pool)
		require.NoError(t, svc.Consume(ctx, ws, "tasks_monthly", 3, now))

		st, err := svc.Remaining(ctx, ws, "tasks_monthly", now)
		require.NoError(t, err)
		assert.True(t, st.Unlimited)
		assert.Equal(t, int64(0), st.Available)
		assert.False(t, st.OverLimit)
		assert.False(t, st.Exhausted)
		assert.Nil(t, st.ResetsAt)
	})
}
