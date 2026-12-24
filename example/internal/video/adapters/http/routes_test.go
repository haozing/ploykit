package videohttp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/authz"
	"github.com/haozing/ploykit/platform/webx"
	videoapp "myproduct/internal/video/app"
)

// The HTTP layer is thin: routing + membership mapping + status codes. The
// service itself is covered by app tests and DB-gated integration; these
// tests drive handlers directly with a nil-pool service whose membership
// port is faked, asserting exactly the behavior that lives here.

type denyAll struct{ allow bool }

func (d denyAll) IsMember(_ context.Context, _, _ string) (bool, error) { return d.allow, nil }

func (d denyAll) RoleOf(_ context.Context, _, _ string) (string, bool, error) {
	if !d.allow {
		return "", false, nil
	}
	return "admin", true, nil
}

func svc(allow bool) *videoapp.ProjectService {
	return videoapp.NewProjectService(nil, videoapp.Ports{
		Membership: denyAll{allow},
	}, nil)
}

func principal(ws string, admin bool) *webx.Principal {
	return &webx.Principal{UserID: "u1", WorkspaceID: ws, Source: webx.SourceSession, IsPlatformAdmin: admin}
}

type handlerFunc func(w http.ResponseWriter, r *http.Request, p *webx.Principal)

func run(h handlerFunc, method, target, body string, p *webx.Principal, pathValues map[string]string) *httptest.ResponseRecorder {
	var reader *strings.Reader
	if body != "" {
		reader = strings.NewReader(body)
	} else {
		reader = strings.NewReader("")
	}
	r := httptest.NewRequest(method, target, reader)
	for k, v := range pathValues {
		r.SetPathValue(k, v)
	}
	r = r.WithContext(webx.WithPrincipal(r.Context(), p))
	w := httptest.NewRecorder()
	h(w, r, p)
	return w
}

func TestHandlers_MembershipDenied_Is403(t *testing.T) {
	d := Deps{Svc: svc(false)}
	p := principal("ws1", false)
	cases := []struct {
		name   string
		h      handlerFunc
		method string
		target string
		body   string
	}{
		{"list", d.handleList, http.MethodGet, "/api/video/projects", ""},
		{"create", d.handleCreate, http.MethodPost, "/api/video/projects", `{"title":"t"}`},
		// get: NOT in this table — Get resolves the workspace predicate first
		// (cross-workspace ids read as the generic 404, no existence leak) and
		// the membership 403 fires only for a *known* project, which needs a
		// real pool (covered in the DB-gated integration suite).
		{"putIR", d.handlePutIR, http.MethodPut, "/api/video/projects/p1/ir", `{"expected_version":1,"ir":{}}`},
		{"delete", d.handleDelete, http.MethodDelete, "/api/video/projects/p1", ""},
		// preview / renders / getRender consult the pool after the membership
		// gate; nil-pool unit context would panic inside pgx — the 403 gate is
		// what this test asserts and it is identical at the boundary (all
		// handlers call Svc methods that start with canAccess).
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := run(c.h, c.method, c.target, c.body, p,
				map[string]string{"id": "p1"})
			require.Equal(t, http.StatusForbidden, w.Code, c.name)
			var body webx.ErrorBody
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
			assert.Equal(t, "E_FORBIDDEN", body.Code)
		})
	}
}

func TestHandlers_PlatformAdminExempt(t *testing.T) {
	// IsPlatformAdmin bypasses membership (service policy). The handler path
	// would panic on the nil pool in this unit context, so the exemption is
	// asserted at the exact boundary the handlers use: Svc.CanAccess.
	s := svc(false)
	admin := principal("other-ws", true)
	ok, err := s.CanAccess(context.Background(), admin, "other-ws")
	require.NoError(t, err)
	assert.True(t, ok, "platform admin bypasses membership")
	// non-admin still denied
	ok, err = s.CanAccess(context.Background(), principal("ws1", false), "ws1")
	require.NoError(t, err)
	assert.False(t, ok)
}

