package authz

import (
	"log/slog"
	"net/http"

	"github.com/haozing/ploykit/platform/webx"
)

func logPermissionDenied(p *webx.Principal, perm Permission) {
	slog.Warn("authz: permission denied",
		"permission", string(perm), "user_id", p.UserID,
		"workspace_id", p.WorkspaceID)
}

func Require(a *Authorizer, perm Permission) func(http.HandlerFunc) http.HandlerFunc {
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			p := webx.PrincipalFromRequest(r)
			if p == nil {
				webx.ErrUnauthenticated(w, "authentication required")
				return
			}
			if !a.CanIn(r.Context(), p, perm) {
				if effectiveRole(p) == "" {
					// Distinct from a real denial: an empty role means the
					// mount never resolved roles (see Authorizer.CanIn) —
					// "insufficient permission" would send the operator
					// chasing grants that cannot fix a wiring bug.
					webx.WriteErr(w, webx.NewError(http.StatusForbidden, "E_ROLE_UNRESOLVED",
						"role unresolved for this principal (empty role): the role middleware is probably not wired on this mount"))
					return
				}
				// Keep the specific permission out of the response body: it
				// exposes the internal permission matrix to low-privilege
				// callers (C-069). Log it server-side instead.
				logPermissionDenied(p, perm)
				webx.ErrForbidden(w, "insufficient permission")
				return
			}
			next(w, r)
		}
	}
}

func RequireOwn(a *Authorizer, base Permission, isOwn func(r *http.Request, p *webx.Principal) bool) func(http.HandlerFunc) http.HandlerFunc {
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			p := webx.PrincipalFromRequest(r)
			if p == nil {
				webx.ErrUnauthenticated(w, "authentication required")
				return
			}

			allowed := a.CanIn(r.Context(), p, base)
			if !allowed && isOwn != nil {
				allowed = isOwn(r, p) && a.CanIn(r.Context(), p, base+"_own")
			}
			if !allowed {
				if effectiveRole(p) == "" {
					webx.WriteErr(w, webx.NewError(http.StatusForbidden, "E_ROLE_UNRESOLVED",
						"role unresolved for this principal (empty role): the role middleware is probably not wired on this mount"))
					return
				}
				logPermissionDenied(p, base)
				webx.ErrForbidden(w, "insufficient permission")
				return
			}
			next(w, r)
		}
	}
}
