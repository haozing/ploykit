package task

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/quota"
)

// withTaskPlan points the test workspace at a fresh plan with the given
// tasks_monthly limit and restores the default on cleanup.
func withTaskPlan(t *testing.T, e *taskEnv, limit int64) {
	t.Helper()
	ctx := context.Background()
	code := fmt.Sprintf("taskfix_%d", time.Now().UnixNano())
	limits, err := json.Marshal(map[string]int64{"tasks_monthly": limit})
	require.NoError(t, err)
	_, err = e.pool.Exec(ctx, `
		INSERT INTO plan (code, name, limits, sort_no, currency)
		VALUES ($1, $1, $2::jsonb, 99, 'USD')`, code, limits)
	require.NoError(t, err)
	_, err = e.pool.Exec(ctx, `UPDATE workspace SET plan_code=$2 WHERE id=$1`, e.wsID, code)
	require.NoError(t, err)
	t.Cleanup(func() {
		cctx := context.Background()
		_, _ = e.pool.Exec(cctx, `UPDATE workspace SET plan_code='free' WHERE id=$1`, e.wsID)
		_, _ = e.pool.Exec(cctx, `DELETE FROM plan WHERE code=$1`, code)
	})
}

func taskCount(t *testing.T, e *taskEnv, wsID string) int {
	t.Helper()
	var n int
	require.NoError(t, e.pool.QueryRow(context.Background(),
		`SELECT count(*) FROM task WHERE workspace_id=$1 AND removed_at IS NULL`, wsID).Scan(&n))
	return n
}

func taskPlanUsed(t *testing.T, e *taskEnv) int64 {
	t.Helper()
	st, err := e.d.Quota.Check(context.Background(), e.wsID, quotaKeyTasksMonthly, time.Now().UTC())
	require.NoError(t, err)
	return st.Used
}

func taskWalletAvailable(t *testing.T, e *taskEnv) int64 {
	t.Helper()
	bal, err := e.d.Quota.CreditBalance(context.Background(), e.wsID, quotaKeyTasksMonthly, time.Now().UTC())
	require.NoError(t, err)
	return bal.Available
}

func TestTaskCreate_AtomicRollbackAfterCharge_DB(t *testing.T) {
	t.Run("plan-funded create rolls back charge when insert fails", func(t *testing.T) {
		e := newTaskEnv(t)
		withTaskPlan(t, e, 2)
		injected := errors.New("injected failure after charge")
		var once sync.Once
		e.d.afterCharge = func(context.Context, pgx.Tx) error {
			var err error
			once.Do(func() { err = injected })
			return err
		}

		w := e.doCreate(t, "atomic task", "atomic-plan-key", e.wsID)
		assert.Equal(t, http.StatusInternalServerError, w.Code, w.Body.String())
		assert.Zero(t, taskPlanUsed(t, e), "failed tx must roll back the plan charge")
		assert.Zero(t, taskCount(t, e, e.wsID), "failed tx must leave no task row")

		// Retry with the same client key after the fault clears: one charge,
		// one row, and a repeat is a replay without another charge.
		w2 := e.doCreate(t, "atomic task", "atomic-plan-key", e.wsID)
		require.Equal(t, http.StatusCreated, w2.Code, w2.Body.String())
		assert.EqualValues(t, 1, taskPlanUsed(t, e))
		assert.Equal(t, 1, taskCount(t, e, e.wsID))

		w3 := e.doCreate(t, "atomic task", "atomic-plan-key", e.wsID)
		require.Equal(t, http.StatusOK, w3.Code, w3.Body.String())
		assert.EqualValues(t, 1, taskPlanUsed(t, e), "replay must not charge again")
		assert.Equal(t, 1, taskCount(t, e, e.wsID))
	})

	t.Run("wallet-funded create rolls back charge when insert fails", func(t *testing.T) {
		e := newTaskEnv(t)
		withTaskPlan(t, e, 0)
		_, err := e.d.Quota.CreditGrant(context.Background(), quota.CreditGrantRequest{
			WorkspaceID: e.wsID, QuotaKey: quotaKeyTasksMonthly, Amount: 2,
			Reason: "credit_pack", RefID: "atomic-wallet", IdemKey: "grant-atomic-wallet",
			Now: time.Now().UTC(),
		})
		require.NoError(t, err)
		require.EqualValues(t, 2, taskWalletAvailable(t, e))

		e.d.afterCharge = func(context.Context, pgx.Tx) error {
			return errors.New("simulated crash after wallet charge")
		}
		w := e.doCreate(t, "wallet atomic", "atomic-wallet-key", e.wsID)
		assert.Equal(t, http.StatusInternalServerError, w.Code, w.Body.String())
		assert.EqualValues(t, 2, taskWalletAvailable(t, e), "wallet lot untouched after rollback")
		assert.Zero(t, taskPlanUsed(t, e))
		assert.Zero(t, taskCount(t, e, e.wsID))

		e.d.afterCharge = nil
		w2 := e.doCreate(t, "wallet atomic", "atomic-wallet-key", e.wsID)
		require.Equal(t, http.StatusCreated, w2.Code, w2.Body.String())
		assert.EqualValues(t, 1, taskWalletAvailable(t, e))
		assert.Equal(t, 1, taskCount(t, e, e.wsID))
	})
}