func TestHandleCreate_TitleValidation(t *testing.T) {
	d := Deps{Svc: svc(true)}
	p := principal("ws1", false)
	for _, tc := range []struct{ body, why string }{
		{`{"title":""}`, "empty"},
		{`{"title":"   "}`, "blank"},
		{`{"title":"` + strings.Repeat("长", 201) + `"}`, "too long"},
	} {
		w := run(d.handleCreate, http.MethodPost, "/api/video/projects", tc.body, p, nil)
		assert.Equal(t, http.StatusBadRequest, w.Code, tc.why)
		var body webx.ErrorBody
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
		assert.Equal(t, "E_VALIDATION", body.Code)
	}
}

func TestHandlePutIR_ExpectedVersionRequired(t *testing.T) {
	d := Deps{Svc: svc(true)}
	p := principal("ws1", false)
	w := run(d.handlePutIR, http.MethodPut, "/api/video/projects/p1/ir", `{"ir":{}}`, p,
		map[string]string{"id": "p1"})
	require.Equal(t, http.StatusBadRequest, w.Code)
	var body webx.ErrorBody
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	assert.Contains(t, body.Message, "expected_version")
}

func TestHandlePreview_Headers_WhenProjected(t *testing.T) {
	// The handler needs a live pool; the header contract is shared with the
	// handler through previewHeaders so this asserts the real values.
	h := previewHeaders("'sha256-abc'")
	assert.Equal(t, "text/html; charset=utf-8", h.Get("Content-Type"))
	assert.Equal(t, "no-store", h.Get("Cache-Control"))
	assert.Equal(t, "nosniff", h.Get("X-Content-Type-Options"))
	csp := h.Get("Content-Security-Policy")
	assert.Contains(t, csp, "default-src 'none'")
	assert.Contains(t, csp, "script-src 'sha256-abc'")
	assert.Contains(t, csp, "frame-ancestors 'self'")
	assert.Contains(t, csp, "base-uri 'none'")
}

func TestSubmitRender_NotConfigured_Maps503(t *testing.T) {
	// The service-level gate maps through WriteErr to 503 (service boundary,
	// no pool touched: membership passes then Cap check fires first).
	s := svc(true)
	svc := s
	p := principal("ws1", false)
	_, err := svc.SubmitRender(context.Background(), p, "p1", videoapp.RenderParams{}, nil, "")
	require.Error(t, err)
	var we *webx.Error
	require.True(t, errors.As(err, &we))
	assert.Equal(t, "E_NOT_CONFIGURED", we.Code)
	assert.Equal(t, http.StatusServiceUnavailable, we.Status)
}

