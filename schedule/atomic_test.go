package schedule

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type atomicFakeRepo struct {
	*fakeRepo
	claimed []Claimed
	fireErr error
}

func (r *atomicFakeRepo) ClaimDueAtomic(_ context.Context, _ time.Time, _ int, fire FireTxFunc) (int, error) {
	total := 0
	for _, c := range r.claimed {
		n, err := fire(context.Background(), nil, c)
		if err != nil {
			// Emulate a transaction rollback: the plan stays due.
			return total, nil
		}
		total += n
	}
	return total, nil
}

func TestScanOnceAtomicPath(t *testing.T) {
	ctx := context.Background()
	due := fixedNow.Add(-5 * time.Second)
	plan := SchedulePlan{ID: "p1", WorkspaceID: "ws-1", Kind: "k", CronExpr: "0 9 * * *",
		Timezone: "UTC", Misfire: MisfireSkip, Enabled: true}

	t.Run("uses FireTx and returns fired count", func(t *testing.T) {
		repo := &atomicFakeRepo{
			fakeRepo: newFakeRepo(),
			claimed:  []Claimed{{Plan: plan, Due: due}},
		}
		var gotPlan string
		var gotAt time.Time
		w := &ScannerWorker{
			Repo: repo,
			Now:  func() time.Time { return fixedNow },
			FireTx: func(_ context.Context, _ pgx.Tx, p SchedulePlan, at time.Time) error {
				gotPlan = p.ID
				gotAt = at
				return nil
			},
		}
		n, err := w.ScanOnce(ctx)
		require.NoError(t, err)
		assert.Equal(t, 1, n)
		assert.Equal(t, "p1", gotPlan)
		assert.True(t, gotAt.Equal(due))
	})

	t.Run("misfire skip returns zero fires without error", func(t *testing.T) {
		lateDue := fixedNow.Add(-10 * time.Minute)
		repo := &atomicFakeRepo{
			fakeRepo: newFakeRepo(),
			claimed:  []Claimed{{Plan: plan, Due: lateDue}},
		}
		called := false
		w := &ScannerWorker{
			Repo: repo,
			Now:  func() time.Time { return fixedNow },
			FireTx: func(context.Context, pgx.Tx, SchedulePlan, time.Time) error {
				called = true
				return nil
			},
		}
		n, err := w.ScanOnce(ctx)
		require.NoError(t, err)
		assert.Zero(t, n)
		assert.False(t, called, "overdue skip plan must not enqueue")
	})

	t.Run("enqueue error is swallowed per plan (claim rolled back by repo)", func(t *testing.T) {
		repo := &atomicFakeRepo{
			fakeRepo: newFakeRepo(),
			claimed:  []Claimed{{Plan: plan, Due: due}},
		}
		w := &ScannerWorker{
			Repo: repo,
			Now:  func() time.Time { return fixedNow },
			FireTx: func(context.Context, pgx.Tx, SchedulePlan, time.Time) error {
				return assert.AnError
			},
		}
		n, err := w.ScanOnce(ctx)
		require.NoError(t, err)
		assert.Zero(t, n)
	})
}
