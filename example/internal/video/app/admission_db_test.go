package videoapp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/migrations"
	"github.com/haozing/ploykit/platform/pgmigrate"
	"github.com/haozing/ploykit/platform/webx"
	"github.com/haozing/ploykit/quota"
)

// DB-gated admission tests (Task 3.4b + 3.4c): combined plan+wallet
// admission, idempotent replay, multi-instance DB concurrency lease, rolling
// 24h budget boundary/timezone/refund and free/paid tier limits.

type realQuotaPort struct{ svc *quota.Service }

func (p realQuotaPort) ConsumeWithTx(ctx context.Context, tx pgx.Tx, workspaceID, key string, n int64, now time.Time, idemKey string) error {
	_, err := p.svc.ConsumeWithTx(ctx, tx, workspaceID, key, n, now, quota.ConsumeOpts{IdemKey: idemKey})
	return err
}

func (p realQuotaPort) ReleaseTx(ctx context.Context, tx pgx.Tx, workspaceID, key string, n int64, period string) error {
	return p.svc.ReleaseTx(ctx, tx, workspaceID, key, n, period)
}

func (p realQuotaPort) Release(ctx context.Context, workspaceID, key string, n int64, now time.Time) error {
	return p.svc.Release(ctx, workspaceID, key, n, now)
}

func (p realQuotaPort) ConsumeWithWalletTx(ctx context.Context, tx pgx.Tx, req QuotaCombinedConsumeRequest) (QuotaCombinedConsumeResult, error) {
	res, err := p.svc.ConsumeWithWalletTx(ctx, tx, quota.CombinedConsumeRequest{
		WorkspaceID:          req.WorkspaceID,
		Key:                  req.Key,
		Amount:               req.Amount,
		Policy:               quota.WalletPolicy(req.Policy),
		AllowSoftPlanOverrun: req.AllowSoftPlanOverrun,
		IdemKey:              req.IdemKey,
		RefOrderID:           req.RefOrderID,
		Now:                  req.Now,
	})
	if err != nil {
		return QuotaCombinedConsumeResult{}, err
	}
	return QuotaCombinedConsumeResult{
		Replay:          res.Replay,
		WorkspaceID:     res.WorkspaceID,
		Key:             res.Key,
		Period:          res.Period,
		Amount:          res.Amount,
		PlanAmount:      res.PlanAmount,
		WalletAmount:    res.WalletAmount,
		Policy:          string(res.Policy),
		Soft:            res.Soft,
		PlanUnlimited:   res.PlanUnlimited,
		PlanOverrun:     res.PlanOverrun,
		WalletBypassed:  res.WalletBypassed,
		PlanLimit:       res.PlanLimit,
		PlanUsed:        res.PlanUsed,
		PlanGranted:     res.PlanGranted,
		PlanReserved:    res.PlanReserved,
		PlanRemaining:   res.PlanRemaining,
		WalletRemaining: res.WalletRemaining,
	}, nil
}

func (p realQuotaPort) ReleaseCombined(ctx context.Context, req QuotaCombinedReleaseRequest) (QuotaCombinedReleaseResult, error) {
	res, err := p.svc.ReleaseCombinedConsume(ctx, quota.CombinedReleaseRequest{
		WorkspaceID:        req.WorkspaceID,
		Key:                req.Key,
		IdemKey:            req.IdemKey,
		FallbackPlanAmount: req.FallbackPlanAmount,
		Period:             req.Period,
		LegacyFallback:     req.LegacyFallback,
		Now:                req.Now,
	})
	if err != nil {
		return QuotaCombinedReleaseResult{}, err
	}
	return QuotaCombinedReleaseResult{
		Replay:         res.Replay,
		PlanReleased:   res.PlanReleased,
		WalletReleased: res.WalletReleased,
		WalletExpired:  res.WalletExpired,
	}, nil
}

func (p realQuotaPort) CreditBalance(ctx context.Context, workspaceID, quotaKey string, now time.Time) (QuotaCreditBalance, error) {
	bal, err := p.svc.CreditBalance(ctx, workspaceID, quotaKey, now)
	if err != nil {
		return QuotaCreditBalance{}, err
	}
	return QuotaCreditBalance{WorkspaceID: bal.WorkspaceID, QuotaKey: bal.QuotaKey, Available: bal.Available}, nil
}

func (p realQuotaPort) PlanCode(ctx context.Context, workspaceID string) (string, error) {
	_, code, _, err := p.svc.LimitsAndModeFor(ctx, workspaceID)
	return code, err
}

