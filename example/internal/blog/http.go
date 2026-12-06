package blog

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/haozing/ploykit/audit"
	"github.com/haozing/ploykit/platform/storagex"
	"github.com/haozing/ploykit/platform/webx"
)

// ChangeKind tells the product composition root what happened, so it can
// invalidate the right renderx patterns and (optionally) push IndexNow.
type ChangeKind string

const (
	ChangeCreated     ChangeKind = "created"
	ChangeUpdated     ChangeKind = "updated"
	ChangePublished   ChangeKind = "published"
	ChangeUnpublished ChangeKind = "unpublished"
	ChangeDeleted     ChangeKind = "deleted"
)

type Change struct {
	Kind           ChangeKind
	Lang           string
	Slug           string
	Status         string
	TranslationKey string
	// OldSlug / OldTranslationKey are set when an update moved the post: the
	// composition root must invalidate the abandoned URL and the abandoned
	// hreflang group too, or other instances keep serving the old links.
	OldSlug           string
	OldTranslationKey string
	Tags              []string
}

// IngestDeps is the AI-facing surface.
//
// Authorization is platform admin first, scope second: a PAT inherits its
// owner's admin bit, and a scoped PAT that does not declare blog:write is
// further narrowed. A non-admin PAT with blog:write must still be refused —
// scope is a restriction, never a grant. AllowedUsers is the optional
// BLOG_INGEST_USER_IDS allowlist for non-admin service accounts; nil means
// "platform admins only".
type IngestDeps struct {
	Pool         *pgxpool.Pool
	Uploads      *storagex.LocalBackend
	Auditor      *audit.Recorder
	DefaultLang  string
	AllowedUsers map[string]bool
}

func MountIngest(mux webx.Router, d IngestDeps) {
	if d.Pool == nil || d.Uploads == nil || d.Auditor == nil || d.DefaultLang == "" {
		panic("blog: MountIngest requires Pool, Uploads, Auditor and DefaultLang")
	}
	scope := webx.RequireScope("blog:write")
	mux.Handle("POST /api/blog/ingest", scope(webx.P(d.ingest)))
	mux.Handle("POST /api/blog/assets", scope(webx.P(d.asset)))
}

// AdminDeps is the human review surface. Every route requires a platform
// admin (browser session, no impersonation, no PAT).
type AdminDeps struct {
	Pool        *pgxpool.Pool
	Uploads     *storagex.LocalBackend
	Auditor     *audit.Recorder
	Guard       func(http.Handler) http.Handler
	DefaultLang string
	OnChanged   func(context.Context, Change)
}

func MountAdmin(mux webx.Router, d AdminDeps) {
	if d.Pool == nil || d.Uploads == nil || d.Auditor == nil || d.Guard == nil || d.DefaultLang == "" {
		panic("blog: MountAdmin requires Pool, Uploads, Auditor, Guard and DefaultLang")
	}
	w := func(fn func(http.ResponseWriter, *http.Request, *webx.Principal)) http.Handler {
		return d.Guard(webx.P(fn))
	}
	mux.Handle("GET /api/admin/blog/config", w(d.adminConfig))
	mux.Handle("GET /api/admin/blog/posts", w(d.adminList))
	mux.Handle("POST /api/admin/blog/posts", w(d.adminCreate))
	mux.Handle("GET /api/admin/blog/posts/{slug}", w(d.adminGet))
	mux.Handle("PUT /api/admin/blog/posts/{slug}", w(d.adminUpdate))
	mux.Handle("POST /api/admin/blog/posts/{slug}/publish", w(d.adminPublish))
	mux.Handle("POST /api/admin/blog/posts/{slug}/unpublish", w(d.adminUnpublish))
	mux.Handle("DELETE /api/admin/blog/posts/{slug}", w(d.adminDelete))
	mux.Handle("POST /api/admin/blog/preview", w(d.adminPreview))
	mux.Handle("POST /api/admin/blog/upload", w(d.adminUpload))
}

// --- AI ingest ------------------------------------------------------------

