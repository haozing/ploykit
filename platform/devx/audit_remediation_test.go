package devx

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/mcpx"
	"github.com/haozing/ploykit/platform/webx"
)

func TestDoctor_DurationMSIsMilliseconds(t *testing.T) {
	d := NewDoctor()
	d.Register(Check{Name: "sleeper", Summary: "sleeps", Run: func(ctx context.Context) Result {
		time.Sleep(20 * time.Millisecond)
		return Result{Pass: true}
	}})
	out := d.RunDoctor(context.Background(), time.Second)
	assert.GreaterOrEqual(t, out.DurationMS, int64(15))
	assert.Less(t, out.DurationMS, int64(5000), "duration_ms must be milliseconds, not nanoseconds")

	b, err := json.Marshal(out)
	require.NoError(t, err)
	var raw map[string]any
	require.NoError(t, json.Unmarshal(b, &raw))
	ms, ok := raw["duration_ms"].(float64)
	require.True(t, ok)
	assert.Less(t, ms, float64(5000), "serialized duration_ms must stay in milliseconds")
}

func TestSealKeyCheck_MasterSecretFallback(t *testing.T) {
	t.Setenv("PLOYKIT_SEAL_KEY", "")
	t.Setenv("PLOYKIT_MASTER_SECRET", "master-secret-value")
	res := SealKeyCheck("PLOYKIT_SEAL_KEY").Run(context.Background())
	assert.True(t, res.Pass, "master secret satisfies credential sealing")
	assert.Contains(t, res.Detail, "PLOYKIT_MASTER_SECRET")

	t.Setenv("PLOYKIT_MASTER_SECRET", "")
	res = SealKeyCheck("PLOYKIT_SEAL_KEY").Run(context.Background())
	assert.False(t, res.Pass)
	assert.Contains(t, res.FixHint, "PLOYKIT_SEAL_KEY")
}

func TestJobsClampListLimit(t *testing.T) {
	assert.Equal(t, 50, clampListLimit(0))
	assert.Equal(t, 50, clampListLimit(-1))
	assert.Equal(t, 75, clampListLimit(75))
	assert.Equal(t, 200, clampListLimit(201))
}

func TestDevToolErrorResult_MapsNotWiredLikeHTTP(t *testing.T) {
	res := devToolErrorResult(ErrNotWired)
	require.True(t, res.IsError)
	te, ok := res.StructuredContent.(*mcpx.ToolError)
	require.True(t, ok)
	assert.Equal(t, webx.CodeNotFound, te.Code)
}
