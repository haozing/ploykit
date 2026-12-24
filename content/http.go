package content

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/haozing/ploykit/platform/storagex"
	"github.com/haozing/ploykit/platform/webx"
)

// AuditRecorder is the narrow audit port (same shape as admin.Auditor /
// legal.Auditor). content must NOT import the audit domain (A3); the app
// composition layer injects an adapter around *audit.Recorder. A nil
// AuditRecorder is allowed and means "no audit recording" (tests/embeddings).
type AuditRecorder interface {
	Record(ctx context.Context, workspaceID *string, p *webx.Principal, action, resourceType, resourceID string, meta map[string]any)
}

// PAT scope names used by the content HTTP and MCP surfaces. Scope is a
// narrowing gate only: authorization is the platform-admin bit (plus the
// optional ingest allowlist), never the scope itself.
const (
	ScopeContentRead  = "content:read"
	ScopeContentWrite = "content:write"
)

// IngestDeps is the AI-facing surface:
//
//	POST /api/content/{collection}/ingest
//	POST /api/content/{collection}/assets
type IngestDeps struct {
	Pool         *pgxpool.Pool
	Uploads      *storagex.LocalBackend
	Auditor      AuditRecorder
	Hooks        Hooks
	Collections  []Collection
	DefaultLang  string
	AllowedUsers map[string]bool
}

// MountIngest registers the ingest routes. Every route requires a platform
// admin principal (or an allowlisted user via CONTENT_INGEST_USER_IDS), with
// PAT scope content:write as a second, narrowing gate.
//
// The asset upload route (POST /api/content/{collection}/assets) accepts a
// multipart body up to 3MB. The composition that mounts these routes MUST pair
// it with a request-timeout override (e.g. 30s via app.WithTimeoutOverrides)
// and a matching body-limit allowance (app.WithBodyLimitPrefixLimits): the
// default 5s request timeout bisects slow uploads (AGENTS.md mounting pitfall
// #2). Use AssetUploadPrefixes to build the concrete per-collection prefixes.
func MountIngest(mux webx.Router, d IngestDeps) {
	if mux == nil {
		panic("content: MountIngest requires a mux")
	}
	if d.Pool == nil || d.Uploads == nil || d.DefaultLang == "" || len(d.Collections) == 0 {
		panic("content: MountIngest requires Pool, Uploads, DefaultLang and Collections")
	}
	scope := webx.RequireScope(ScopeContentWrite)
	mux.Handle("POST /api/content/{collection}/ingest", scope(webx.P(d.ingest)))
	mux.Handle("POST /api/content/{collection}/assets", scope(webx.P(d.asset)))
}

// AdminDeps is the human review surface:
//
//	GET    /api/content/{collection}/admin/config
//	GET    /api/content/{collection}/admin/entries
//	POST   /api/content/{collection}/admin/entries
//	GET    /api/content/{collection}/admin/entries/{id}
//	PUT    /api/content/{collection}/admin/entries/{id}
//	DELETE /api/content/{collection}/admin/entries/{id}
//	POST   /api/content/{collection}/admin/entries/{id}/publish
//	POST   /api/content/{collection}/admin/entries/{id}/unpublish
//	POST   /api/content/{collection}/admin/preview
//	POST   /api/content/{collection}/admin/assets
//
// Entries are addressed by their UUID id (unique across collections and
// languages, so no ?lang= disambiguation is needed). Guard is the injectable
// platform-admin middleware; nil falls back to the default guard requiring a
// browser-session platform admin without impersonation.
//
// Like MountIngest, the admin asset upload route
// (POST /api/content/{collection}/admin/assets) accepts a multipart body up to
// 3MB and MUST be paired by the composition with a timeout override (e.g.
// 30s) and a matching body-limit allowance — see AssetUploadPrefixes.
type AdminDeps struct {
	Pool        *pgxpool.Pool
	Uploads     *storagex.LocalBackend
	Auditor     AuditRecorder
	Hooks       Hooks
	Collections []Collection
	DefaultLang string
	Guard       func(http.Handler) http.Handler
}

