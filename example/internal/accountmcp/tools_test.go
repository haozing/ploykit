package accountmcp

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	billingapp "github.com/haozing/ploykit/billing/app"
	"github.com/haozing/ploykit/billing/domain"
	"github.com/haozing/ploykit/platform/mcpx"
	"github.com/haozing/ploykit/platform/webx"
	"github.com/haozing/ploykit/quota"
)

// ---- fixtures -------------------------------------------------------------

type fixtureReader struct {
	plans []domain.Plan
	err   error
}

func (r *fixtureReader) ListPlans(context.Context) ([]domain.Plan, error) {
	if r.err != nil {
		return nil, r.err
	}
	return append([]domain.Plan(nil), r.plans...), nil
}

func (r *fixtureReader) GetPlan(_ context.Context, code string) (domain.Plan, bool, error) {
	if r.err != nil {
		return domain.Plan{}, false, r.err
	}
	for _, p := range r.plans {
		if p.Code == code {
			return p, true, nil
		}
	}
	return domain.Plan{}, false, nil
}

func fixturePlans() []domain.Plan {
	return []domain.Plan{
		{Code: "free", Name: "Free", Currency: "USD", SortNo: 1, Limits: map[string]int{
			"workspaces": 1, "tasks_monthly": 50,
		}},
		{Code: "pro", Name: "Pro", Currency: "USD", SortNo: 2, Limits: map[string]int{
			"price_monthly_cents": 9900, "price_yearly_cents": 99900,
			"workspaces": -1, "tasks_monthly": -1, "trial_days": 14,
		}},
		{Code: "pack_100", Name: "100 Tasks", Currency: "USD", SortNo: 3, Limits: map[string]int{
			"price_one_time_cents": 1500, "tasks_monthly": 100,
		}},
		// Billing internal: never appears as a public plan or purchasable pack.
		{Code: "overage", Name: "Metered Overage", Currency: "USD", SortNo: 4, Limits: map[string]int{
			"price_one_time_cents": 500, "price_per_task_cents": 5,
		}},
	}
}

func fixtureCatalogOptions() billingapp.CatalogOptions {
	return billingapp.CatalogOptions{
		Copy: map[string]billingapp.PlanCopy{
			"pro": {
				Features:   []billingapp.PlanFeature{{Text: "Unlimited tasks", LimitKey: "tasks_monthly"}},
				RefundNote: "30-day policy",
			},
		},
		Offers: map[string]billingapp.OfferSpec{
			"pack_100": {Purpose: billingapp.OfferPurposeCreditPack, QuotaKey: "tasks_monthly", Amount: 100},
			"overage":  {Purpose: billingapp.OfferPurposeMeteredOverage, QuotaKey: "tasks_monthly", Amount: 1},
		},
	}
}

func fixtureCatalog() *billingapp.CatalogService {
	return billingapp.NewCatalogService(&fixtureReader{plans: fixturePlans()}, "USD", fixtureCatalogOptions())
}

type fakeQuota struct {
	limits   quota.Limits
	planCode string
	mode     string
	statuses map[string]quota.Status // keyed by workspace|key
	err      error
	nows     []time.Time
	limitWS  []string
	remainWS []string
}

func (q *fakeQuota) LimitsAndModeFor(_ context.Context, workspaceID string) (quota.Limits, string, string, error) {
	q.limitWS = append(q.limitWS, workspaceID)
	if q.err != nil {
		return nil, "", "", q.err
	}
	return q.limits, q.planCode, q.mode, nil
}

func (q *fakeQuota) Remaining(_ context.Context, workspaceID, key string, now time.Time) (quota.Status, error) {
	q.nows = append(q.nows, now)
	q.remainWS = append(q.remainWS, workspaceID)
	if q.err != nil {
		return quota.Status{}, q.err
	}
	if st, ok := q.statuses[workspaceID+"|"+key]; ok {
		return st, nil
	}
	return quota.Status{Key: key}, nil
}

type fakeWallet struct {
	balances []WalletBalance
	err      error
	calls    []string
}

func (w *fakeWallet) CreditBalances(_ context.Context, workspaceID string) ([]WalletBalance, error) {
	w.calls = append(w.calls, workspaceID)
	if w.err != nil {
		return nil, w.err
	}
	return append([]WalletBalance(nil), w.balances...), nil
}

type fakeMembership struct {
	members map[string]bool
	roles   map[string]string
	err     error
	calls   []string
}

func membershipFor(ws, user, role string) *fakeMembership {
	key := ws + "|" + user
	return &fakeMembership{
		members: map[string]bool{key: true},
		roles:   map[string]string{key: role},
	}
}

func (m *fakeMembership) IsMember(_ context.Context, workspaceID, userID string) (bool, error) {
	m.calls = append(m.calls, "member:"+workspaceID)
	if m.err != nil {
		return false, m.err
	}
	return m.members[workspaceID+"|"+userID], nil
}

func (m *fakeMembership) RoleOf(_ context.Context, workspaceID, userID string) (string, bool, error) {
	m.calls = append(m.calls, "role:"+workspaceID)
	if m.err != nil {
		return "", false, m.err
	}
	role, ok := m.roles[workspaceID+"|"+userID]
	return role, ok, nil
}

type fakeAuthz struct {
	allow      bool
	perms      []string
	principals []*webx.Principal
}

