package pgrepo

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/attribution"
)

// seedAttributionUser inserts a throwaway user row so the user_attribution FK
// is satisfied; deleting the user cascades the attribution row (cleanup).
func seedAttributionUser(t *testing.T, repo *Repo, uid string) {
	t.Helper()
	ctx := context.Background()
	_, err := repo.pool.Exec(ctx,
		`INSERT INTO "user" (id, email) VALUES ($1, $2)`, uid, "attr-"+uid+"@test.dev")
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = repo.pool.Exec(context.Background(), `DELETE FROM "user" WHERE id = $1`, uid)
	})
}

func TestAttribution_RecordGetIdempotentNoOverwrite(t *testing.T) {
	repo, pool, closeDB := anTestDB(t)
	defer closeDB()
	ctx := context.Background()

	userID := uuid.NewString()
	seedAttributionUser(t, repo, userID)
	firstSeen := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	first := attribution.FirstTouch{
		Source:       "chatgpt.com",
		Medium:       "ai",
		Campaign:     "launch",
		Term:         "geo",
		Content:      "cta",
		GCLID:        "gclid-1",
		LandingPath:  "/pricing",
		ReferrerHost: "chatgpt.com",
		FirstSeenAt:  firstSeen,
	}

	err := repo.RecordFirstTouch(ctx, userID, first, firstSeen.Add(time.Minute))
	require.NoError(t, err)

	got, found, err := repo.GetFirstTouch(ctx, userID)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, first.Source, got.Source)
	assert.Equal(t, first.Medium, got.Medium)
	assert.Equal(t, first.Campaign, got.Campaign)
	assert.Equal(t, first.Term, got.Term)
	assert.Equal(t, first.Content, got.Content)
	assert.Equal(t, first.GCLID, got.GCLID)
	assert.Equal(t, first.LandingPath, got.LandingPath)
	assert.Equal(t, first.ReferrerHost, got.ReferrerHost)
	assert.True(t, got.FirstSeenAt.Equal(firstSeen))

	// Second touch for the same user: ON CONFLICT DO NOTHING, not overwritten.
	second := attribution.FirstTouch{Source: "google.com", Medium: "cpc", FirstSeenAt: firstSeen.Add(2 * time.Hour)}
	err = repo.RecordFirstTouch(ctx, userID, second, firstSeen.Add(2*time.Hour))
	require.NoError(t, err)

	got, found, err = repo.GetFirstTouch(ctx, userID)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "chatgpt.com", got.Source)
	assert.Equal(t, "ai", got.Medium)

	var n int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM user_attribution WHERE user_id = $1`, userID).Scan(&n))
	assert.Equal(t, 1, n)
}

func TestAttribution_GetMissing(t *testing.T) {
	repo, _, closeDB := anTestDB(t)
	defer closeDB()
	got, found, err := repo.GetFirstTouch(context.Background(), uuid.NewString())
	require.NoError(t, err)
	assert.False(t, found)
	assert.True(t, got.IsEmpty())
}

func TestAttribution_AggregateAndTimeFilter(t *testing.T) {
	repo, _, closeDB := anTestDB(t)
	defer closeDB()
	ctx := context.Background()

	early := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	late := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	srcA := "attr-src-" + uuid.NewString()[:8]
	srcB := "attr-src-" + uuid.NewString()[:8]

	u1, u2, u3 := uuid.NewString(), uuid.NewString(), uuid.NewString()
	for _, uid := range []string{u1, u2, u3} {
		seedAttributionUser(t, repo, uid)
	}
	err := repo.RecordFirstTouch(ctx, u1, attribution.FirstTouch{Source: srcA, Medium: "ai", FirstSeenAt: early}, early)
	require.NoError(t, err)
	err = repo.RecordFirstTouch(ctx, u2, attribution.FirstTouch{Source: srcA, Medium: "ai", FirstSeenAt: late}, late)
	require.NoError(t, err)
	err = repo.RecordFirstTouch(ctx, u3, attribution.FirstTouch{Source: srcB, Medium: "cpc", FirstSeenAt: late}, late)
	require.NoError(t, err)

	since := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	rows, err := repo.AggregateFirstTouch(ctx, since)
	require.NoError(t, err)
	byKey := map[string]int{}
	for _, r := range rows {
		byKey[r.Source+"/"+r.Medium] = r.Users
	}
	assert.Equal(t, 1, byKey[srcA+"/ai"], "since excludes the early row")
	assert.Equal(t, 1, byKey[srcB+"/cpc"])

	rowsAll, err := repo.AggregateFirstTouch(ctx, time.Time{})
	require.NoError(t, err)
	all := map[string]int{}
	for _, r := range rowsAll {
		all[r.Source+"/"+r.Medium] = r.Users
	}
	assert.Equal(t, 2, all[srcA+"/ai"], "all-time includes the early row")
	assert.Equal(t, 1, all[srcB+"/cpc"], "all-time includes all sources")

	rowsRange, err := repo.AggregateFirstTouchRange(ctx, early, late)
	require.NoError(t, err)
	byRange := map[string]int{}
	for _, r := range rowsRange {
		byRange[r.Source+"/"+r.Medium] = r.Users
	}
	assert.Equal(t, 1, byRange[srcA+"/ai"], "half-open [from,to) includes the early row only")
	assert.Equal(t, 0, byRange[srcB+"/cpc"], "to bound excludes rows at/after late")

	// Delete one user: FK ON DELETE CASCADE removes the attribution row.
	_, err = repo.pool.Exec(ctx, `DELETE FROM "user" WHERE id = $1`, u1)
	require.NoError(t, err)
	_, found, err := repo.GetFirstTouch(ctx, u1)
	require.NoError(t, err)
	assert.False(t, found, "account purge cascades attribution cleanup")
}
