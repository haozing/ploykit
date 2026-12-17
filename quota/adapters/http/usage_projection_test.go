package quotahttp

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/quota"
)

func TestToUsageItem_RemainingProjectionShape(t *testing.T) {
	reset := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	item := toUsageItem(quota.Status{
		Key: "tasks_monthly", Limit: 50, Used: 40, Granted: 5, Reserved: 5, Period: "2026-12",
		Available: 10, Unlimited: false, Mode: quota.LimitModeHard,
		OverLimit: false, Exhausted: false, ResetsAt: &reset,
	})
	assert.Equal(t, "tasks_monthly", item.Key)
	assert.Equal(t, int64(50), item.Limit)
	assert.Equal(t, int64(40), item.Used)
	assert.Equal(t, int64(5), item.Granted)
	assert.Equal(t, int64(5), item.Reserved)
	assert.Equal(t, int64(10), item.Remaining.Available)
	assert.False(t, item.Remaining.Unlimited)
	assert.Equal(t, quota.LimitModeHard, item.Remaining.Mode)
	assert.False(t, item.Remaining.OverLimit)
	assert.False(t, item.Remaining.Exhausted)
	require.NotNil(t, item.Remaining.ResetsAt)
	assert.True(t, item.Remaining.ResetsAt.Equal(reset))

	raw, err := json.Marshal(item)
	require.NoError(t, err)
	var m map[string]any
	require.NoError(t, json.Unmarshal(raw, &m))
	rem, ok := m["remaining"].(map[string]any)
	require.True(t, ok, "remaining projection must be an additive nested object: %s", raw)
	assert.Equal(t, float64(10), rem["available"])
	assert.Equal(t, "hard", rem["mode"])
	assert.Equal(t, "2027-01-01T00:00:00Z", rem["resets_at"])
	for _, legacy := range []string{"key", "limit", "used", "granted", "reserved", "period"} {
		assert.Contains(t, m, legacy)
	}
}
