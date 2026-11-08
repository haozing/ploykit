package projects

// ---- 无 DB 的端口/路由测试（401/404/4xx 口径与校验面；DB 集成测试见
// integration_test.go，TEST_DATABASE_URL 门控——与 internal/works、
// internal/sticker 同款处理）----

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/authz"
	"github.com/haozing/ploykit/platform/webx"
)

func ownerPrincipal() *webx.Principal {
	return &webx.Principal{
		WorkspaceID: "0b14e39b-6a2d-4a7d-b2d3-59f3d8e16a01",
		UserID:      "8a2f6c1e-90ab-4c3e-a1b2-3c4d5e6f7a8b",
		Role:        authz.RoleOwner,
	}
}

// jsonField 提取响应体顶层字段（string；与 works routes_test 同款）。
func jsonField(t *testing.T, body []byte, key string) string {
	t.Helper()
	var m map[string]any
	require.NoError(t, json.Unmarshal(body, &m))
	s, _ := m[key].(string)
	return s
}

// ---- mux 级路由契约（authz 门 + 401/404/405；照 works testMux 起法）----

// testAuthorizer 镜像 main.go 的真实授权面：三个角色都有 projects 读写
// （member 也有——云存档是每个成员的个人资产，与他人可见性无关）。
func testAuthorizer() *authz.Authorizer {
	cat := authz.NewCatalog(authz.DefaultPerms()...)
	cat.Register(PermProjectsRead, PermProjectsWrite)
	roles := authz.DefaultRoles().Clone()
	for _, role := range []string{authz.RoleOwner, authz.RoleAdmin, authz.RoleMember} {
		roles.Grant(role, PermProjectsRead, PermProjectsWrite)
	}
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
	d := &Deps{Authz: testAuthorizer()}
	mux := webx.NewMux()
	Mount(mux, d, func(h http.Handler) http.Handler {
		return injectPrincipal(principal)(h)
	})
	return mux
}

// TestAllEndpointsRequireAuth：五个端点都是登录面——匿名一律 401
// E_UNAUTHENTICATED（生产里 CSRF 中间件先于鉴权，匿名写请求在到达 wsMW
// 前已被 403 E_FORBIDDEN——域内测试 mux 不挂 CSRF，看到的是 authz/webx.P
// 的 401，与 works 同款约定）。
func TestAllEndpointsRequireAuth(t *testing.T) {
	mux := testMux(nil) // 匿名
	id := "3f2b8c1e-1111-4111-8111-111111111111"
	for _, tc := range []struct{ method, path string }{
		{"GET", "/api/v1/projects"},
		{"POST", "/api/v1/projects"},
		{"GET", "/api/v1/projects/" + id},
		{"PUT", "/api/v1/projects/" + id},
		{"DELETE", "/api/v1/projects/" + id},
	} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, strings.NewReader("{}")))
		require.Equal(t, http.StatusUnauthorized, w.Code, "%s %s", tc.method, tc.path)
		assert.Equal(t, "E_UNAUTHENTICATED", jsonField(t, w.Body.Bytes(), "error"), "%s %s", tc.method, tc.path)
	}
}

// TestGet404Contract：404 口径——非 uuid/不存在/无 DB 一律同形 404
// PROJECT_NOT_FOUND（不泄露存在性）。
func TestGet404Contract(t *testing.T) {
	mux := testMux(ownerPrincipal())
	for _, path := range []string{
		"/api/v1/projects/not-a-uuid",
		"/api/v1/projects/3f2b8c1e-1111-4111-8111-111111111111",
	} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		require.Equal(t, http.StatusNotFound, w.Code, "path=%s", path)
		assert.Equal(t, "PROJECT_NOT_FOUND", jsonField(t, w.Body.Bytes(), "error"), "path=%s", path)
	}
	// PUT/DELETE 同口径（无 DB：更新/删除影响 0 行 → 404）。
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("PUT",
		"/api/v1/projects/3f2b8c1e-1111-4111-8111-111111111111",
		strings.NewReader(`{"title":"x"}`)))
	require.Equal(t, http.StatusNotFound, w.Code)
	w2 := httptest.NewRecorder()
	mux.ServeHTTP(w2, httptest.NewRequest("DELETE",
		"/api/v1/projects/3f2b8c1e-1111-4111-8111-111111111111", nil))
	require.Equal(t, http.StatusNotFound, w2.Code)
}

// TestListDegradedEmpty：无 DB（降级装配）列表回空态而非 500——前端列表页
// 有自己的空态（与 works gallery 降级契约同构）。
func TestListDegradedEmpty(t *testing.T) {
	mux := testMux(ownerPrincipal())
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/projects", nil))
	require.Equal(t, http.StatusOK, w.Code)
	var body listResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	assert.Empty(t, body.Projects)
	assert.Equal(t, 0, body.Total)
}

// TestRouteShape：注册面形状（未注册方法 405、未注册路径 404）。
func TestRouteShape(t *testing.T) {
	mux := testMux(ownerPrincipal())
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("PATCH",
		"/api/v1/projects/3f2b8c1e-1111-4111-8111-111111111111", strings.NewReader("{}")))
	assert.Equal(t, http.StatusMethodNotAllowed, w.Code, "projects 无 PATCH（更新走 PUT）")

	w2 := httptest.NewRecorder()
	mux.ServeHTTP(w2, httptest.NewRequest("GET", "/api/v1/nonexistent", nil))
	assert.Equal(t, http.StatusNotFound, w2.Code)
}

