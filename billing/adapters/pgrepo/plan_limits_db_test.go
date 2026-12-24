package pgrepo

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPlanLimits_LimitModeSoftSurvivesReadsAndAdminUpdate(t *testing.T) {
	repo := subTestDB(t)
	ctx := context.Background()
	const code = "limit_mode_soft_test"
	_, err := repo.pool.Exec(ctx, `
		INSERT INTO plan (code, name, limits, sort_no, currency)
		VALUES ($1, 'soft mode plan',
		        '{"price_monthly_cents":9900,"tasks_monthly":50,"limit_mode":"soft",
		          "metered_tasks_monthly_unit_cents":10,"metered_tasks_monthly_included":100}'::jsonb,
		        77, 'CNY')`, code)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = repo.pool.Exec(context.Background(), `DELETE FROM plan WHERE code = $1`, code)
	})

	plans, err := repo.ListPlans(ctx)
	require.NoError(t, err)
	found := false
	for _, p := range plans {
		if p.Code != code {
			continue
		}
		found = true
		assert.Equal(t, 9900, p.Limits["price_monthly_cents"], "price key must not be dropped by string config")
		assert.Equal(t, 50, p.Limits["tasks_monthly"])
		assert.Equal(t, 10, p.Limits["metered_tasks_monthly_unit_cents"])
	}
	require.True(t, found, "seeded plan must be listed")

	plan, ok, err := repo.GetPlan(ctx, code)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, 9900, plan.Limits["price_monthly_cents"])
	assert.Equal(t, 50, plan.Limits["tasks_monthly"])

	// ListMeteredWorkspaces must also keep the numeric limits when the same
	// JSONB carries "limit_mode":"soft".
	exp := time.Now().UTC().AddDate(0, 1, 0)
	ws := seedWS(t, repo, code, "", &exp)
	metered, err := repo.ListMeteredWorkspaces(ctx, "2026-09", "", 50)
	require.NoError(t, err)
	var got *int
	for _, m := range metered {
		if m.WorkspaceID == ws {
			v := m.Limits["metered_tasks_monthly_unit_cents"]
			got = &v
		}
	}
	require.NotNil(t, got, "metered workspace must be listed")
	assert.Equal(t, 10, *got)

	// Admin update replaces the numeric keys but keeps the non-integer
	// configuration key limit_mode intact.
	foundPlan, err := repo.UpdatePlan(ctx, code, "soft mode plan 2",
		`{"price_monthly_cents":8800,"tasks_monthly":80}`, 78, "CNY")
	require.NoError(t, err)
	require.True(t, foundPlan)

	var raw []byte
	require.NoError(t, repo.pool.QueryRow(ctx, `SELECT limits FROM plan WHERE code = $1`, code).Scan(&raw))
	var stored map[string]any
	require.NoError(t, json.Unmarshal(raw, &stored))
	assert.Equal(t, "soft", stored["limit_mode"], "admin round-trip must not turn soft into a lost key")
	assert.EqualValues(t, 8800, stored["price_monthly_cents"])
	assert.EqualValues(t, 80, stored["tasks_monthly"])
	_, oldKeyGone := stored["metered_tasks_monthly_unit_cents"]
	assert.False(t, oldKeyGone, "numeric full-replace semantics still drop omitted numeric keys")

	after, ok, err := repo.GetPlan(ctx, code)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, 8800, after.Limits["price_monthly_cents"])
}
