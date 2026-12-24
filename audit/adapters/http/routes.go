package audithttp

import (
	"bytes"
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/haozing/ploykit/audit"
	"github.com/haozing/ploykit/authz"
	"github.com/haozing/ploykit/platform/webx"
)

// Deps configures the audit HTTP surface.
//
// WsMW resolves the caller's workspace membership and role. Authz enforces
// the audit:read permission (including PAT Scope.Permissions and
// Scope.WorkspaceIDs). When Authz is nil the mount falls back to a built-in
// owner/admin check that still enforces the principal's credential scope;
// when WsMW is nil the caller must already have a principal on the request
// context. Production mounts should pass both.
type Deps struct {
	Rec *audit.Recorder

	WsMW func(http.Handler) http.Handler

	Authz *authz.Authorizer
}

func Mount(mux webx.Router, d Deps) {
	mux.Handle("GET /api/audit", d.ws(webx.P(d.list)))
	mux.Handle("GET /api/audit/export.csv", d.ws(webx.P(d.export)))
}

func (d Deps) ws(h http.Handler) http.Handler {
	if d.WsMW != nil {
		return d.WsMW(h)
	}
	return h
}

func (d Deps) canRead(ctx context.Context, p *webx.Principal) bool {
	if d.Authz != nil {
		return d.Authz.CanIn(ctx, p, "audit:read")
	}
	if p.Role != "owner" && p.Role != "admin" {
		return false
	}
	// The fallback has no authorizer to enforce CredentialScope, so enforce
	// it here: a scoped PAT must not reach audit:read just because its
	// resolved role is owner/admin.
	return p.Scope.AllowsWorkspace(p.WorkspaceID) && p.Scope.AllowsPermission("audit:read")
}

func (d Deps) guard(w http.ResponseWriter, r *http.Request, p *webx.Principal) bool {
	if p.WorkspaceID == "" {
		webx.ErrUnauthenticated(w, "workspace context required")
		return false
	}
	if !d.canRead(r.Context(), p) {
		if p.Role == "" {
			webx.WriteErr(w, webx.NewError(http.StatusForbidden, "E_ROLE_UNRESOLVED",
				"role unresolved for this principal (empty role): the role middleware is probably not wired on this mount"))
			return false
		}
		webx.ErrForbidden(w, "audit:read permission required")
		return false
	}
	return true
}

func parseQuery(w http.ResponseWriter, r *http.Request) (audit.ListQuery, bool) {
	q := audit.ListQuery{
		ActorID:      r.URL.Query().Get("actor_id"),
		Action:       r.URL.Query().Get("action"),
		ResourceType: r.URL.Query().Get("resource_type"),
		RequestID:    r.URL.Query().Get("request_id"),
	}
	for _, s := range []struct {
		name string
		dst  *int
	}{
		{"limit", &q.Limit},
		{"offset", &q.Offset},
	} {
		if v := r.URL.Query().Get(s.name); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil {
				webx.ErrValidation(w, s.name+" must be an integer")
				return q, false
			}
			*s.dst = n
		}
	}
	for _, s := range []struct {
		name string
		dst  **time.Time
	}{
		{"from", &q.From},
		{"to", &q.To},
	} {
		if v := r.URL.Query().Get(s.name); v != "" {
			t, err := time.Parse(time.RFC3339, v)
			if err != nil {
				webx.ErrValidation(w, s.name+" must be RFC3339 (e.g. 2026-10-05T00:00:00Z)")
				return q, false
			}
			*s.dst = &t
		}
	}
	return q, true
}

func (d Deps) list(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	if !d.guard(w, r, p) {
		return
	}
	q, ok := parseQuery(w, r)
	if !ok {
		return
	}
	q.WorkspaceID = p.WorkspaceID
	items, total, err := d.Rec.Query(r.Context(), q)
	if err != nil {
		webx.ErrInternal(w)
		return
	}
	webx.WriteJSON(w, http.StatusOK, map[string]any{"items": items, "total": total})
}

func (d Deps) export(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	if !d.guard(w, r, p) {
		return
	}
	q, ok := parseQuery(w, r)
	if !ok {
		return
	}
	q.WorkspaceID = p.WorkspaceID

	total, err := d.Rec.CountFiltered(r.Context(), q)
	if err != nil {
		webx.ErrInternal(w)
		return
	}
	var buf bytes.Buffer
	written, truncated, err := d.Rec.ExportCSVStatus(r.Context(), q, &buf)
	if err != nil {
		webx.ErrInternal(w)
		return
	}
	// Compliance surface (FP walk): a silent 5000-row cap is worse than an
	// error — the consumer cannot tell they are looking at partial audit
	// data. Name it in headers instead. Truncation is determined by the same
	// query that produced the rows (only the server cap counts; an explicit
	// smaller limit is caller pagination, not truncation).
	if truncated {
		w.Header().Set("X-Truncated", "true")
	}
	w.Header().Set("X-Total-Filtered-Count", strconv.Itoa(total))
	w.Header().Set("X-Rows-Exported", strconv.Itoa(written))
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition",
		`attachment; filename="audit-`+p.WorkspaceID+`-`+time.Now().UTC().Format("20060102")+`.csv"`)
	_, _ = w.Write(buf.Bytes())
}
