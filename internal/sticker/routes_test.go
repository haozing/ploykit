package sticker

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/authz"
	"github.com/haozing/ploykit/platform/webx"
)

// ---- 无 DB 的端口/路由测试（4xx/404 与 quota 决策）----

// quotaStub 是 QuotaPort 的内存假件（记录调用轨迹供断言）。
type quotaStub struct {
	exhausted bool
	reserved  []string // idem keys
	settled   []string // reservation ids
	released  []string
	failResve error
}

func (q *quotaStub) Reserve(_ context.Context, _, _ string, _ int64, idemKey string, _ ReserveOpts) (ReserveResult, error) {
	if q.failResve != nil {
		return ReserveResult{}, q.failResve
	}
	if q.exhausted {
		return ReserveResult{}, webx.NewError(429, "E_QUOTA_EXHAUSTED",
			"quota exhausted for generations_monthly: available 0, want 1")
	}
	q.reserved = append(q.reserved, idemKey)
	return ReserveResult{ReservationID: "res-" + idemKey}, nil
}

func (q *quotaStub) Settle(_ context.Context, reservationID string, actual int64, _ string) (SettleResult, error) {
	q.settled = append(q.settled, reservationID)
	return SettleResult{Actual: actual}, nil
}

func (q *quotaStub) ReleaseReservation(_ context.Context, reservationID string, _ int64, _ string) (ReleaseResult, error) {
	q.released = append(q.released, reservationID)
	return ReleaseResult{Released: 1}, nil
}

func newRouteDeps() (*Deps, *quotaStub) {
	q := &quotaStub{}
	return &Deps{
		Quota:        q,
		Templates:    testRegistry(),
		TemplatesDir: filepath.Join("testdata", "templates"),
		StyleCards:   testStyleCards(),
	}, q
}

func ownerPrincipal() *webx.Principal {
	return &webx.Principal{WorkspaceID: "0b14e39b-6a2d-4a7d-b2d3-59f3d8e16a01", UserID: "8a2f6c1e-90ab-4c3e-a1b2-3c4d5e6f7a8b", Role: authz.RoleOwner}
}

func TestCreateBadJSON(t *testing.T) {
	d, _ := newRouteDeps()
	w := httptest.NewRecorder()
	r := httptest.NewRequest("POST", "/api/v1/generations", strings.NewReader("not-json"))
	d.create(w, r, ownerPrincipal())
	require.Equal(t, http.StatusBadRequest, w.Code)
	assert.Equal(t, "E_BAD_JSON", jsonField(t, w.Body.Bytes(), "error"))
}

func TestCreateUnknownTemplate(t *testing.T) {
	d, _ := newRouteDeps()
	w := httptest.NewRecorder()
	r := httptest.NewRequest("POST", "/api/v1/generations",
		strings.NewReader(`{"templateId":"nope","styleId":"storybook-warm"}`))
	d.create(w, r, ownerPrincipal())
	require.Equal(t, http.StatusBadRequest, w.Code)
	assert.Equal(t, "TEMPLATE_NOT_FOUND", jsonField(t, w.Body.Bytes(), "error"))
}

// styleId 可选契约的 202 断言在 integration_test.go（createTask 不带 styleId）——
// 单元 fake 的 Pool 为 nil，create 通过校验后即入 insertTask，无法在此到达。
func TestCreateQuotaExhausted(t *testing.T) {
	d, q := newRouteDeps()
	q.exhausted = true
	w := httptest.NewRecorder()
	r := httptest.NewRequest("POST", "/api/v1/generations",
		strings.NewReader(`{"templateId":"room_shell_B","styleId":"ocean"}`))
	d.create(w, r, ownerPrincipal())
	require.Equal(t, http.StatusPaymentRequired, w.Code, "§6：402 QUOTA_EXCEEDED")
	assert.Equal(t, "QUOTA_EXCEEDED", jsonField(t, w.Body.Bytes(), "error"))
}

func TestCreateBadWorkspaceIdentity(t *testing.T) {
	// 非 uuid 工作区 = 没走 workspace 中间件：500（与 task 域同口径），不触 quota。
	d, q := newRouteDeps()
	w := httptest.NewRecorder()
	r := httptest.NewRequest("POST", "/api/v1/generations",
		strings.NewReader(`{"templateId":"room_shell_B","styleId":"ocean"}`))
	d.create(w, r, &webx.Principal{WorkspaceID: "not-a-uuid", UserID: "u", Role: authz.RoleOwner})
	require.Equal(t, http.StatusInternalServerError, w.Code)
	assert.Empty(t, q.reserved)
}

