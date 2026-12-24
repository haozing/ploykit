package webx

import (
	"net/http"
	"strings"
)

// RequireScope closes the PAT scope-enforcement gap on endpoints that do NOT
// go through authz (machine-to-machine mounts such as MCP tools, OpenAPI
// servers, webhook receivers). authz.CanIn already enforces
// CredentialScope.Permissions when the product calls it; this middleware is
// the equivalent default for handlers that build their own actor straight
// from the Principal — without it, any PAT passes regardless of its declared
// scope (field report: risk-engine-server issue #12, a scoped PAT invoking an
// unrestricted MCP tool succeeded where it should have been rejected).
//
// RequireScope is NOT an authentication or authorization gate: anonymous
// requests (Principal == nil) and browser sessions pass by design, because
// its contract is only to narrow PAT scope. Pair it with RequireAuth (and any
// role/admin guard the endpoint needs) — mounting RequireScope alone leaves
// the route open to anyone.
//
// Semantics:
//   - Non-PAT principals (sessions) and anonymous requests pass untouched —
//     browser sessions are not scope-bounded; authentication and authorization
//     stay with RequireAuth / authz role checks.
//   - PATs whose scope carries no Permissions list are unrestricted by design
//     (AllowsPermission: nil = allow-all) and pass.
//   - A PAT with a Permissions list passes only if some declared permission
//     shares the domain of at least one required permission
//     (permDomain: "post:submit" and "post:*" both cover domain "post").
//
// Mount it right after Authenticate on machine-facing routes:
//
//	mux.Handle("POST /mcp", Authenticate(...)(RequireAuth(RequireScope("post:submit", "post:publish")(h))))
//
// Workspace bounding (Scope.WorkspaceIDs) is checked by
// RequireWorkspaceScope, which resolves the target workspace from the request
// (X-Workspace-Id header, workspace path/query selector) or Principal.WorkspaceID.
func RequireScope(required ...string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if p := PrincipalFrom(r.Context()); p != nil && p.Source == SourcePAT && !p.Scope.Allows(required...) {
				ErrForbidden(w, "PAT scope does not include the required permission")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// RequireWorkspaceScope bounds a PAT to its declared workspace list. The
// target workspace is resolved from the request in this order:
//
//  1. explicit request selectors the handler will act on — the X-Workspace-Id
//     header, the `workspaceId`/`workspace_id` route path values, or (GET
//     only) the `workspace_id` query parameter;
//  2. Principal.WorkspaceID when the request carries no explicit selector.
//
// An explicit selector always wins over Principal.WorkspaceID, so a request
// targeting a workspace outside the PAT's list is rejected even when the
// principal is pinned to an allowed one. When no target can be resolved and
// the PAT's scope restricts WorkspaceIDs, AllowsWorkspace("") is false and the
// request fails closed. Non-PAT principals pass untouched.
//
// Mount it after Authenticate (and after any middleware that populates
// Principal.WorkspaceID); for handlers that derive the workspace in their own
// way, keep using authz.CanIn inside the handler.
func RequireWorkspaceScope() func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if p := PrincipalFrom(r.Context()); p != nil && p.Source == SourcePAT {
				ws := targetWorkspace(r, p)
				if !p.Scope.AllowsWorkspace(ws) {
					ErrForbidden(w, "PAT scope does not include the target workspace")
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

func targetWorkspace(r *http.Request, p *Principal) string {
	if v := strings.TrimSpace(r.Header.Get("X-Workspace-Id")); v != "" {
		return v
	}
	for _, name := range []string{"workspaceId", "workspace_id"} {
		if v := strings.TrimSpace(r.PathValue(name)); v != "" {
			return v
		}
	}
	if r.Method == http.MethodGet && r.URL != nil {
		if v := strings.TrimSpace(r.URL.Query().Get("workspace_id")); v != "" {
			return v
		}
	}
	return p.WorkspaceID
}
