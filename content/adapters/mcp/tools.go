// Package contentmcp registers the content_* and site_* MCP tools (§4.5) on
// the product's MCP server. Pattern mirrors the video MCP adapter: typed input
// structs with jsonschema tags, PAT-only principals, per-tool scope gate, and
// the same content.Service code path as the HTTP surface.
//
// Authorization: PAT-only; the declared scope (content:write / content:read /
// dev:observe) narrows, and the platform-admin bit (or the optional ingest
// allowlist) authorizes — a non-admin PAT is refused even with an unrestricted
// scope. Site tools operate on the whole single-tenant site, so there is no
// workspace resolution step.
package contentmcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/haozing/ploykit/content"
	"github.com/haozing/ploykit/platform/mcpx"
	"github.com/haozing/ploykit/platform/renderx"
	"github.com/haozing/ploykit/platform/webx"
)

// Scope names (authz catalog keys; the wiring layer registers them).
const (
	ScopeRead    = content.ScopeContentRead
	ScopeWrite   = content.ScopeContentWrite
	ScopeObserve = "dev:observe"
)

// ErrScopeDenied is returned when a principal fails the PAT / scope /
// platform-admin gate. Errors wrap it so callers can match with errors.Is.
var ErrScopeDenied = errors.New("contentmcp: scope denied")

// Deps carries the content service plus optional site integrations.
type Deps struct {
	Service      *content.Service
	Collections  []content.Collection
	DefaultLang  string
	Auditor      content.AuditRecorder
	AllowedUsers map[string]bool
	// SiteURL is the absolute site origin used to turn "/path" inputs of
	// site_indexnow_push into absolute URLs.
	SiteURL string
	// IndexNow carries key/host/client; an empty Key or Host disables the tool
	// with a structured error.
	IndexNow renderx.IndexNowDeps
	// Doctor returns the site doctor report (the app wires devx run_doctor);
	// nil disables site_doctor.
	Doctor func(ctx context.Context) (any, error)
}

func (d Deps) svc() (*content.Service, error) {
	if d.Service == nil || d.Service.Pool == nil {
		return nil, webx.NewError(503, "E_NOT_CONFIGURED", "contentmcp: content service is not configured")
	}
	return d.Service, nil
}

// IngestInput is the content_ingest tool input: Markdown with YAML front
// matter (default) or a JSON envelope {"front":{...},"content":"..."}. The
// collection comes from this input, never from front matter.
type IngestInput struct {
	Collection  string `json:"collection" jsonschema:"collection key (e.g. blog, guides)"`
	Body        string `json:"body" jsonschema:"Markdown with YAML front matter, or JSON envelope {front, content}"`
	ContentType string `json:"content_type,omitempty" jsonschema:"text/markdown (default) or application/json"`
}

// ListInput is the content_list tool input.
type ListInput struct {
	Collection string `json:"collection,omitempty" jsonschema:"optional collection filter (empty = all collections)"`
	Status     string `json:"status,omitempty" jsonschema:"draft, published, or empty"`
	Lang       string `json:"lang,omitempty" jsonschema:"language filter, e.g. en or zh-CN"`
	Page       int    `json:"page,omitempty" jsonschema:"page number (default 1)"`
	Size       int    `json:"size,omitempty" jsonschema:"page size (default 20, max 100)"`
}

// PreviewInput is the content_preview tool input.
type PreviewInput struct {
	Content    string `json:"content" jsonschema:"Markdown or HTML source to render"`
	BodyFormat string `json:"body_format,omitempty" jsonschema:"markdown (default) or html"`
}

// EntryRefInput addresses one entry for publish/unpublish/delete by id
// (preferred) or by slug + lang.
type EntryRefInput struct {
	Collection string `json:"collection" jsonschema:"collection key"`
	ID         string `json:"id,omitempty" jsonschema:"entry id (preferred)"`
	Slug       string `json:"slug,omitempty" jsonschema:"slug (alternative to id)"`
	Lang       string `json:"lang,omitempty" jsonschema:"language for slug lookup (defaults to the site default)"`
}

// IndexNowInput is the site_indexnow_push tool input.
type IndexNowInput struct {
	URLs []string `json:"urls" jsonschema:"absolute URLs, or site-relative paths starting with /"`
}