func (a *fakeAuthz) CanIn(_ context.Context, p *webx.Principal, perm string) bool {
	a.perms = append(a.perms, perm)
	a.principals = append(a.principals, p)
	return a.allow
}

// ---- helpers --------------------------------------------------------------

var testNow = time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)

func patPrincipal(userID string, workspaceIDs []string, perms ...string) *webx.Principal {
	return &webx.Principal{
		UserID: userID,
		Source: webx.SourcePAT,
		PATID:  "pat-test",
		Scope:  &webx.CredentialScope{WorkspaceIDs: workspaceIDs, Permissions: perms},
	}
}

func ctxWith(p *webx.Principal) context.Context {
	ctx := context.Background()
	if p == nil {
		return ctx
	}
	return webx.WithPrincipal(ctx, p)
}

func runTool(t *testing.T, deps Deps, ctx context.Context, name string, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	ct, st := mcp.NewInMemoryTransports()
	s := mcp.NewServer(&mcp.Implementation{Name: "accountmcp-test"}, nil)
	RegisterTools(s, deps)
	runCtx, cancel := context.WithCancel(ctx)
	t.Cleanup(cancel)
	go func() { _ = s.Run(runCtx, st) }() //nolint:errcheck — in-memory transport errors only on teardown
	c := mcp.NewClient(&mcp.Implementation{Name: "test-client"}, nil)
	cs, err := c.Connect(runCtx, ct, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = cs.Close() })
	if args == nil {
		args = map[string]any{}
	}
	res, err := cs.CallTool(runCtx, &mcp.CallToolParams{Name: name, Arguments: args})
	require.NoError(t, err, "tool execution errors come back as isError=true results, not transport errors")
	return res
}

func resultText(t *testing.T, res *mcp.CallToolResult) string {
	t.Helper()
	require.NotEmpty(t, res.Content)
	tc, ok := res.Content[0].(*mcp.TextContent)
	require.True(t, ok, "want *mcp.TextContent, got %T", res.Content[0])
	return tc.Text
}

func decodeOut[T any](t *testing.T, res *mcp.CallToolResult) T {
	t.Helper()
	require.False(t, res.IsError, "unexpected tool error: %s", resultText(t, res))
	var out T
	require.NoError(t, json.Unmarshal([]byte(resultText(t, res)), &out))
	return out
}

func decodeToolError(t *testing.T, res *mcp.CallToolResult) mcpx.ToolError {
	t.Helper()
	require.True(t, res.IsError, "expected an MCP tool error result, got: %s", resultText(t, res))
	var te mcpx.ToolError
	require.NoError(t, json.Unmarshal([]byte(resultText(t, res)), &te))
	return te
}

func fixtureDeps() Deps {
	return Deps{
		Catalog:    fixtureCatalog(),
		Quota:      &fakeQuota{limits: quota.Limits{"tasks_monthly": -1, "workspaces": -1}, planCode: "pro", mode: quota.LimitModeHard, statuses: map[string]quota.Status{}},
		Membership: membershipFor("ws-1", "user-1", "owner"),
		Offers:     fixtureCatalogOptions().Offers,
		Currency:   "USD",
		Now:        func() time.Time { return testNow },
	}
}

func projected(mode string, now time.Time, base quota.Status) quota.Status {
	base.Project(mode, now)
	return base
}

// ---- billing_plans --------------------------------------------------------

func TestBillingPlansMatchesCatalogProjection(t *testing.T) {
	catalog := fixtureCatalog()
	readerPlans, err := catalog.List(context.Background())
	require.NoError(t, err)
	require.Len(t, readerPlans, 4)

	byCode := make(map[string]billingapp.PublicPlan, len(readerPlans))
	for _, p := range readerPlans {
		byCode[p.Code] = p
	}

	deps := fixtureDeps()
	res := runTool(t, deps, ctxWith(patPrincipal("user-1", []string{"ws-1"}, ScopeRead)), ToolBillingPlans, nil)
	out := decodeOut[PlansOutput](t, res)

	assert.Equal(t, "USD", out.Currency)
	require.Len(t, out.Plans, 2, "subscription plans are free + pro; pack/overage are not subscription plans")
	assert.Equal(t, []string{"free", "pro"}, []string{out.Plans[0].Code, out.Plans[1].Code})

	// Every emitted plan equals the PublicPlanCatalog row field-for-field
	// (prices in minor units, currency, limits, features, sellable_intervals).
	assert.Equal(t, byCode["free"], out.Plans[0])
	assert.Equal(t, byCode["pro"], out.Plans[1])
	assert.Equal(t, 9900, out.Plans[1].Monthly)
	assert.Equal(t, 99900, out.Plans[1].Yearly)
	assert.Equal(t, -1, out.Plans[1].OneTime)
	assert.Equal(t, []string{"Unlimited tasks"}, out.Plans[1].Features)
	assert.Equal(t, []string{"monthly", "yearly"}, out.Plans[1].SellableIntervals)
	assert.Equal(t, "30-day policy", out.Plans[1].RefundNote)

	// Only the sellable credit_pack offer is exposed; metered_overage is
	// never advertised as purchasable.
	require.Len(t, out.Offers, 1)
	pack := out.Offers[0]
	assert.Equal(t, byCode["pack_100"], pack.PublicPlan)
	assert.Equal(t, "pack_100", pack.Code)
	assert.Equal(t, 1500, pack.OneTime)
	assert.Equal(t, []string{"one_time"}, pack.SellableIntervals)
	assert.True(t, pack.IsSubscriptionPlan() == false, "one-time pack is not a subscription candidate")
	assert.Equal(t, "tasks_monthly", pack.QuotaKey)
	assert.Equal(t, 100, pack.Credits)
}

