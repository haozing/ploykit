package works

// ---- 无 DB 的端口/路由测试（4xx/404 口径与限频；DB 集成测试见 integration_test.go，
// TEST_DATABASE_URL 门控——与 internal/sticker 同款处理）----

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/authz"
	"github.com/haozing/ploykit/platform/webx"
)

func newRouteDeps() *Deps {
	d := &Deps{Log: testLog, Now: func() time.Time { return time.Unix(1700000000, 0) }}
	d.ensure()
	return d
}

func ownerPrincipal() *webx.Principal {
	return &webx.Principal{WorkspaceID: "0b14e39b-6a2d-4a7d-b2d3-59f3d8e16a01", UserID: "8a2f6c1e-90ab-4c3e-a1b2-3c4d5e6f7a8b", Role: authz.RoleOwner}
}

// jsonField 提取响应体顶层字段（string；与 sticker routes_test 同款）。
func jsonField(t *testing.T, body []byte, key string) string {
	t.Helper()
	var m map[string]any
	require.NoError(t, json.Unmarshal(body, &m))
	s, _ := m[key].(string)
	return s
}

func jsonNum(t *testing.T, body []byte, key string) float64 {
	t.Helper()
	var m map[string]any
	require.NoError(t, json.Unmarshal(body, &m))
	n, _ := m[key].(float64)
	return n
}

// ---- mux 级路由契约（authz 门 + 401/404/405；照 sticker testMux 起法）----

func testAuthorizer() *authz.Authorizer {
	cat := authz.NewCatalog(authz.DefaultPerms()...)
	cat.Register(PermWorksWrite)
	roles := authz.DefaultRoles().Clone()
	roles.Grant(authz.RoleOwner, PermWorksWrite)
	return authz.New(cat, roles)
}

func injectPrincipal(p *webx.Principal) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(w, r.WithContext(webx.WithPrincipal(r.Context(), p)))
		})
	}
}

func testMux(principal *webx.Principal) *webx.Mux {
	d := newRouteDeps()
	d.Authz = testAuthorizer()
	mux := webx.NewMux()
	Mount(mux, d, func(h http.Handler) http.Handler {
		return injectPrincipal(principal)(h)
	})
	return mux
}

// TestGalleryPublicReachable：gallery 是公开面（无会话可达；docs/12 §5.3）。
// 无 DB（Pool nil）降级为空列表——gallery 页有自己的空态。
func TestGalleryPublicReachable(t *testing.T) {
	mux := testMux(nil) // 匿名
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/gallery", nil))
	require.Equal(t, http.StatusOK, w.Code)
	var body map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	assert.Contains(t, body, "works")
	assert.Equal(t, float64(0), jsonNum(t, w.Body.Bytes(), "total"))

	// 校验面：sort 枚举 / page 数字在触 DB 之前拒绝。
	for _, q := range []string{"?sort=trending", "?page=0", "?page=x"} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/gallery"+q, nil))
		assert.Equal(t, http.StatusBadRequest, w.Code, "query=%s", q)
		assert.Equal(t, "E_VALIDATION", jsonField(t, w.Body.Bytes(), "error"), "query=%s", q)
	}
}

// TestWork404Contract：works 404 口径——不存在/非 uuid/无 DB 一律同形 404
// WORK_NOT_FOUND（不泄露存在性），游客与登录态同口径。
func TestWork404Contract(t *testing.T) {
	for _, principal := range []*webx.Principal{nil, ownerPrincipal()} {
		mux := testMux(principal)
		for _, path := range []string{
			"/api/v1/works/not-a-uuid",
			"/api/v1/works/3f2b8c1e-1111-4111-8111-111111111111",
			"/api/v1/works/3f2b8c1e-1111-4111-8111-111111111111/project_doc.json",
		} {
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
			require.Equal(t, http.StatusNotFound, w.Code, "path=%s principal=%v", path, principal != nil)
			assert.Equal(t, "WORK_NOT_FOUND", jsonField(t, w.Body.Bytes(), "error"), "path=%s", path)
		}
	}
}