// RegisterTools installs the content_* / site_* MCP tool family.
func RegisterTools(s *mcp.Server, deps Deps) {
	mcpAdd(s, "content_ingest",
		"Ingest Markdown (with YAML front matter) or a JSON envelope {front, content} into a collection. "+
			"Creates a draft, updates the matching draft idempotently, or refuses to overwrite a published entry. "+
			"Returns {id, collection, slug, lang, status, created, updated, unchanged}.",
		deps, toolContentIngest)
	mcpAdd(s, "content_list",
		"List content entries with optional collection/status/lang filters and pagination (admin projection, no body).",
		deps, toolContentList)
	mcpAdd(s, "content_preview",
		"Render Markdown or HTML with the same allowlist sanitizer used by the public pages; returns {html}.",
		deps, toolContentPreview)
	mcpAdd(s, "content_publish",
		"Publish one entry by id (or slug+lang). Triggers cache invalidation via the content hooks and returns the new status.",
		deps, toolContentPublish)
	mcpAdd(s, "content_unpublish",
		"Unpublish one entry (back to draft) by id (or slug+lang), removing active 301s pointing at it.",
		deps, toolContentUnpublish)
	mcpAdd(s, "content_delete",
		"Delete one entry by id (or slug+lang) and clean up the redirects pointing at it.",
		deps, toolContentDelete)
	mcpAdd(s, "site_indexnow_push",
		"Submit absolute URLs (or site-relative paths) to IndexNow for re-crawling.",
		deps, toolSiteIndexNowPush)
	mcpAdd(s, "site_doctor",
		"Return the site doctor report (the same checks as /dev/doctor).",
		deps, toolSiteDoctor)
}

func mcpAdd[In any](s *mcp.Server, name, description string, deps Deps, fn func(context.Context, Deps, *webx.Principal, In) (any, error)) {
	mcpx.AddTool(s, &mcp.Tool{Name: name, Description: description},
		func(ctx context.Context, _ *mcp.CallToolRequest, in In) (*mcp.CallToolResult, any, error) {
			out, err := fn(ctx, deps, webx.PrincipalFrom(ctx), in)
			if err != nil {
				return contentToolErrorResult(err), nil, nil
			}
			b, _ := json.Marshal(out)
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(b)}}}, nil, nil
		})
}

// contentToolErrorResult maps content domain errors to the structured MCP
// ToolError contract. Known input/conflict/not-found sentinels stay
// agent-actionable; unknown errors (DB/transport) are sanitized by mcpx to
// E_INTERNAL / "internal tool error" so raw SQL/paths never reach the caller.
func contentToolErrorResult(err error) *mcp.CallToolResult {
	if err == nil {
		return nil
	}
	if errors.Is(err, ErrScopeDenied) {
		return mcpx.ToolErrorResult(webx.NewForbidden(err.Error()))
	}
	var we *webx.Error
	if errors.As(err, &we) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return mcpx.ToolErrorResult(err)
	}
	var ce *content.ConflictError
	if errors.As(err, &ce) {
		return mcpx.ToolErrorResult(webx.NewError(409, webx.CodeConflict, ce.Message))
	}
	switch {
	case errors.Is(err, content.ErrNotFound):
		return mcpx.ToolErrorResult(webx.NewError(404, webx.CodeNotFound, err.Error()))
	case errors.Is(err, content.ErrAlreadyPublished), errors.Is(err, content.ErrRedirectConflict):
		return mcpx.ToolErrorResult(webx.NewError(409, webx.CodeConflict, err.Error()))
	case errors.Is(err, content.ErrRedirectLimit):
		return mcpx.ToolErrorResult(webx.NewError(400, "E_REDIRECT_LIMIT", err.Error()))
	case errors.Is(err, content.ErrInvalidRedirect):
		return mcpx.ToolErrorResult(webx.NewValidation(err.Error()))
	case errors.Is(err, content.ErrUnknownCollection), errors.Is(err, content.ErrInvalidCollection):
		return mcpx.ToolErrorResult(webx.NewValidation(err.Error()))
	case errors.Is(err, content.ErrContentTooLarge):
		return mcpx.ToolErrorResult(webx.NewError(413, "E_CONTENT_TOO_LARGE", err.Error()))
	case errors.Is(err, content.ErrInvalidContent):
		return mcpx.ToolErrorResult(webx.NewValidation(err.Error()))
	}
	return mcpx.ToolErrorResult(err)
}