func TestBillingPlansRequiresScopeWithoutWorkspace(t *testing.T) {
	deps := fixtureDeps()
	// A scope bound to a workspace is fine for the public catalog; no
	// workspace resolution is needed.
	res := runTool(t, deps, ctxWith(patPrincipal("user-1", []string{"ws-1"}, "billing:*")), ToolBillingPlans, nil)
	require.False(t, res.IsError, resultText(t, res))
}

// ---- get_account: plan, quota projection, packs ---------------------------

func TestGetAccountUnlimitedPlanAndCreditPacks(t *testing.T) {
	mem := membershipFor("ws-1", "user-1", "member")
	q := &fakeQuota{
		limits:   quota.Limits{"tasks_monthly": -1, "workspaces": -1},
		planCode: "pro",
		mode:     quota.LimitModeHard,
		statuses: map[string]quota.Status{
			"ws-1|tasks_monthly": projected(quota.LimitModeHard, testNow, quota.Status{
				Key: "tasks_monthly", Limit: -1, Used: 4, Period: "2026-12",
			}),
			"ws-1|workspaces": projected(quota.LimitModeHard, testNow, quota.Status{
				Key: "workspaces", Limit: -1, Used: 2, Period: "2026-12",
			}),
		},
	}
	deps := fixtureDeps()
	deps.Quota = q
	deps.Membership = mem

	p := patPrincipal("user-1", []string{"ws-1"}, ScopeRead)
	// no arguments: single-workspace PAT resolves the workspace automatically.
	res := runTool(t, deps, ctxWith(p), ToolGetAccount, nil)
	out := decodeOut[AccountOutput](t, res)

	assert.Equal(t, "ws-1", out.WorkspaceID)
	assert.Equal(t, "USD", out.Currency)
	assert.Equal(t, "pro", out.Plan.Code)
	assert.Equal(t, "Pro", out.Plan.Name)
	assert.Equal(t, "USD", out.Plan.Currency)
	assert.Equal(t, quota.LimitModeHard, out.Plan.Mode)
	assert.Equal(t, map[string]int64{"tasks_monthly": -1, "workspaces": -1}, out.Plan.Limits)
	require.NotNil(t, out.Plan.Public)
	assert.Equal(t, 9900, out.Plan.Public.Monthly)
	assert.Equal(t, []string{"Unlimited tasks"}, out.Plan.Public.Features)

	// Derived quota keys are the plan limits keys in sorted order.
	require.Len(t, out.Quota, 2)
	assert.Equal(t, "tasks_monthly", out.Quota[0].Key)
	assert.Equal(t, "workspaces", out.Quota[1].Key)
	for _, qp := range out.Quota {
		assert.True(t, qp.Unlimited, "key %s should be unlimited", qp.Key)
		assert.Equal(t, int64(0), qp.Available, "unlimited reports available=0 and unlimited=true")
		assert.False(t, qp.Exhausted)
		assert.False(t, qp.OverLimit)
		assert.Equal(t, quota.LimitModeHard, qp.Mode)
		assert.Nil(t, qp.ResetsAt, "unlimited quota has no reset boundary")
		assert.Equal(t, "2026-12", qp.Period)
	}

	// Available credit packs come from the same catalog projection.
	require.Len(t, out.CreditPacks, 1)
	pack := out.CreditPacks[0]
	assert.Equal(t, "pack_100", pack.Code)
	assert.Equal(t, 1500, pack.OneTime)
	assert.Equal(t, "tasks_monthly", pack.QuotaKey)
	assert.Equal(t, 100, pack.Credits)
	assert.Equal(t, []string{"one_time"}, pack.SellableIntervals)

	// Wallet provider is nil → not_wired, not an error.
	assert.Equal(t, "not_wired", out.Wallet.Status)
	assert.Empty(t, out.Wallet.Balances)

	// Every quota read and the membership check targeted only ws-1.
	assert.Equal(t, []string{"ws-1"}, q.limitWS)
	assert.Equal(t, []string{"ws-1", "ws-1"}, q.remainWS)
	assert.Equal(t, []string{"member:ws-1"}, mem.calls, "Authz is nil here, so membership is the only tenancy gate")
	for _, got := range q.nows {
		assert.Equal(t, testNow, got, "Deps.Now drives quota period projection")
	}
}

