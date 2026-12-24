package accountmcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	billingapp "github.com/haozing/ploykit/billing/app"
	"github.com/haozing/ploykit/billing/domain"
	"github.com/haozing/ploykit/platform/mcpx"
	"github.com/haozing/ploykit/platform/webx"
	"github.com/haozing/ploykit/quota"
)

// RegisterTools installs the read-only account/quote MCP tools on s. Every
// registration goes through mcpx.AddTool so call-level observation
// (platform/mcpx.Observer) fires for success and denial alike.
func RegisterTools(s *mcp.Server, deps Deps) {
	mcpAdd(s, ToolGetAccount,
		"Read-only account snapshot for the authenticated workspace: current plan (code, quota limits, "+
			"enforcement mode), quota availability projection per quota key (available/unlimited/mode/"+
			"over_limit/exhausted/resets_at), purchasable one-time credit packs (minor-unit prices), and "+
			"credit wallet balance when wired. Requires a PAT with an explicit scope containing billing:read. "+
			"Pass workspace_id only when the PAT is not bound to a single workspace; another workspace's data "+
			"is never returned.",
		deps, toolGetAccount)
	mcpAdd(s, ToolBillingPlans,
		"Public plan catalog shared with the pricing page and GET /api/billing/plans: subscription plans "+
			"(code, name, currency, minor-unit monthly/yearly prices, limits, features, sellable_intervals) and "+
			"purchasable one-time credit packs (one_time price, quota_key, credits). Requires a PAT with an "+
			"explicit scope containing billing:read. No arguments.",
		deps, toolBillingPlans)
}

func mcpAdd[In any](s *mcp.Server, name, description string, deps Deps, fn func(context.Context, Deps, *webx.Principal, In) (any, error)) {
	mcpx.AddTool(s, &mcp.Tool{Name: name, Description: description},
		func(ctx context.Context, _ *mcp.CallToolRequest, in In) (*mcp.CallToolResult, any, error) {
			out, err := fn(ctx, deps, webx.PrincipalFrom(ctx), in)
			if err != nil {
				return toolErrorResult(err), nil, nil
			}
			b, merr := json.Marshal(out)
			if merr != nil {
				deps.logError("accountmcp: marshal result failed", merr)
				return toolErrorResult(webx.NewError(500, webx.CodeInternal, "account tool failed")), nil, nil
			}
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(b)}}}, nil, nil
		})
}

// toolErrorResult maps package errors onto the structured MCP ToolError
// contract. Unknown errors are sanitized (no SQL/stack text ever reaches the
// tool result); scope denials map to E_FORBIDDEN.
func toolErrorResult(err error) *mcp.CallToolResult {
	if err == nil {
		return nil
	}
	if errors.Is(err, ErrScopeDenied) {
		return mcpx.ToolErrorResult(webx.NewForbidden(err.Error()))
	}
	var we *webx.Error
	if errors.As(err, &we) {
		return mcpx.ToolErrorResult(we)
	}
	return mcpx.ToolErrorResult(webx.NewError(500, webx.CodeInternal, "account tool failed"))
}

// authorizeRead enforces the PAT-only + explicit-scope gate for the account
// tools. Mirrors content/video adapters: session callers are rejected (the
// /mcp route is CSRF-exempt), impersonated principals are rejected, and an
// unrestricted PAT (nil scope or no declared permissions) is refused because
// this surface is an agent-capability boundary — a narrow billing:read PAT
// must be minted instead.
func authorizeRead(p *webx.Principal) error {
	if p == nil {
		return fmt.Errorf("%w: no principal", ErrScopeDenied)
	}
	if p.Source != webx.SourcePAT {
		return fmt.Errorf("%w: account MCP tools require a PAT (session callers use the REST billing API)", ErrScopeDenied)
	}
	if p.ImpersonatedBy != "" {
		return fmt.Errorf("%w: impersonated principal", ErrScopeDenied)
	}
	if p.Scope == nil || len(p.Scope.Permissions) == 0 {
		return fmt.Errorf("%w: account MCP tools require a PAT with an explicit permission scope including %s "+
			"(an unrestricted PAT is refused here)", ErrScopeDenied, ScopeRead)
	}
	if !p.Scope.Allows(ScopeRead) {
		return fmt.Errorf("%w: PAT scope does not include %s", ErrScopeDenied, ScopeRead)
	}
	return nil
}

