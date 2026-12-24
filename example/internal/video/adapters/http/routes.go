// Package videohttp mounts the video studio's REST surface (§4.7):
// project CRUD, IR replacement, preview projection, render submission and
// status, multipart asset upload, and the Range-capable file handler.
// Authorization model: the global Authenticate middleware has run (principal
// present — webx.P asserts); every handler re-checks workspace membership
// through the service (platform-admin exemption lives in the service).
package videohttp

import (
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/haozing/ploykit/authz"
	"github.com/haozing/ploykit/platform/storagex"
	"github.com/haozing/ploykit/platform/webx"

	videoapp "myproduct/internal/video/app"
)

// dispositionFor mirrors storagex's safety default: scriptable types
// (svg/html) download as attachments, everything else inlines.
func dispositionFor(contentType string) string {
	ct := strings.ToLower(contentType)
	if strings.Contains(ct, "svg") || strings.Contains(ct, "html") {
		return "attachment"
	}
	return "inline"
}

// Deps wires the HTTP surface. Files are served from Deps.Store: Local
// streams bytes with http.ServeContent (Range/If-Range/HEAD — mp4 scrubbing
// needs it).
type Deps struct {
	Svc *videoapp.ProjectService

	// Components is the component-authoring service (remediation Task 6):
	// the PUT .../components/{elementID}/variant route drives its
	// Replace/RestoreVariant through the same Mutate transaction the project
	// routes use. Nil = the route degrades to 503 E_NOT_CONFIGURED.
	Components *videoapp.ComponentService

	// Component catalog / bundle surfaces (remediation Task 12). Nil routes
	// degrade to 503 E_NOT_CONFIGURED the same way.
	ComponentCatalog *videoapp.ComponentCataloger
	ComponentExport  *videoapp.ComponentExporter
	ComponentImport  *videoapp.ComponentImporter

	// Authz is the workspace authorizer (authz.New product wiring). Mount
	// panics without it — running the video surface without role checks is a
	// wiring bug (delivery-audit-video-studio §3 N2: the registered
	// video:read/write/render keys must gate the routes, not decorate them).
	Authz *authz.Authorizer

	Store storagex.Store
}