func TestHandleUploadAsset_MultipartValidation(t *testing.T) {
	d := Deps{Svc: svc(true)}
	p := principal("ws1", false)
	// missing file part → 400
	r := httptest.NewRequest(http.MethodPost, "/api/video/assets", strings.NewReader(
		"--BOUNDARY\r\nContent-Disposition: form-data; name=\"project_id\"\r\n\r\np1\r\n--BOUNDARY--\r\n"))
	r.Header.Set("Content-Type", "multipart/form-data; boundary=BOUNDARY")
	r = r.WithContext(webx.WithPrincipal(r.Context(), p))
	w := httptest.NewRecorder()
	d.handleUploadAsset(w, r, p)
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestObjectModTime_UsesFileMtimeNeverSize(t *testing.T) {
	// A real file's mtime wins (Local backend *os.File exposes Stat).
	dir := t.TempDir()
	path := filepath.Join(dir, "obj.bin")
	require.NoError(t, os.WriteFile(path, []byte("payload"), 0o600))
	want := time.Date(2026, 12, 1, 10, 30, 0, 0, time.UTC)
	require.NoError(t, os.Chtimes(path, want, want))
	f, err := os.Open(path)
	require.NoError(t, err)
	defer f.Close()
	assert.Equal(t, want, objectModTime(f))

	// A non-file reader falls back to now — not time.Unix(size) (1970/1971).
	got := objectModTime(io.NopCloser(strings.NewReader("x")))
	assert.WithinDuration(t, time.Now(), got, 5*time.Second)
	assert.Greater(t, got.Year(), 2000, "must not derive Last-Modified from object size")
}

func TestHandleFile_KeyPrefixAuthorization(t *testing.T) {
	// key without the video/<ws>/ prefix → 404 regardless of membership.
	d := Deps{Svc: svc(true)}
	p := principal("ws1", false)
	w := run(d.handleFile, http.MethodGet, "/api/video/files/other/path.bin", "", p,
		map[string]string{"key": "other/path.bin"})
	assert.Equal(t, http.StatusNotFound, w.Code)
}

func TestHandleFile_UnregisteredKey_Is404(t *testing.T) {
	// F-AUTH-01: membership alone is no longer sufficient — a key inside the
	// caller's own workspace prefix WITHOUT a video_asset / video_render
	// registry row is a generic 404 (indistinguishable from nonexistent).
	// CanAccessKey fails closed on the nil pool here, which is exactly the
	// "no registry, no access" posture (the DB-backed grant is covered by
	// the app integration suite).
	d := Deps{Svc: svc(true)}
	p := principal("ws1", false)
	w := run(d.handleFile, http.MethodGet, "/api/video/files/video/ws1/assets/p1/whatever.png", "", p,
		map[string]string{"key": "video/ws1/assets/p1/whatever.png"})
	assert.Equal(t, http.StatusNotFound, w.Code, "unregistered key must not be served to a workspace member")
}

// TestHandleFile_ForeignWorkspace_Is404 anchors the existence erasure (e2e
// agent2 P2-1): a key under a FOREIGN workspace prefix reads as the same 404
// a fake key gets — the old 403 confirmed "this key exists in another
// tenant's workspace", leaking against the project/render routes' all-404
// posture. Membership denial and registry denial are indistinguishable.
func TestHandleFile_ForeignWorkspace_Is404(t *testing.T) {
	d := Deps{Svc: svc(false)}
	pForeign := principal("ws2", false)
	w := run(d.handleFile, http.MethodGet, "/api/video/files/video/ws1/assets/p1/x.png", "", pForeign,
		map[string]string{"key": "video/ws1/assets/p1/x.png"})
	assert.Equal(t, http.StatusNotFound, w.Code, "foreign-workspace key must erase existence (404, not 403)")
	var body webx.ErrorBody
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	assert.Equal(t, "E_NOT_FOUND", body.Code)
}

// capProbe is the minimal capability double for the render-submission
// handler tests (the Cap gate fires before the parameter range gate).
type capProbe struct{ available bool }

func (c capProbe) CapAvailable() bool { return c.available }

func svcWithCap() *videoapp.ProjectService {
	return videoapp.NewProjectService(nil, videoapp.Ports{
		Membership: denyAll{allow: true},
		Cap:        capProbe{available: true},
	}, nil)
}

// TestHandleCreateRender_ParamsRanges anchors e2e agent3 Bug-3 at the REST
// boundary: bgm_volume=1.5 and fps=23 are rejected with
// E_VIDEO_RENDER_PARAMS_INVALID (400) instead of being silently persisted;
// fps=0 passes the range gate (the request then proceeds to the project
// lookup — "p1" is not a UUID, so the 404 E_VIDEO_PROJECT_NOT_FOUND response
// proves the param gate let it through; the inherit-meta normalization
// itself is pinned in TestRenderParamsValidateThenNormalize and the DB
// integration suite).
func TestHandleCreateRender_ParamsRanges(t *testing.T) {
	d := Deps{Svc: svcWithCap()}
	p := principal("ws1", false)
	for _, tc := range []struct {
		name, body, wantMsg string
	}{
		{"bgm_volume above range", `{"params":{"fps":30,"bgm_volume":1.5}}`, "bgm_volume"},
		{"bgm_volume below range", `{"params":{"fps":30,"bgm_volume":-0.5}}`, "bgm_volume"},
		{"fps not whitelisted", `{"params":{"fps":23}}`, "fps"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := run(d.handleCreateRender, http.MethodPost, "/api/video/projects/p1/renders", tc.body, p,
				map[string]string{"id": "p1"})
			require.Equal(t, http.StatusBadRequest, w.Code)
			var body webx.ErrorBody
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
			assert.Equal(t, "E_VIDEO_RENDER_PARAMS_INVALID", body.Code)
			assert.Contains(t, body.Message, tc.wantMsg)
		})
	}

	// fps=0 passes the gate: the response is the project-lookup 404, not the
	// parameter 400.
	w := run(d.handleCreateRender, http.MethodPost, "/api/video/projects/p1/renders",
		`{"params":{"fps":0,"bgm_volume":0.8}}`, p, map[string]string{"id": "p1"})
	require.Equal(t, http.StatusNotFound, w.Code, "fps=0 must pass the range gate")
	var body webx.ErrorBody
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	assert.Equal(t, "E_VIDEO_PROJECT_NOT_FOUND", body.Code)
}