func TestGetAccountHardQuotaProjectionFiniteAndExhausted(t *testing.T) {
	now := testNow
	q := &fakeQuota{
		limits:   quota.Limits{"tasks_monthly": 50, "workspaces": 1},
		planCode: "free",
		mode:     quota.LimitModeHard,
		statuses: map[string]quota.Status{
			// capacity 55, used 10, reserved 3 → available 42
			"ws-1|tasks_monthly": projected(quota.LimitModeHard, now, quota.Status{
				Key: "tasks_monthly", Limit: 50, Used: 10, Granted: 5, Reserved: 3, Period: "2026-12",
			}),
			// used+reserved == capacity 1 → exhausted, over_limit true.
			"ws-1|workspaces": projected(quota.LimitModeHard, now, quota.Status{
				Key: "workspaces", Limit: 1, Used: 1, Period: "2026-12",
			}),
		},
	}
	deps := fixtureDeps()
	deps.Quota = q
	deps.Membership = membershipFor("ws-1", "user-1", "owner")

	res := runTool(t, deps, ctxWith(patPrincipal("user-1", []string{"ws-1"}, ScopeRead)), ToolGetAccount, map[string]any{})
	out := decodeOut[AccountOutput](t, res)
	require.Len(t, out.Quota, 2)

	tasks := out.Quota[0]
	assert.Equal(t, "tasks_monthly", tasks.Key)
	assert.Equal(t, int64(50), tasks.Limit)
	assert.Equal(t, int64(10), tasks.Used)
	assert.Equal(t, int64(5), tasks.Granted)
	assert.Equal(t, int64(3), tasks.Reserved)
	assert.Equal(t, int64(42), tasks.Available)
	assert.False(t, tasks.Unlimited)
	assert.Equal(t, quota.LimitModeHard, tasks.Mode)
	assert.False(t, tasks.OverLimit)
	assert.False(t, tasks.Exhausted)
	require.NotNil(t, tasks.ResetsAt)
	assert.Equal(t, time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), tasks.ResetsAt.UTC())

	ws := out.Quota[1]
	assert.Equal(t, "workspaces", ws.Key)
	assert.Equal(t, int64(0), ws.Available)
	assert.True(t, ws.OverLimit, "hard mode at capacity counts as over limit")
	assert.True(t, ws.Exhausted)
	require.NotNil(t, ws.ResetsAt)

	// free plan has no copy → empty features slice, still matches catalog row.
	assert.Equal(t, "free", out.Plan.Code)
	assert.Equal(t, "Free", out.Plan.Name)
	require.NotNil(t, out.Plan.Public)
	assert.Equal(t, []string{}, out.Plan.Public.Features)
	// Credit packs are public purchasable offers independent of the current plan.
	require.Len(t, out.CreditPacks, 1)
	assert.Equal(t, "pack_100", out.CreditPacks[0].Code)
	assert.Equal(t, 1500, out.CreditPacks[0].OneTime)
}

func TestGetAccountSoftModeAndQuotaKeySelection(t *testing.T) {
	q := &fakeQuota{
		limits:   quota.Limits{"tasks_monthly": 5, "seats": 3},
		planCode: "free",
		mode:     quota.LimitModeSoft,
		statuses: map[string]quota.Status{
			// soft mode: used past capacity → over_limit true, exhausted false, available 0.
			"ws-1|tasks_monthly": projected(quota.LimitModeSoft, testNow, quota.Status{
				Key: "tasks_monthly", Limit: 5, Used: 6, Period: "2026-12",
			}),
			"ws-1|seats": projected(quota.LimitModeSoft, testNow, quota.Status{
				Key: "seats", Limit: 3, Used: 2, Period: "2026-12",
			}),
		},
	}
	deps := fixtureDeps()
	deps.Quota = q
	deps.Membership = membershipFor("ws-1", "user-1", "owner")
	deps.QuotaKeys = []string{"tasks_monthly"} // explicit selection

	res := runTool(t, deps, ctxWith(patPrincipal("user-1", []string{"ws-1"}, ScopeRead)), ToolGetAccount, map[string]any{})
	out := decodeOut[AccountOutput](t, res)
	require.Len(t, out.Quota, 1, "only configured quota keys are projected")
	qp := out.Quota[0]
	assert.Equal(t, "tasks_monthly", qp.Key)
	assert.Equal(t, quota.LimitModeSoft, qp.Mode)
	assert.True(t, qp.OverLimit)
	assert.False(t, qp.Exhausted, "soft mode always admits new work")
	assert.Equal(t, int64(0), qp.Available)
	require.NotNil(t, qp.ResetsAt)
	assert.Equal(t, []string{"ws-1"}, q.remainWS)
}

// ---- get_account: wallet provider -----------------------------------------

func TestGetAccountWalletProviderPresentSorted(t *testing.T) {
	w := &fakeWallet{balances: []WalletBalance{
		{QuotaKey: "workspaces", Available: 2},
		{QuotaKey: "tasks_monthly", Available: 7, Debt: 3},
	}}
	q := &fakeQuota{
		limits:   quota.Limits{"tasks_monthly": 50, "workspaces": 1},
		planCode: "free",
		mode:     quota.LimitModeHard,
		statuses: map[string]quota.Status{
			"ws-1|tasks_monthly": projected(quota.LimitModeHard, testNow, quota.Status{Key: "tasks_monthly", Limit: 50, Used: 0}),
			"ws-1|workspaces":    projected(quota.LimitModeHard, testNow, quota.Status{Key: "workspaces", Limit: 1, Used: 0}),
		},
	}
	deps := fixtureDeps()
	deps.Quota = q
	deps.Membership = membershipFor("ws-1", "user-1", "owner")
	deps.Wallet = w

	res := runTool(t, deps, ctxWith(patPrincipal("user-1", []string{"ws-1"}, ScopeRead)), ToolGetAccount, map[string]any{})
	out := decodeOut[AccountOutput](t, res)
	assert.Equal(t, "ok", out.Wallet.Status)
	assert.Equal(t, []WalletBalance{
		{QuotaKey: "tasks_monthly", Available: 7, Debt: 3},
		{QuotaKey: "workspaces", Available: 2},
	}, out.Wallet.Balances, "balances sorted by quota_key for stable output")
	assert.Equal(t, []string{"ws-1"}, w.calls)
}

