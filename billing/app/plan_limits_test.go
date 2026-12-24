package app

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParsePlanLimits_ToleratesNonIntegerConfig(t *testing.T) {
	got, err := ParsePlanLimits([]byte(`{
		"price_monthly_cents": 9900,
		"tasks_monthly": 50,
		"trial_days": 14,
		"limit_mode": "soft",
		"flag": true,
		"quoted_number": "50"
	}`))
	require.NoError(t, err)
	assert.Equal(t, map[string]int{
		"price_monthly_cents": 9900,
		"tasks_monthly":       50,
		"trial_days":          14,
	}, got, "integer limits/prices survive non-integer keys; config strings are skipped")

	empty, err := ParsePlanLimits([]byte(`null`))
	require.NoError(t, err)
	assert.Empty(t, empty)

	_, err = ParsePlanLimits([]byte(`[]`))
	assert.Error(t, err, "a non-object payload is a malformed plan limits value")
}