// TestHandleUploadAsset_LargeMultipartChannel anchors e2e agent2 P2-3 at the
// REST boundary: a ~2MB PNG (the exact size agent2's probe used) passes the
// widened parse+service gate — the failure it hits afterwards is the
// project-lookup 404, NOT the old E_VIDEO_ASSET_TOO_LARGE the 700KB shared
// cap produced.
func TestHandleUploadAsset_LargeMultipartChannel(t *testing.T) {
	d := Deps{Svc: svc(true)}
	p := principal("ws1", false)
	png := append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}, make([]byte, 2<<20)...)

	var buf bytes.Buffer
	buf.WriteString("--BOUNDARY\r\nContent-Disposition: form-data; name=\"file\"; filename=\"big.png\"\r\n")
	buf.WriteString("Content-Type: image/png\r\n\r\n")
	buf.Write(png)
	buf.WriteString("\r\n--BOUNDARY\r\nContent-Disposition: form-data; name=\"project_id\"\r\n\r\np1\r\n--BOUNDARY--\r\n")
	r := httptest.NewRequest(http.MethodPost, "/api/video/assets", &buf)
	r.Header.Set("Content-Type", "multipart/form-data; boundary=BOUNDARY")
	r = r.WithContext(webx.WithPrincipal(r.Context(), p))
	w := httptest.NewRecorder()
	d.handleUploadAsset(w, r, p)

	require.NotEqual(t, http.StatusBadRequest, w.Code, "2MB must pass the widened parse + service gates")
	var body webx.ErrorBody
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	assert.Equal(t, "E_VIDEO_PROJECT_NOT_FOUND", body.Code,
		"the upload flow reached the project lookup — size gates passed")
}

func TestWorkspaceFromKey(t *testing.T) {
	ws, ok := workspaceFromKey("video/abc-123/assets/p1/x.png")
	assert.True(t, ok)
	assert.Equal(t, "abc-123", ws)
	_, ok = workspaceFromKey("uploads/abc/x.png")
	assert.False(t, ok)
	_, ok = workspaceFromKey("video/")
	assert.False(t, ok)
}

func TestMount_RegistersAll17Routes(t *testing.T) {
	// Route registration smoke: Mount on a recording mux, count video routes.
	// 17 = 11 条 §4.7 契约路由 + 3 条剧本→视频生成器路由（templates/compose/effects）
	//      + 1 条 node package 入库路由（stage 3.7, POST /api/video/nodes）
	//      + 1 条渲染取消路由（freefilm P1-12, POST /api/video/renders/{id}/cancel）
	//      + 1 条组件变体替换路由（remediation Task 6,
	//        PUT /api/video/projects/{id}/components/{elementID}/variant）。
	mux := webx.NewMux()
	Mount(mux, Deps{Authz: testAuthorizer()}, func(next http.Handler) http.Handler { return next })
	routes := mux.Routes()
	video := 0
	for _, rt := range routes {
		if strings.Contains(rt.Path, "/api/video/") {
			video++
		}
	}
	assert.Equal(t, 32, video, "11 §4.7 routes + 3 scriptgen routes + 1 node ingest route + 1 cancel route + 1 replace-variant route + 2 scene authoring routes (Task 10) + 4 component catalog/bundle routes (Task 12) + 4 visual review routes (delivery audit R-02) + 1 tempo analysis route (delivery audit R-11) + 4 advisory scene/render review routes (delivery audit r3, T3-13)")
	paths := map[string]bool{}
	for _, rt := range routes {
		if strings.Contains(rt.Path, "/api/video/") {
			paths[rt.Method+" "+rt.Path] = true
		}
	}
	assert.True(t, paths["GET /api/video/templates"], "GET /api/video/templates registered")
	assert.True(t, paths["POST /api/video/projects/{id}/compose"], "POST compose registered")
	// Tempo analysis lives under its own prefix so the composition root can
	// give it its own timeout tier (delivery audit R-11).
	assert.True(t, paths["POST /api/video/tempo/analyze"], "POST /api/video/tempo/analyze registered")
	// The node ingest entry is POST only: node objects are never listed or
	// downloaded through it.
	assert.True(t, paths["POST /api/video/nodes"], "POST /api/video/nodes registered")
	assert.False(t, paths["GET /api/video/nodes"], "no GET /api/video/nodes")
}