// TestWriteEndpointsRequireAuth：登录 + workspace 写面匿名 401（E_UNAUTHENTICATED）。
// 生产里 CSRF 中间件先于鉴权，匿名 POST 在到达 wsMW 前已被 403 E_FORBIDDEN
// （docs/09 §6 调用约定）——域内测试 mux 不挂 CSRF，看到的是 wsMW 的 401。
func TestWriteEndpointsRequireAuth(t *testing.T) {
	mux := testMux(nil)
	for _, tc := range []struct{ method, path string }{
		{"POST", "/api/v1/works"},
		{"PATCH", "/api/v1/works/3f2b8c1e-1111-4111-8111-111111111111"},
		{"POST", "/api/v1/works/3f2b8c1e-1111-4111-8111-111111111111/remix"},
		{"PUT", "/api/v1/works/3f2b8c1e-1111-4111-8111-111111111111/like"},
		{"DELETE", "/api/v1/works/3f2b8c1e-1111-4111-8111-111111111111/like"},
	} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, strings.NewReader("{}")))
		require.Equal(t, http.StatusUnauthorized, w.Code, "%s %s", tc.method, tc.path)
		assert.Equal(t, "E_UNAUTHENTICATED", jsonField(t, w.Body.Bytes(), "error"), "%s %s", tc.method, tc.path)
	}
	// 举报是公开面：匿名可达（进入 handler 后被 reason 校验拦下，证明路由通了）。
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("POST",
		"/api/v1/works/3f2b8c1e-1111-4111-8111-111111111111/reports",
		strings.NewReader(`{"reason":"nope"}`)))
	require.Equal(t, http.StatusBadRequest, w.Code)
}

// TestRouteUnknownPath：注册面形状（已注册路径异方法 405、未注册路径 404）。
func TestRouteUnknownPath(t *testing.T) {
	mux := testMux(ownerPrincipal())
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/works", nil))
	assert.Equal(t, http.StatusMethodNotAllowed, w.Code, "works 列表端点不存在（只有 POST 创建与 GET /gallery）")

	w2 := httptest.NewRecorder()
	mux.ServeHTTP(w2, httptest.NewRequest("GET", "/api/v1/nonexistent", nil))
	assert.Equal(t, http.StatusNotFound, w2.Code)
}

// TestRouteOwnerReachesHandler：authz 门通过 → 进入 handler → 业务校验
// （无需 DB：400 面在 insert 之前）。
func TestRouteOwnerReachesHandler(t *testing.T) {
	mux := testMux(ownerPrincipal())
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("POST", "/api/v1/works",
		strings.NewReader(`{"title":"","projectDoc":{}}`)))
	require.Equal(t, http.StatusBadRequest, w.Code)
	assert.Equal(t, "E_VALIDATION", jsonField(t, w.Body.Bytes(), "error"))
}

// ---- POST /works 校验面（无 DB：全部在 insert 之前拒绝）----

func TestCreateValidation(t *testing.T) {
	doc := `{"version":1}`
	cases := []struct {
		name string
		body string
		code string
	}{
		{"坏 JSON", `not-json`, "E_BAD_JSON"},
		{"缺 projectDoc", `{"title":"t"}`, "E_VALIDATION"},
		{"projectDoc 非对象", `{"title":"t","projectDoc":[1,2]}`, "E_VALIDATION"},
		{"projectDoc 坏 JSON", `{"title":"t","projectDoc":{"a":`, "E_BAD_JSON"},
		{"manifest 坏 JSON", `{"title":"t","projectDoc":` + doc + `,"manifest":{`, "E_BAD_JSON"},
		{"未知 visibility", `{"title":"t","projectDoc":` + doc + `,"visibility":"draft"}`, "E_VALIDATION"},
		{"title 超长", `{"title":"` + strings.Repeat("屋", titleMaxRunes+1) + `","projectDoc":` + doc + `}`, "E_VALIDATION"},
		{"tag 超长", `{"title":"t","projectDoc":` + doc + `,"tags":["` + strings.Repeat("标", tagMaxRunes+1) + `"]}`, "E_VALIDATION"},
		{"tags 超数", `{"title":"t","projectDoc":` + doc + `,"tags":[` + strings.TrimSuffix(strings.Repeat(`"x",`, tagsMaxCount+1), ",") + `]}`, "E_VALIDATION"},
		{"derivedFrom 非 uuid", `{"title":"t","projectDoc":` + doc + `,"derivedFrom":"zz"}`, "WORK_NOT_FOUND"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := newRouteDeps()
			w := httptest.NewRecorder()
			r := httptest.NewRequest("POST", "/api/v1/works", strings.NewReader(tc.body))
			d.create(w, r, ownerPrincipal())
			require.Equal(t, http.StatusBadRequest, w.Code, "body=%s", w.Body.String())
			assert.Equal(t, tc.code, jsonField(t, w.Body.Bytes(), "error"))
		})
	}
}