// Mount registers the video REST routes (count the mux.Handle calls below
// rather than trusting this comment) behind the full authorization chain:
// wsMW (fills principal.WorkspaceID from the X-Workspace-Id header — without
// it every non-admin request is a 403 because the session principal carries
// no workspace) → authz.Require (role gate on the video:* keys the product
// registered) → webx.P (principal assertion). Service-level membership remains
// as defense in depth. CSRF for the write methods is enforced by the product's
// global csrf middleware covering /api/ (main.go wiring; nothing to do here).
func Mount(mux webx.Router, d Deps, wsMW func(http.Handler) http.Handler) {
	if d.Authz == nil {
		panic("videohttp.Mount: Deps.Authz is required (role checks are not optional)")
	}
	if wsMW == nil {
		wsMW = func(next http.Handler) http.Handler { return next }
	}
	read := authz.Require(d.Authz, "video:read")
	write := authz.Require(d.Authz, "video:write")
	renderPerm := authz.Require(d.Authz, "video:render")
	mux.Handle("GET /api/video/projects", wsMW(read(webx.P(d.handleList))))
	mux.Handle("POST /api/video/projects", wsMW(write(webx.P(d.handleCreate))))
	mux.Handle("GET /api/video/projects/{id}", wsMW(read(webx.P(d.handleGet))))
	mux.Handle("PUT /api/video/projects/{id}/ir", wsMW(write(webx.P(d.handlePutIR))))
	mux.Handle("DELETE /api/video/projects/{id}", wsMW(write(webx.P(d.handleDelete))))
	mux.Handle("GET /api/video/projects/{id}/preview.html", wsMW(read(webx.P(d.handlePreview))))
	mux.Handle("POST /api/video/projects/{id}/renders", wsMW(renderPerm(webx.P(d.handleCreateRender))))
	mux.Handle("POST /api/video/renders/{id}/cancel", wsMW(renderPerm(webx.P(d.handleCancelRender))))
	mux.Handle("GET /api/video/projects/{id}/renders", wsMW(read(webx.P(d.handleListRenders))))
	mux.Handle("GET /api/video/renders/{id}", wsMW(read(webx.P(d.handleGetRender))))
	// Advisory render review (delivery audit r3, T3-13): generation photographs
	// the encoded MP4 (a write: it runs the extractor and stores evidence);
	// the read returns the newest persisted report. Never a publish gate.
	mux.Handle("POST /api/video/renders/{id}/review", wsMW(write(webx.P(d.handleReviewRender))))
	mux.Handle("GET /api/video/renders/{id}/review", wsMW(read(webx.P(d.handleGetRenderReview))))
	mux.Handle("POST /api/video/assets", wsMW(write(webx.P(d.handleUploadAsset))))
	// Stage 3.7: the controlled HTTP entry for node packages. Same
	// write-permission gate as asset upload; the handler owns multipart
	// parsing only — every verification lives in Svc.IngestNodePackage,
	// which the MCP path shares.
	mux.Handle("POST /api/video/nodes", wsMW(write(webx.P(d.handleUploadNode))))
	// Remediation Task 6: swap the compiled variant behind one embedded node
	// element (restore=true rolls back to a previously replaced variant).
	// Same video:write gate as the other IR mutations; the service method is
	// shared with the MCP tool video_replace_component.
	mux.Handle("PUT /api/video/projects/{id}/components/{elementID}/variant", wsMW(write(webx.P(d.handleReplaceComponentVariant))))
	// Remediation Task 12: unified catalog + single-package distribution.
	// Same video:write chain; catalog is read-only.
	mux.Handle("GET /api/video/components", wsMW(read(webx.P(d.handleListComponents))))
	mux.Handle("POST /api/video/components/compile", wsMW(write(webx.P(d.handleCompileComponent))))
	mux.Handle("GET /api/video/components/{variantID}/export", wsMW(read(webx.P(d.handleExportComponent))))
	mux.Handle("POST /api/video/components/import", wsMW(write(webx.P(d.handleImportComponent))))
	// Visual review surface (delivery audit R-02): the only publish lane.
	// Reading a variant and its evidence needs video:read (it is the input
	// of a review anyone in the workspace may submit); collecting evidence
	// runs the capture bridge and concluding changes the row — video:write.
	// (The variant resource lives under its own segment: a nested
	// /components/variants/{id} would be ambiguous with
	// /components/{variantID}/export in the mux.)
	mux.Handle("GET /api/video/component-variants/{variantID}", wsMW(read(webx.P(d.handleGetComponentVariant))))
	mux.Handle("GET /api/video/component-variants/{variantID}/review/evidence", wsMW(read(webx.P(d.handleGetVariantEvidence))))
	mux.Handle("POST /api/video/component-variants/{variantID}/review/evidence", wsMW(write(webx.P(d.handleRefreshVariantEvidence))))
	mux.Handle("POST /api/video/component-variants/{variantID}/review", wsMW(write(webx.P(d.handleReviewComponentVariant))))
	// Remediation Task 10: the SceneSpec authoring surface. Both routes ride
	// the VIDEO_COMPONENTS_V2 gate (plan §23.1: default off until the
	// acceptance run flips it — the handlers answer 503 E_FEATURE_DISABLED)
	// and the same video:write chain as the other IR mutations.
	mux.Handle("POST /api/video/projects/{id}/scene", wsMW(write(webx.P(d.handleRecomposeScene))))
	mux.Handle("POST /api/video/projects/{id}/scene/adopt", wsMW(write(webx.P(d.handleAdoptScene))))
	// Advisory scene review (delivery audit r3, T3-13): generation photographs
	// the project's CURRENT lowered IR through the capture bridge and persists
	// the report; the read returns the newest one. Advisory by design — a FAIL
	// never blocks recompose or render.
	mux.Handle("POST /api/video/projects/{id}/scene/review", wsMW(write(webx.P(d.handleReviewScene))))
	mux.Handle("GET /api/video/projects/{id}/scene/review", wsMW(read(webx.P(d.handleGetSceneReview))))
	// Tempo analysis (delivery audit R-11): the optional beat-analysis lane
	// (energy-v1 / remote). Same video:write chain — it runs an analyzer and
	// may write the estimate into the project's IR. Own prefix so the
	// composition root can give it a request-timeout tier of its own.
	mux.Handle("POST /api/video/tempo/analyze", wsMW(write(webx.P(d.handleAnalyzeTempo))))
	mux.Handle("GET /api/video/files/{key...}", wsMW(read(webx.P(d.handleFile))))
	// 剧本→视频生成器（2026-11 批次）：模板/主题目录 + 一键合成 IR。
	mux.Handle("GET /api/video/templates", wsMW(read(webx.P(d.handleVideoTemplates))))
	mux.Handle("POST /api/video/projects/{id}/compose", wsMW(write(webx.P(d.handleComposeProject))))
	mux.Handle("GET /api/video/effects", wsMW(read(webx.P(d.handleVideoEffects))))
}