// resolveWorkspaceTenant picks the ONE workspace this call may read. The
// workspace must be allowed by the PAT's credential scope; the PAT's declared
// workspace_ids list is not proof of membership (membership is checked by
// checkWorkspaceAccess before any data read).
func resolveWorkspaceTenant(p *webx.Principal, inputWorkspaceID string) (string, error) {
	input := strings.TrimSpace(inputWorkspaceID)
	if p.WorkspaceID != "" {
		// The transport already bound a workspace (e.g. workspace-scoped
		// surface). An explicit mismatch is refused, never silently ignored.
		if input != "" && input != p.WorkspaceID {
			return "", fmt.Errorf("%w: workspace_id does not match the authenticated workspace", ErrScopeDenied)
		}
		if !p.Scope.AllowsWorkspace(p.WorkspaceID) {
			return "", fmt.Errorf("%w: workspace not in this PAT's credential scope", ErrScopeDenied)
		}
		return p.WorkspaceID, nil
	}
	var allowed []string
	if p.Scope != nil {
		allowed = p.Scope.WorkspaceIDs
	}
	if input == "" {
		switch len(allowed) {
		case 1:
			input = allowed[0]
		case 0:
			return "", webx.NewValidation("workspace_id is required: this PAT is not bound to a single workspace")
		default:
			return "", webx.NewValidation("workspace_id is required: this PAT spans multiple workspaces")
		}
	}
	if !p.Scope.AllowsWorkspace(input) {
		return "", fmt.Errorf("%w: workspace_id not in this PAT's credential scope", ErrScopeDenied)
	}
	return input, nil
}

// checkWorkspaceAccess verifies the caller belongs to workspaceID and (when a
// role matrix is wired) that its role grants billing:read. Failing closed on a
// nil Membership keeps a misconfigured mount from leaking tenant data.
func checkWorkspaceAccess(ctx context.Context, deps Deps, p *webx.Principal, workspaceID string) error {
	if p.IsPlatformAdmin {
		return nil
	}
	if deps.Membership == nil {
		return fmt.Errorf("%w: workspace membership cannot be verified", ErrScopeDenied)
	}
	ok, err := deps.Membership.IsMember(ctx, workspaceID, p.UserID)
	if err != nil {
		deps.logError("accountmcp: membership check failed", err)
		return webx.NewError(503, webx.CodeUnavailable, "account data is temporarily unavailable")
	}
	if !ok {
		return fmt.Errorf("%w: caller is not a member of the target workspace", ErrScopeDenied)
	}
	if deps.Authz == nil {
		return nil
	}
	role := p.Role
	if role == "" {
		r, found, rerr := deps.Membership.RoleOf(ctx, workspaceID, p.UserID)
		if rerr != nil {
			deps.logError("accountmcp: role lookup failed", rerr)
			return webx.NewError(503, webx.CodeUnavailable, "account data is temporarily unavailable")
		}
		if !found {
			return fmt.Errorf("%w: caller is not a member of the target workspace", ErrScopeDenied)
		}
		role = r
	}
	resolved := *p
	resolved.WorkspaceID = workspaceID
	resolved.Role = role
	if !deps.Authz.CanIn(ctx, &resolved, ScopeRead) {
		return fmt.Errorf("%w: workspace role does not grant %s", ErrScopeDenied, ScopeRead)
	}
	return nil
}

func toolBillingPlans(ctx context.Context, deps Deps, p *webx.Principal, _ struct{}) (any, error) {
	if err := authorizeRead(p); err != nil {
		return nil, err
	}
	if deps.Catalog == nil {
		return nil, webx.NewError(500, "E_NOT_CONFIGURED", "account MCP tools: plan catalog is not configured")
	}
	plans, err := deps.Catalog.List(ctx)
	if err != nil {
		deps.logError("accountmcp: plan catalog list failed", err)
		return nil, webx.NewError(503, webx.CodeUnavailable, "plan catalog is temporarily unavailable")
	}
	return buildPlansOutput(plans, deps), nil
}

