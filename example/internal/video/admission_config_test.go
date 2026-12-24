package video

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	videoapp "myproduct/internal/video/app"
)

func TestResolveAdmissionPolicy_Defaults(t *testing.T) {
	t.Setenv("VIDEO_MAX_CONCURRENT_FREE", "")
	t.Setenv("VIDEO_MAX_CONCURRENT_PAID", "")
	t.Setenv("VIDEO_BUDGET_24H_FREE", "")
	t.Setenv("VIDEO_BUDGET_24H_PAID", "")
	t.Setenv("VIDEO_LEASE_TTL", "")
	t.Setenv("VIDEO_PAID_PLAN_CODES", "")

	p := resolveAdmissionPolicy(nil)
	assert.Equal(t, videoapp.AdmissionLimits{MaxConcurrent: 1, Budget24h: 5}, p.Free)
	assert.Equal(t, videoapp.AdmissionLimits{MaxConcurrent: 4, Budget24h: 100}, p.Paid)
	assert.Equal(t, 2*time.Hour, p.LeaseTTL)
	assert.Nil(t, p.PaidPlanCodes, "nil = any plan except free counts as paid")
}

func TestResolveAdmissionPolicy_EnvOverrides(t *testing.T) {
	t.Setenv("VIDEO_MAX_CONCURRENT_FREE", "2")
	t.Setenv("VIDEO_MAX_CONCURRENT_PAID", "8")
	t.Setenv("VIDEO_BUDGET_24H_FREE", "3")
	t.Setenv("VIDEO_BUDGET_24H_PAID", "-1")
	t.Setenv("VIDEO_LEASE_TTL", "45m")
	t.Setenv("VIDEO_PAID_PLAN_CODES", "pro, enterprise")

	p := resolveAdmissionPolicy(nil)
	assert.Equal(t, videoapp.AdmissionLimits{MaxConcurrent: 2, Budget24h: 3}, p.Free)
	assert.Equal(t, videoapp.AdmissionLimits{MaxConcurrent: 8, Budget24h: -1}, p.Paid,
		"negative budget = unlimited")
	assert.Equal(t, 45*time.Minute, p.LeaseTTL)
	assert.True(t, p.PaidPlanCodes["pro"])
	assert.True(t, p.PaidPlanCodes["enterprise"])
}

func TestResolveAdmissionPolicy_ExplicitOverrideWins(t *testing.T) {
	t.Setenv("VIDEO_MAX_CONCURRENT_FREE", "99")
	override := &videoapp.AdmissionPolicy{
		Free:     videoapp.AdmissionLimits{MaxConcurrent: 7, Budget24h: 7},
		Paid:     videoapp.AdmissionLimits{MaxConcurrent: 9, Budget24h: 9},
		LeaseTTL: time.Minute,
	}
	p := resolveAdmissionPolicy(override)
	require.Equal(t, *override, p)
}