func TestGetAccountWalletProviderErrorDegradesBounded(t *testing.T) {
	deps := fixtureDeps()
	deps.Membership = membershipFor("ws-1", "user-1", "owner")
	deps.Wallet = &fakeWallet{err: errors.New("wallet db secret: relation quota_credit_lot does not exist")}

	res := runTool(t, deps, ctxWith(patPrincipal("user-1", []string{"ws-1"}, ScopeRead)), ToolGetAccount, map[string]any{})
	require.False(t, res.IsError, "wallet failure must not fail the account snapshot")
	assert.NotContains(t, resultText(t, res), "quota_credit_lot")
	assert.NotContains(t, resultText(t, res), "wallet db secret")
	out := decodeOut[AccountOutput](t, res)
	assert.Equal(t, "error", out.Wallet.Status)
	assert.Empty(t, out.Wallet.Balances)
	assert.Equal(t, "ws-1", out.WorkspaceID)
}

// ---- authorization / scope gate -------------------------------------------

func TestAccountToolsScopeGateMatrix(t *testing.T) {
	cases := []struct {
		name string
		p    *webx.Principal
		ok   bool
	}{
		{"missing principal", nil, false},
		{"session caller rejected", &webx.Principal{UserID: "user-1", Source: webx.SourceSession, IsPlatformAdmin: true, Scope: &webx.CredentialScope{Permissions: []string{ScopeRead}}}, false},
		{"unrestricted PAT (nil scope) rejected", &webx.Principal{UserID: "user-1", Source: webx.SourcePAT, PATID: "p"}, false},
		{"PAT with workspace only (no permissions) rejected", &webx.Principal{UserID: "user-1", Source: webx.SourcePAT, PATID: "p", Scope: &webx.CredentialScope{WorkspaceIDs: []string{"ws-1"}}}, false},
		{"PAT with empty permissions rejected", &webx.Principal{UserID: "user-1", Source: webx.SourcePAT, PATID: "p", Scope: &webx.CredentialScope{Permissions: []string{}}}, false},
		{"PAT wrong scope rejected", patPrincipal("user-1", []string{"ws-1"}, "video:read"), false},
		{"impersonated PAT rejected", &webx.Principal{UserID: "user-1", Source: webx.SourcePAT, PATID: "p", ImpersonatedBy: "admin", Scope: &webx.CredentialScope{Permissions: []string{ScopeRead}}}, false},
		{"PAT exact scope accepted", patPrincipal("user-1", []string{"ws-1"}, ScopeRead), true},
		{"PAT wildcard scope accepted", patPrincipal("user-1", nil, "billing:*"), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			deps := fixtureDeps()
			res := runTool(t, deps, ctxWith(tc.p), ToolBillingPlans, nil)
			if tc.ok {
				require.False(t, res.IsError, resultText(t, res))
				return
			}
			te := decodeToolError(t, res)
			assert.Equal(t, webx.CodeForbidden, te.Code)
			assert.False(t, te.Retryable)
		})
	}
}

func TestGetAccountScopeDeniedBeforeTenantLookups(t *testing.T) {
	mem := membershipFor("ws-1", "user-1", "owner")
	q := &fakeQuota{limits: quota.Limits{}, planCode: "free", mode: quota.LimitModeHard}
	deps := fixtureDeps()
	deps.Membership = mem
	deps.Quota = q

	// Wrong scope: the gate must run before membership/quota/catalog reads.
	res := runTool(t, deps, ctxWith(patPrincipal("user-1", []string{"ws-1"}, "video:read")), ToolGetAccount, nil)
	te := decodeToolError(t, res)
	assert.Equal(t, webx.CodeForbidden, te.Code)
	assert.Empty(t, mem.calls)
	assert.Empty(t, q.limitWS)
	assert.Empty(t, q.remainWS)
}

// ---- tenant isolation / workspace resolution ------------------------------