func TestTaskCreate_ConcurrentIdempotencyChargesOnce_DB(t *testing.T) {
	e := newTaskEnv(t)
	withTaskPlan(t, e, 10)

	var wg sync.WaitGroup
	results := make([]int, 6)
	bodies := make([][]byte, 6)
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			w := e.doCreate(t, "并发幂等扣费", "race-charge-key", e.wsID)
			results[i] = w.Code
			bodies[i] = append([]byte(nil), w.Body.Bytes()...)
		}(i)
	}
	wg.Wait()

	created := 0
	for i, code := range results {
		require.Contains(t, []int{http.StatusOK, http.StatusCreated}, code, string(bodies[i]))
		if code == http.StatusCreated {
			created++
		}
	}
	assert.Equal(t, 1, created, "exactly one request creates the task")
	assert.EqualValues(t, 1, taskPlanUsed(t, e), "duplicate idempotency key charges exactly once")
	assert.Equal(t, 1, taskCount(t, e, e.wsID))
}

func TestTaskCreate_QuotaExhausted_NoTaskRow_DB(t *testing.T) {
	e := newTaskEnv(t)
	withTaskPlan(t, e, 0)

	w := e.doCreate(t, "no quota", "", e.wsID)
	assert.Equal(t, http.StatusPaymentRequired, w.Code, w.Body.String())
	var body webxErrorBody
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	assert.Equal(t, "E_QUOTA_EXCEEDED", body.Code)
	assert.Zero(t, taskPlanUsed(t, e))
	assert.Zero(t, taskCount(t, e, e.wsID), "quota rejection must not insert a task row")
}

type webxErrorBody struct {
	Code    string `json:"error"`
	Message string `json:"message"`
}