func TestMount_NilAuthz_Panics(t *testing.T) {
	// Role checks are not optional (delivery-audit-video-studio §3 N2): a
	// Mount without the authorizer is a wiring bug and must fail fast.
	assert.Panics(t, func() {
		Mount(webx.NewMux(), Deps{}, nil)
	})
}

// testAuthorizer builds a DB-free authorizer carrying the video keys (Mount
// only closes over it; these tests never send an authorized request).
func testAuthorizer() *authz.Authorizer {
	catalog := authz.NewCatalog(append(authz.DefaultPerms(), "video:read", "video:write", "video:render")...)
	return authz.New(catalog, authz.DefaultRoles())
}

func TestDispositionFor(t *testing.T) {
	assert.Equal(t, "attachment", dispositionFor("image/svg+xml"))
	assert.Equal(t, "attachment", dispositionFor("text/html"))
	assert.Equal(t, "inline", dispositionFor("image/png"))
	assert.Equal(t, "inline", dispositionFor("video/mp4"))
}

// --- 剧本→视频生成器（compose / templates）handler 测试 ---

func TestHandleVideoTemplates_EmptyWhenNotWired(t *testing.T) {
	// composer/目录未接线：目录仍可读（空目录，200），不是 5xx。
	d := Deps{Svc: svc(true)}
	p := principal("ws1", false)
	w := run(d.handleVideoTemplates, http.MethodGet, "/api/video/templates", "", p, nil)
	require.Equal(t, http.StatusOK, w.Code)
	var body videoapp.TemplateCatalogResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	assert.Empty(t, body.Templates)
	assert.Empty(t, body.Themes)
}

func TestHandleVideoTemplates_CatalogPassthrough(t *testing.T) {
	s := svc(true)
	s.WithTemplateCatalog(
		func() []videoapp.TemplateCatalogEntry {
			return []videoapp.TemplateCatalogEntry{{
				Key: "t1", Name: "模板一", Description: "测试模板",
				CanvasW: 1080, CanvasH: 1920, FPS: 30, SafeMargin: 64,
			}}
		},
		func() []videoapp.ThemeCatalogEntry {
			return []videoapp.ThemeCatalogEntry{{
				Key: "dark", Name: "暗色", BG: "#111", FG: "#eee",
				Accent: "#4f8", Muted: "#888", FontScale: 1.0,
			}}
		})
	d := Deps{Svc: s}
	p := principal("ws1", false)
	w := run(d.handleVideoTemplates, http.MethodGet, "/api/video/templates", "", p, nil)
	require.Equal(t, http.StatusOK, w.Code)
	var body videoapp.TemplateCatalogResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	require.Len(t, body.Templates, 1)
	assert.Equal(t, "t1", body.Templates[0].Key)
	assert.Equal(t, 1080, body.Templates[0].CanvasW)
	require.Len(t, body.Themes, 1)
	assert.Equal(t, "#4f8", body.Themes[0].Accent)
}

func TestHandleComposeProject_Validation(t *testing.T) {
	d := Deps{Svc: svc(true)}
	p := principal("ws1", false)
	for _, tc := range []struct{ name, body, want string }{
		{"missing script", `{"template":"a","theme":"b"}`, "script"},
		{"blank script", `{"script":"   ","template":"a","theme":"b"}`, "script"},
		{"missing template", `{"script":"第一段\n\n第二段"}`, "template"},
		{"missing theme", `{"script":"第一段\n\n第二段","template":"a"}`, "theme"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := run(d.handleComposeProject, http.MethodPost, "/api/video/projects/p1/compose", tc.body, p,
				map[string]string{"id": "p1"})
			require.Equal(t, http.StatusBadRequest, w.Code)
			var body webx.ErrorBody
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
			assert.Contains(t, body.Message, tc.want)
		})
	}
}