func (d Deps) handleList(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	items, err := d.Svc.List(r.Context(), p)
	if err != nil {
		webx.WriteErr(w, err)
		return
	}
	// Contract shape {items:[...]} (openapi listVideoProjects required:[items],
	// matching listVideoRenders) — the old bare array broke generated clients.
	webx.WriteJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (d Deps) handleCreate(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	var req struct {
		Title string `json:"title"`
	}
	if !webx.DecodeJSON(w, r, &req) {
		return
	}
	title := strings.TrimSpace(req.Title)
	if title == "" || len([]rune(title)) > 200 {
		webx.ErrValidation(w, "title must be 1-200 characters after trim")
		return
	}
	pr, err := d.Svc.Create(r.Context(), p, title)
	if err != nil {
		webx.WriteErr(w, err)
		return
	}
	webx.WriteJSON(w, http.StatusCreated, pr)
}

func (d Deps) handleGet(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	pr, err := d.Svc.Get(r.Context(), p, r.PathValue("id"))
	if err != nil {
		writeSvcErr(w, err)
		return
	}
	// Author-truth state (delivery audit P1-10): the detail response carries
	// the three-state machine value + spec lineage so the UI can initialize
	// its legacy/synced/custom hint on load instead of guessing. Fail-closed:
	// a read error here is surfaced (same writeSvcErr shape), never swallowed
	// into a silently-missing panel.
	st, err := d.Svc.GetSourceState(r.Context(), p, r.PathValue("id"))
	if err != nil {
		writeSvcErr(w, err)
		return
	}
	webx.WriteJSON(w, http.StatusOK, map[string]any{
		"project": pr, "ir": pr.IR, "version": pr.Version,
		"source_status": st.Status, "source_hash": st.SourceHash, "has_spec": st.HasSpec,
	})
}

// handlePutIR replaces the whole IR; expected_version is mandatory (optimistic
// lock — a blind overwrite would clobber concurrent agent edits).
func (d Deps) handlePutIR(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	var req struct {
		IR              videoapp.IR `json:"ir"`
		ExpectedVersion *int        `json:"expected_version"`
	}
	if !webx.DecodeJSON(w, r, &req) {
		return
	}
	if req.ExpectedVersion == nil {
		webx.ErrValidation(w, "expected_version is required for IR replacement")
		return
	}
	// Mutate runs Validate + anchor re-resolution on top; run fn = wholesale
	// replacement after Meta normalization defaults (fps 0 → 30).
	newVersion, resolutions, err := d.Svc.Mutate(r.Context(), p, r.PathValue("id"), req.ExpectedVersion, func(cur *videoapp.IR) error {
		next := req.IR
		*cur = next
		return nil
	})
	if err != nil {
		writeSvcErr(w, err)
		return
	}
	webx.WriteJSON(w, http.StatusOK, map[string]any{"version": newVersion, "resolutions": resolutions})
}

func (d Deps) handleDelete(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	if err := d.Svc.Delete(r.Context(), p, r.PathValue("id")); err != nil {
		writeSvcErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handlePreview projects the self-contained player document (§4.4.4):
// text/html; no-store; hash-based CSP; frame-ancestors 'self'.
func (d Deps) handlePreview(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	pr, err := d.Svc.Get(r.Context(), p, r.PathValue("id"))
	if err != nil {
		writeSvcErr(w, err)
		return
	}
	html, err := d.Svc.ProjectHTML(r.Context(), p.WorkspaceID, pr.IR)
	if err != nil {
		webx.ErrInternal(w)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	hash, herr := videoapp.InlineScriptHash()
	if herr != nil {
		// A preview without the CSP is not servable: the whole document is
		// inline scripts, so serving it hash-less would be a policy failure,
		// not a degradation (audit P10: silent skip -> explicit error).
		webx.WriteErr(w, videoapp.ErrInternalPreview)
		return
	}
	for k, vs := range previewHeaders(hash) {
		for _, v := range vs {
			h.Set(k, v)
		}
	}
	_, _ = w.Write(html)
}

// previewHeaders is the preview document's security header contract
// (extracted so the handler path and its unit test share one source).
func previewHeaders(scriptHash string) http.Header {
	h := http.Header{}
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	// font-src data: — the projector inlines the Noto Sans SC subset as a
	// data URI @font-face (F-FNT-01); default-src 'none' would block it.
	// 'self' — brand fonts (ir.fontAssets) resolve to the authorized
	// same-origin /api/video/files URL on the preview path (render inlines
	// them as data: URIs); without 'self' the preview CSP would block them.
	h.Set("Content-Security-Policy", "default-src 'none'; script-src "+scriptHash+
		"; style-src 'unsafe-inline'; img-src 'self' data:; font-src 'self' data:; media-src 'self';"+
		" frame-ancestors 'self'; base-uri 'none'; form-action 'none'")
	h.Set("X-Content-Type-Options", "nosniff")
	return h
}

func (d Deps) handleCreateRender(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	var req struct {
		Params          videoapp.RenderParams `json:"params"`
		ExpectedVersion *int                  `json:"expected_version"`
	}
	if !webx.DecodeJSON(w, r, &req) {
		return
	}
	// Idempotency-Key (audit §4 P7): a network retry with the same key
	// returns the first submission's render instead of charging twice. The
	// service trims/validates the key (UTF-8 + 128-byte ceiling); an empty
	// header stays the legacy fire-and-forget submission.
	key := r.Header.Get("Idempotency-Key")
	render, err := d.Svc.SubmitRender(r.Context(), p, r.PathValue("id"), req.Params, req.ExpectedVersion, key)
	if err != nil {
		writeSvcErr(w, err)
		return
	}
	webx.WriteJSON(w, http.StatusCreated, render)
}

func (d Deps) handleListRenders(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	items, err := d.Svc.ListRenders(r.Context(), p, r.PathValue("id"))
	if err != nil {
		writeSvcErr(w, err)
		return
	}
	// 契约形状 {items:[...]}（openapi listVideoRenders required:[items]）——
	// 曾直接 WriteJSON(items) 返回裸数组，与契约和前端双双漂移（界面走查抓出）。
	for i := range items {
		items[i].Error = videoapp.PublicRenderError(items[i].Status, items[i].Error)
	}
	webx.WriteJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (d Deps) handleGetRender(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	render, err := d.Svc.GetRender(r.Context(), p, r.PathValue("id"))
	if err != nil {
		writeSvcErr(w, err)
		return
	}
	render.Error = videoapp.PublicRenderError(render.Status, render.Error)
	webx.WriteJSON(w, http.StatusOK, render)
}

// handleCancelRender stops a queued/running render on behalf of a workspace
// member (freefilm P1-12): the row CASes to interrupted (quota released),
// and a registered in-flight context is canceled so the capture/encode
// pipeline aborts instead of finishing into a discarded render. Requires the
// same video:render scope as submission. A render that is already terminal
// answers 409 E_VIDEO_RENDER_NOT_CANCELLABLE.
func (d Deps) handleCancelRender(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	// Task 17: the cancel surface lives on RenderService (videoapp.Cancel —
	// the composition root wired render.NewCanceler behind the RenderCanceler
	// port); this handler no longer imports videorender. The contract is
	// byte-identical: 409 E_VIDEO_RENDER_NOT_CANCELLABLE for already-terminal
	// / missing / cross-workspace renders, 200 {id, status:interrupted} on a
	// stop.
	render, err := d.Svc.Cancel(r.Context(), p, r.PathValue("id"))
	if err != nil {
		writeSvcErr(w, err)
		return
	}
	webx.WriteJSON(w, http.StatusOK, map[string]any{"id": render.ID, "status": render.Status})
}

// handleUploadAsset parses one multipart part (storagex.ParseUpload; the
// route's 50MiB body-limit exemption in main.go is matched by
// UploadLimitLarge here — the single-layer BodyLimitExcept pairs with the
// 120s timeout tier; five-pitfalls #2) and persists content-addressed.
func (d Deps) handleUploadAsset(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	up, err := storagex.ParseUpload(r, videoapp.UploadLimitLarge)
	if err != nil {
		if errors.Is(err, storagex.ErrUploadTooLarge) {
			webx.WriteErr(w, videoapp.ErrAssetTooLarge)
			return
		}
		webx.ErrValidation(w, "multipart file field required")
		return
	}
	projectID := r.FormValue("project_id")
	if projectID == "" {
		webx.ErrValidation(w, "project_id form field required")
		return
	}
	key, err := d.Svc.UploadAsset(r.Context(), p, projectID, up.Filename, up.ContentType, up.Data, videoapp.UploadLimitLarge)
	if err != nil {
		writeSvcErr(w, err)
		return
	}
	webx.WriteJSON(w, http.StatusCreated, map[string]any{
		"key": key, "url": "/api/video/files/" + key, "size": len(up.Data),
	})
}

// handleFile serves one storage object with THREE-layer authorization
// (§D8 + F-AUTH-01/F-TRA-01): (1) the key must carry the video/<wsID>/
// prefix (fail-fast — a foreign key is a 404 before any DB work); (2)
// workspace membership on the prefix-derived wsID, checked BEFORE any byte
// is served — a membership failure reads as the SAME 404 as a missing key
// (existence erasure, e2e agent2 isolation matrix: the old 403 confirmed
// the key exists in another tenant's workspace, leaking against the
// project/render routes' all-404 posture); (3) the key must trace to a
// registered ownership credential (video_asset row / video_render row) via
// Svc.CanAccessKey — workspace membership alone no longer grants read on
// every object under the prefix ("member ≠ all-readable"), and project
// deletion revokes access with the CASCADEd rows. The store is streamed via
// http.ServeContent (Range/HEAD/If-Range — mp4 scrubbing).
func (d Deps) handleFile(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	key := r.PathValue("key")
	wsID, ok := workspaceFromKey(key)
	if !ok {
		webx.ErrNotFound(w, "object not found")
		return
	}
	ok, err := d.Svc.CanAccess(r.Context(), p, wsID)
	if err != nil {
		webx.ErrInternal(w)
		return
	}
	if !ok {
		// Existence erasure: a key under a foreign workspace prefix is the
		// same 404 a nonexistent key is (agent2 P2-1).
		webx.ErrNotFound(w, "object not found")
		return
	}
	// Registry gate (F-AUTH-01): membership is necessary but not sufficient.
	// An unregistered (or CASCADE-deleted) key is indistinguishable from a
	// nonexistent one: generic 404, no existence leak.
	ok, aerr := d.Svc.CanAccessKey(r.Context(), p, key)
	if aerr != nil {
		webx.ErrInternal(w)
		return
	}
	if !ok {
		webx.ErrNotFound(w, "object not found")
		return
	}
	// Open + ServeContent (Range etc.). Content is PRIVATE and
	// revocable (project delete CASCADEs the registry row that authorizes
	// it), so the cache window is short (round4 Q1: the year-long immutable
	// window outlived the revocation — max-age=300 keeps mp4 scrubbing snappy
	// while letting an authorization change stick within minutes).
	body, obj, err := d.Store.Open(r.Context(), key)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			webx.ErrNotFound(w, "object not found")
			return
		}
		webx.ErrInternal(w)
		return
	}
	defer body.Close()
	ct := obj.ContentType
	if ct == "" {
		ct = contentTypeFor(key)
	}
	if ct == "" {
		ct = "application/octet-stream"
	}
	h := w.Header()
	h.Set("Content-Type", ct)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "private, max-age=300")
	// Last-Modified must be a real wall-clock time, never a byte size masquerading
	// as Unix seconds (50MB rendered as 1971). Prefer the backend file's mtime
	// when the reader exposes Stat (Local *os.File); otherwise fall back to
	// now. ServeContent gets the same modtime so If-Modified-Since / Range and
	// the header stay consistent.
	modTime := objectModTime(body)
	h.Set("Last-Modified", modTime.Format(http.TimeFormat))
	if dispositionFor(ct) == "attachment" {
		h.Set("Content-Disposition", "attachment")
	}
	if rs, ok := body.(io.ReadSeeker); ok {
		http.ServeContent(w, r, "", modTime, rs)
		return
	}
	// non-seekable store: no Range, plain stream
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, body)
}

// objectModTime returns the object's real modification time when the reader
// exposes Stat (Local backend *os.File), falling back to "now" — never a
// size-derived timestamp.
func objectModTime(body any) time.Time {
	now := time.Now().UTC().Truncate(time.Second)
	if st, ok := body.(interface{ Stat() (os.FileInfo, error) }); ok {
		if fi, err := st.Stat(); err == nil && !fi.ModTime().IsZero() {
			return fi.ModTime().UTC().Truncate(time.Second)
		}
	}
	return now
}

// workspaceFromKey extracts the workspace segment from video/<wsID>/...
func workspaceFromKey(key string) (string, bool) {
	parts := strings.SplitN(key, "/", 3)
	if len(parts) < 3 || parts[0] != "video" || parts[1] == "" {
		return "", false
	}
	return parts[1], true
}

func contentTypeFor(key string) string {
	if i := strings.LastIndexByte(key, '.'); i >= 0 {
		ext := key[i:]
		if ext == ".woff2" {
			// mime.TypeByExtension misses .woff2 on Windows (it consults the
			// OS registry); brand fonts must serve as font/woff2 or the
			// preview @font-face refuses to parse them.
			return "font/woff2"
		}
		return mime.TypeByExtension(ext)
	}
	return ""
}

// handleVideoTemplates 返回模板 + 主题目录（一次返回两目录，前端画模板
// 选择卡片用）。目录数据由 scriptgen/template 侧注入（app.TemplateCatalog
// 透传）；composer 未接线时目录仍可读（空目录响应）。
func (d Deps) handleVideoTemplates(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	cat := d.Svc.TemplateCatalog(r.Context())
	webx.WriteJSON(w, http.StatusOK, cat)
}

// handleVideoEffects 返回动效选单（效果注册表的投影；前端画入场/出场
// 两列单选用）。与 templates 同为静态目录：composer 未接线时仍可读。
func (d Deps) handleVideoEffects(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	webx.WriteJSON(w, http.StatusOK, map[string]any{"effects": d.Svc.EffectsCatalog()})
}

// motionOf maps an absent motion to the zero value (the composer's default).
func motionOf(m *videoapp.Motion) videoapp.Motion {
	if m == nil {
		return videoapp.Motion{}
	}
	return *m
}

// handleComposeProject 一键合成：剧本文案 + 模板 + 主题 → 完整可渲染 IR
// （服务端管线，词表沿 SetScript 降级链派生，永不因 TTS 缺失失败）。
// script 非空校验在 handler；模板/主题 key 校验与分卡边界在 scriptgen
// （映射为 400 E_VIDEO_IR_INVALID 可读文案）。
func (d Deps) handleComposeProject(w http.ResponseWriter, r *http.Request, p *webx.Principal) {
	var req struct {
		Script          string           `json:"script"`
		Template        string           `json:"template"`
		Theme           string           `json:"theme"`
		ExpectedVersion *int             `json:"expected_version"`
		Motion          *videoapp.Motion `json:"motion"`
	}
	if !webx.DecodeJSON(w, r, &req) {
		return
	}
	script := strings.TrimSpace(req.Script)
	if script == "" {
		webx.ErrValidation(w, "script is required")
		return
	}
	if len([]rune(script)) > videoapp.MaxScriptChars {
		webx.ErrValidation(w, "script exceeds "+strconv.Itoa(videoapp.MaxScriptChars)+" characters")
		return
	}
	if strings.TrimSpace(req.Template) == "" || strings.TrimSpace(req.Theme) == "" {
		webx.ErrValidation(w, "template and theme are required (see GET /api/video/templates)")
		return
	}
	res, err := d.Svc.ComposeProject(r.Context(), p, r.PathValue("id"), videoapp.ComposeInput{
		Script:          script,
		TemplateKey:     strings.TrimSpace(req.Template),
		ThemeKey:        strings.TrimSpace(req.Theme),
		ExpectedVersion: req.ExpectedVersion,
		Motion:          motionOf(req.Motion),
	})
	if err != nil {
		writeSvcErr(w, err)
		return
	}
	webx.WriteJSON(w, http.StatusOK, res)
}

// writeSvcErr maps domain errors to HTTP responses (WriteErr handles
// *webx.Error; anything else is a 500).
func writeSvcErr(w http.ResponseWriter, err error) {
	webx.WriteErr(w, err)
}