func TestGetAccountNeverReadsUnauthorizedWorkspace(t *testing.T) {
	t.Run("workspace_id outside PAT scope denied with no lookups", func(t *testing.T) {
		mem := membershipFor("ws-b", "user-1", "owner")
		q := &fakeQuota{limits: quota.Limits{"tasks_monthly": 5}, planCode: "free", mode: quota.LimitModeHard}
		w := &fakeWallet{}
		deps := fixtureDeps()
		deps.Membership = mem
		deps.Quota = q
		deps.Wallet = w

		p := patPrincipal("user-1", []string{"ws-a"}, ScopeRead)
		res := runTool(t, deps, ctxWith(p), ToolGetAccount, map[string]any{"workspace_id": "ws-b"})
		te := decodeToolError(t, res)
		assert.Equal(t, webx.CodeForbidden, te.Code)
		assert.Empty(t, mem.calls)
		assert.Empty(t, q.limitWS)
		assert.Empty(t, q.remainWS)
		assert.Empty(t, w.calls)
	})

	t.Run("principal workspace mismatch denied", func(t *testing.T) {
		p := patPrincipal("user-1", []string{"ws-a"}, ScopeRead)
		p.WorkspaceID = "ws-a"
		mem := membershipFor("ws-a", "user-1", "owner")
		q := &fakeQuota{limits: quota.Limits{"tasks_monthly": 5}, planCode: "free", mode: quota.LimitModeHard}
		deps := fixtureDeps()
		deps.Membership = mem
		deps.Quota = q

		res := runTool(t, deps, ctxWith(p), ToolGetAccount, map[string]any{"workspace_id": "ws-b"})
		te := decodeToolError(t, res)
		assert.Equal(t, webx.CodeForbidden, te.Code)
		assert.Empty(t, mem.calls)
		assert.Empty(t, q.limitWS)
	})

	t.Run("single-workspace PAT resolves automatically and only queries that workspace", func(t *testing.T) {
		mem := membershipFor("ws-a", "user-1", "owner")
		q := &fakeQuota{
			limits:   quota.Limits{"tasks_monthly": 5},
			planCode: "free",
			mode:     quota.LimitModeHard,
			statuses: map[string]quota.Status{"ws-a|tasks_monthly": projected(quota.LimitModeHard, testNow, quota.Status{Key: "tasks_monthly", Limit: 5, Used: 1})},
		}
		deps := fixtureDeps()
		deps.Membership = mem
		deps.Quota = q
		p := patPrincipal("user-1", []string{"ws-a"}, ScopeRead)
		// even an explicit matching workspace_id is accepted.
		res := runTool(t, deps, ctxWith(p), ToolGetAccount, map[string]any{"workspace_id": "ws-a"})
		out := decodeOut[AccountOutput](t, res)
		assert.Equal(t, "ws-a", out.WorkspaceID)
		assert.Equal(t, []string{"ws-a"}, q.limitWS)
		assert.Equal(t, []string{"ws-a"}, q.remainWS)
	})

	t.Run("membership failure denies even when PAT scope lists the workspace", func(t *testing.T) {
		// A PAT's declared workspace_ids is not proof of membership.
		mem := &fakeMembership{members: map[string]bool{}, roles: map[string]string{}}
		q := &fakeQuota{limits: quota.Limits{"tasks_monthly": 5}, planCode: "free", mode: quota.LimitModeHard}
		deps := fixtureDeps()
		deps.Membership = mem
		deps.Quota = q
		p := patPrincipal("user-1", []string{"ws-other"}, ScopeRead)

		res := runTool(t, deps, ctxWith(p), ToolGetAccount, nil)
		te := decodeToolError(t, res)
		assert.Equal(t, webx.CodeForbidden, te.Code)
		assert.Equal(t, []string{"member:ws-other"}, mem.calls)
		assert.Empty(t, q.limitWS, "no quota read happens after a membership denial")
	})

	t.Run("multi-workspace PAT requires workspace_id", func(t *testing.T) {
		deps := fixtureDeps()
		deps.Membership = &fakeMembership{members: map[string]bool{"ws-a|user-1": true, "ws-b|user-1": true}, roles: map[string]string{"ws-a|user-1": "owner", "ws-b|user-1": "owner"}}
		p := patPrincipal("user-1", []string{"ws-a", "ws-b"}, ScopeRead)
		res := runTool(t, deps, ctxWith(p), ToolGetAccount, nil)
		te := decodeToolError(t, res)
		assert.Equal(t, webx.CodeValidation, te.Code)
		assert.False(t, te.Retryable)

		res = runTool(t, deps, ctxWith(p), ToolGetAccount, map[string]any{"workspace_id": "ws-b"})
		out := decodeOut[AccountOutput](t, res)
		assert.Equal(t, "ws-b", out.WorkspaceID)
	})

	t.Run("unrestricted workspace list requires workspace_id and still checks membership", func(t *testing.T) {
		mem := &fakeMembership{members: map[string]bool{}, roles: map[string]string{}}
		q := &fakeQuota{limits: quota.Limits{"tasks_monthly": 5}, planCode: "free", mode: quota.LimitModeHard}
		deps := fixtureDeps()
		deps.Membership = mem
		deps.Quota = q
		p := patPrincipal("user-1", nil, ScopeRead)

		res := runTool(t, deps, ctxWith(p), ToolGetAccount, nil)
		te := decodeToolError(t, res)
		assert.Equal(t, webx.CodeValidation, te.Code)

		res = runTool(t, deps, ctxWith(p), ToolGetAccount, map[string]any{"workspace_id": "ws-b"})
		te = decodeToolError(t, res)
		assert.Equal(t, webx.CodeForbidden, te.Code)
		assert.Equal(t, []string{"member:ws-b"}, mem.calls)
		assert.Empty(t, q.limitWS)
	})

	t.Run("nil membership checker fails closed for non-admin", func(t *testing.T) {
		q := &fakeQuota{limits: quota.Limits{"tasks_monthly": 5}, planCode: "free", mode: quota.LimitModeHard}
		deps := fixtureDeps()
		deps.Membership = nil
		deps.Quota = q
		p := patPrincipal("user-1", []string{"ws-a"}, ScopeRead)
		res := runTool(t, deps, ctxWith(p), ToolGetAccount, nil)
		te := decodeToolError(t, res)
		assert.Equal(t, webx.CodeForbidden, te.Code)
		assert.Empty(t, q.limitWS)
	})

	t.Run("platform admin PAT bypasses membership but needs scope", func(t *testing.T) {
		q := &fakeQuota{
			limits:   quota.Limits{"tasks_monthly": 5},
			planCode: "free",
			mode:     quota.LimitModeHard,
			statuses: map[string]quota.Status{"ws-x|tasks_monthly": projected(quota.LimitModeHard, testNow, quota.Status{Key: "tasks_monthly", Limit: 5, Used: 0})},
		}
		deps := fixtureDeps()
		deps.Membership = nil
		deps.Quota = q
		p := patPrincipal("admin-1", []string{"ws-x"}, ScopeRead)
		p.IsPlatformAdmin = true
		res := runTool(t, deps, ctxWith(p), ToolGetAccount, nil)
		out := decodeOut[AccountOutput](t, res)
		assert.Equal(t, "ws-x", out.WorkspaceID)
		assert.Equal(t, []string{"ws-x"}, q.limitWS)
	})
}

