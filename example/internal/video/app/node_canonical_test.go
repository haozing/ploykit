package videoapp

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCanonicalBundleJSON_StringEscapingAndKeyOrder(t *testing.T) {
	// Literal backslash-u003c inside a string must round-trip as an escaped
	// backslash plus text — the old post-ReplaceAll pass corrupted it into a
	// JSON-illegal `"\<"`.
	got, err := CanonicalBundleJSON([]byte(`{"s":"\\u003c"}`))
	require.NoError(t, err)
	assert.Equal(t, `{"s":"\\u003c"}`, got)

	// <, >, &, U+2028 and U+2029 stay literal like JSON.stringify.
	got, err = CanonicalBundleJSON([]byte(`{"s":"<>&\u2028\u2029"}`))
	require.NoError(t, err)
	assert.Equal(t, "{\"s\":\"<>&\u2028\u2029\"}", got)

	// JS key sort is UTF-16 code-unit order: the surrogate pair for U+1F44D
	// (0xD83D 0xDC4D) sorts before U+E000 (0xE000), opposite to UTF-8 order.
	got, err = CanonicalBundleJSON([]byte(`{"👍":1,"\ue000":2}`))
	require.NoError(t, err)
	assert.Equal(t, "{\"👍\":1,\"\ue000\":2}", got)
}

func TestCanonicalBundleJSON_TrailingGarbageRejected(t *testing.T) {
	_, err := CanonicalBundleJSON([]byte(`{"a":1}garbage`))
	require.Error(t, err)

	_, err = CanonicalBundleJSON([]byte(`{"a":1} {"b":2}`))
	require.Error(t, err)
}