func TestStickerPNGBadFileName(t *testing.T) {
	d, _ := newRouteDeps()
	// 文件名形状校验（§5.8 {face}-{idx}.png）：face 段兼容旧三面与图纸模式
	// sheet.ID（小写标识符+下划线，如 wall_left_furniture-01.png），故
	// 未知但形状合法的前缀（如 side-01.png）不再被正则拒绝——由落库查询
	// 兜底 404（同错误码，见集成测试）。
	for _, name := range []string{"Side-01.png", "left-1.png", "left-001.png", "left-01.jpg", "evil/../../etc.png"} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "/api/v1/generations/T1/stickers/"+name, nil)
		r.SetPathValue("id", "T1")
		r.SetPathValue("file", name)
		d.stickerPNG(w, r, ownerPrincipal())
		assert.Equal(t, http.StatusNotFound, w.Code, "file=%s", name)
		assert.Equal(t, "STICKER_NOT_FOUND", jsonField(t, w.Body.Bytes(), "error"), "file=%s", name)
	}
}

func TestGetBadWorkspaceIdentity(t *testing.T) {
	d, _ := newRouteDeps()
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/api/v1/generations/T1", nil)
	r.SetPathValue("id", "T1")
	d.get(w, r, &webx.Principal{WorkspaceID: "nope", UserID: "u"})
	assert.Equal(t, http.StatusInternalServerError, w.Code)
}

// ---- quota 结算决策（done/partial → Settle；failed/capped → Release）----

func TestSettleQuotaDecision(t *testing.T) {
	cases := []struct {
		status  string
		settle  bool
		release bool
	}{
		{StatusDone, true, false},
		{StatusPartial, true, false},
		{StatusFailed, false, true},
		{StatusCanceled, false, true},
	}
	for _, c := range cases {
		q := &quotaStub{}
		d := &Deps{Quota: q}
		require.NoError(t, d.settleQuota(context.Background(), "res-1", "T1", c.status))
		if c.settle {
			assert.Equal(t, []string{"res-1"}, q.settled, "status=%s", c.status)
			assert.Empty(t, q.released, "status=%s", c.status)
		} else {
			assert.Equal(t, []string{"res-1"}, q.released, "status=%s", c.status)
			assert.Empty(t, q.settled, "status=%s", c.status)
		}
	}
}

func TestSettleQuotaNilGuard(t *testing.T) {
	d := &Deps{}
	require.NoError(t, d.settleQuota(context.Background(), "", "T1", StatusDone))
	d = &Deps{Quota: &quotaStub{}}
	require.NoError(t, d.settleQuota(context.Background(), "", "T1", StatusDone), "无 reservation id 直接跳过")
}

// ---- POST 风格输入校验（docs/10 v2 §4；400 面在 quota/insert 之前，无需 DB）----

