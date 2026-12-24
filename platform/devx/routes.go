package devx

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/haozing/ploykit/platform/webx"
)

// ScopeObserve gates read-only dev endpoints (logs, job list/get, doctor);
// ScopeOperate gates mutating ones (job retry/cancel). Both follow the PAT
// scope model (webx.CredentialScope): non-PAT principals (browser sessions)
// pass untouched, PATs must carry the scope. Scope checks are layered on top
// of authentication + platform-admin guards, never used as the only gate.
const (
	ScopeObserve = "dev:observe"
	ScopeOperate = "dev:operate"
)

// AuditHook is the optional audit sink for mutating dev operations. It is a
// hook, not an import: platform packages cannot reach the audit domain, so
// the product injects its Auditor here (mounted endpoints do not auto-audit).
// The first parameter is the request/tool context (never a possibly-nil
// *http.Request): the MCP tools have no HTTP request value and a nil request
// used to panic before any audit row was written.
type AuditHook func(ctx context.Context, action, target string)

// Deps wires the dev surface.
type Deps struct {
	// Logs serves /dev/logs. Optional; nil → endpoint reports not enabled.
	Logs *LogService
	// Jobs serves /dev/jobs. Optional; nil → endpoints report not wired.
	Jobs *JobService
	// Doctor serves /dev/doctor. Required for that endpoint; nil → not found.
	Doctor *Doctor
	// Audit, when set, records mutating operations (retry/cancel).
	Audit AuditHook
	// Log is reserved for the platform's own operational lines; the HTTP
	// mount currently logs nothing itself (denials are answered as JSON).
	Log *slog.Logger
}