// TestCreateMultipartAlias：multipart 变体与 JSON 主路径同校验口径
// （meta + project_doc 字段；缺 project_doc → 400）。
func TestCreateMultipartAlias(t *testing.T) {
	d := newRouteDeps()
	body := strings.NewReader("--BOUNDARY\r\n" +
		`Content-Disposition: form-data; name="meta"` + "\r\n\r\n" +
		`{"title":"multipart 作品"}` + "\r\n" +
		"--BOUNDARY--\r\n")
	r := httptest.NewRequest("POST", "/api/v1/works", body)
	r.Header.Set("Content-Type", "multipart/form-data; boundary=BOUNDARY")
	w := httptest.NewRecorder()
	d.create(w, r, ownerPrincipal())
	require.Equal(t, http.StatusBadRequest, w.Code)
	assert.Equal(t, "E_VALIDATION", jsonField(t, w.Body.Bytes(), "error"), "缺 project_doc 字段")
}

// ---- 限频面（无 DB：限频先于 DB 触达，入口即记录）----

func TestRemixRateLimited(t *testing.T) {
	d := newRouteDeps()
	id := "3f2b8c1e-1111-4111-8111-111111111111"
	r := httptest.NewRequest("POST", "/api/v1/works/"+id+"/remix", nil)
	r.SetPathValue("id", id)
	w := httptest.NewRecorder()
	d.remix(w, r, ownerPrincipal())
	// 首次进入（限频放行并占用窗口），无 DB → 404。
	require.Equal(t, http.StatusNotFound, w.Code)

	w2 := httptest.NewRecorder()
	r2 := httptest.NewRequest("POST", "/api/v1/works/"+id+"/remix", nil)
	r2.SetPathValue("id", id)
	d.remix(w2, r2, ownerPrincipal())
	require.Equal(t, http.StatusTooManyRequests, w2.Code, "同 workspace 同源 60s 内拒绝重复")
	assert.Equal(t, "REMIX_RATE_LIMITED", jsonField(t, w2.Body.Bytes(), "error"))
}

func TestReportRateLimitedPerIP(t *testing.T) {
	d := newRouteDeps()
	id := "3f2b8c1e-1111-4111-8111-111111111111"
	req := func(ip string) *http.Request {
		r := httptest.NewRequest("POST", "/api/v1/works/"+id+"/reports", strings.NewReader(`{"reason":"spam"}`))
		r.SetPathValue("id", id)
		r.RemoteAddr = ip + ":1234"
		return r
	}
	// 每个 IP 独立窗口；首个请求在 reason 校验后因无 DB 404（窗口已被占用）。
	w := httptest.NewRecorder()
	d.report(w, req("10.0.0.1"))
	require.Equal(t, http.StatusNotFound, w.Code, "无 DB：作品查不到，404 同口径")

	w2 := httptest.NewRecorder()
	d.report(w2, req("10.0.0.1"))
	require.Equal(t, http.StatusTooManyRequests, w2.Code, "同 IP 1/min 限频")
	assert.Equal(t, "REPORT_RATE_LIMITED", jsonField(t, w2.Body.Bytes(), "error"))

	w3 := httptest.NewRecorder()
	d.report(w3, req("10.0.0.2"))
	assert.Equal(t, http.StatusNotFound, w3.Code, "不同 IP 独立窗口")
}

