package audit

import (
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPrepareMeta_SanitizesRedactsAndCaps(t *testing.T) {
	t.Run("error values become readable strings", func(t *testing.T) {
		got, err := prepareMeta(map[string]any{"error": errors.New("boom\x00")})
		require.NoError(t, err)
		m := got.(map[string]any)
		assert.Equal(t, "boom", m["error"], "errors must not serialize as {}")
	})

	t.Run("NUL and invalid UTF-8 are stripped from keys and values", func(t *testing.T) {
		got, err := prepareMeta(map[string]any{
			"k\x00ey": "a\x00b",
			"nested":  map[string]string{"s": "x\xffy", "note": "ok\x00"},
		})
		require.NoError(t, err)
		m := got.(map[string]any)
		assert.Equal(t, "ab", m["key"])
		nested := m["nested"].(map[string]string)
		assert.Equal(t, "x\ufffdy", nested["s"])
		assert.Equal(t, "ok", nested["note"])
	})

	t.Run("nested string collections and sensitive keys are redacted", func(t *testing.T) {
		in := map[string]any{
			"password": "plain-password-123",
			"token":    "short-opaque-tok",
			"nested": map[string]string{
				"api_key": "short-key",
				"note":    "safe",
			},
			"list":  []string{"ghp_" + strings.Repeat("x1y2z3", 7), "plain"},
			"typed": []map[string]any{{"password": "plain"}},
			"url":   "https://app.test/cb?access_token=" + strings.Repeat("a", 24),
		}
		got, err := prepareMeta(in)
		require.NoError(t, err)
		m := got.(map[string]any)
		assert.Equal(t, redactedSensitiveValue, m["password"])
		assert.Equal(t, redactedSensitiveValue, m["token"])
		nested := m["nested"].(map[string]string)
		assert.Equal(t, redactedSensitiveValue, nested["api_key"])
		assert.Equal(t, "safe", nested["note"])
		list := m["list"].([]string)
		assert.Contains(t, list[0], "[REDACTED:github_token]")
		assert.Equal(t, "plain", list[1])
		typed := m["typed"].([]any)
		assert.Equal(t, redactedSensitiveValue, typed[0].(map[string]any)["password"])
		assert.Contains(t, m["url"], "[REDACTED:query_secret]")
		assert.NotContains(t, m["url"], strings.Repeat("a", 24))

		assert.Equal(t, "plain-password-123", in["password"], "caller input is not mutated")
		assert.Equal(t, "short-key", in["nested"].(map[string]string)["api_key"])
	})

	t.Run("oversized metadata is replaced by a marker", func(t *testing.T) {
		got, err := prepareMeta(map[string]any{"blob": strings.Repeat("x", MaxMetadataBytes+10)})
		require.NoError(t, err)
		m := got.(map[string]any)
		assert.Equal(t, true, m["truncated"])
		assert.EqualValues(t, MaxMetadataBytes, m["limit_bytes"])
		assert.Greater(t, m["original_bytes"].(int), MaxMetadataBytes)
	})

	t.Run("unserializable metadata fails explicitly", func(t *testing.T) {
		_, err := prepareMeta(map[string]any{"ch": make(chan int)})
		require.Error(t, err)
	})
}

func TestRecord_SanitizedMetaArguments(t *testing.T) {
	fake := &captureExecer{}
	r := NewRecorder(nil, nil)
	r.writer = fake
	ctx := webxRequestIDCtx(t, "req-meta")

	r.Record(ctx, nil, nil, "action", "order", "o1", map[string]any{
		"password": "plain",
		"error":    errors.New("boom"),
	})
	require.Equal(t, 1, fake.calls)
	meta := fake.args[8].(map[string]any)
	assert.Equal(t, redactedSensitiveValue, meta["password"])
	assert.Equal(t, "boom", meta["error"])
	assert.Equal(t, "req-meta", fake.args[7])
}
