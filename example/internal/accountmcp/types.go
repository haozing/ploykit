// Package accountmcp registers the read-only account/quote MCP tool family
// (get_account / billing_plans) on the product's MCP server (Task 3.4a,
// ADR 0021 / ADR 0020). It is the agent-facing read surface over the same
// projections the HTTP pricing/billing APIs and the /pricing SSR page use:
//
//   - billing_plans: the PublicPlanCatalog projection — subscription plans and
//     purchasable one-time credit packs with currency, minor-unit prices
//     (monthly/yearly/one_time), limits, features and sellable_intervals.
//   - get_account: the caller's workspace snapshot — current plan code/limits,
//     quota availability projection per quota key (available/unlimited/mode/
//     over_limit/exhausted/resets_at), available credit packs, and the optional
//     credit wallet balance (nil provider = wallet.status "not_wired").
//
// Authorization: PAT-only, explicit credential scope required (ScopeRead =
// "billing:read"). This mirrors content/video adapters: the MCP mount's
// Authenticate middleware supplies the principal, but tools re-check the PAT
// scope + workspace binding themselves (the /mcp route is CSRF-exempt, so
// session callers are refused). Unlike the content site tools, account tools
// do NOT require a platform-admin PAT — any workspace member with a
// billing:read PAT may read their own workspace's plan/quota; cross-tenant
// isolation comes from PAT workspace scope + workspace membership (a PAT's
// declared workspace_ids list is not proof of membership on its own).
package accountmcp

import (
	"context"
	"errors"
	"log/slog"
	"time"

	billingapp "github.com/haozing/ploykit/billing/app"
	"github.com/haozing/ploykit/platform/webx"
	"github.com/haozing/ploykit/quota"
)

// Tool names (Task 3.4a; MCP routes are contract-exempt per ADR 0014).
const (
	ToolGetAccount   = "get_account"
	ToolBillingPlans = "billing_plans"
)

// ScopeRead is the existing authz permission ("billing:read" in
// authz.DefaultPerms, used by GET /api/billing/subscription and
// /api/billing/usage-preview). The account tools require a PAT whose explicit
// permission scope includes it (a domain wildcard such as "billing:*" also
// matches via CredentialScope.Allows).
const ScopeRead = "billing:read"

// ErrScopeDenied wraps every authentication/authorization refusal (missing
// principal, session caller, missing/insufficient PAT scope, wrong workspace,
// non-member caller). Handlers translate it to E_FORBIDDEN via mcpx.ToolError.
var ErrScopeDenied = errors.New("accountmcp: scope denied")

// QuotaReader is the read-only quota surface get_account needs. It is
// satisfied by *quota.Service and kept narrow so tests need no database.
type QuotaReader interface {
	// LimitsAndModeFor returns the workspace plan's quota dimensions, plan
	// code and limit enforcement mode ("hard" or "soft").
	LimitsAndModeFor(ctx context.Context, workspaceID string) (quota.Limits, string, string, error)
	// Remaining returns the read-only availability projection for key in the
	// workspace's current period. It never reserves or consumes capacity.
	Remaining(ctx context.Context, workspaceID, key string, now time.Time) (quota.Status, error)
}

// Membership resolves workspace tenancy for the MCP face. A PAT's declared
// workspace_ids list is only format-validated at creation, not proof of
// membership, so the tool layer checks membership before reading any
// tenant-scoped data. Satisfied by a thin adapter over workspace/app.Repo.
type Membership interface {
	IsMember(ctx context.Context, workspaceID, userID string) (bool, error)
	// RoleOf returns the caller's workspace role. ok=false means "not a
	// member" (indistinguishable from a denial).
	RoleOf(ctx context.Context, workspaceID, userID string) (role string, ok bool, err error)
}

// Authorizer is the workspace role-matrix check for permission ScopeRead
// (satisfied by *authz.Authorizer through a one-method adapter). Optional: nil
// leaves membership as the only tenancy gate.
type Authorizer interface {
	CanIn(ctx context.Context, p *webx.Principal, perm string) bool
}

// WalletBalance is one credit-wallet balance line, keyed by quota dimension.
// Available is the spendable credit count for that key; Debt is the outstanding
// clawback amount recorded by the wallet (never subtracted from Available).
type WalletBalance struct {
	QuotaKey  string `json:"quota_key"`
	Available int64  `json:"available"`
	Debt      int64  `json:"debt,omitempty"`
}

// WalletBalanceProvider is the optional credit-wallet projection. Nil in Deps
// means the wallet is not wired yet (Task 2.2): get_account reports
// wallet.status = "not_wired" instead of failing. Only the resolved workspace
// id (already scope- and membership-checked) is ever passed in.
type WalletBalanceProvider interface {
	CreditBalances(ctx context.Context, workspaceID string) ([]WalletBalance, error)
}