// RequirePlatformAdmin rejects unauthenticated, impersonated and non-admin
// callers. The dev surface exposes process logs, job payloads and job
// retry/cancel: it is operator tooling, so every route (HTTP and MCP) is
// gated by this guard in addition to PAT scope.
func RequirePlatformAdmin() func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p := webx.PrincipalFromRequest(r)
			if p == nil {
				webx.ErrUnauthenticated(w, "authentication required")
				return
			}
			if p.ImpersonatedBy != "" {
				webx.ErrForbidden(w, "impersonated sessions cannot use the dev surface")
				return
			}
			if !p.IsPlatformAdmin {
				webx.ErrForbidden(w, "platform admin required")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// Mount registers the dev endpoints on the router (webx.Mux or a plain
// *http.ServeMux — both satisfy webx.Router):
//
//	GET  /dev/logs?request_id=&level=&limit=
//	GET  /dev/jobs?state=&queue=&kind=&limit=
//	GET  /dev/jobs/{id}
//	POST /dev/jobs/{id}/retry
//	POST /dev/jobs/{id}/cancel
//	GET  /dev/doctor
//
// Every route is wrapped with webx.RequireAuth + RequirePlatformAdmin (an
// authenticated, non-impersonated platform-admin session or PAT) and then
// webx.RequireScope(ScopeObserve / ScopeOperate) so PAT callers are also
// bounded by their declared scope. webx.RequireScope alone is NOT an
// authentication gate: it passes anonymous requests and browser sessions.
func Mount(mux webx.Router, deps Deps) {
	observe := webx.RequireScope(ScopeObserve)
	operate := webx.RequireScope(ScopeOperate)
	gate := func(scope func(http.Handler) http.Handler, h http.Handler) http.Handler {
		return webx.RequireAuth(RequirePlatformAdmin()(scope(h)))
	}

	mux.Handle("GET /dev/logs", gate(observe, http.HandlerFunc(deps.handleLogs)))
	mux.Handle("GET /dev/jobs", gate(observe, http.HandlerFunc(deps.handleJobList)))
	mux.Handle("GET /dev/jobs/{id}", gate(observe, http.HandlerFunc(deps.handleJobGet)))
	mux.Handle("POST /dev/jobs/{id}/retry", gate(operate, http.HandlerFunc(deps.handleJobRetry)))
	mux.Handle("POST /dev/jobs/{id}/cancel", gate(operate, http.HandlerFunc(deps.handleJobCancel)))
	mux.Handle("GET /dev/doctor", gate(observe, http.HandlerFunc(deps.handleDoctor)))
}

func (d *Deps) audit(r *http.Request, action, target string) {
	if d.Audit != nil {
		d.Audit(r.Context(), action, target)
	}
}

func (d *Deps) auditCtx(ctx context.Context, action, target string) {
	if d.Audit != nil {
		if ctx == nil {
			ctx = context.Background()
		}
		d.Audit(ctx, action, target)
	}
}

func jobIDFromPath(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

func (d *Deps) handleJobList(w http.ResponseWriter, r *http.Request) {
	if d.Jobs == nil || !d.Jobs.Available() {
		webx.ErrNotFound(w, "job inspection not enabled (events not wired)")
		return
	}
	q := r.URL.Query()
	jobs, err := d.Jobs.List(r.Context(), q.Get("state"), q.Get("queue"), q.Get("kind"), atoiDefault(q.Get("limit"), 50))
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	webx.WriteJSON(w, http.StatusOK, map[string]any{"jobs": jobs})
}

func (d *Deps) handleJobGet(w http.ResponseWriter, r *http.Request) {
	id, ok := jobIDFromPath(r)
	if !ok {
		webx.ErrValidation(w, "invalid job id")
		return
	}
	if d.Jobs == nil || !d.Jobs.Available() {
		webx.ErrNotFound(w, "job inspection not enabled (events not wired)")
		return
	}
	job, err := d.Jobs.Get(r.Context(), id)
	if err != nil {
		writeServiceErr(w, err)
		return
	}
	webx.WriteJSON(w, http.StatusOK, job)
}

func (d *Deps) handleJobRetry(w http.ResponseWriter, r *http.Request) {
	id, ok := jobIDFromPath(r)
	if !ok {
		webx.ErrValidation(w, "invalid job id")
		return
	}
	if d.Jobs == nil || !d.Jobs.Available() {
		webx.ErrNotFound(w, "job operations not enabled (events not wired)")
		return
	}
	if err := d.Jobs.Retry(r.Context(), id); err != nil {
		writeServiceErr(w, err)
		return
	}
	d.audit(r, "devx.job.retry", strconv.FormatInt(id, 10))
	webx.WriteJSON(w, http.StatusOK, map[string]any{"id": id, "action": "retry"})
}

func (d *Deps) handleJobCancel(w http.ResponseWriter, r *http.Request) {
	id, ok := jobIDFromPath(r)
	if !ok {
		webx.ErrValidation(w, "invalid job id")
		return
	}
	if d.Jobs == nil || !d.Jobs.Available() {
		webx.ErrNotFound(w, "job operations not enabled (events not wired)")
		return
	}
	if err := d.Jobs.Cancel(r.Context(), id); err != nil {
		writeServiceErr(w, err)
		return
	}
	d.audit(r, "devx.job.cancel", strconv.FormatInt(id, 10))
	webx.WriteJSON(w, http.StatusOK, map[string]any{"id": id, "action": "cancel"})
}

func (d *Deps) handleDoctor(w http.ResponseWriter, r *http.Request) {
	if d.Doctor == nil {
		webx.ErrNotFound(w, "doctor not configured")
		return
	}
	webx.WriteJSON(w, http.StatusOK, d.Doctor.RunDoctor(r.Context(), 0))
}

// writeServiceErr maps JobService sentinel errors to HTTP statuses once.
func writeServiceErr(w http.ResponseWriter, err error) {
	switch {
	case err == nil:
		return
	case errors.Is(err, ErrJobNotFound):
		webx.ErrNotFound(w, ErrJobNotFound.Error())
	case errors.Is(err, ErrNotWired):
		webx.ErrNotFound(w, ErrNotWired.Error())
	default:
		if errors.Is(err, ErrValidation) {
			webx.ErrValidation(w, err.Error())
			return
		}
		webx.ErrInternal(w)
	}
}

func atoiDefault(s string, def int) int {
	if s == "" {
		return def
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return def
	}
	return n
}