// contentInputErr converts errors from pure input/parsing/validation helpers
// (ResolveCollection, ParseIngest, ValidateFront, ValidateContent,
// CheckRenderBudget, RenderHTML) into explicit E_VALIDATION errors so their
// human-actionable detail survives sanitization.
func contentInputErr(err error) error {
	if err == nil {
		return nil
	}
	var we *webx.Error
	if errors.As(err, &we) {
		return err
	}
	if errors.Is(err, content.ErrContentTooLarge) || errors.Is(err, content.ErrInvalidContent) ||
		errors.Is(err, content.ErrUnknownCollection) || errors.Is(err, content.ErrInvalidCollection) ||
		errors.Is(err, content.ErrRedirectLimit) || errors.Is(err, content.ErrInvalidRedirect) {
		return err
	}
	return webx.NewValidation(err.Error())
}

// authorizeTool enforces the PAT-only + scope + platform-admin gate.
func authorizeTool(p *webx.Principal, scope string, allowed map[string]bool) error {
	if p == nil {
		return fmt.Errorf("%w: no principal", ErrScopeDenied)
	}
	if p.Source != webx.SourcePAT {
		return fmt.Errorf("%w: content MCP tools require a PAT (session callers use the REST surface)", ErrScopeDenied)
	}
	if p.ImpersonatedBy != "" {
		return fmt.Errorf("%w: impersonated principal", ErrScopeDenied)
	}
	if p.Scope != nil && !p.Scope.Allows(scope) {
		return fmt.Errorf("%w: PAT scope does not include %s", ErrScopeDenied, scope)
	}
	if !p.IsPlatformAdmin && !allowed[p.UserID] {
		return fmt.Errorf("%w: content MCP tools require a platform-admin PAT (or an allowlisted user)", ErrScopeDenied)
	}
	return nil
}

func recordAudit(auditor content.AuditRecorder, ctx context.Context, p *webx.Principal, action string, e content.Entry, meta map[string]any) {
	if auditor == nil {
		return
	}
	if meta == nil {
		meta = map[string]any{"title": e.Title, "status": e.Status, "collection": e.Collection}
	}
	auditor.Record(ctx, nil, p, action, "content_entry", e.Collection+"/"+e.Lang+"/"+e.Slug, meta)
}

func toolContentIngest(ctx context.Context, deps Deps, p *webx.Principal, in IngestInput) (any, error) {
	if err := authorizeTool(p, ScopeWrite, deps.AllowedUsers); err != nil {
		return nil, err
	}
	col, err := content.ResolveCollection(deps.Collections, in.Collection)
	if err != nil {
		return nil, contentInputErr(err)
	}
	ct := strings.TrimSpace(in.ContentType)
	if ct == "" {
		ct = "text/markdown"
	}
	f, md, err := content.ParseIngest(ct, []byte(in.Body))
	if err != nil {
		return nil, contentInputErr(err)
	}
	if err := content.ValidateFront(&f, deps.DefaultLang); err != nil {
		return nil, contentInputErr(err)
	}
	if err := content.ValidateContent(md, f.BodyFormat); err != nil {
		return nil, contentInputErr(err)
	}
	if err := content.CheckRenderBudgetWithData(md, f.BodyFormat, f.Data); err != nil {
		return nil, contentInputErr(err)
	}
	svc, err := deps.svc()
	if err != nil {
		return nil, err
	}
	hash := content.CanonicalHash(f, md)
	res, err := svc.IngestUpsert(ctx, col.Key, f, md, content.SourceLabel(p), hash)
	if err != nil {
		return nil, err
	}
	if !res.Unchanged {
		action := "content.entry.mcp.ingest.create"
		if res.Updated {
			action = "content.entry.mcp.ingest.update"
		}
		recordAudit(deps.Auditor, ctx, p, action, res.Entry, nil)
	}
	return map[string]any{
		"id": res.Entry.ID, "collection": col.Key, "slug": res.Entry.Slug, "lang": res.Entry.Lang,
		"status": res.Entry.Status, "created": res.Created, "updated": res.Updated, "unchanged": res.Unchanged,
	}, nil
}