func toolGetAccount(ctx context.Context, deps Deps, p *webx.Principal, in AccountInput) (any, error) {
	if err := authorizeRead(p); err != nil {
		return nil, err
	}
	if deps.Catalog == nil || deps.Quota == nil {
		return nil, webx.NewError(500, "E_NOT_CONFIGURED", "account MCP tools: catalog/quota is not configured")
	}
	wsID, err := resolveWorkspaceTenant(p, in.WorkspaceID)
	if err != nil {
		return nil, err
	}
	if err := checkWorkspaceAccess(ctx, deps, p, wsID); err != nil {
		return nil, err
	}

	now := deps.now()
	limits, planCode, mode, err := deps.Quota.LimitsAndModeFor(ctx, wsID)
	if err != nil {
		deps.logError("accountmcp: quota limits lookup failed", err)
		return nil, webx.NewError(503, webx.CodeUnavailable, "account data is temporarily unavailable")
	}
	if mode == "" {
		mode = quota.LimitModeHard
	}
	if planCode == "" {
		planCode = "free"
	}
	plans, err := deps.Catalog.List(ctx)
	if err != nil {
		deps.logError("accountmcp: plan catalog list failed", err)
		return nil, webx.NewError(503, webx.CodeUnavailable, "plan catalog is temporarily unavailable")
	}

	limitMap := make(map[string]int64, len(limits))
	for k, v := range limits {
		limitMap[k] = v
	}
	plan := AccountPlan{Code: planCode, Mode: mode, Limits: limitMap}
	currency := deps.Currency
	for i := range plans {
		if currency == "" && plans[i].Currency != "" {
			currency = plans[i].Currency
		}
		if plans[i].Code == planCode {
			pub := plans[i]
			plan.Name = pub.Name
			plan.Currency = pub.Currency
			plan.Public = &pub
			if pub.Currency != "" {
				currency = pub.Currency
			}
			break
		}
	}

	keys := quotaKeys(deps.QuotaKeys, limits)
	projections := make([]QuotaProjection, 0, len(keys))
	for _, key := range keys {
		st, rerr := deps.Quota.Remaining(ctx, wsID, key, now)
		if rerr != nil {
			deps.logError("accountmcp: quota remaining lookup failed", rerr)
			return nil, webx.NewError(503, webx.CodeUnavailable, "account data is temporarily unavailable")
		}
		if st.Mode == "" {
			// Defensive: a provider that returned base counters only still
			// gets the canonical availability projection.
			st.Project(mode, now)
		}
		projections = append(projections, projectQuota(key, st))
	}

	wallet := walletProjection(ctx, deps, wsID)

	return AccountOutput{
		WorkspaceID: wsID,
		Currency:    currency,
		Plan:        plan,
		Quota:       projections,
		CreditPacks: buildCreditPacks(plans, deps.Offers),
		Wallet:      wallet,
	}, nil
}

func walletProjection(ctx context.Context, deps Deps, workspaceID string) WalletProjection {
	if deps.Wallet == nil {
		return WalletProjection{Status: "not_wired"}
	}
	balances, err := deps.Wallet.CreditBalances(ctx, workspaceID)
	if err != nil {
		deps.logError("accountmcp: wallet balance lookup failed", err)
		return WalletProjection{Status: "error"}
	}
	out := make([]WalletBalance, len(balances))
	copy(out, balances)
	sort.SliceStable(out, func(i, j int) bool { return out[i].QuotaKey < out[j].QuotaKey })
	return WalletProjection{Status: "ok", Balances: out}
}

func quotaKeys(configured []string, limits quota.Limits) []string {
	if len(configured) > 0 {
		out := make([]string, 0, len(configured))
		seen := make(map[string]bool, len(configured))
		for _, k := range configured {
			k = strings.TrimSpace(k)
			if k == "" || seen[k] {
				continue
			}
			seen[k] = true
			out = append(out, k)
		}
		return out
	}
	out := make([]string, 0, len(limits))
	for k := range limits {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func projectQuota(key string, st quota.Status) QuotaProjection {
	out := QuotaProjection{
		Key:       key,
		Limit:     st.Limit,
		Used:      st.Used,
		Granted:   st.Granted,
		Reserved:  st.Reserved,
		Available: st.Available,
		Unlimited: st.Unlimited,
		Mode:      st.Mode,
		OverLimit: st.OverLimit,
		Exhausted: st.Exhausted,
		Period:    st.Period,
	}
	if st.ResetsAt != nil {
		t := *st.ResetsAt
		out.ResetsAt = &t
	}
	return out
}

func buildPlansOutput(plans []billingapp.PublicPlan, deps Deps) PlansOutput {
	out := PlansOutput{
		Currency: deps.Currency,
		Plans:    make([]billingapp.PublicPlan, 0),
		Offers:   buildCreditPacks(plans, deps.Offers),
	}
	for i := range plans {
		if out.Currency == "" && plans[i].Currency != "" {
			out.Currency = plans[i].Currency
		}
		if plans[i].IsSubscriptionPlan() {
			out.Plans = append(out.Plans, plans[i])
		}
	}
	return out
}

// buildCreditPacks returns the sellable one-time offers from the catalog. Only
// plans whose sellable_intervals include "one_time" qualify: metered_overage
// rows and unpriced/unmapped one_time rows are billing internals and never
// exposed as purchasable packs.
func buildCreditPacks(plans []billingapp.PublicPlan, offers map[string]billingapp.OfferSpec) []CreditPack {
	out := make([]CreditPack, 0)
	for i := range plans {
		p := plans[i]
		if !hasSellableInterval(p, domain.IntervalOneTime) {
			continue
		}
		cp := CreditPack{PublicPlan: p}
		if spec, ok := offers[p.Code]; ok && spec.Purpose == billingapp.OfferPurposeCreditPack {
			cp.QuotaKey = spec.QuotaKey
			cp.Credits = spec.Amount
		}
		out = append(out, cp)
	}
	return out
}

func hasSellableInterval(p billingapp.PublicPlan, interval domain.BillingInterval) bool {
	for _, iv := range p.SellableIntervals {
		if iv == string(interval) {
			return true
		}
	}
	return false
}
