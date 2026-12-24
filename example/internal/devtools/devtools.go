// Package devtools registers the example's product-specific MCP tools — the
// reference integration for "a product extends the agent control plane with
// its own intent-level tools". Framework tools (devx) cover logs, jobs and
// doctor; anything product-shaped (this repo's dev tenant, domain-specific
// diagnostics) registers here, in the product, never in the framework.
package devtools

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/haozing/ploykit/identity/domain"
	"github.com/haozing/ploykit/platform/devx"
	"github.com/haozing/ploykit/platform/mcpx"
	"github.com/haozing/ploykit/platform/webx"

	"myproduct/internal/devtenant"
)

// Server aliases the SDK server type so the composition root can pass the
// mcpx mount's server without importing the SDK itself.
type Server = mcp.Server

// RegisterProductTools installs the example's tools on the MCP server. It is
// called from the composition root (cmd/app/main.go) inside the mcpx register
// callback — the framework cannot import product code, so this direction is
// the only one available (A1).
//
// Callers MUST only register this tool family when the dev surface is enabled
// outside production (the composition root gates on DevEnabled && !Production).
// The handler repeats the authorization checks as defense in depth: an
// authenticated, non-impersonated platform admin, and for PAT callers the
// dev:operate scope. Registration goes through mcpx.AddTool so the tool is
// observed and a handler panic cannot terminate the process.
func RegisterProductTools(s *Server, pool *pgxpool.Pool, log *slog.Logger) {
	type provisionIn struct {
		Email string `json:"email,omitempty" jsonschema:"login email for the dev tenant user (default dev@tenant.local; must use a local/test domain)"`
	}
	mcpx.AddTool(s, &mcp.Tool{
		Name:        "provision_dev_tenant",
		Description: "Idempotently provision a local dev tenant (user + owned workspace) so workspace-scoped API calls have something to reference. Dev-environment tool: only registered when the dev surface is enabled outside production, and only callable by a platform admin.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, in provisionIn) (*mcp.CallToolResult, any, error) {
		if err := authorizeProvision(ctx); err != nil {
			return mcpx.ToolErrorResult(err), nil, nil
		}
		email, err := validateDevEmail(in.Email)
		if err != nil {
			return mcpx.ToolErrorResult(err), nil, nil
		}
		res, err := devtenant.Ensure(ctx, pool, log, &devtenant.Options{Email: email})
		if err != nil {
			// devtenant wraps pgx errors with SQLSTATE/constraint details —
			// log the cause server-side and return a sanitized error.
			if log != nil {
				log.Error("devtools: provision_dev_tenant failed", "email", email, "err", err)
			}
			return mcpx.ToolErrorResult(webx.NewError(500, webx.CodeInternal, "dev tenant provisioning failed")), nil, nil
		}
		out := map[string]any{
			"user_id":      res.UserID,
			"email":        res.Email,
			"workspace_id": res.WorkspaceID,
			"workspace":    res.WorkspaceSlug,
		}
		b, _ := json.Marshal(out)
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(b)}}}, nil, nil
	})
}

func authorizeProvision(ctx context.Context) error {
	p := webx.PrincipalFrom(ctx)
	if p == nil {
		return webx.NewUnauthenticated("authentication required")
	}
	if p.ImpersonatedBy != "" {
		return webx.NewForbidden("impersonated sessions cannot provision dev tenants")
	}
	if !p.IsPlatformAdmin {
		return webx.NewForbidden("platform admin required")
	}
	if p.Source == webx.SourcePAT && !p.Scope.Allows(devx.ScopeOperate) {
		return webx.NewForbidden("PAT scope does not include " + devx.ScopeOperate)
	}
	return nil
}

// validateDevEmail normalizes the target email and restricts it to local/test
// domains: the tool creates an email-verified account directly, so it must not
// be usable to pre-claim real mailboxes even in a shared dev environment.
func validateDevEmail(raw string) (string, error) {
	email := strings.ToLower(strings.TrimSpace(raw))
	if email == "" {
		email = devtenant.DefaultEmail
	}
	if !domain.EmailOK(email) {
		return "", webx.NewValidation("invalid email address")
	}
	at := strings.LastIndexByte(email, '@')
	if at < 0 {
		return "", webx.NewValidation("invalid email address")
	}
	if !isDevDomain(email[at+1:]) {
		return "", webx.NewValidation("dev tenant email must use a local/test domain (.local, .test, .example, .invalid, localhost, or example.com)")
	}
	return email, nil
}

func isDevDomain(domain string) bool {
	if domain == "localhost" || domain == "example.com" || strings.HasSuffix(domain, ".example.com") {
		return true
	}
	for _, suffix := range []string{".local", ".test", ".example", ".invalid"} {
		if strings.HasSuffix(domain, suffix) {
			return true
		}
	}
	return false
}