func toolContentList(ctx context.Context, deps Deps, p *webx.Principal, in ListInput) (any, error) {
	if err := authorizeTool(p, ScopeRead, deps.AllowedUsers); err != nil {
		return nil, err
	}
	status := strings.TrimSpace(in.Status)
	if status != "" && status != content.StatusDraft && status != content.StatusPublished {
		return nil, webx.NewValidation("status must be draft, published, or empty")
	}
	lang := content.NormalizeLang(in.Lang)
	if lang != "" && !content.ValidLang(lang) {
		return nil, webx.NewValidation("lang is invalid")
	}
	collection := strings.TrimSpace(in.Collection)
	if collection != "" {
		if _, err := content.ResolveCollection(deps.Collections, collection); err != nil {
			return nil, contentInputErr(err)
		}
	}
	page, size := in.Page, in.Size
	if page < 1 {
		page = 1
	}
	if page > content.MaxPage {
		return nil, webx.NewValidation("page is out of range")
	}
	if size < 1 {
		size = 20
	}
	if size > 100 {
		size = 100
	}
	svc, err := deps.svc()
	if err != nil {
		return nil, err
	}
	rows, totalPages, err := content.AdminList(ctx, svc.Pool, collection, status, lang, page, size)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"items": rows, "page": page, "totalPages": totalPages,
		"collection": collection, "defaultLang": deps.DefaultLang,
	}, nil
}

func toolContentPreview(_ context.Context, deps Deps, p *webx.Principal, in PreviewInput) (any, error) {
	if err := authorizeTool(p, ScopeRead, deps.AllowedUsers); err != nil {
		return nil, err
	}
	if len(in.Content) > content.MaxContentBytes {
		return nil, webx.NewValidation("content is too large")
	}
	html, err := content.RenderHTML(in.Content, in.BodyFormat)
	if err != nil {
		return nil, contentInputErr(err)
	}
	return map[string]any{"html": html}, nil
}

func resolveEntryID(ctx context.Context, svc *content.Service, col content.Collection, defaultLang string, in EntryRefInput) (uuid.UUID, error) {
	if id := strings.TrimSpace(in.ID); id != "" {
		u, err := uuid.Parse(id)
		if err != nil {
			return uuid.Nil, webx.NewValidation(fmt.Sprintf("invalid id %q", id))
		}
		return u, nil
	}
	slug := strings.TrimSpace(in.Slug)
	if slug == "" {
		return uuid.Nil, webx.NewValidation("either id or slug is required")
	}
	lang := content.NormalizeLang(in.Lang)
	if lang == "" {
		lang = defaultLang
	}
	if lang == "" {
		lang = content.DefaultLang
	}
	if !content.ValidLang(lang) {
		return uuid.Nil, webx.NewValidation("lang is invalid")
	}
	e, found, err := content.AdminGetBySlug(ctx, svc.Pool, col.Key, lang, slug)
	if err != nil {
		return uuid.Nil, err
	}
	if !found {
		return uuid.Nil, content.ErrNotFound
	}
	return e.ID, nil
}

func toolContentPublish(ctx context.Context, deps Deps, p *webx.Principal, in EntryRefInput) (any, error) {
	if err := authorizeTool(p, ScopeWrite, deps.AllowedUsers); err != nil {
		return nil, err
	}
	col, err := content.ResolveCollection(deps.Collections, in.Collection)
	if err != nil {
		return nil, contentInputErr(err)
	}
	svc, err := deps.svc()
	if err != nil {
		return nil, err
	}
	id, err := resolveEntryID(ctx, svc, col, deps.DefaultLang, in)
	if err != nil {
		return nil, err
	}
	e, err := svc.Publish(ctx, col.Key, id)
	if err != nil {
		return nil, err
	}
	recordAudit(deps.Auditor, ctx, p, "content.entry.mcp.publish", e, nil)
	return map[string]any{
		"id": e.ID, "collection": e.Collection, "slug": e.Slug, "lang": e.Lang,
		"status": e.Status, "published_at": e.PublishedAt,
	}, nil
}