// ---- 校验面（无 DB：全部在触达 Pool 之前拒绝）----

func TestCreateValidation(t *testing.T) {
	doc := `{"version":1}`
	cases := []struct {
		name string
		body string
		code string
	}{
		{"坏 JSON", `not-json`, "E_BAD_JSON"},
		{"缺 doc", `{"title":"t"}`, "E_VALIDATION"},
		{"doc 非对象（数组）", `{"title":"t","doc":[1,2]}`, "E_VALIDATION"},
		{"doc 非对象（标量）", `{"title":"t","doc":123}`, "E_VALIDATION"},
		{"doc 非对象（null）", `{"title":"t","doc":null}`, "E_VALIDATION"},
		{"doc 坏 JSON", `{"title":"t","doc":{"a":`, "E_BAD_JSON"},
		{"title 超长", `{"title":"` + strings.Repeat("屋", titleMaxRunes+1) + `","doc":` + doc + `}`, "E_VALIDATION"},
		{"未知字段", `{"title":"t","doc":` + doc + `,"extra":1}`, "E_BAD_JSON"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := &Deps{}
			w := httptest.NewRecorder()
			r := httptest.NewRequest("POST", "/api/v1/projects", strings.NewReader(tc.body))
			d.create(w, r, ownerPrincipal())
			require.Equal(t, http.StatusBadRequest, w.Code, "body=%s", w.Body.String())
			assert.Equal(t, tc.code, jsonField(t, w.Body.Bytes(), "error"))
		})
	}
}

// TestCreateDocTooLarge：doc 超 5MB → 413 E_PAYLOAD_TOO_LARGE（字段级上限，
// 独立于 HTTP body 分档——body 放行不等于 doc 放行）。
func TestCreateDocTooLarge(t *testing.T) {
	d := &Deps{}
	// pad 使整体 JSON 长度刚过 docMaxBytes（+8 留出 {"pad":""} 包装余量）。
	body := `{"title":"t","doc":{"pad":"` + strings.Repeat("x", docMaxBytes) + `"}}`
	w := httptest.NewRecorder()
	r := httptest.NewRequest("POST", "/api/v1/projects", strings.NewReader(body))
	d.create(w, r, ownerPrincipal())
	require.Equal(t, http.StatusRequestEntityTooLarge, w.Code)
	assert.Equal(t, "E_PAYLOAD_TOO_LARGE", jsonField(t, w.Body.Bytes(), "error"))

	// 上限内（docMaxBytes-64 的 pad）放行到 DB 层（无 DB → 500，证明 413
	// 校验已过；生产 Pool 恒非 nil）。
	okBody := `{"title":"t","doc":{"pad":"` + strings.Repeat("x", docMaxBytes-64) + `"}}`
	w2 := httptest.NewRecorder()
	r2 := httptest.NewRequest("POST", "/api/v1/projects", strings.NewReader(okBody))
	d.create(w2, r2, ownerPrincipal())
	assert.Equal(t, http.StatusInternalServerError, w2.Code, "413 已过，无 DB 卡在落库")
}

func TestUpdateValidation(t *testing.T) {
	id := "3f2b8c1e-1111-4111-8111-111111111111"
	for _, tc := range []struct {
		name   string
		body   string
		status int
		code   string
	}{
		{"坏 JSON", `not-json`, http.StatusBadRequest, "E_BAD_JSON"},
		{"空 body（两字段都未传）", `{}`, http.StatusBadRequest, "E_VALIDATION"},
		{"title 超长", `{"title":"` + strings.Repeat("屋", titleMaxRunes+1) + `"}`, http.StatusBadRequest, "E_VALIDATION"},
		{"doc 非对象", `{"doc":[1]}`, http.StatusBadRequest, "E_VALIDATION"},
		{"doc 超 5MB", `{"doc":{"pad":"` + strings.Repeat("x", docMaxBytes) + `"}}`, http.StatusRequestEntityTooLarge, "E_PAYLOAD_TOO_LARGE"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := &Deps{}
			w := httptest.NewRecorder()
			r := httptest.NewRequest("PUT", "/api/v1/projects/"+id, strings.NewReader(tc.body))
			r.SetPathValue("id", id)
			d.update(w, r, ownerPrincipal())
			require.Equal(t, tc.status, w.Code, "body=%s", w.Body.String())
			assert.Equal(t, tc.code, jsonField(t, w.Body.Bytes(), "error"))
		})
	}
}

// TestUpdateNonUUID：非 uuid id 与不存在同口径 404（不泄露形状信息）。
func TestUpdateNonUUID(t *testing.T) {
	d := &Deps{}
	w := httptest.NewRecorder()
	r := httptest.NewRequest("PUT", "/api/v1/projects/zzz", strings.NewReader(`{"title":"t"}`))
	r.SetPathValue("id", "zzz")
	d.update(w, r, ownerPrincipal())
	assert.Equal(t, http.StatusNotFound, w.Code)
	assert.Equal(t, "PROJECT_NOT_FOUND", jsonField(t, w.Body.Bytes(), "error"))
}