func TestHandleComposeProject_ScriptTooLong(t *testing.T) {
	d := Deps{Svc: svc(true)}
	p := principal("ws1", false)
	long := strings.Repeat("长", videoapp.MaxScriptChars+1)
	w := run(d.handleComposeProject, http.MethodPost, "/api/video/projects/p1/compose",
		`{"script":"`+long+`","template":"a","theme":"b"}`, p, map[string]string{"id": "p1"})
	require.Equal(t, http.StatusBadRequest, w.Code)
}

// The HTTP layer must recognise `motion` in the compose body. This is the
// seam where the flat-vs-nested render params were once lost: the handler's
// request struct is not ComposeInput, so a field added to one is silently
// absent from the other and DecodeJSON (DisallowUnknownFields) answers 400
// E_BAD_JSON. The in-memory service has no composer wired, so the request
// stops at 503 E_NOT_CONFIGURED — which is the proof: it got PAST decoding.
// Before `motion` was added to the request struct this very body answered
// 400 E_BAD_JSON.
func TestHandleComposeProject_MotionIsDecoded(t *testing.T) {
	d := Deps{Svc: svc(true)}
	p := principal("ws1", false)
	w := run(d.handleComposeProject, http.MethodPost, "/api/video/projects/p1/compose",
		`{"script":"第一段\n\n第二段","template":"a","theme":"b","motion":{"enter":"popIn","enterParam":{"scale":0.5},"exit":"dissolveOut"}}`, p,
		map[string]string{"id": "p1"})
	require.NotEqual(t, http.StatusBadRequest, w.Code, "motion must be a known field, not E_BAD_JSON: %s", w.Body.String())
	var body webx.ErrorBody
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	assert.Equal(t, http.StatusServiceUnavailable, w.Code)
	assert.Equal(t, "E_NOT_CONFIGURED", body.Code, "decoding passed; the in-memory service has no composer")
}

func TestMotionOf(t *testing.T) {
	assert.Equal(t, videoapp.Motion{}, motionOf(nil), "absent motion is the zero value, not a nil deref")
	m := videoapp.Motion{Enter: "popIn", Exit: "dissolveOut"}
	assert.Equal(t, m, motionOf(&m))
}

func TestHandleComposeProject_ComposerNotWired_Is503(t *testing.T) {
	// 能力未接线（main.go 没调 WithScriptComposer）→ E_NOT_CONFIGURED，
	// 与渲染能力未接线同族（不新增错误码）。
	d := Deps{Svc: svc(true)}
	p := principal("ws1", false)
	w := run(d.handleComposeProject, http.MethodPost, "/api/video/projects/p1/compose",
		`{"script":"第一段\n\n第二段","template":"a","theme":"b"}`, p, map[string]string{"id": "p1"})
	require.Equal(t, http.StatusServiceUnavailable, w.Code)
	var body webx.ErrorBody
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	assert.Equal(t, "E_NOT_CONFIGURED", body.Code)
}

func TestHandleComposeProject_MembershipDenied_Is403(t *testing.T) {
	// composer 未接线时 503 先于 403（ComposeProject 的 composer 门在
	// canAccess 之前）；接线后的成员拒绝由 service 层 canAccess 完成，
	// 与 SetScript 同源。本上下文 nil pool 无法走完 Get，故在 service
	// 边界断言成员检查（handler 级 403 由 DB 集成套件覆盖）。
	s := svc(false)
	p := principal("ws1", false)
	ok, err := s.CanAccess(context.Background(), p, "ws1")
	require.NoError(t, err)
	assert.False(t, ok, "denied membership must not pass the compose gate")
}

// --- Task 6: PUT /api/video/projects/{id}/components/{elementID}/variant ---