func MountAdmin(mux webx.Router, d AdminDeps) {
	if mux == nil {
		panic("content: MountAdmin requires a mux")
	}
	if d.Pool == nil || d.Uploads == nil || d.DefaultLang == "" || len(d.Collections) == 0 {
		panic("content: MountAdmin requires Pool, Uploads, DefaultLang and Collections")
	}
	guard := d.Guard
	if guard == nil {
		guard = defaultAdminGuard
	}
	w := func(fn func(http.ResponseWriter, *http.Request, *webx.Principal)) http.Handler {
		return guard(webx.P(fn))
	}
	mux.Handle("GET /api/content/{collection}/admin/config", w(d.adminConfig))
	mux.Handle("GET /api/content/{collection}/admin/entries", w(d.adminList))
	mux.Handle("POST /api/content/{collection}/admin/entries", w(d.adminCreate))
	mux.Handle("GET /api/content/{collection}/admin/entries/{id}", w(d.adminGet))
	mux.Handle("PUT /api/content/{collection}/admin/entries/{id}", w(d.adminUpdate))
	mux.Handle("DELETE /api/content/{collection}/admin/entries/{id}", w(d.adminDelete))
	mux.Handle("POST /api/content/{collection}/admin/entries/{id}/publish", w(d.adminPublish))
	mux.Handle("POST /api/content/{collection}/admin/entries/{id}/unpublish", w(d.adminUnpublish))
	mux.Handle("POST /api/content/{collection}/admin/preview", w(d.adminPreview))
	mux.Handle("POST /api/content/{collection}/admin/assets", w(d.adminUpload))
}