func TestGetAccountRoleMatrixEnforcedWhenAuthzWired(t *testing.T) {
	q := &fakeQuota{
		limits:   quota.Limits{"tasks_monthly": 5},
		planCode: "free",
		mode:     quota.LimitModeHard,
		statuses: map[string]quota.Status{"ws-1|tasks_monthly": projected(quota.LimitModeHard, testNow, quota.Status{Key: "tasks_monthly", Limit: 5, Used: 0})},
	}
	mem := membershipFor("ws-1", "user-1", "viewer")

	t.Run("denied by role matrix", func(t *testing.T) {
		authz := &fakeAuthz{allow: false}
		deps := fixtureDeps()
		deps.Quota = q
		deps.Membership = mem
		deps.Authz = authz
		res := runTool(t, deps, ctxWith(patPrincipal("user-1", []string{"ws-1"}, ScopeRead)), ToolGetAccount, nil)
		te := decodeToolError(t, res)
		assert.Equal(t, webx.CodeForbidden, te.Code)
		assert.Equal(t, []string{ScopeRead}, authz.perms)
		require.Len(t, authz.principals, 1)
		assert.Equal(t, "ws-1", authz.principals[0].WorkspaceID)
		assert.Equal(t, "viewer", authz.principals[0].Role)
	})

	t.Run("allowed by role matrix", func(t *testing.T) {
		authz := &fakeAuthz{allow: true}
		deps := fixtureDeps()
		deps.Quota = q
		deps.Membership = membershipFor("ws-1", "user-1", "member")
		deps.Authz = authz
		res := runTool(t, deps, ctxWith(patPrincipal("user-1", []string{"ws-1"}, ScopeRead)), ToolGetAccount, nil)
		require.False(t, res.IsError, resultText(t, res))
		assert.Equal(t, []string{ScopeRead}, authz.perms)
	})
}

// ---- dependency errors are structured and sanitized -----------------------

func TestAccountToolsMissingDependenciesAndErrorSanitization(t *testing.T) {
	p := patPrincipal("user-1", []string{"ws-1"}, ScopeRead)

	t.Run("catalog nil -> E_NOT_CONFIGURED", func(t *testing.T) {
		deps := fixtureDeps()
		deps.Catalog = nil
		te := decodeToolError(t, runTool(t, deps, ctxWith(p), ToolBillingPlans, nil))
		assert.Equal(t, "E_NOT_CONFIGURED", te.Code)
		assert.False(t, te.Retryable)
		te = decodeToolError(t, runTool(t, deps, ctxWith(p), ToolGetAccount, nil))
		assert.Equal(t, "E_NOT_CONFIGURED", te.Code)
	})

	t.Run("quota nil -> E_NOT_CONFIGURED", func(t *testing.T) {
		deps := fixtureDeps()
		deps.Quota = nil
		te := decodeToolError(t, runTool(t, deps, ctxWith(p), ToolGetAccount, nil))
		assert.Equal(t, "E_NOT_CONFIGURED", te.Code)
	})

	t.Run("quota error sanitized and retryable", func(t *testing.T) {
		q := &fakeQuota{err: errors.New("SELECT secret_sql FROM quota_counter failed")}
		deps := fixtureDeps()
		deps.Quota = q
		deps.Membership = membershipFor("ws-1", "user-1", "owner")
		res := runTool(t, deps, ctxWith(p), ToolGetAccount, nil)
		te := decodeToolError(t, res)
		assert.Equal(t, webx.CodeUnavailable, te.Code)
		assert.True(t, te.Retryable, "503 transient dependency failure is retryable")
		assert.NotContains(t, resultText(t, res), "secret_sql")
	})

	t.Run("catalog error sanitized", func(t *testing.T) {
		deps := fixtureDeps()
		deps.Catalog = billingapp.NewCatalogService(&fixtureReader{err: errors.New("pg: relation plan secret_table")}, "USD", fixtureCatalogOptions())
		res := runTool(t, deps, ctxWith(p), ToolBillingPlans, nil)
		te := decodeToolError(t, res)
		assert.Equal(t, webx.CodeUnavailable, te.Code)
		assert.NotContains(t, resultText(t, res), "secret_table")
	})

	t.Run("membership error sanitized", func(t *testing.T) {
		mem := membershipFor("ws-1", "user-1", "owner")
		mem.err = errors.New("db error: workspace_member secret_pii")
		deps := fixtureDeps()
		deps.Membership = mem
		res := runTool(t, deps, ctxWith(p), ToolGetAccount, nil)
		te := decodeToolError(t, res)
		assert.Equal(t, webx.CodeUnavailable, te.Code)
		assert.NotContains(t, resultText(t, res), "secret_pii")
	})
}