// Deps carries the read sources and optional wallet provider. Catalog and
// Quota are required for the tools that use them; missing dependencies return
// a structured E_NOT_CONFIGURED tool error rather than panicking.
type Deps struct {
	// Catalog is the PublicPlanCatalog shared with the pricing page and
	// GET /api/billing/plans (pricing.Service / billingapp.NewCatalogService).
	Catalog billingapp.PublicPlanCatalog
	// Quota is the read-only quota service (or a fake in tests).
	Quota QuotaReader
	// Membership verifies the caller is a member of the resolved workspace.
	// Nil fails closed for non-platform-admin callers.
	Membership Membership
	// Authz optionally enforces the workspace role matrix (billing:read).
	Authz Authorizer
	// Wallet is optional; nil = wallet.status "not_wired".
	Wallet WalletBalanceProvider
	// Offers enriches credit packs with the product's one-time offer mapping
	// (quota_key / credits). Optional; the catalog projection still carries
	// price/features/sellable_intervals without it.
	Offers map[string]billingapp.OfferSpec
	// QuotaKeys selects the quota dimensions get_account projects. Empty =
	// derive every quota dimension from the workspace plan limits (sorted).
	QuotaKeys []string
	// Currency is the fallback top-level currency when the catalog has no
	// plan row carrying one.
	Currency string
	// Now is the clock used for quota period/reset projection. Nil = time.Now.
	Now func() time.Time
	// Logger receives dependency-failure details (never returned to callers).
	// Nil = silent.
	Logger *slog.Logger
}

func (d Deps) now() time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}

func (d Deps) logError(msg string, err error) {
	if d.Logger != nil {
		d.Logger.Warn(msg, "err", err)
	}
}

// CreditPack is one purchasable one-time offer from the public catalog. The
// embedded PublicPlan carries the canonical fields (code/name/currency/
// one_time/limits/features/sellable_intervals); QuotaKey/Credits come from
// the product's offer mapping when available.
type CreditPack struct {
	billingapp.PublicPlan
	QuotaKey string `json:"quota_key,omitempty"`
	Credits  int    `json:"credits,omitempty"`
}

// PlansOutput is the billing_plans tool result.
type PlansOutput struct {
	Currency string                  `json:"currency"`
	Plans    []billingapp.PublicPlan `json:"plans"`
	Offers   []CreditPack            `json:"offers"`
}

// QuotaProjection is the bounded account-facing view of one quota.Status:
// the availability projection the agent needs to plan work, without the
// per-reservation detail list.
type QuotaProjection struct {
	Key       string     `json:"key"`
	Limit     int64      `json:"limit"`
	Used      int64      `json:"used"`
	Granted   int64      `json:"granted"`
	Reserved  int64      `json:"reserved"`
	Available int64      `json:"available"`
	Unlimited bool       `json:"unlimited"`
	Mode      string     `json:"mode"`
	OverLimit bool       `json:"over_limit"`
	Exhausted bool       `json:"exhausted"`
	ResetsAt  *time.Time `json:"resets_at,omitempty"`
	Period    string     `json:"period,omitempty"`
}

// AccountPlan is the current workspace plan projection: the plan code, quota
// limits used for enforcement, and the matching public plan row when the
// catalog has it.
type AccountPlan struct {
	Code     string                 `json:"code"`
	Name     string                 `json:"name,omitempty"`
	Currency string                 `json:"currency,omitempty"`
	Mode     string                 `json:"mode"`
	Limits   map[string]int64       `json:"limits"`
	Public   *billingapp.PublicPlan `json:"public,omitempty"`
}

// WalletProjection is the optional credit-wallet balance block. Status is
// "ok", "not_wired" (no provider supplied) or "error" (provider failed; the
// account snapshot still succeeds with a bounded status instead of leaking
// the dependency error).
type WalletProjection struct {
	Status   string          `json:"status"`
	Balances []WalletBalance `json:"balances,omitempty"`
}

// AccountOutput is the get_account tool result.
type AccountOutput struct {
	WorkspaceID string            `json:"workspace_id"`
	Currency    string            `json:"currency,omitempty"`
	Plan        AccountPlan       `json:"plan"`
	Quota       []QuotaProjection `json:"quota"`
	CreditPacks []CreditPack      `json:"credit_packs"`
	Wallet      WalletProjection  `json:"wallet"`
}

// AccountInput is the get_account tool input. workspace_id is optional: it is
// only needed when the PAT is not bound to a single workspace.
type AccountInput struct {
	WorkspaceID string `json:"workspace_id,omitempty" jsonschema:"target workspace id; optional when the PAT is bound to a single workspace"`
}
