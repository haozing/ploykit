package main

import (
	"context"
	"sort"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/haozing/ploykit/app"
	"github.com/haozing/ploykit/authz"
	billingpg "github.com/haozing/ploykit/billing/adapters/pgrepo"
	billingapp "github.com/haozing/ploykit/billing/app"
	"github.com/haozing/ploykit/platform/webx"
	"github.com/haozing/ploykit/quota"
	workspaceapp "github.com/haozing/ploykit/workspace/app"

	"myproduct/internal/accountmcp"
	"myproduct/internal/pricing"
)

// registerAccountMCPTools installs the read-only account/quote MCP tool family
// (get_account / billing_plans, Task 3.4a) on the product's MCP server.
//
// Call it from installExampleProducts inside a.MCP().OnMCP(...) after the
// content tools:
//
//	a.MCP().OnMCP(func(s *mcp.Server) {
//	        devtools.RegisterProductTools(s, pool, log)
//	        contentmcp.RegisterTools(s, contentmcp.Deps{...})
//	        registerAccountMCPTools(s, a, currency)
//	})
//
// The catalog is built from the same billingpg reader + pricing.CatalogOptions
// + currency as the runtime billing service and the /pricing SSR loader, so
// MCP quotes share one numeric source of truth with HTML/API/Checkout.
// Wallet reports unexpired credit balances per quota key through the same
// quota credit wallet used by order fulfillment and task consumption; a nil
// wallet provider degrades get_account to wallet.status="not_wired".
func registerAccountMCPTools(s *mcp.Server, a *app.App, currency string) {
	if s == nil || a == nil || a.Pool() == nil {
		return
	}
	var quotaSvc *quota.Service
	var quotaReader accountmcp.QuotaReader
	if q := a.Quota(); q != nil {
		quotaSvc = q
		quotaReader = q
	} else if log := a.Logger(); log != nil {
		log.Warn("account MCP tools: quota service missing; get_account will report E_NOT_CONFIGURED")
	}
	opts := pricing.CatalogOptions()
	var wallet accountmcp.WalletBalanceProvider
	if quotaSvc != nil {
		wallet = accountWalletBalances{svc: quotaSvc, keys: creditWalletKeys(opts)}
	}
	deps := accountmcp.Deps{
		Catalog:    billingapp.NewCatalogService(billingpg.New(a.Pool()), currency, opts),
		Quota:      quotaReader,
		Membership: accountMembership{repo: a.Workspace().Repo()},
		Authz:      accountAuthz{authorizer: a.Authz()},
		Wallet:     wallet,
		Offers:     opts.Offers,
		Logger:     a.Logger(),
	}
	accountmcp.RegisterTools(s, deps)
}

// creditWalletKeys derives the quota dimensions whose credit wallet balances
// get_account reports: every one-time offer mapping's quota_key plus the task
// dimension used by the example's real wallet-consumption path.
func creditWalletKeys(opts billingapp.CatalogOptions) []string {
	seen := map[string]bool{}
	for _, spec := range opts.Offers {
		if spec.QuotaKey != "" {
			seen[spec.QuotaKey] = true
		}
	}
	seen["tasks_monthly"] = true
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// walletBalanceService is the batch credit-wallet projection the adapter
// needs; satisfied by *quota.Service.
type walletBalanceService interface {
	CreditBalances(ctx context.Context, workspaceID string, quotaKeys []string, now time.Time) (map[string]quota.CreditBalance, error)
}

// accountWalletBalances adapts quota.Service.CreditBalances to the read-only
// account MCP WalletBalanceProvider (unexpired remaining credit and debt per
// key). One batch call returns every key with a fixed number of queries.
type accountWalletBalances struct {
	svc  walletBalanceService
	keys []string
}

func (w accountWalletBalances) CreditBalances(ctx context.Context, workspaceID string) ([]accountmcp.WalletBalance, error) {
	if w.svc == nil {
		return nil, nil
	}
	now := time.Now().UTC()
	bals, err := w.svc.CreditBalances(ctx, workspaceID, w.keys, now)
	if err != nil {
		return nil, err
	}
	out := make([]accountmcp.WalletBalance, 0, len(w.keys))
	for _, key := range w.keys {
		bal := bals[key]
		if bal.Available == 0 && bal.Debt == 0 {
			continue
		}
		out = append(out, accountmcp.WalletBalance{QuotaKey: key, Available: bal.Available, Debt: bal.Debt})
	}
	return out, nil
}

// accountMembership adapts workspaceapp.Repo to accountmcp.Membership.
type accountMembership struct{ repo workspaceapp.Repo }

func (m accountMembership) IsMember(ctx context.Context, workspaceID, userID string) (bool, error) {
	if m.repo == nil {
		return false, nil
	}
	_, ok, err := m.repo.GetMember(ctx, workspaceID, userID)
	return ok, err
}

func (m accountMembership) RoleOf(ctx context.Context, workspaceID, userID string) (string, bool, error) {
	if m.repo == nil {
		return "", false, nil
	}
	mem, ok, err := m.repo.GetMember(ctx, workspaceID, userID)
	if err != nil || !ok {
		return "", false, err
	}
	return mem.Role, true, nil
}

// accountAuthz adapts *authz.Authorizer to accountmcp.Authorizer (permission
// strings stay plain at the port boundary).
type accountAuthz struct{ authorizer *authz.Authorizer }

func (a accountAuthz) CanIn(ctx context.Context, p *webx.Principal, perm string) bool {
	if a.authorizer == nil {
		return false
	}
	return a.authorizer.CanIn(ctx, p, authz.Permission(perm))
}