func toolContentUnpublish(ctx context.Context, deps Deps, p *webx.Principal, in EntryRefInput) (any, error) {
	if err := authorizeTool(p, ScopeWrite, deps.AllowedUsers); err != nil {
		return nil, err
	}
	col, err := content.ResolveCollection(deps.Collections, in.Collection)
	if err != nil {
		return nil, contentInputErr(err)
	}
	svc, err := deps.svc()
	if err != nil {
		return nil, err
	}
	id, err := resolveEntryID(ctx, svc, col, deps.DefaultLang, in)
	if err != nil {
		return nil, err
	}
	e, err := svc.Unpublish(ctx, col.Key, id)
	if err != nil {
		return nil, err
	}
	recordAudit(deps.Auditor, ctx, p, "content.entry.mcp.unpublish", e, nil)
	return map[string]any{
		"id": e.ID, "collection": e.Collection, "slug": e.Slug, "lang": e.Lang, "status": e.Status,
	}, nil
}

func toolContentDelete(ctx context.Context, deps Deps, p *webx.Principal, in EntryRefInput) (any, error) {
	if err := authorizeTool(p, ScopeWrite, deps.AllowedUsers); err != nil {
		return nil, err
	}
	col, err := content.ResolveCollection(deps.Collections, in.Collection)
	if err != nil {
		return nil, contentInputErr(err)
	}
	svc, err := deps.svc()
	if err != nil {
		return nil, err
	}
	id, err := resolveEntryID(ctx, svc, col, deps.DefaultLang, in)
	if err != nil {
		return nil, err
	}
	old, found, err := content.AdminGet(ctx, svc.Pool, col.Key, id)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, content.ErrNotFound
	}
	if err := svc.Delete(ctx, col.Key, id); err != nil {
		return nil, err
	}
	recordAudit(deps.Auditor, ctx, p, "content.entry.mcp.delete", old, nil)
	return map[string]any{"deleted": true, "id": id, "collection": col.Key}, nil
}

func toolSiteIndexNowPush(ctx context.Context, deps Deps, p *webx.Principal, in IndexNowInput) (any, error) {
	if err := authorizeTool(p, ScopeWrite, deps.AllowedUsers); err != nil {
		return nil, err
	}
	siteBase := strings.TrimRight(strings.TrimSpace(deps.SiteURL), "/")
	idx := deps.IndexNow
	if idx.Host == "" && siteBase != "" {
		if u, err := url.Parse(siteBase); err == nil {
			idx.Host = u.Host
		}
	}
	if strings.TrimSpace(idx.Key) == "" || strings.TrimSpace(idx.Host) == "" {
		return nil, webx.NewError(503, "E_NOT_CONFIGURED", "site_indexnow_push: IndexNow key/host is not configured")
	}
	out := make([]string, 0, len(in.URLs))
	for _, raw := range in.URLs {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		if strings.HasPrefix(raw, "/") {
			if siteBase == "" {
				return nil, webx.NewValidation("site_indexnow_push: site URL is required for relative paths")
			}
			raw = siteBase + raw
		}
		u, err := url.Parse(raw)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return nil, webx.NewValidation(fmt.Sprintf("site_indexnow_push: invalid URL %q", raw))
		}
		out = append(out, raw)
	}
	if len(out) == 0 {
		return nil, webx.NewValidation("site_indexnow_push: at least one URL is required")
	}
	if err := renderx.IndexNow(ctx, idx, out); err != nil {
		return nil, err
	}
	return map[string]any{"pushed": out, "count": len(out)}, nil
}

func toolSiteDoctor(ctx context.Context, deps Deps, p *webx.Principal, _ struct{}) (any, error) {
	if err := authorizeTool(p, ScopeObserve, deps.AllowedUsers); err != nil {
		return nil, err
	}
	if deps.Doctor == nil {
		return nil, webx.NewError(503, "E_NOT_CONFIGURED", "site_doctor: doctor is not configured")
	}
	return deps.Doctor(ctx)
}