func TestCreateStyleValidation(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{"custom 缺 styleBrief", `{"templateId":"room_shell_B","styleId":"custom"}`},
		{"未知卡", `{"templateId":"room_shell_B","styleId":"vaporwave"}`},
		{"styleBrief 只属 custom", `{"templateId":"room_shell_B","styleId":"ocean","styleBrief":"赛博朋克"}`},
		{"styleBrief 超长", `{"templateId":"room_shell_B","styleId":"custom","styleBrief":"` + strings.Repeat("风", 201) + `"}`},
		{"brief 超长", `{"templateId":"room_shell_B","brief":"` + strings.Repeat("主", 201) + `"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d, q := newRouteDeps()
			w := httptest.NewRecorder()
			r := httptest.NewRequest("POST", "/api/v1/generations", strings.NewReader(tc.body))
			d.create(w, r, ownerPrincipal())
			require.Equal(t, http.StatusBadRequest, w.Code, "body=%s", w.Body.String())
			assert.Equal(t, "E_INVALID_STYLE", jsonField(t, w.Body.Bytes(), "error"))
			assert.Empty(t, q.reserved, "校验失败不触 quota")
		})
	}
	// 合法输入通过校验（后续在 quota 面失败，证明校验已放行）。
	d, q := newRouteDeps()
	q.exhausted = true
	w := httptest.NewRecorder()
	r := httptest.NewRequest("POST", "/api/v1/generations",
		strings.NewReader(`{"templateId":"room_shell_B","styleId":"custom","styleBrief":"赛博朋克","brief":"星际小屋"}`))
	d.create(w, r, ownerPrincipal())
	require.Equal(t, http.StatusPaymentRequired, w.Code, "合法 v2 输入应通过校验抵达 quota")
}

// ---- mux 级路由测试：authz 门 + 401/403/404 ----

func testAuthorizer() *authz.Authorizer {
	cat := authz.NewCatalog(authz.DefaultPerms()...)
	cat.Register(PermGenerationsRead, PermGenerationsCreate)
	roles := authz.DefaultRoles().Clone()
	roles.Grant(authz.RoleOwner, PermGenerationsRead, PermGenerationsCreate)
	roles.Grant(authz.RoleMember, PermGenerationsRead) // member 无 create → 403
	return authz.New(cat, roles)
}

func passthrough(h http.Handler) http.Handler { return h }

func injectPrincipal(p *webx.Principal) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(w, r.WithContext(webx.WithPrincipal(r.Context(), p)))
		})
	}
}

func testMux(principal *webx.Principal) (*webx.Mux, *quotaStub) {
	d, q := newRouteDeps()
	d.Authz = testAuthorizer()
	mux := webx.NewMux()
	Mount(mux, d, func(h http.Handler) http.Handler {
		return passthrough(injectPrincipal(principal)(h))
	})
	return mux, q
}

func TestRouteUnauthenticated(t *testing.T) {
	mux, _ := testMux(nil)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("POST", "/api/v1/generations",
		strings.NewReader(`{"templateId":"room_shell_B","styleId":"s"}`)))
	require.Equal(t, http.StatusUnauthorized, w.Code)
	assert.Equal(t, "E_UNAUTHENTICATED", jsonField(t, w.Body.Bytes(), "error"))
}

func TestRouteForbiddenForRoleWithoutCreate(t *testing.T) {
	p := ownerPrincipal()
	p.Role = authz.RoleMember
	mux, _ := testMux(p)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("POST", "/api/v1/generations",
		strings.NewReader(`{"templateId":"room_shell_B","styleId":"s"}`)))
	require.Equal(t, http.StatusForbidden, w.Code)
	assert.Equal(t, "E_FORBIDDEN", jsonField(t, w.Body.Bytes(), "error"))
}

func TestRouteOwnerReachesHandler(t *testing.T) {
	mux, _ := testMux(ownerPrincipal())
	// authz 门通过 → 进入 handler → 业务校验 400 TEMPLATE_NOT_FOUND（无需 DB）。
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("POST", "/api/v1/generations",
		strings.NewReader(`{"templateId":"ghost","styleId":"s"}`)))
	require.Equal(t, http.StatusBadRequest, w.Code)
	assert.Equal(t, "TEMPLATE_NOT_FOUND", jsonField(t, w.Body.Bytes(), "error"))
}

func TestRouteUnknownPath(t *testing.T) {
	mux, _ := testMux(ownerPrincipal())
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/generations", nil))
	assert.Equal(t, http.StatusMethodNotAllowed, w.Code,
		"GET 列表端点未注册（§6 只定义单任务 GET）；ServeMux 对已注册路径的异方法回 405")

	w2 := httptest.NewRecorder()
	mux.ServeHTTP(w2, httptest.NewRequest("GET", "/api/v1/nonexistent", nil))
	assert.Equal(t, http.StatusNotFound, w2.Code)
}

// TestRouteTemplatesRegistered 已随 GET /api/v1/templates 移交 theme 域删除
// （2026-11-10 模板真源迁 DB：端点契约测试归 internal/theme）。

// jsonField 提取响应体顶层字段（string）。
func jsonField(t *testing.T, body []byte, key string) string {
	t.Helper()
	var m map[string]any
	require.NoError(t, json.Unmarshal(body, &m))
	s, _ := m[key].(string)
	return s
}

// ---- Phase 2 主题绑定假件（契约 model.go「generations API 增补」/「管线回写」；
// 单元假件归本文件，integration_test.go 复用）----

// themeGuardStub 是 ThemeGuard 的内存假件（生产适配器 cmd/app themeGuard 的
// 同语义仿真：themeID → 归属工作区；未知/跨工作区拒绝）。记录调用轨迹供断言。
type themeGuardStub struct {
	owned map[string]string // themeID → wsID uuid 串
	calls []string          // "wsID|themeID" 轨迹
}

func (g *themeGuardStub) ValidateForGeneration(_ context.Context, wsID uuid.UUID, themeID string) error {
	g.calls = append(g.calls, wsID.String()+"|"+themeID)
	if owner, ok := g.owned[themeID]; !ok || owner != wsID.String() {
		return errors.New("theme not available for generation")
	}
	return nil
}

// themeDocSinkStub 是 ThemeDocSink 的内存假件：记录 (themeID, doc) 调用；
// err 非空时全部调用失败（best-effort 失败路径用）。
type themeDocSinkStub struct {
	calls []sinkCall
	err   error
}

type sinkCall struct {
	themeID string
	doc     []byte
}

func (s *themeDocSinkStub) SetProjectDoc(_ context.Context, themeID string, doc []byte) error {
	s.calls = append(s.calls, sinkCall{themeID: themeID, doc: doc})
	return s.err
}

// TestCreateThemeIdValidation：create 的 themeId 校验面（2026-11-10 Phase 2，
// 契约 E_INVALID_THEME）——nil guard + 非空 themeId = 装配缺口 500；guard 拒绝
// （未知/跨工作区）→ 400 E_INVALID_THEME 且不触 quota；guard 放行 → 抵达 quota
// （exhausted 402 作放行探针）且 guard 收到正确 (wsID, themeID)。
func TestCreateThemeIdValidation(t *testing.T) {
	wsID := uuid.MustParse(ownerPrincipal().WorkspaceID)

	// 装配缺口：nil guard + 非空 themeId → 500 防御（正常装配不出现）。
	d, q := newRouteDeps()
	w := httptest.NewRecorder()
	r := httptest.NewRequest("POST", "/api/v1/generations",
		strings.NewReader(`{"templateId":"room_shell_B","themeId":"thm-1"}`))
	d.create(w, r, ownerPrincipal())
	require.Equal(t, http.StatusInternalServerError, w.Code)
	assert.Empty(t, q.reserved, "guard 缺失不触 quota")

	// guard 拒绝：未知主题 → 400 E_INVALID_THEME，quota 未触。
	guard := &themeGuardStub{}
	d, q = newRouteDeps()
	d.ThemeGuard = guard
	w = httptest.NewRecorder()
	r = httptest.NewRequest("POST", "/api/v1/generations",
		strings.NewReader(`{"templateId":"room_shell_B","themeId":"ghost-theme"}`))
	d.create(w, r, ownerPrincipal())
	require.Equal(t, http.StatusBadRequest, w.Code)
	assert.Equal(t, "E_INVALID_THEME", jsonField(t, w.Body.Bytes(), "error"))
	assert.Empty(t, q.reserved, "guard 拒绝不触 quota")

	// 跨工作区：主题存在但属于别的工作区 → 同形 400（存在性/成因不泄露）。
	guard = &themeGuardStub{owned: map[string]string{"thm-1": "00000000-0000-0000-0000-000000000099"}}
	d, q = newRouteDeps()
	d.ThemeGuard = guard
	w = httptest.NewRecorder()
	r = httptest.NewRequest("POST", "/api/v1/generations",
		strings.NewReader(`{"templateId":"room_shell_B","themeId":"thm-1"}`))
	d.create(w, r, ownerPrincipal())
	require.Equal(t, http.StatusBadRequest, w.Code)
	assert.Equal(t, "E_INVALID_THEME", jsonField(t, w.Body.Bytes(), "error"))
	assert.Empty(t, q.reserved)

	// guard 放行：走到 quota（402 探针），guard 收到本工作区与 themeId。
	guard = &themeGuardStub{owned: map[string]string{"thm-1": wsID.String()}}
	d, q = newRouteDeps()
	d.ThemeGuard = guard
	q.exhausted = true
	w = httptest.NewRecorder()
	r = httptest.NewRequest("POST", "/api/v1/generations",
		strings.NewReader(`{"templateId":"room_shell_B","themeId":"thm-1"}`))
	d.create(w, r, ownerPrincipal())
	require.Equal(t, http.StatusPaymentRequired, w.Code, "guard 放行后抵达 quota")
	require.Len(t, guard.calls, 1)
	assert.Equal(t, wsID.String()+"|thm-1", guard.calls[0])

	// 空 themeId = 经典路径：不调 guard（guard 为 nil 也不 500），直抵 quota。
	d, q = newRouteDeps()
	q.exhausted = true
	w = httptest.NewRecorder()
	r = httptest.NewRequest("POST", "/api/v1/generations",
		strings.NewReader(`{"templateId":"room_shell_B"}`))
	d.create(w, r, ownerPrincipal())
	require.Equal(t, http.StatusPaymentRequired, w.Code, "空 themeId 走经典路径")
}