func (p realQuotaPort) Remaining(ctx context.Context, workspaceID, key string, now time.Time) (QuotaStatus, error) {
	st, err := p.svc.Remaining(ctx, workspaceID, key, now)
	if err != nil {
		return QuotaStatus{}, err
	}
	out := QuotaStatus{
		Key:       st.Key,
		Limit:     st.Limit,
		Used:      st.Used,
		Granted:   st.Granted,
		Reserved:  st.Reserved,
		Available: st.Available,
		Unlimited: st.Unlimited,
		Mode:      st.Mode,
		OverLimit: st.OverLimit,
		Exhausted: st.Exhausted,
		ResetsAt:  st.ResetsAt,
		Period:    st.Period,
	}
	for _, r := range st.Reservations {
		out.Reservations = append(out.Reservations, QuotaReservationBrief{
			ID: r.ID, Amount: r.Amount, Status: r.Status, ExpiresAt: r.ExpiresAt,
		})
	}
	return out, nil
}

// Period / IsIdemReplay satisfy the merged QuotaPort contract (Task 17).
func (p realQuotaPort) Period(now time.Time) string { return quota.Period(now) }

func (p realQuotaPort) IsIdemReplay(err error) bool { return errors.Is(err, quota.ErrIdemReplay) }

type admissionTestEnv struct {
	t        *testing.T
	pool     *pgxpool.Pool
	quotaSvc *quota.Service
	port     realQuotaPort
	svc      *ProjectService
	ports    Ports
	policy   AdmissionPolicy
	userID   string
	wsID     string
	projID   string
	planCode string
	now      time.Time
}