func TestTaskIdempotency_BindsRequestPayload_DB(t *testing.T) {
	e := newTaskEnv(t)
	withTaskPlan(t, e, 5)

	w1 := e.doCreate(t, "原始请求", "bind-key", e.wsID)
	require.Equal(t, http.StatusCreated, w1.Code, w1.Body.String())
	var first Task
	require.NoError(t, json.Unmarshal(w1.Body.Bytes(), &first))

	// Same key + same payload replays the existing task.
	w2 := e.doCreate(t, "原始请求", "bind-key", e.wsID)
	require.Equal(t, http.StatusOK, w2.Code, w2.Body.String())
	var second Task
	require.NoError(t, json.Unmarshal(w2.Body.Bytes(), &second))
	assert.Equal(t, first.ID, second.ID)

	// Same key + different title is a conflict, not a replay.
	w3 := e.doCreate(t, "不同请求", "bind-key", e.wsID)
	assert.Equal(t, http.StatusConflict, w3.Code, w3.Body.String())
	var body webxErrorBody
	require.NoError(t, json.Unmarshal(w3.Body.Bytes(), &body))
	assert.Equal(t, "E_CONFLICT", body.Code)
	assert.EqualValues(t, 1, taskPlanUsed(t, e), "conflicting request must not charge")

	// Legacy row with an empty fingerprint still binds through creator+title.
	ctx := context.Background()
	legacyID := "11111111-1111-4111-8111-111111111111"
	_, err := e.pool.Exec(ctx, `
		INSERT INTO task (id, workspace_id, number, title, created_by, idempotency_key)
		VALUES ($1, $2, (SELECT COALESCE(max(number),0)+1 FROM task WHERE workspace_id=$2), '遗留任务', $3, 'legacy-bind')`,
		legacyID, e.wsID, e.userID)
	require.NoError(t, err)

	w4 := e.doCreate(t, "遗留任务", "legacy-bind", e.wsID)
	require.Equal(t, http.StatusOK, w4.Code, w4.Body.String())
	var legacy Task
	require.NoError(t, json.Unmarshal(w4.Body.Bytes(), &legacy))
	assert.Equal(t, legacyID, legacy.ID)

	w5 := e.doCreate(t, "别的标题", "legacy-bind", e.wsID)
	assert.Equal(t, http.StatusConflict, w5.Code, w5.Body.String())
}

type failOnceCombinedReleaser struct {
	inner    *quota.Service
	mu       sync.Mutex
	failNext bool
	calls    int
	success  int
}

func (f *failOnceCombinedReleaser) Consume(context.Context, string, string, int64, time.Time) error {
	return nil
}

func (f *failOnceCombinedReleaser) Release(ctx context.Context, ws, key string, n int64, now time.Time) error {
	return f.inner.Release(ctx, ws, key, n, now)
}

func (f *failOnceCombinedReleaser) ReleaseCombinedConsume(ctx context.Context, req quota.CombinedReleaseRequest) (quota.CombinedReleaseResult, error) {
	f.mu.Lock()
	f.calls++
	fail := f.failNext
	if fail {
		f.failNext = false
	}
	f.mu.Unlock()
	if fail {
		return quota.CombinedReleaseResult{}, errors.New("injected release failure")
	}
	res, err := f.inner.ReleaseCombinedConsume(ctx, req)
	if err == nil {
		f.mu.Lock()
		f.success++
		f.mu.Unlock()
	}
	return res, err
}

func (f *failOnceCombinedReleaser) stats() (calls, success int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls, f.success
}

func TestTaskDeleteQuotaRelease_RepeatDeleteRetriesPending_DB(t *testing.T) {
	e := newTaskEnv(t)
	withTaskPlan(t, e, 1)
	fr := &failOnceCombinedReleaser{inner: e.d.Quota, failNext: true}
	e.d.QuotaReleaser = fr

	tk := e.createTask(t, "重试删除")
	require.Equal(t, http.StatusNoContent, e.doDelete(t, tk.ID, e.wsID).Code)
	assert.EqualValues(t, 1, taskPlanUsed(t, e), "first refund attempt failed")

	// Repeat DELETE still answers 404, but retries the pending refund.
	w := e.doDelete(t, tk.ID, e.wsID)
	assert.Equal(t, http.StatusNotFound, w.Code, w.Body.String())
	assert.Zero(t, taskPlanUsed(t, e), "repeat delete retried the pending refund")
	calls, successes := fr.stats()
	assert.Equal(t, 2, calls)
	assert.Equal(t, 1, successes)

	// Further repeats are 404 and do not release again.
	assert.Equal(t, http.StatusNotFound, e.doDelete(t, tk.ID, e.wsID).Code)
	assert.Zero(t, taskPlanUsed(t, e))
	calls, _ = fr.stats()
	assert.Equal(t, 2, calls)
}