func TestReportReasonEnum(t *testing.T) {
	d := newRouteDeps()
	id := "3f2b8c1e-1111-4111-8111-111111111111"
	// 每个 reason 独立 IP（限频窗口按 IP 隔离，互不污染断言）。
	for i, reason := range []string{"", "inappropriate", "copyright", "spam", "other"} {
		r := httptest.NewRequest("POST", "/api/v1/works/"+id+"/reports",
			strings.NewReader(`{"reason":"`+reason+`"}`))
		r.SetPathValue("id", id)
		r.RemoteAddr = "10.9.9." + strconv.Itoa(i) + ":1"
		w := httptest.NewRecorder()
		d.report(w, r)
		if reason == "" {
			assert.Equal(t, http.StatusBadRequest, w.Code, "reason=%q 必填", reason)
			continue
		}
		assert.Equal(t, http.StatusNotFound, w.Code, "reason=%q 合法（无 DB：作品查不到，404 同口径）", reason)
	}
	// 非法枚举 → 400 E_VALIDATION。
	r := httptest.NewRequest("POST", "/api/v1/works/"+id+"/reports", strings.NewReader(`{"reason":"hate"}`))
	r.SetPathValue("id", id)
	r.RemoteAddr = "10.9.8.8:1"
	w := httptest.NewRecorder()
	d.report(w, r)
	require.Equal(t, http.StatusBadRequest, w.Code)
	assert.Equal(t, "E_VALIDATION", jsonField(t, w.Body.Bytes(), "error"))
}

// TestOptionalAuthReadGate：可选会话面——游客读私有作品 404 同口径
// （loadReadableWork 的成员判定需要 DB；无 DB 一律 404，形状与不存在一致）。
func TestOptionalAuthReadGate(t *testing.T) {
	d := newRouteDeps()
	id := "3f2b8c1e-1111-4111-8111-111111111111"

	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/api/v1/works/"+id, nil)
	r.SetPathValue("id", id)
	d.getWork(w, r) // 游客（无 principal）
	assert.Equal(t, http.StatusNotFound, w.Code)
	assert.Equal(t, "WORK_NOT_FOUND", jsonField(t, w.Body.Bytes(), "error"))

	w2 := httptest.NewRecorder()
	r2 := httptest.NewRequest("GET", "/api/v1/works/"+id+"/project_doc.json", nil)
	r2.SetPathValue("id", id)
	d.projectDocJSON(w2, r2)
	assert.Equal(t, http.StatusNotFound, w2.Code)
}

// TestLikeNonUUIDWork：like/reports 的非 uuid id 与不存在同口径 404。
func TestLikeNonUUIDWork(t *testing.T) {
	d := newRouteDeps()
	r := httptest.NewRequest("PUT", "/api/v1/works/zzz/like", nil)
	r.SetPathValue("id", "zzz")
	w := httptest.NewRecorder()
	d.putLike(w, r, ownerPrincipal())
	assert.Equal(t, http.StatusNotFound, w.Code)
	assert.Equal(t, "WORK_NOT_FOUND", jsonField(t, w.Body.Bytes(), "error"))
}

// TestPatchValidation：PATCH 校验面（无 DB：在 tx 之前拒绝）。
func TestPatchValidation(t *testing.T) {
	d := newRouteDeps()
	id := "3f2b8c1e-1111-4111-8111-111111111111"
	for _, tc := range []struct{ name, body string }{
		{"坏 JSON", `not-json`},
		{"未知 visibility", `{"visibility":"draft"}`},
		{"title 超长", `{"title":"` + strings.Repeat("屋", titleMaxRunes+1) + `"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			r := httptest.NewRequest("PATCH", "/api/v1/works/"+id, strings.NewReader(tc.body))
			r.SetPathValue("id", id)
			d.patch(w, r, ownerPrincipal())
			require.Equal(t, http.StatusBadRequest, w.Code, "body=%s", w.Body.String())
		})
	}
}