func newAdmissionTestEnv(t *testing.T, planLimits map[string]int, policy AdmissionPolicy, paid bool) *admissionTestEnv {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set, skipping integration test")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	require.NoError(t, pgmigrate.Up(ctx, pool, migrations.FS, "."), "framework migration chain")
	require.NoError(t, applyProductMigrations(ctx, t, pool), "product migration chain 1001+")

	uniq := time.Now().UnixNano()
	var uid, wsID string
	require.NoError(t, pool.QueryRow(ctx,
		`INSERT INTO "user" (email, display_name) VALUES ($1, 'admission test') RETURNING id`,
		fmt.Sprintf("adm-%d@test.local", uniq)).Scan(&uid))

	wsSlug := fmt.Sprintf("adm-%d", uniq)
	require.NoError(t, pool.QueryRow(ctx,
		`INSERT INTO workspace (slug, name, created_by) VALUES ($1, 'admission', $2) RETURNING id`,
		wsSlug, uid).Scan(&wsID))

	planCode := fmt.Sprintf("vadm_%d", uniq)
	raw, merr := json.Marshal(planLimits)
	require.NoError(t, merr)
	_, err = pool.Exec(ctx, `
		INSERT INTO plan (code, name, limits, sort_no, currency)
		VALUES ($1, $1, $2::jsonb, 99, 'USD')`, planCode, raw)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE workspace SET plan_code = $2 WHERE id = $1`, wsID, planCode)
	require.NoError(t, err)
	t.Cleanup(func() {
		cctx := context.Background()
		_, _ = pool.Exec(cctx, `DELETE FROM workspace WHERE id = $1`, wsID)
		_, _ = pool.Exec(cctx, `DELETE FROM plan WHERE code = $1`, planCode)
		_, _ = pool.Exec(cctx, `DELETE FROM "user" WHERE id = $1`, uid)
	})

	// Custom plan codes are classified explicitly so tests never depend on
	// the shared seed plans: paid=true → this code is the paid tier;
	// paid=false → a dummy entry makes every other code the free tier.
	if paid {
		policy.PaidPlanCodes = map[string]bool{planCode: true}
	} else if len(policy.PaidPlanCodes) == 0 {
		policy.PaidPlanCodes = map[string]bool{"__never_paid__": true}
	}

	quotaSvc := quota.NewService(pool)
	port := realQuotaPort{svc: quotaSvc}
	ports := Ports{
		Quota:      port,
		Membership: memberOf{wsID: wsID, userID: uid},
		Cap:        fakeCap{available: true},
		Audit:      noopAudit{},
	}
	env := &admissionTestEnv{
		t: t, pool: pool, quotaSvc: quotaSvc, port: port,
		ports: ports, policy: policy, userID: uid, wsID: wsID,
		planCode: planCode, now: time.Now().UTC(),
	}
	env.svc = env.newInstance()
	pr, err := env.svc.Create(ctx, env.principal(), "admission project")
	require.NoError(t, err)
	env.projID = pr.ID
	return env
}

func (e *admissionTestEnv) newInstance() *ProjectService {
	svc := NewProjectService(e.pool, e.ports, testLogger())
	svc.SetAdmissionPolicy(e.policy)
	svc.SetClock(func() time.Time { return e.now })
	return svc
}

func (e *admissionTestEnv) principal() *webx.Principal {
	return &webx.Principal{UserID: e.userID, WorkspaceID: e.wsID, Source: webx.SourceSession}
}

func (e *admissionTestEnv) submit(svc *ProjectService, key string) (*Render, error) {
	return svc.SubmitRender(context.Background(), e.principal(), e.projID, RenderParams{}, nil, key)
}

func (e *admissionTestEnv) grantWallet(amount int64, ref string) {
	e.t.Helper()
	ctx := context.Background()
	_, err := e.quotaSvc.CreditGrant(ctx, quota.CreditGrantRequest{
		WorkspaceID: e.wsID, QuotaKey: QuotaKey, Amount: amount,
		Reason: "credit_pack", RefID: ref, IdemKey: "grant-" + ref, Now: e.now,
	})
	require.NoError(e.t, err)
}

func (e *admissionTestEnv) planUsed() int64 {
	e.t.Helper()
	used, _, err := e.quotaSvc.Usage(context.Background(), e.wsID, QuotaKey, quota.Period(e.now))
	require.NoError(e.t, err)
	return used
}

func (e *admissionTestEnv) walletAvailable() int64 {
	e.t.Helper()
	bal, err := e.quotaSvc.CreditBalance(context.Background(), e.wsID, QuotaKey, e.now)
	require.NoError(e.t, err)
	return bal.Available
}

func (e *admissionTestEnv) count(query string, args ...any) int {
	e.t.Helper()
	var n int
	require.NoError(e.t, e.pool.QueryRow(context.Background(), query, args...).Scan(&n))
	return n
}

func (e *admissionTestEnv) renderCount() int {
	return e.count(`SELECT count(*) FROM video_render WHERE workspace_id=$1`, e.wsID)
}

func (e *admissionTestEnv) leaseCount() int {
	return e.count(`SELECT count(*) FROM video_render_lease WHERE workspace_id=$1 AND kind=$2`, e.wsID, LeaseKindRender)
}

func (e *admissionTestEnv) budgetRows(unreleasedOnly bool) int {
	q := `SELECT count(*) FROM video_budget_usage WHERE workspace_id=$1 AND kind=$2`
	if unreleasedOnly {
		q += ` AND released_at IS NULL`
	}
	return e.count(q, e.wsID, BudgetKindRender24h)
}

func combinedOpResult(t *testing.T, pool *pgxpool.Pool, wsID, idemKey string) quota.CombinedConsumeResult {
	t.Helper()
	var raw []byte
	require.NoError(t, pool.QueryRow(context.Background(),
		`SELECT result FROM quota_credit_op WHERE workspace_id=$1 AND idem_key=$2`, wsID, idemKey).Scan(&raw))
	var out quota.CombinedConsumeResult
	require.NoError(t, json.Unmarshal(raw, &out))
	return out
}

func assertWebxCode(t *testing.T, err error, code string, status int) *webx.Error {
	t.Helper()
	require.Error(t, err)
	var we *webx.Error
	require.True(t, errors.As(err, &we), "expected *webx.Error, got %T: %v", err, err)
	assert.Equal(t, code, we.Code)
	if status != 0 {
		assert.Equal(t, status, we.Status)
	}
	return we
}

func TestIntegration_Admission_CombinedPlanThenWallet(t *testing.T) {
	policy := AdmissionPolicy{
		Free:     AdmissionLimits{MaxConcurrent: 10, Budget24h: 10},
		Paid:     AdmissionLimits{MaxConcurrent: 10, Budget24h: 10},
		LeaseTTL: time.Hour,
		Window:   24 * time.Hour,
	}
	e := newAdmissionTestEnv(t, map[string]int{"video_renders_monthly": 1}, policy, false)
	ctx := context.Background()
	e.grantWallet(1, "pack-1")

	r1, err := e.submit(e.svc, "s1")
	require.NoError(t, err)
	first := combinedOpResult(t, e.pool, e.wsID, "s1")
	assert.Equal(t, int64(1), first.PlanAmount, "plan_first uses the monthly allowance first")
	assert.Equal(t, int64(0), first.WalletAmount)
	assert.Equal(t, int64(1), e.planUsed())
	assert.Equal(t, int64(1), e.walletAvailable())
	var admissionKey string
	require.NoError(t, e.pool.QueryRow(ctx,
		`SELECT admission_key FROM video_render WHERE id=$1`, r1.ID).Scan(&admissionKey))
	assert.Equal(t, "s1", admissionKey)

	r2, err := e.submit(e.svc, "s2")
	require.NoError(t, err)
	second := combinedOpResult(t, e.pool, e.wsID, "s2")
	assert.Equal(t, int64(0), second.PlanAmount, "plan exhausted → plan share 0")
	assert.Equal(t, int64(1), second.WalletAmount, "remaining share falls back to the wallet")
	assert.Equal(t, quota.WalletPolicyPlanFirst, second.Policy)
	assert.Equal(t, int64(1), e.planUsed())
	assert.Equal(t, int64(0), e.walletAvailable())
	assert.Equal(t, 2, e.renderCount())
	assert.Equal(t, 2, e.leaseCount())
	assert.Equal(t, 2, e.budgetRows(true))

	// Both sources insufficient → E_QUOTA_EXCEEDED; nothing written.
	_, err = e.submit(e.svc, "s3")
	assertWebxCode(t, err, webx.CodeQuotaExceeded, 402)
	assert.Equal(t, 2, e.renderCount(), "rejected admission leaves no render row")
	assert.Equal(t, 2, e.leaseCount(), "rejected admission leaves no lease")
	assert.Equal(t, 2, e.budgetRows(true), "rejected admission leaves no budget row")
	assert.Equal(t, int64(0), e.walletAvailable(), "wallet untouched on rejected admission")
	assert.Equal(t, int64(1), e.planUsed(), "plan counter untouched on rejected admission")

	// Retried submit with the same key returns the existing row, no new charge.
	replay, err := e.submit(e.svc, "s2")
	require.NoError(t, err)
	assert.Equal(t, r2.ID, replay.ID, "duplicate submission returns the first render")
	assert.Equal(t, 2, e.renderCount())
	assert.Equal(t, 2, e.leaseCount())
	assert.Equal(t, 2, e.budgetRows(true))
	assert.Equal(t, int64(0), e.walletAvailable())
	assert.Equal(t, int64(1), e.planUsed())
}

func TestIntegration_Admission_IdempotentConcurrentSubmit(t *testing.T) {
	policy := AdmissionPolicy{
		Free:     AdmissionLimits{MaxConcurrent: 10, Budget24h: 10},
		Paid:     AdmissionLimits{MaxConcurrent: 10, Budget24h: 10},
		LeaseTTL: time.Hour,
		Window:   24 * time.Hour,
	}
	e := newAdmissionTestEnv(t, map[string]int{"video_renders_monthly": -1}, policy, false)
	e.grantWallet(5, "pack-idem")
	svc1, svc2 := e.newInstance(), e.newInstance()

	var wg sync.WaitGroup
	results := make([]*Render, 2)
	errs := make([]error, 2)
	start := make(chan struct{})
	for i, svc := range []*ProjectService{svc1, svc2} {
		wg.Add(1)
		go func(i int, svc *ProjectService) {
			defer wg.Done()
			<-start
			results[i], errs[i] = e.submit(svc, "dup-key")
		}(i, svc)
	}
	close(start)
	wg.Wait()
	require.NoError(t, errs[0])
	require.NoError(t, errs[1])
	assert.Equal(t, results[0].ID, results[1].ID, "both calls observe the same render")
	assert.Equal(t, 1, e.renderCount(), "one render row for one idempotency key")
	assert.Equal(t, 1, e.leaseCount(), "one lease for one render")
	assert.Equal(t, 1, e.budgetRows(true), "one budget deduction for one render")
	assert.Equal(t, int64(1), e.planUsed(), "plan charged exactly once")
	assert.Equal(t, int64(5), e.walletAvailable(), "wallet not charged when plan unlimited")

	// Sequential retry after admission: same row, no additional charge even
	// if the caller reused the key against another instance.
	replay, err := e.submit(svc2, "dup-key")
	require.NoError(t, err)
	assert.Equal(t, results[0].ID, replay.ID)
	assert.Equal(t, int64(1), e.planUsed())
	assert.Equal(t, 1, e.renderCount())
}

func TestIntegration_Admission_ConcurrencyLease_TwoInstancesAndReclaim(t *testing.T) {
	policy := AdmissionPolicy{
		Free:     AdmissionLimits{MaxConcurrent: 1, Budget24h: 10},
		Paid:     AdmissionLimits{MaxConcurrent: 1, Budget24h: 10},
		LeaseTTL: time.Hour,
		Window:   24 * time.Hour,
	}
	e := newAdmissionTestEnv(t, map[string]int{"video_renders_monthly": -1}, policy, false)
	e.now = time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	svc1, svc2 := e.newInstance(), e.newInstance()

	var wg sync.WaitGroup
	results := make([]*Render, 2)
	errs := make([]error, 2)
	start := make(chan struct{})
	for i, svc := range []*ProjectService{svc1, svc2} {
		wg.Add(1)
		go func(i int, svc *ProjectService) {
			defer wg.Done()
			<-start
			results[i], errs[i] = e.submit(svc, fmt.Sprintf("c%d", i+1))
		}(i, svc)
	}
	close(start)
	wg.Wait()

	var okCount, limitCount int
	for i, err := range errs {
		if err == nil {
			okCount++
			require.NotNil(t, results[i])
			continue
		}
		limitCount++
		we := assertWebxCode(t, err, "E_VIDEO_CONCURRENCY_LIMIT", 429)
		assert.Greater(t, we.RetryAfter, time.Duration(0), "429 carries a retry hint")
	}
	assert.Equal(t, 1, okCount, "one of two concurrent submissions wins the single lease")
	assert.Equal(t, 1, limitCount)
	assert.Equal(t, 1, e.renderCount())
	assert.Equal(t, 1, e.leaseCount())
	assert.Equal(t, 1, e.budgetRows(true), "loser's transaction rolled back its lease+budget")
	assert.Equal(t, int64(1), e.planUsed(), "loser's combined admission rolled back too")

	// Abandoned lease reclaim: advance past the lease TTL; the next submission
	// lazily deletes the expired lease and acquires a fresh slot.
	e.now = e.now.Add(time.Hour + time.Second)
	r3, err := e.submit(svc2, "c3")
	require.NoError(t, err)
	require.NotNil(t, r3)
	assert.Equal(t, 1, e.leaseCount(), "expired lease reclaimed, new lease installed")
	var leaseKey string
	require.NoError(t, e.pool.QueryRow(context.Background(),
		`SELECT lease_key FROM video_render_lease WHERE workspace_id=$1 AND kind=$2`,
		e.wsID, LeaseKindRender).Scan(&leaseKey))
	assert.Equal(t, r3.ID, leaseKey)
	assert.Equal(t, 2, e.renderCount())
	assert.Equal(t, 2, e.budgetRows(true))
	assert.Equal(t, int64(2), e.planUsed())
}

func TestIntegration_Admission_FreeVsPaidLimits(t *testing.T) {
	policy := AdmissionPolicy{
		Free:     AdmissionLimits{MaxConcurrent: 1, Budget24h: 10},
		Paid:     AdmissionLimits{MaxConcurrent: 2, Budget24h: 10},
		LeaseTTL: time.Hour,
		Window:   24 * time.Hour,
	}

	t.Run("free concurrency limit 1", func(t *testing.T) {
		e := newAdmissionTestEnv(t, map[string]int{"video_renders_monthly": -1}, policy, false)
		_, err := e.submit(e.svc, "f1")
		require.NoError(t, err)
		_, err = e.submit(e.svc, "f2")
		assertWebxCode(t, err, "E_VIDEO_CONCURRENCY_LIMIT", 429)
		assert.Equal(t, 1, e.renderCount())
	})

	t.Run("paid concurrency limit 2 allows a second concurrent render", func(t *testing.T) {
		e := newAdmissionTestEnv(t, map[string]int{"video_renders_monthly": -1}, policy, true)
		_, err := e.submit(e.svc, "p1")
		require.NoError(t, err)
		_, err = e.submit(e.svc, "p2")
		require.NoError(t, err)
		assert.Equal(t, 2, e.renderCount())
		assert.Equal(t, 2, e.leaseCount())
	})
}

func TestIntegration_Admission_24hBudget_WindowBoundaryTimezoneRollover(t *testing.T) {
	policy := AdmissionPolicy{
		Free:     AdmissionLimits{MaxConcurrent: 10, Budget24h: 1},
		Paid:     AdmissionLimits{MaxConcurrent: 10, Budget24h: 1},
		LeaseTTL: time.Hour,
		Window:   24 * time.Hour,
	}
	e := newAdmissionTestEnv(t, map[string]int{"video_renders_monthly": -1}, policy, false)
	loc := time.FixedZone("UTC+8", 8*3600)
	// 23:30 local (+08) == 15:30 UTC. Local-midnight crossings must not reset
	// the rolling window; only 24h of UTC elapsed time does.
	e.now = time.Date(2026, 12, 17, 23, 30, 0, 0, loc)

	_, err := e.submit(e.svc, "b1")
	require.NoError(t, err)
	assert.Equal(t, 1, e.budgetRows(true))
	var occurredAt time.Time
	require.NoError(t, e.pool.QueryRow(context.Background(),
		`SELECT occurred_at FROM video_budget_usage WHERE workspace_id=$1 AND ref_key=$2`,
		e.wsID, mustLastRenderID(t, e)).Scan(&occurredAt))
	assert.True(t, occurredAt.Equal(time.Date(2026, 12, 17, 15, 30, 0, 0, time.UTC)),
		"budget rows are stored as the UTC instant, not a local wall clock")

	// Local midnight has passed, but only 40 minutes elapsed → still counted.
	e.now = time.Date(2026, 12, 18, 0, 10, 0, 0, loc)
	_, err = e.submit(e.svc, "b2")
	we := assertWebxCode(t, err, "E_VIDEO_BUDGET_EXCEEDED", 429)
	assert.Greater(t, we.RetryAfter, time.Duration(0))
	assert.Equal(t, 1, e.renderCount())
	assert.Equal(t, 1, e.budgetRows(true))

	// 23h59m59s later: still inside the half-open (now-24h, now] window.
	e.now = time.Date(2026, 12, 18, 23, 29, 59, 0, loc)
	_, err = e.submit(e.svc, "b3")
	assertWebxCode(t, err, "E_VIDEO_BUDGET_EXCEEDED", 429)
	assert.Equal(t, 1, e.renderCount())

	// Exactly 24h after the first render: the old row exits the window.
	e.now = time.Date(2026, 12, 19, 23, 30, 0, 0, loc)
	r4, err := e.submit(e.svc, "b4")
	require.NoError(t, err)
	require.NotNil(t, r4)
	assert.Equal(t, 2, e.renderCount())
	assert.Equal(t, 2, e.budgetRows(true))
}

func mustLastRenderID(t *testing.T, e *admissionTestEnv) string {
	t.Helper()
	var id string
	require.NoError(t, e.pool.QueryRow(context.Background(),
		`SELECT id FROM video_render WHERE workspace_id=$1 ORDER BY created_at DESC LIMIT 1`, e.wsID).Scan(&id))
	return id
}

func TestIntegration_Admission_WalletFallbackWhenPlanExhausted(t *testing.T) {
	policy := AdmissionPolicy{
		Free:     AdmissionLimits{MaxConcurrent: 10, Budget24h: 10},
		Paid:     AdmissionLimits{MaxConcurrent: 10, Budget24h: 10},
		LeaseTTL: time.Hour,
		Window:   24 * time.Hour,
	}
	e := newAdmissionTestEnv(t, map[string]int{"video_renders_monthly": 0}, policy, false)
	var exhausted int
	e.quotaSvc.WithHooks(quota.QuotaHooks{
		OnExhausted: func(context.Context, string, string) error { exhausted++; return nil },
	})
	e.grantWallet(1, "pack-fallback")
	e.now = time.Now().UTC()

	// Monthly plan capacity is 0 (hard exhausted), wallet can pay: submission
	// succeeds and OnExhausted must not fire.
	r, err := e.submit(e.svc, "w1")
	require.NoError(t, err)
	require.NotNil(t, r)
	assert.Equal(t, int64(0), e.planUsed())
	assert.Equal(t, int64(0), e.walletAvailable())
	assert.Equal(t, 1, e.renderCount())
	assert.Zero(t, exhausted, "wallet-covered admission must not report exhausted")

	// Both insufficient → rejected before creating a row; still nothing spent.
	_, err = e.submit(e.svc, "w2")
	assertWebxCode(t, err, webx.CodeQuotaExceeded, 402)
	assert.Equal(t, 1, e.renderCount())
	assert.Equal(t, int64(0), e.walletAvailable())
}