func (d IngestDeps) ingest(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	if !d.ingestAllowed(p) {
		webx.ErrForbidden(w, "blog ingest requires a platform-admin principal (or an allowlisted user) with blog:write")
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
	if err := checkRenderBudget(md, f.BodyFormat); err != nil {
		writeBlogErr(w, err)
		return
	}
	hash := CanonicalHash(f, md)
	res, err := IngestUpsert(r.Context(), d.Pool, f, md, sourceLabel(p), hash)
	if err != nil {
		writeBlogErr(w, err)
		return
	}
	if !res.Unchanged {
		action := "blog.post.ingest.create"
		if res.Updated {
			action = "blog.post.ingest.update"
		}
		d.Auditor.Record(r.Context(), nil, p, action, "blog_post",
			res.Post.Lang+"/"+res.Post.Slug, map[string]any{"title": res.Post.Title})
	}
	status := http.StatusOK
	if res.Created {
		status = http.StatusCreated
	}
	webx.WriteJSON(w, status, map[string]any{
		"post":      res.Post,
		"created":   res.Created,
		"updated":   res.Updated,
		"unchanged": res.Unchanged,
	})
}

func (d IngestDeps) asset(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	if !d.ingestAllowed(p) {
		webx.ErrForbidden(w, "blog asset upload requires a platform-admin principal (or an allowlisted user) with blog:write")
		return
	}
	uploadAsset(w, r, d.Uploads)
}

func (d IngestDeps) ingestAllowed(p *webx.Principal) bool {
	if p == nil || p.ImpersonatedBy != "" {
		return false
	}
	if !p.IsPlatformAdmin && !d.AllowedUsers[p.UserID] {
		return false
	}
	// Scope.Allows treats a nil scope as unrestricted; the admin check above
	// is the real boundary, this only narrows declared scopes.
	if p.Source == webx.SourcePAT && !p.Scope.Allows("blog:write") {
		return false
	}
	return true
}

func sourceLabel(p *webx.Principal) string {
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

func (d AdminDeps) adminConfig(w http.ResponseWriter, r *http.Request, _ *webx.Principal) {
	langs, err := Languages(r.Context(), d.Pool, d.DefaultLang)
	if err != nil {
		langs = []string{d.DefaultLang}
	}
	webx.WriteJSON(w, http.StatusOK, map[string]any{"defaultLang": d.DefaultLang, "languages": langs})
}

func (d AdminDeps) adminList(w http.ResponseWriter, r *http.Request, _ *webx.Principal) {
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
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			page = n
		}
	}
	if v := r.URL.Query().Get("size"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 100 {
			size = n
		}
	}
	rows, totalPages, err := AdminList(r.Context(), d.Pool, status, lang, page, size)
	if err != nil {
		webx.ErrInternal(w)
		return
	}
	webx.WriteJSON(w, http.StatusOK, map[string]any{
		"items": rows, "page": page, "totalPages": totalPages, "defaultLang": d.DefaultLang,
	})
}

func (d AdminDeps) adminCreate(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	var in PostInput
	if !webx.DecodeJSON(w, r, &in) {
		return
	}
	if err := ValidatePostInput(&in, d.DefaultLang); err != nil {
		webx.ErrValidation(w, err.Error())
		return
	}
	if err := checkRenderBudget(in.Content, in.BodyFormat); err != nil {
		writeBlogErr(w, err)
		return
	}
	post, err := Create(r.Context(), d.Pool, in, sourceLabel(p))
	if err != nil {
		writeBlogErr(w, err)
		return
	}
	d.audit(r.Context(), p, "blog.post.create", post, nil)
	d.notify(r.Context(), post, ChangeCreated, nil)
	webx.WriteJSON(w, http.StatusCreated, map[string]any{"post": post})
}

func (d AdminDeps) adminGet(w http.ResponseWriter, r *http.Request, _ *webx.Principal) {
	lang, ok := d.langParam(w, r)
	if !ok {
		return
	}
	slug := r.PathValue("slug")
	post, found, err := AdminGet(r.Context(), d.Pool, lang, slug)
	if err != nil {
		webx.ErrInternal(w)
		return
	}
	if !found {
		webx.ErrNotFound(w, "post not found")
		return
	}
	translations, err := Translations(r.Context(), d.Pool, post.TranslationKey, false)
	if err != nil {
		webx.ErrInternal(w)
		return
	}
	webx.WriteJSON(w, http.StatusOK, map[string]any{"post": post, "translations": translations})
}

func (d AdminDeps) adminUpdate(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	lang, ok := d.langParam(w, r)
	if !ok {
		return
	}
	var in PostInput
	if !webx.DecodeJSON(w, r, &in) {
		return
	}
	// lang is immutable after create; the query parameter is authoritative.
	in.Lang = lang
	if err := ValidatePostInput(&in, d.DefaultLang); err != nil {
		webx.ErrValidation(w, err.Error())
		return
	}
	if err := checkRenderBudget(in.Content, in.BodyFormat); err != nil {
		writeBlogErr(w, err)
		return
	}
	old, found, err := AdminGet(r.Context(), d.Pool, lang, r.PathValue("slug"))
	if err != nil {
		webx.ErrInternal(w)
		return
	}
	if !found {
		webx.ErrNotFound(w, "post not found")
		return
	}
	post, err := Update(r.Context(), d.Pool, lang, r.PathValue("slug"), in)
	if err != nil {
		writeBlogErr(w, err)
		return
	}
	d.audit(r.Context(), p, "blog.post.update", post, nil)
	d.notify(r.Context(), post, ChangeUpdated, &old)
	webx.WriteJSON(w, http.StatusOK, map[string]any{"post": post})
}

func (d AdminDeps) adminPublish(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	lang, ok := d.langParam(w, r)
	if !ok {
		return
	}
	post, err := Publish(r.Context(), d.Pool, lang, r.PathValue("slug"))
	if err != nil {
		writeBlogErr(w, err)
		return
	}
	d.audit(r.Context(), p, "blog.post.publish", post, nil)
	d.notify(r.Context(), post, ChangePublished, nil)
	webx.WriteJSON(w, http.StatusOK, map[string]any{"post": post})
}