// defaultAdminGuard is the fallback guard when AdminDeps.Guard is nil: a
// platform admin browser session, no impersonation, no PAT. Products with a
// different admin session model inject their own guard (app does).
func defaultAdminGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := webx.PrincipalFromRequest(r)
		if p == nil {
			webx.ErrUnauthenticated(w, "authentication required")
			return
		}
		if !p.IsPlatformAdmin || p.ImpersonatedBy != "" || p.Source == webx.SourcePAT {
			webx.ErrForbidden(w, "platform admin session required")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// --- AI ingest ------------------------------------------------------------

func (d IngestDeps) ingest(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	col, ok := resolveHandlerCollection(w, r, d.Collections)
	if !ok {
		return
	}
	if !d.ingestAllowed(p) {
		webx.ErrForbidden(w, "content ingest requires a platform-admin principal (or an allowlisted user) with content:write")
		return
	}
	body, err := readLimited(r.Body, 300<<10)
	if err != nil {
		webx.WriteError(w, http.StatusRequestEntityTooLarge, "E_PAYLOAD_TOO_LARGE", "ingest body exceeds 300KB", nil)
		return
	}
	f, md, err := ParseIngest(r.Header.Get("Content-Type"), body)
	if err != nil {
		webx.ErrValidation(w, err.Error())
		return
	}
	if err := ValidateFront(&f, d.DefaultLang); err != nil {
		webx.ErrValidation(w, err.Error())
		return
	}
	if err := ValidateContent(md, f.BodyFormat); err != nil {
		webx.ErrValidation(w, err.Error())
		return
	}
	if err := CheckRenderBudgetWithData(md, f.BodyFormat, f.Data); err != nil {
		writeContentErr(w, err)
		return
	}
	hash := CanonicalHash(f, md)
	svc := &Service{Pool: d.Pool, Hooks: d.Hooks}
	res, err := svc.IngestUpsert(r.Context(), col.Key, f, md, SourceLabel(p), hash)
	if err != nil {
		writeContentErr(w, err)
		return
	}
	if !res.Unchanged {
		action := "content.entry.ingest.create"
		if res.Updated {
			action = "content.entry.ingest.update"
		}
		recordAudit(d.Auditor, r.Context(), p, action, col.Key, res.Entry,
			map[string]any{"title": res.Entry.Title, "collection": col.Key})
	}
	status := http.StatusOK
	if res.Created {
		status = http.StatusCreated
	}
	webx.WriteJSON(w, status, map[string]any{
		"entry": res.Entry, "id": res.Entry.ID, "slug": res.Entry.Slug, "status": res.Entry.Status,
		"created": res.Created, "updated": res.Updated, "unchanged": res.Unchanged,
	})
}

func (d IngestDeps) asset(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	col, ok := resolveHandlerCollection(w, r, d.Collections)
	if !ok {
		return
	}
	if !d.ingestAllowed(p) {
		webx.ErrForbidden(w, "content asset upload requires a platform-admin principal (or an allowlisted user) with content:write")
		return
	}
	uploadAsset(w, r, d.Uploads, col.Key)
}

// AssetUploadPrefixes returns the concrete URL path prefixes that accept
// multipart asset uploads for the configured collections (for every valid
// collection key: /api/content/<key>/assets and
// /api/content/<key>/admin/assets). Compositions use it to generate the
// matching timeout-override and body-limit maps without hard-coding one
// collection key.
func AssetUploadPrefixes(cols []Collection) []string {
	out := make([]string, 0, 2*len(cols))
	for _, c := range cols {
		n, err := NormalizeCollection(c)
		if err != nil {
			continue
		}
		out = append(out, "/api/content/"+n.Key+"/assets", "/api/content/"+n.Key+"/admin/assets")
	}
	return out
}

func (d IngestDeps) ingestAllowed(p *webx.Principal) bool {
	return IngestAllowed(p, d.AllowedUsers)
}

// IngestAllowed is the content ingest authorization rule:
//
//   - nil principal or impersonated session: denied.
//   - platform admin, or a user id listed in the optional allowlist: allowed.
//   - PAT whose declared scope does not cover content:write: denied. Scope is
//     a restriction, never a grant — a non-admin PAT with content:write is
//     still refused by the admin/allowlist check above.
func IngestAllowed(p *webx.Principal, allowedUsers map[string]bool) bool {
	if p == nil || p.ImpersonatedBy != "" {
		return false
	}
	if !p.IsPlatformAdmin && !allowedUsers[p.UserID] {
		return false
	}
	// Scope.Allows treats a nil scope as unrestricted; the admin check above
	// is the real boundary, this only narrows declared scopes.
	if p.Source == webx.SourcePAT && !p.Scope.Allows(ScopeContentWrite) {
		return false
	}
	return true
}

// SourceLabel names the principal recorded as the entry source and used for
// ingest idempotency (source + external_id + lang).
func SourceLabel(p *webx.Principal) string {
	if p == nil {
		return ""
	}
	switch {
	case p.PATID != "":
		return "pat:" + p.PATID
	case p.UserID != "":
		return "admin:" + p.UserID
	case p.AgentID != "":
		return "agent:" + p.AgentID
	default:
		return ""
	}
}

func readLimited(r io.Reader, max int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > max {
		return nil, errors.New("too large")
	}
	return b, nil
}

// --- Admin ----------------------------------------------------------------

func (d AdminDeps) svc() *Service {
	return &Service{Pool: d.Pool, Hooks: d.Hooks}
}

func (d AdminDeps) adminConfig(w http.ResponseWriter, r *http.Request, _ *webx.Principal) {
	col, ok := resolveHandlerCollection(w, r, d.Collections)
	if !ok {
		return
	}
	langs, err := Languages(r.Context(), d.Pool, col.Key, d.DefaultLang)
	if err != nil {
		// The config endpoint is how an admin inspects collection state; a
		// failed languages query must surface as an error, not a silent
		// single-language guess (matches adminList's error handling).
		webx.ErrInternal(w)
		return
	}
	webx.WriteJSON(w, http.StatusOK, map[string]any{
		"collection": col.Key, "basePath": col.BasePath, "pageSize": col.PageSize, "tags": col.Tags,
		"defaultLang": d.DefaultLang, "languages": langs,
	})
}

func (d AdminDeps) adminList(w http.ResponseWriter, r *http.Request, _ *webx.Principal) {
	col, ok := resolveHandlerCollection(w, r, d.Collections)
	if !ok {
		return
	}
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	if status != "" && status != StatusDraft && status != StatusPublished {
		webx.ErrValidation(w, "status must be draft, published, or empty")
		return
	}
	lang := NormalizeLang(r.URL.Query().Get("lang"))
	if lang != "" && !validLang(lang) {
		webx.ErrValidation(w, "lang is invalid")
		return
	}
	page, size := 1, 20
	if v := r.URL.Query().Get("page"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > MaxPage {
			webx.ErrValidation(w, "page must be between 1 and "+strconv.Itoa(MaxPage))
			return
		}
		page = n
	}
	if v := r.URL.Query().Get("size"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 100 {
			size = n
		}
	}
	rows, totalPages, err := AdminList(r.Context(), d.Pool, col.Key, status, lang, page, size)
	if err != nil {
		webx.ErrInternal(w)
		return
	}
	webx.WriteJSON(w, http.StatusOK, map[string]any{
		"items": rows, "page": page, "totalPages": totalPages,
		"defaultLang": d.DefaultLang, "collection": col.Key,
	})
}

func (d AdminDeps) adminCreate(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	col, ok := resolveHandlerCollection(w, r, d.Collections)
	if !ok {
		return
	}
	var in EntryInput
	if !webx.DecodeJSON(w, r, &in) {
		return
	}
	if err := ValidateEntryInput(&in, d.DefaultLang); err != nil {
		webx.ErrValidation(w, err.Error())
		return
	}
	if err := CheckRenderBudgetWithData(in.Content, in.BodyFormat, in.Data); err != nil {
		writeContentErr(w, err)
		return
	}
	e, err := d.svc().Create(r.Context(), col.Key, in, SourceLabel(p))
	if err != nil {
		writeContentErr(w, err)
		return
	}
	recordAudit(d.Auditor, r.Context(), p, "content.entry.create", col.Key, e, nil)
	webx.WriteJSON(w, http.StatusCreated, map[string]any{"entry": e})
}

func (d AdminDeps) adminGet(w http.ResponseWriter, r *http.Request, _ *webx.Principal) {
	col, ok := resolveHandlerCollection(w, r, d.Collections)
	if !ok {
		return
	}
	id, ok := entryIDFromPath(r)
	if !ok {
		webx.ErrNotFound(w, "entry not found")
		return
	}
	e, found, err := AdminGet(r.Context(), d.Pool, col.Key, id)
	if err != nil {
		webx.ErrInternal(w)
		return
	}
	if !found {
		webx.ErrNotFound(w, "entry not found")
		return
	}
	translations, err := Translations(r.Context(), d.Pool, col.Key, e.TranslationKey, false)
	if err != nil {
		webx.ErrInternal(w)
		return
	}
	webx.WriteJSON(w, http.StatusOK, map[string]any{"entry": e, "translations": translations})
}

func (d AdminDeps) adminUpdate(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	col, ok := resolveHandlerCollection(w, r, d.Collections)
	if !ok {
		return
	}
	id, ok := entryIDFromPath(r)
	if !ok {
		webx.ErrNotFound(w, "entry not found")
		return
	}
	var in EntryInput
	if !webx.DecodeJSON(w, r, &in) {
		return
	}
	old, found, err := AdminGet(r.Context(), d.Pool, col.Key, id)
	if err != nil {
		webx.ErrInternal(w)
		return
	}
	if !found {
		webx.ErrNotFound(w, "entry not found")
		return
	}
	// lang is immutable after create; the existing row is authoritative.
	in.Lang = old.Lang
	if err := ValidateEntryInput(&in, d.DefaultLang); err != nil {
		webx.ErrValidation(w, err.Error())
		return
	}
	if err := CheckRenderBudgetWithData(in.Content, in.BodyFormat, in.Data); err != nil {
		writeContentErr(w, err)
		return
	}
	e, err := d.svc().Update(r.Context(), col.Key, id, in)
	if err != nil {
		writeContentErr(w, err)
		return
	}
	recordAudit(d.Auditor, r.Context(), p, "content.entry.update", col.Key, e, nil)
	webx.WriteJSON(w, http.StatusOK, map[string]any{"entry": e})
}

func (d AdminDeps) adminPublish(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	col, ok := resolveHandlerCollection(w, r, d.Collections)
	if !ok {
		return
	}
	id, ok := entryIDFromPath(r)
	if !ok {
		webx.ErrNotFound(w, "entry not found")
		return
	}
	e, err := d.svc().Publish(r.Context(), col.Key, id)
	if err != nil {
		writeContentErr(w, err)
		return
	}
	recordAudit(d.Auditor, r.Context(), p, "content.entry.publish", col.Key, e, nil)
	webx.WriteJSON(w, http.StatusOK, map[string]any{"entry": e})
}

func (d AdminDeps) adminUnpublish(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	col, ok := resolveHandlerCollection(w, r, d.Collections)
	if !ok {
		return
	}
	id, ok := entryIDFromPath(r)
	if !ok {
		webx.ErrNotFound(w, "entry not found")
		return
	}
	e, err := d.svc().Unpublish(r.Context(), col.Key, id)
	if err != nil {
		writeContentErr(w, err)
		return
	}
	recordAudit(d.Auditor, r.Context(), p, "content.entry.unpublish", col.Key, e, nil)
	webx.WriteJSON(w, http.StatusOK, map[string]any{"entry": e})
}

func (d AdminDeps) adminDelete(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	col, ok := resolveHandlerCollection(w, r, d.Collections)
	if !ok {
		return
	}
	id, ok := entryIDFromPath(r)
	if !ok {
		webx.ErrNotFound(w, "entry not found")
		return
	}
	old, found, err := AdminGet(r.Context(), d.Pool, col.Key, id)
	if err != nil {
		webx.ErrInternal(w)
		return
	}
	if !found {
		webx.ErrNotFound(w, "entry not found")
		return
	}
	if err := d.svc().Delete(r.Context(), col.Key, id); err != nil {
		writeContentErr(w, err)
		return
	}
	recordAudit(d.Auditor, r.Context(), p, "content.entry.delete", col.Key, old, nil)
	w.WriteHeader(http.StatusNoContent)
}

func (d AdminDeps) adminPreview(w http.ResponseWriter, r *http.Request, _ *webx.Principal) {
	if _, ok := resolveHandlerCollection(w, r, d.Collections); !ok {
		return
	}
	var in struct {
		Content    string `json:"content"`
		BodyFormat string `json:"body_format"`
	}
	if !webx.DecodeJSON(w, r, &in) {
		return
	}
	if len(in.Content) > MaxContentBytes {
		webx.ErrValidation(w, "content is too large")
		return
	}
	html, err := RenderHTML(in.Content, in.BodyFormat)
	if err != nil {
		webx.ErrValidation(w, err.Error())
		return
	}
	webx.WriteJSON(w, http.StatusOK, map[string]any{"html": html})
}

func (d AdminDeps) adminUpload(w http.ResponseWriter, r *http.Request, _ *webx.Principal) {
	col, ok := resolveHandlerCollection(w, r, d.Collections)
	if !ok {
		return
	}
	uploadAsset(w, r, d.Uploads, col.Key)
}

// --- Shared helpers -------------------------------------------------------

func resolveHandlerCollection(w http.ResponseWriter, r *http.Request, cols []Collection) (Collection, bool) {
	col, err := ResolveCollection(cols, r.PathValue("collection"))
	if err != nil {
		webx.ErrNotFound(w, "unknown content collection")
		return Collection{}, false
	}
	return col, true
}

func entryIDFromPath(r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(strings.TrimSpace(r.PathValue("id")))
	if err != nil {
		return uuid.Nil, false
	}
	return id, true
}

func recordAudit(auditor AuditRecorder, ctx context.Context, p *webx.Principal, action, collection string, e Entry, meta map[string]any) {
	if auditor == nil {
		return
	}
	if meta == nil {
		meta = map[string]any{"title": e.Title, "status": e.Status, "collection": collection}
	}
	auditor.Record(ctx, nil, p, action, "content_entry", collection+"/"+e.Lang+"/"+e.Slug, meta)
}

func uploadAsset(w http.ResponseWriter, r *http.Request, uploads *storagex.LocalBackend, collection string) {
	up, err := storagex.ParseUpload(r, 3<<20)
	if err != nil {
		if errors.Is(err, storagex.ErrUploadTooLarge) {
			webx.WriteError(w, http.StatusRequestEntityTooLarge, "E_PAYLOAD_TOO_LARGE", "image exceeds the 3MB limit", nil)
			return
		}
		webx.ErrValidation(w, "multipart body with a 'file' part required")
		return
	}
	ct := http.DetectContentType(up.Data)
	ext, ok := imageExt(ct)
	if !ok {
		webx.ErrValidation(w, "asset must be jpeg/png/webp/gif (got "+ct+")")
		return
	}
	key := "content/" + collection + "/assets/" + uuid.NewString() + ext
	obj, err := uploads.Put(r.Context(), key, ct, bytes.NewReader(up.Data))
	if err != nil {
		webx.ErrInternal(w)
		return
	}
	webx.WriteJSON(w, http.StatusOK, map[string]any{
		"key": obj.Key, "url": uploads.URL(obj.Key), "size": obj.Size,
	})
}

func imageExt(contentType string) (string, bool) {
	switch contentType {
	case "image/jpeg":
		return ".jpg", true
	case "image/png":
		return ".png", true
	case "image/webp":
		return ".webp", true
	case "image/gif":
		return ".gif", true
	default:
		return "", false
	}
}

func writeContentErr(w http.ResponseWriter, err error) {
	var ce *ConflictError
	if errors.As(err, &ce) {
		webx.WriteError(w, http.StatusConflict, "E_CONFLICT", ce.Message, map[string]any{"field": ce.Field})
		return
	}
	switch {
	case errors.Is(err, ErrAlreadyPublished):
		webx.WriteError(w, http.StatusConflict, "E_ALREADY_PUBLISHED", ErrAlreadyPublished.Error(), nil)
	case errors.Is(err, ErrRedirectConflict):
		webx.WriteError(w, http.StatusConflict, "E_REDIRECT_CONFLICT", err.Error(), nil)
	case errors.Is(err, ErrRedirectLimit):
		webx.WriteError(w, http.StatusBadRequest, "E_REDIRECT_LIMIT", err.Error(), nil)
	case errors.Is(err, ErrInvalidRedirect):
		webx.ErrValidation(w, err.Error())
	case errors.Is(err, ErrContentTooLarge):
		webx.WriteError(w, http.StatusRequestEntityTooLarge, "E_CONTENT_TOO_LARGE",
			"rendered entry exceeds the 448KB props budget; shorten the content or data", nil)
	case errors.Is(err, ErrInvalidContent):
		webx.ErrValidation(w, err.Error())
	case errors.Is(err, ErrNotFound):
		webx.ErrNotFound(w, "entry not found")
	case errors.Is(err, ErrUnknownCollection):
		webx.ErrNotFound(w, "unknown content collection")
	case errors.Is(err, ErrInvalidCollection):
		webx.ErrValidation(w, err.Error())
	default:
		webx.ErrInternal(w)
	}
}