// ---- mcpx.AddTool observation fires ---------------------------------------

type recordingObserver struct {
	mu    sync.Mutex
	calls []mcpx.ToolCall
}

func (o *recordingObserver) ToolCalled(_ context.Context, call mcpx.ToolCall) {
	o.mu.Lock()
	o.calls = append(o.calls, call)
	o.mu.Unlock()
}

func (o *recordingObserver) snapshot() []mcpx.ToolCall {
	o.mu.Lock()
	defer o.mu.Unlock()
	out := make([]mcpx.ToolCall, len(o.calls))
	copy(out, o.calls)
	return out
}

func runObservedMount(t *testing.T, deps Deps, ctx context.Context, name string, args map[string]any) (*mcp.CallToolResult, *recordingObserver) {
	t.Helper()
	obs := &recordingObserver{}
	enabled := true
	m := mcpx.NewMount(mcpx.Config{Enabled: &enabled, Observer: obs}, func(s *mcp.Server) {
		RegisterTools(s, deps)
	})
	ct, st := mcp.NewInMemoryTransports()
	runCtx, cancel := context.WithCancel(ctx)
	t.Cleanup(cancel)
	go func() { _ = m.Server().Run(runCtx, st) }() //nolint:errcheck
	c := mcp.NewClient(&mcp.Implementation{Name: "test-client"}, nil)
	cs, err := c.Connect(runCtx, ct, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = cs.Close() })
	if args == nil {
		args = map[string]any{}
	}
	res, err := cs.CallTool(runCtx, &mcp.CallToolParams{Name: name, Arguments: args})
	require.NoError(t, err)
	require.Eventually(t, func() bool { return len(obs.snapshot()) == 1 }, 2*time.Second, 10*time.Millisecond)
	return res, obs
}

func TestAccountToolsObservedThroughMcpxAddTool(t *testing.T) {
	p := patPrincipal("user-1", []string{"ws-1"}, ScopeRead)
	p.WorkspaceID = "ws-1"
	deps := fixtureDeps()
	deps.Membership = membershipFor("ws-1", "user-1", "owner")
	deps.Quota = &fakeQuota{
		limits:   quota.Limits{"tasks_monthly": 50},
		planCode: "free",
		mode:     quota.LimitModeHard,
		statuses: map[string]quota.Status{"ws-1|tasks_monthly": projected(quota.LimitModeHard, testNow, quota.Status{Key: "tasks_monthly", Limit: 50, Used: 0})},
	}

	res, obs := runObservedMount(t, deps, ctxWith(p), ToolGetAccount, nil)
	require.False(t, res.IsError, resultText(t, res))
	calls := obs.snapshot()
	require.Len(t, calls, 1)
	assert.Equal(t, ToolGetAccount, calls[0].Tool)
	assert.Equal(t, mcpx.OutcomeOK, calls[0].Outcome)
	assert.Equal(t, "pat", calls[0].PrincipalSource)
	assert.Equal(t, "user-1", calls[0].UserID)
	assert.Equal(t, "ws-1", calls[0].WorkspaceID)
	assert.GreaterOrEqual(t, calls[0].Duration, time.Duration(0))

	// Denied call still produces one bounded observation with E_FORBIDDEN.
	res, obs = runObservedMount(t, deps, ctxWith(patPrincipal("user-1", []string{"ws-1"}, "video:read")), ToolBillingPlans, nil)
	require.True(t, res.IsError)
	calls = obs.snapshot()
	require.Len(t, calls, 1)
	assert.Equal(t, ToolBillingPlans, calls[0].Tool)
	assert.Equal(t, mcpx.OutcomeError, calls[0].Outcome)
	assert.Equal(t, webx.CodeForbidden, calls[0].ErrorCode)
}

// ---- tool listing sanity --------------------------------------------------

func TestRegisterToolsExposesExpectedNames(t *testing.T) {
	ct, st := mcp.NewInMemoryTransports()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := mcp.NewServer(&mcp.Implementation{Name: "accountmcp-test"}, nil)
	RegisterTools(s, fixtureDeps())
	go func() { _ = s.Run(ctx, st) }() //nolint:errcheck
	c := mcp.NewClient(&mcp.Implementation{Name: "test-client"}, nil)
	cs, err := c.Connect(ctx, ct, nil)
	require.NoError(t, err)
	defer func() { _ = cs.Close() }()
	list, err := cs.ListTools(ctx, nil)
	require.NoError(t, err)
	names := make([]string, 0, len(list.Tools))
	for _, tool := range list.Tools {
		names = append(names, tool.Name)
	}
	assert.ElementsMatch(t, []string{ToolGetAccount, ToolBillingPlans}, names)
	for _, tool := range list.Tools {
		assert.True(t, strings.Contains(tool.Description, ScopeRead), tool.Name+" description documents the required scope")
	}
}