func (d AdminDeps) adminUnpublish(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	lang, ok := d.langParam(w, r)
	if !ok {
		return
	}
	post, err := Unpublish(r.Context(), d.Pool, lang, r.PathValue("slug"))
	if err != nil {
		writeBlogErr(w, err)
		return
	}
	d.audit(r.Context(), p, "blog.post.unpublish", post, nil)
	d.notify(r.Context(), post, ChangeUnpublished, nil)
	webx.WriteJSON(w, http.StatusOK, map[string]any{"post": post})
}

func (d AdminDeps) adminDelete(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	lang, ok := d.langParam(w, r)
	if !ok {
		return
	}
	slug := r.PathValue("slug")
	post, found, err := AdminGet(r.Context(), d.Pool, lang, slug)
	if err != nil {
		webx.ErrInternal(w)
		return
	}
	if !found {
		webx.ErrNotFound(w, "post not found")
		return
	}
	if err := Delete(r.Context(), d.Pool, lang, slug); err != nil {
		writeBlogErr(w, err)
		return
	}
	d.audit(r.Context(), p, "blog.post.delete", post, nil)
	d.notify(r.Context(), post, ChangeDeleted, nil)
	w.WriteHeader(http.StatusNoContent)
}

func (d AdminDeps) adminPreview(w http.ResponseWriter, r *http.Request, _ *webx.Principal) {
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
	uploadAsset(w, r, d.Uploads)
}

// langParam resolves the ?lang= of a write. An omitted lang is only accepted
// when the slug exists in exactly one language; several rows are ambiguous and
// must be disambiguated by the caller (E_LANG_REQUIRED), never guessed.
func (d AdminDeps) langParam(w http.ResponseWriter, r *http.Request) (string, bool) {
	if raw := strings.TrimSpace(r.URL.Query().Get("lang")); raw != "" {
		lang := NormalizeLang(raw)
		if !validLang(lang) {
			webx.ErrValidation(w, "lang is invalid")
			return "", false
		}
		return lang, true
	}
	langs, err := LanguagesForSlug(r.Context(), d.Pool, r.PathValue("slug"))
	if err != nil {
		webx.ErrInternal(w)
		return "", false
	}
	switch len(langs) {
	case 0:
		return d.DefaultLang, true // the write below reports 404
	case 1:
		return langs[0], true
	default:
		webx.WriteError(w, http.StatusBadRequest, "E_LANG_REQUIRED",
			"this slug exists in several languages; pass ?lang=", map[string]any{"languages": langs})
		return "", false
	}
}

func (d AdminDeps) audit(ctx context.Context, p *webx.Principal, action string, post Post, meta map[string]any) {
	if meta == nil {
		meta = map[string]any{"title": post.Title, "status": post.Status}
	}
	d.Auditor.Record(ctx, nil, p, action, "blog_post", post.Lang+"/"+post.Slug, meta)
}

func (d AdminDeps) notify(ctx context.Context, post Post, kind ChangeKind, old *Post) {
	if d.OnChanged == nil {
		return
	}
	c := Change{
		Kind: kind, Lang: post.Lang, Slug: post.Slug,
		Status: post.Status, TranslationKey: post.TranslationKey,
		Tags: post.Tags,
	}
	if old != nil {
		c.OldSlug = old.Slug
		c.OldTranslationKey = old.TranslationKey
	}
	d.OnChanged(ctx, c)
}

// --- Shared helpers -------------------------------------------------------

// MaxRenderedHTMLBytes reserves room for JSON escaping and metadata inside
// renderx's 512KB props budget.
const MaxRenderedHTMLBytes = 448 << 10

var (
	ErrContentTooLarge = errors.New("blog: rendered HTML exceeds the props budget")
	ErrInvalidContent  = errors.New("blog: content cannot be rendered")
)

func checkRenderBudget(content, bodyFormat string) error {
	html, err := RenderHTML(content, bodyFormat)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidContent, err)
	}
	if len(html) > MaxRenderedHTMLBytes {
		return ErrContentTooLarge
	}
	return nil
}

func uploadAsset(w http.ResponseWriter, r *http.Request, uploads *storagex.LocalBackend) {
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
	key := "blog/assets/" + uuid.NewString() + ext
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

func writeBlogErr(w http.ResponseWriter, err error) {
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
	case errors.Is(err, ErrContentTooLarge):
		webx.WriteError(w, http.StatusRequestEntityTooLarge, "E_CONTENT_TOO_LARGE",
			"rendered HTML exceeds the 448KB props budget; shorten the post or split it", nil)
	case errors.Is(err, ErrInvalidContent):
		webx.ErrValidation(w, err.Error())
	case errors.Is(err, ErrNotFound):
		webx.ErrNotFound(w, "post not found")
	default:
		webx.ErrInternal(w)
	}
}