// TestTaskDeleteLegacyOldTaskDoesNotDebitCurrentPeriod_DB pins the fallback
// guard: a legacy task from an earlier month (no combined admission record)
// must not decrement the current month's used counter when deleted.
func TestTaskDeleteLegacyOldTaskDoesNotDebitCurrentPeriod_DB(t *testing.T) {
	e := newTaskEnv(t)
	withTaskPlan(t, e, 5)
	e.d.QuotaReleaser = e.d.Quota

	e.createTask(t, "本月正常任务")
	require.EqualValues(t, 1, taskPlanUsed(t, e))

	legacyID := uuid.NewString()
	oldCreated := time.Now().UTC().AddDate(0, -2, 0)
	_, err := e.pool.Exec(context.Background(), `
		INSERT INTO task (id, workspace_id, number, title, created_by, created_at)
		VALUES ($1, $2, (SELECT COALESCE(max(number),0)+1 FROM task WHERE workspace_id=$2), '旧期遗留任务', $3, $4)`,
		legacyID, e.wsID, e.userID, oldCreated)
	require.NoError(t, err)

	w := e.doDelete(t, legacyID, e.wsID)
	require.Equal(t, http.StatusNoContent, w.Code, w.Body.String())
	assert.EqualValues(t, 1, taskPlanUsed(t, e),
		"deleting an older-period legacy task must not refund the current month")
	var releasedAt *time.Time
	require.NoError(t, e.pool.QueryRow(context.Background(),
		`SELECT quota_released_at FROM task WHERE workspace_id=$1 AND id=$2`, e.wsID, legacyID).Scan(&releasedAt))
	require.NotNil(t, releasedAt, "legacy task is still marked compensated")
}

func TestTaskDeleteQuotaRelease_RetryableAndIdempotent_DB(t *testing.T) {
	e := newTaskEnv(t)
	withTaskPlan(t, e, 2)
	fr := &failOnceCombinedReleaser{inner: e.d.Quota, failNext: true}
	e.d.QuotaReleaser = fr

	tk := e.createTask(t, "待删除")
	assert.EqualValues(t, 1, taskPlanUsed(t, e))

	// First release fails: the soft delete commits and the row stays pending.
	w := e.doDelete(t, tk.ID, e.wsID)
	require.Equal(t, http.StatusNoContent, w.Code)
	assert.EqualValues(t, 1, taskPlanUsed(t, e), "failed release leaves the plan charge intact")
	var releasedAt *time.Time
	require.NoError(t, e.pool.QueryRow(context.Background(),
		`SELECT quota_released_at FROM task WHERE workspace_id=$1 AND id=$2`, e.wsID, tk.ID).Scan(&releasedAt))
	assert.Nil(t, releasedAt, "failed release stays pending")

	// Periodic/retry sweep succeeds and marks the row compensated.
	n, err := e.d.RetryPendingQuotaReleases(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	assert.Zero(t, taskPlanUsed(t, e), "plan charge released exactly once")
	require.NoError(t, e.pool.QueryRow(context.Background(),
		`SELECT quota_released_at FROM task WHERE workspace_id=$1 AND id=$2`, e.wsID, tk.ID).Scan(&releasedAt))
	require.NotNil(t, releasedAt)

	calls, successes := fr.stats()
	assert.Equal(t, 2, calls, "one failed attempt + one successful retry")
	assert.Equal(t, 1, successes)

	// Repeated sweep is a no-op; repeated delete is 404 and never refunds again.
	n, err = e.d.RetryPendingQuotaReleases(context.Background())
	require.NoError(t, err)
	assert.Zero(t, n)
	assert.Equal(t, http.StatusNotFound, e.doDelete(t, tk.ID, e.wsID).Code)
	assert.Zero(t, taskPlanUsed(t, e))

	// Simulate a crash after the refund but before the marker write: the
	// retry replays the idempotent combined release without decrementing twice.
	_, err = e.pool.Exec(context.Background(),
		`UPDATE task SET quota_released_at=NULL WHERE workspace_id=$1 AND id=$2`, e.wsID, tk.ID)
	require.NoError(t, err)
	n, err = e.d.RetryPendingQuotaReleases(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	assert.Zero(t, taskPlanUsed(t, e), "replayed release must not double-decrement")
	calls, _ = fr.stats()
	assert.Equal(t, 3, calls, "retry after simulated crash made exactly one additional call")
}