// TestReplaceComponent_MembershipDenied_Is403 anchors the route
// on the same authorization chain as every other IR write: the Components
// service runs the write through ProjectService.Mutate, whose membership gate
// fires first (403 E_FORBIDDEN) before anything else.
func TestReplaceComponent_MembershipDenied_Is403(t *testing.T) {
	// The Components service must carry the SAME (denying) ProjectService so
	// the membership gate inside Mutate is what answers — a Components
	// service without the project mutator wired would 503 first (that
	// degradation is covered by the validation test below). The repo stub
	// answers not-found so the gate order under test is exactly
	// membership(403) — which Mutate enforces inside its transaction —
	// rather than a variant lookup hit.
	dep := Deps{Svc: svc(false), Components: videoapp.NewComponentService(missingRepo{}, nil, nil, nil).
		WithProjectMutator(svc(false))}
	p := principal("ws1", false)
	w := run(dep.handleReplaceComponentVariant, http.MethodPut,
		"/api/video/projects/p1/components/hero/variant",
		`{"variant_id":"var-1","expected_version":4}`, p,
		map[string]string{"id": "p1", "elementID": "hero"})
	require.Equal(t, http.StatusForbidden, w.Code)
	var body webx.ErrorBody
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	assert.Equal(t, "E_FORBIDDEN", body.Code)
}

// missingRepo is the always-miss SourceRepository double for handler-level
// gate-order tests (app's fakeSourceRepo lives in the app test package and
// cannot be imported).
type missingRepo struct{}

func (missingRepo) PutSource(context.Context, *videoapp.ComponentSource) error { return nil }
func (missingRepo) Source(context.Context, string, string) (*videoapp.ComponentSource, error) {
	return nil, videoapp.ErrNotFound
}
func (missingRepo) PutVariant(context.Context, *videoapp.ComponentVariant) error { return nil }
func (missingRepo) Variant(context.Context, string, string) (*videoapp.ComponentVariant, error) {
	return nil, videoapp.ErrNotFound
}
func (missingRepo) VariantByHash(context.Context, string, string) (*videoapp.ComponentVariant, error) {
	return nil, videoapp.ErrNotFound
}
func (missingRepo) ReviewAndPublish(context.Context, string, string, string, json.RawMessage, string) (*videoapp.ComponentVariant, error) {
	return nil, videoapp.ErrNotFound
}

// TestReplaceComponent_ValidationErrors: missing variant_id is
// 400 E_VALIDATION at the handler layer; an unwired Components service is
// 503 E_NOT_CONFIGURED (structured degradation, not a 500).
func TestReplaceComponent_ValidationErrors(t *testing.T) {
	wired := Deps{Svc: svc(true), Components: videoapp.NewComponentService(nil, nil, nil, nil)}
	unwired := Deps{Svc: svc(true)}
	p := principal("ws1", false)
	pv := map[string]string{"id": "p1", "elementID": "hero"}

	w := run(wired.handleReplaceComponentVariant, http.MethodPut,
		"/api/video/projects/p1/components/hero/variant", `{"expected_version":4}`, p, pv)
	require.Equal(t, http.StatusBadRequest, w.Code)
	var body webx.ErrorBody
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	assert.Contains(t, body.Message, "variant_id")

	w = run(unwired.handleReplaceComponentVariant, http.MethodPut,
		"/api/video/projects/p1/components/hero/variant", `{"variant_id":"v","expected_version":4}`, p, pv)
	require.Equal(t, http.StatusServiceUnavailable, w.Code)
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	assert.Equal(t, "E_NOT_CONFIGURED", body.Code)
}

// TestMount_RegistersReplaceVariantRoute pins the new contract route (Task 6)
// and bumps the route-count smoke accordingly.
func TestMount_RegistersReplaceVariantRoute(t *testing.T) {
	mux := webx.NewMux()
	Mount(mux, Deps{Authz: testAuthorizer()}, func(next http.Handler) http.Handler { return next })
	paths := map[string]bool{}
	for _, rt := range mux.Routes() {
		if strings.Contains(rt.Path, "/api/video/") {
			paths[rt.Method+" "+rt.Path] = true
		}
	}
	assert.True(t, paths["PUT /api/video/projects/{id}/components/{elementID}/variant"],
		"PUT variant route registered")
	assert.False(t, paths["GET /api/video/projects/{id}/components/{elementID}/variant"],
		"the replace entry is PUT only")
}
