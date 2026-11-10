package theme

// routes_test.go —— 端口/路由测试，全部无 DB（Store 是 model.go 接口：fake
// Store + fake ChatJSONer + quotaStub 照旧）。DB 集成面（迁移 1017 真库行为、
// RLS/GUC 通道）归 store_test（Agent A），这里不重复。
//
// 覆盖面：
//   - 公开三端点：形状（与旧 GET /api/v1/templates 逐字段一致）/可见性
//     （仅全局已发布）/404 THEME_NOT_FOUND/降级装配；
//   - 工作区四端点：CRUD happy path（fake store 记录写入 + status=review、
//     source=user）、空串 400、E_INVALID_INPUT（违禁词）400、E_THEME_LIMIT
//     上限 400、配额 402、未登录 401/无 create 权限 403、lazyGrant 周期断言、
//     Reserve/Settle/Release 轨迹与幂等键、跨工作区 404；
//   - 审核面三端点（admin）：AdminDTO 形状与 status 过滤（缺省 review）、
//     非法 status 400、详情 raw spec + prompts 装配（无 spec → 双 null）、
//     promote 成功投影/E_NO_PROJECT_DOC/404、401/403（member 无 themes:admin）；
//   - Registry：faces 解析、缓存命中、nil store 安全、可见性语义。

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/authz"
	"github.com/haozing/ploykit/platform/webx"
	"github.com/haozing/ploykit/quota"

	"myproduct/internal/providers/llm"
)

// ---- 假件 ----

// quotaStub 是 QuotaPort 的内存假件（记录调用轨迹供断言；照 sticker 测试同款）。
type quotaStub struct {
	exhausted bool
	granted   []string // lazyGrant refIDs
	reserved  []string // idem keys
	settled   []string // reservation ids
	released  []string // reservation ids
}

func (q *quotaStub) Grant(_ context.Context, _, _, _, refID string, _ int, _ time.Time) (bool, error) {
	q.granted = append(q.granted, refID)
	return true, nil
}

func (q *quotaStub) Reserve(_ context.Context, _, _ string, _ int64, idemKey string, _ ReserveOpts) (ReserveResult, error) {
	if q.exhausted {
		return ReserveResult{}, webx.NewError(429, quota.CodeQuotaExhausted,
			"quota exhausted for themes_monthly: available 0, want 1")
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

// fakeLLM 是 ChatJSONer 的最小假件：data 非空时把它 unmarshal 进 out
// （unmarshal 失败 = 模拟 LLM 输出非法 JSON，分析器按词表兜底契约处理）；
// err 非空时直接返回错误。
type fakeLLM struct {
	data string
	err  error
}

func (f *fakeLLM) ChatJSON(_ context.Context, _ llm.ChatRequest, out any) error {
	if f.err != nil {
		return f.err
	}
	return json.Unmarshal([]byte(f.data), out)
}

// fakeStore 是 Store 接口的内存假件：可见性语义照 model.go（公开 = 行
// workspace_id 为 nil 且 status=published）；count>0 时 CountByWorkspace
// 固定返回（E_THEME_LIMIT 分支注入）；getCalls 供 Registry 缓存命中断言；
// listStatusCalls 记录 ListByStatus 收到的过滤（审核面缺省 review 断言）。
type fakeStore struct {
	mu              sync.Mutex
	rows            map[string]Theme
	getCalls        int
	count           int
	listStatusCalls []Status
}

func newFakeStore(rows ...Theme) *fakeStore {
	m := make(map[string]Theme, len(rows))
	for _, r := range rows {
		m[r.ID] = r
	}
	return &fakeStore{rows: m}
}

// SeedBuiltin 幂等种入（ON CONFLICT (id) DO NOTHING 契约：已存在不改写）。
func (s *fakeStore) SeedBuiltin(_ context.Context, seeds []SeedTheme) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, sd := range seeds {
		if _, ok := s.rows[sd.ID]; ok {
			continue
		}
		s.rows[sd.ID] = Theme{
			ID: sd.ID, Name: sd.Name,
			Source: SourceBuiltin, Status: StatusPublished,
			Manifest: sd.Manifest, ProjectDoc: sd.ProjectDoc,
		}
	}
	return nil
}

// Get 裸取（无可见性过滤——Registry.Get 的管线语义依赖这一点）。
func (s *fakeStore) Get(_ context.Context, id string) (Theme, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.getCalls++
	t, ok := s.rows[id]
	if !ok {
		return Theme{}, ErrNotFound
	}
	return t, nil
}

func (s *fakeStore) ListPublished(_ context.Context) ([]Theme, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Theme{}
	for _, t := range s.rows {
		if t.WorkspaceID == nil && t.Status == StatusPublished {
			out = append(out, t)
		}
	}
	sort.Slice(out, func(i, j int) bool { // created_at ASC（平局按 id 定序）
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.Before(out[j].CreatedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// GetPublic 当且仅当（workspace_id IS NULL AND status='published'）。
func (s *fakeStore) GetPublic(_ context.Context, id string) (Theme, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.rows[id]
	if !ok || t.WorkspaceID != nil || t.Status != StatusPublished {
		return Theme{}, ErrNotFound
	}
	return t, nil
}

func (s *fakeStore) ListByWorkspace(_ context.Context, ws uuid.UUID) ([]Theme, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Theme{}
	for _, t := range s.rows {
		if t.WorkspaceID != nil && *t.WorkspaceID == ws {
			out = append(out, t)
		}
	}
	sort.Slice(out, func(i, j int) bool { // 新主题在前（created_at DESC）
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.After(out[j].CreatedAt)
		}
		return out[i].ID > out[j].ID
	})
	return out, nil
}

func (s *fakeStore) GetForWorkspace(_ context.Context, ws uuid.UUID, id string) (Theme, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.rows[id]
	if !ok || t.WorkspaceID == nil || *t.WorkspaceID != ws {
		return Theme{}, ErrNotFound
	}
	return t, nil
}

// CreateUserTheme 记录写入并回填 created_at/updated_at（照 DB RETURNING now()
// 契约）；工作区归属以实参为准（不信任调用方填的 WorkspaceID）。
func (s *fakeStore) CreateUserTheme(_ context.Context, ws uuid.UUID, t *Theme) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	w := ws
	t.WorkspaceID = &w
	now := time.Now().UTC()
	t.CreatedAt, t.UpdatedAt = now, now
	s.rows[t.ID] = *t
	return nil
}

func (s *fakeStore) DeleteForWorkspace(_ context.Context, ws uuid.UUID, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.rows[id]
	if !ok || t.WorkspaceID == nil || *t.WorkspaceID != ws {
		return ErrNotFound
	}
	delete(s.rows, id)
	return nil
}

// CountByWorkspace 统计存量；count>0 时注入固定值（上限分支测试）。
func (s *fakeStore) CountByWorkspace(_ context.Context, ws uuid.UUID) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.count > 0 {
		return s.count, nil
	}
	n := 0
	for _, t := range s.rows {
		if t.WorkspaceID != nil && *t.WorkspaceID == ws {
			n++
		}
	}
	return n, nil
}

// ---- Phase 2 三方法（审核面/管线回写；语义照 model.go 契约） ----

// SetProjectDoc 回写编辑器文档（行不存在 → ErrNotFound）；写后行内
// project_doc 供 promote 闭环用。
func (s *fakeStore) SetProjectDoc(_ context.Context, id string, doc json.RawMessage) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.rows[id]
	if !ok {
		return ErrNotFound
	}
	t.ProjectDoc = doc
	s.rows[id] = t
	return nil
}

// ListByStatus 按状态过滤（updated_at DESC，平局按 id 定序）；过滤值记录进
// listStatusCalls 供路由层缺省值/传递断言。
func (s *fakeStore) ListByStatus(_ context.Context, status Status) ([]Theme, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.listStatusCalls = append(s.listStatusCalls, status)
	out := []Theme{}
	for _, t := range s.rows {
		if t.Status == status {
			out = append(out, t)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].UpdatedAt.Equal(out[j].UpdatedAt) {
			return out[i].UpdatedAt.After(out[j].UpdatedAt)
		}
		return out[i].ID > out[j].ID
	})
	return out, nil
}

// Promote 晋升：project_doc 缺失 → ErrNoProjectDoc；行不存在 → ErrNotFound；
// 否则 status='published' + workspace_id=NULL（幂等：已发布的再 promote 是
// no-op 成功，投影不变）。
func (s *fakeStore) Promote(_ context.Context, id string) (Theme, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.rows[id]
	if !ok {
		return Theme{}, ErrNotFound
	}
	if len(t.ProjectDoc) == 0 {
		return Theme{}, ErrNoProjectDoc
	}
	t.Status = StatusPublished
	t.WorkspaceID = nil
	s.rows[id] = t
	return t, nil
}

// ---- 测试常量与挂载设施 ----

const (
	testWsA   = "0b14e39b-6a2d-4a7d-b2d3-59f3d8e16a01"
	testUserA = "8a2f6c1e-90ab-4c3e-a1b2-3c4d5e6f7a8b"
	testWsB   = "7c3d5e2f-a1b2-4c3d-8d4e-5f6a7b8c9d0e"
	testUserB = "9d4f7a3b-c2d3-4e5f-8f6a-7b8c9d0e1f2a"
)

// testFaceNames 是固定三面名（与 sticker.FaceNames 同值；theme 域不重复导出）。
var testFaceNames = [3]string{"left", "right", "floor"}

// builtinSeed 是公开面测试的内置模板种子（template.json 形状的 manifest，
// faces 三面齐全 + previewUrl——与 assets 真实种子同构）。
func builtinSeed(id string, createdAt time.Time) (Theme, SeedTheme) {
	manifest := json.RawMessage(`{"id":"` + id + `","name":"` + id + ` shell","` +
		`previewUrl":"/templates/` + id + `/preview.png","` +
		`faces":{"left":{"slots":54},"right":{"slots":54},"floor":{"slots":54}}}`)
	doc := json.RawMessage(`{"background":{"image":"/templates/` + id + `/bg.png"},"points":{"p1":{"x":0,"y":0}}}`)
	th := Theme{
		ID: id, Name: id + " shell",
		Source: SourceBuiltin, Status: StatusPublished,
		Manifest: manifest, ProjectDoc: doc,
		CreatedAt: createdAt, UpdatedAt: createdAt,
	}
	return th, SeedTheme{ID: id, Name: th.Name, Manifest: manifest, ProjectDoc: doc}
}

func ownerPrincipal() *webx.Principal {
	return &webx.Principal{
		WorkspaceID: testWsA,
		UserID:      testUserA,
		Role:        authz.RoleOwner,
	}
}

// adminPrincipal 是审核面专用身份：平台管理员（IsPlatformAdmin）——admin
// 三端点挂 adminhttp.PlatformAdminGuard 身份级门（2026-11-10 e2e 修正：
// workspace 角色门既不可用——无 wsMW 无 role 投影——也不该用，个人 Owner
// ≠ 运营权），工作区字段仅保持 principal 形状完整。
func adminPrincipal() *webx.Principal {
	p := ownerPrincipal()
	p.IsPlatformAdmin = true
	return p
}

// jsonField 提取响应体顶层字段（string；works/projects routes_test 同款）。
func jsonField(t *testing.T, body []byte, key string) string {
	t.Helper()
	var m map[string]any
	require.NoError(t, json.Unmarshal(body, &m))
	s, _ := m[key].(string)
	return s
}

// decodeMap 解析 JSON 响应体（projects integration 同款）。
func decodeMap(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var m map[string]any
	require.NoError(t, json.Unmarshal(body, &m), "body=%s", body)
	return m
}

// mapKeys 提取对象的键集（DTO 字段形状断言用）。
func mapKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// testAuthorizer 镜像 main.go 的真实授权面，但 member 只授 read——故意收窄
// 以覆盖 403 路径（sticker routes_test 同款口径；生产 member 有 create）。
// 审核面不在此表：admin 三端点挂 PlatformAdminGuard 身份级门（非 authz 角色）。
func testAuthorizer() *authz.Authorizer {
	cat := authz.NewCatalog(authz.DefaultPerms()...)
	cat.Register(PermThemesRead, PermThemesCreate)
	roles := authz.DefaultRoles().Clone()
	roles.Grant(authz.RoleOwner, PermThemesRead, PermThemesCreate)
	roles.Grant(authz.RoleAdmin, PermThemesRead, PermThemesCreate)
	roles.Grant(authz.RoleMember, PermThemesRead) // member 无 create → 403
	return authz.New(cat, roles)
}

func injectPrincipal(p *webx.Principal) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(w, r.WithContext(webx.WithPrincipal(r.Context(), p)))
		})
	}
}

// routeHarness 是路由层测试环境：共享的 fake store / 配额桩 / Deps + 挂好
// wsMW（注入身份）的 A/B 两个 mux（跨工作区 404 用 B 面）。
type routeHarness struct {
	fs   *fakeStore
	q    *quotaStub
	deps *Deps
	muxA *webx.Mux
	muxB *webx.Mux
}

func newHarness(t *testing.T, chat ChatJSONer) *routeHarness {
	t.Helper()
	fs := newFakeStore()
	q := &quotaStub{}
	deps := &Deps{
		Store:    fs,
		Registry: NewRegistry(fs),
		Authz:    testAuthorizer(),
		LLM:      chat,
		Quota:    q,
	}
	mkMux := func(wsID, userID, role string) *webx.Mux {
		p := &webx.Principal{WorkspaceID: wsID, UserID: userID, Role: role, Source: webx.SourceSession}
		mux := webx.NewMux()
		Mount(mux, deps, func(h http.Handler) http.Handler { return injectPrincipal(p)(h) })
		return mux
	}
	return &routeHarness{
		fs: fs, q: q, deps: deps,
		muxA: mkMux(testWsA, testUserA, authz.RoleOwner),
		muxB: mkMux(testWsB, testUserB, authz.RoleOwner),
	}
}

func newDefaultHarness(t *testing.T) *routeHarness {
	// LLM nil = DeepSeek 未配置：分析走词表兜底（ChatJSONer 契约，不报错）。
	return newHarness(t, nil)
}

// doJSON 走完整 mux 链（路由 + wsMW 注入 + handler）。收 http.Handler（而非
// *webx.Mux）以便审核面测试把 principal 注入器包在整个 mux 外层（模拟生产
// 全局 webx.Authenticate——admin 端点不挂 wsMW，身份只能来自全局链）。
func doJSON(t *testing.T, h http.Handler, method, target, body string) *httptest.ResponseRecorder {
	t.Helper()
	var r *http.Request
	if body == "" {
		r = httptest.NewRequest(method, target, nil)
	} else {
		r = httptest.NewRequest(method, target, strings.NewReader(body))
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

// ---- 公开三端点 ----

// TestPublicTemplatesList：GET /api/v1/templates 匿名可读（不挂 wsMW/authz），
// 输出与旧 sticker templateListDTO 逐字段一致（id/name/previewUrl/faces），
// Manifest 不出 HTTP 面。
func TestPublicTemplatesList(t *testing.T) {
	h := newDefaultHarness(t)
	_, sa := builtinSeed("room_shell_A", time.Now().Add(-2*time.Hour))
	_, sb := builtinSeed("room_shell_B", time.Now().Add(-1*time.Hour))
	require.NoError(t, h.fs.SeedBuiltin(context.Background(), []SeedTheme{sb, sa}))

	w := doJSON(t, h.muxA, "GET", "/api/v1/templates", "") // 公开面：走 A 的 mux 与匿名等价（无 principal 依赖）
	require.Equal(t, http.StatusOK, w.Code, "body=%s", w.Body.String())
	var body struct {
		Templates []map[string]any `json:"templates"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	require.Len(t, body.Templates, 2, "created_at ASC：%v", body.Templates)
	assert.Equal(t, "room_shell_A", body.Templates[0]["id"])
	assert.Equal(t, "room_shell_B", body.Templates[1]["id"])

	first := body.Templates[0]
	assert.Equal(t, []string{"faces", "id", "name", "previewUrl"}, mapKeys(first),
		"与旧 templateListDTO 逐字段一致")
	assert.Equal(t, "/templates/room_shell_A/preview.png", first["previewUrl"])
	faces, ok := first["faces"].(map[string]any)
	require.True(t, ok, "faces 是对象（body=%s）", w.Body.String())
	require.Len(t, faces, 3)
	for _, face := range testFaceNames {
		fc, ok := faces[face].(map[string]any)
		require.True(t, ok, "faces.%s 存在", face)
		assert.Equal(t, float64(54), fc["slots"], "faces.%s.slots=54", face)
	}
}

// TestPublicTemplateDetail：GET /api/v1/templates/{id} 只放行全局已发布行
// （Store.GetPublic 语义）；未发布/用户私有/不存在 404 同形 THEME_NOT_FOUND。
func TestPublicTemplateDetail(t *testing.T) {
	h := newDefaultHarness(t)
	th, sd := builtinSeed("room_shell_A", time.Now())
	require.NoError(t, h.fs.SeedBuiltin(context.Background(), []SeedTheme{sd}))

	// ws=nil 的草稿行：全局存在但未发布 → 公开详情 404。
	draft := th
	draft.ID = "draft_shell"
	draft.Status = StatusDraft
	h.fs.mu.Lock()
	h.fs.rows["draft_shell"] = draft
	h.fs.mu.Unlock()

	// 用户私有行（workspace 归属 + review）也 404：公开面不串私有数据。
	private := Theme{ID: "user_theme_1", Source: SourceUser, Status: StatusReview, Name: "私有"}
	wsID := uuid.MustParse(testWsA)
	require.NoError(t, h.fs.CreateUserTheme(context.Background(), wsID, &private))

	w := doJSON(t, h.muxA, "GET", "/api/v1/templates/room_shell_A", "")
	require.Equal(t, http.StatusOK, w.Code, "body=%s", w.Body.String())
	tpl := decodeMap(t, w.Body.Bytes())["template"].(map[string]any)
	assert.Equal(t, []string{"faces", "id", "name", "previewUrl"}, mapKeys(tpl),
		"详情与列表同形状（Template JSON 不含 Manifest）")

	for _, tc := range []struct{ name, id string }{
		{"不存在", "no_such_template"},
		{"草稿不可见", "draft_shell"},
		{"用户私有行不可见", "user_theme_1"},
	} {
		w := doJSON(t, h.muxA, "GET", "/api/v1/templates/"+tc.id, "")
		require.Equal(t, http.StatusNotFound, w.Code, tc.name)
		assert.Equal(t, "THEME_NOT_FOUND", jsonField(t, w.Body.Bytes(), "error"), tc.name)
	}
}

// TestPublicTemplateProjectDoc：GET /api/v1/templates/{id}/project_doc 返回
// ProjectDoc 原文（application/json）；不可见 → 404。
func TestPublicTemplateProjectDoc(t *testing.T) {
	h := newDefaultHarness(t)
	th, sd := builtinSeed("room_shell_A", time.Now())
	require.NoError(t, h.fs.SeedBuiltin(context.Background(), []SeedTheme{sd}))

	// ws=nil 的草稿行：project_doc 对公开面不可见。
	draft := th
	draft.ID = "draft_shell"
	draft.Status = StatusDraft
	h.fs.mu.Lock()
	h.fs.rows["draft_shell"] = draft
	h.fs.mu.Unlock()

	w := doJSON(t, h.muxA, "GET", "/api/v1/templates/room_shell_A/project_doc", "")
	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "application/json", w.Header().Get("Content-Type"))
	assert.JSONEq(t, string(sd.ProjectDoc), w.Body.String(), "原文逐字节语义一致")

	w = doJSON(t, h.muxA, "GET", "/api/v1/templates/draft_shell/project_doc", "")
	require.Equal(t, http.StatusNotFound, w.Code)
	w = doJSON(t, h.muxA, "GET", "/api/v1/templates/nope/project_doc", "")
	require.Equal(t, http.StatusNotFound, w.Code)
	assert.Equal(t, "THEME_NOT_FOUND", jsonField(t, w.Body.Bytes(), "error"))
}

// TestPublicDegraded：零值 Deps（无 Store/Registry）——公开读降级空态/404
// 而非 500（校验面在触达装配之前完成）。
func TestPublicDegraded(t *testing.T) {
	mux := webx.NewMux()
	Mount(mux, &Deps{}, func(h http.Handler) http.Handler { return h })

	w := doJSON(t, mux, "GET", "/api/v1/templates", "")
	require.Equal(t, http.StatusOK, w.Code)
	assert.Empty(t, decodeMap(t, w.Body.Bytes())["templates"], "降级为空列表")

	w = doJSON(t, mux, "GET", "/api/v1/templates/room_shell_A", "")
	require.Equal(t, http.StatusNotFound, w.Code)
	w = doJSON(t, mux, "GET", "/api/v1/templates/room_shell_A/project_doc", "")
	require.Equal(t, http.StatusNotFound, w.Code)
}

// ---- Registry 单元面 ----

// TestRegistryFacesParseAndCache：faces/previewUrl 从 Manifest（template.json
// 形状）解析；Get 二次命中缓存（store.Get 只调一次）；含未发布行（管线语义
// 无可见性过滤）；nil store 安全。
func TestRegistryFacesParseAndCache(t *testing.T) {
	_, seed := builtinSeed("room_shell_A", time.Now())
	fs := newFakeStore()
	require.NoError(t, fs.SeedBuiltin(context.Background(), []SeedTheme{seed}))
	r := NewRegistry(fs)

	tpl, ok := r.Get("room_shell_A")
	require.True(t, ok)
	assert.Equal(t, "room_shell_A", tpl.ID)
	assert.Equal(t, "room_shell_A shell", tpl.Name)
	assert.Equal(t, "/templates/room_shell_A/preview.png", tpl.PreviewURL)
	require.Len(t, tpl.Faces, 3)
	for _, face := range testFaceNames {
		assert.Equal(t, 54, tpl.Faces[face].Slots, "faces.%s.slots", face)
	}
	require.NotEmpty(t, tpl.Manifest, "管线消费字段保留原文")

	_, ok = r.Get("room_shell_A")
	require.True(t, ok, "二次 Get 命中缓存")
	assert.Equal(t, 1, fs.getCalls, "缓存命中后不再触达 store")

	_, ok = r.Get("nope")
	require.False(t, ok, "未命中 (Template{}, false)")

	// 未发布行 Get 可见（Get 任意行，含未发布——管线/装配内部用，不做
	// 可见性过滤；直接入行绕过 SeedBuiltin 的 published 语义）。
	fs.mu.Lock()
	fs.rows["draft_shell"] = Theme{ID: "draft_shell", Source: SourceBuiltin,
		Status: StatusDraft, Name: "草稿", Manifest: seed.Manifest}
	fs.mu.Unlock()

	got, ok := r.Get("draft_shell")
	require.True(t, ok, "Get 不做可见性过滤")
	assert.Equal(t, "draft_shell", got.ID)

	// nil store 空壳安全。
	empty := NewRegistry(nil)
	_, ok = empty.Get("room_shell_A")
	assert.False(t, ok)
	assert.Empty(t, empty.List())
	raw, ok := empty.ProjectDocRaw("room_shell_A")
	assert.False(t, ok)
	assert.Nil(t, raw)
}

// TestRegistryListAndProjectDocVisibility：List=ListPublished 投影（created_at
// ASC，只含全局已发布）；ProjectDocRaw 只放行全局已发布行。
func TestRegistryListAndProjectDocVisibility(t *testing.T) {
	a, seedA := builtinSeed("room_shell_A", time.Now().Add(-2*time.Hour))
	_, seedB := builtinSeed("room_shell_B", time.Now().Add(-1*time.Hour))
	fs := newFakeStore()
	require.NoError(t, fs.SeedBuiltin(context.Background(), []SeedTheme{seedB, seedA}))

	draft := a
	draft.ID = "draft_shell"
	draft.Status = StatusDraft
	fs.mu.Lock()
	fs.rows["draft_shell"] = draft // ws=nil 的草稿：List 不含
	fs.mu.Unlock()

	r := NewRegistry(fs)
	list := r.List()
	require.Len(t, list, 2)
	assert.Equal(t, "room_shell_A", list[0].ID, "created_at ASC")
	assert.Equal(t, "room_shell_B", list[1].ID)

	raw, ok := r.ProjectDocRaw("room_shell_A")
	require.True(t, ok)
	assert.JSONEq(t, string(seedA.ProjectDoc), string(raw))

	_, ok = r.ProjectDocRaw("draft_shell")
	assert.False(t, ok, "草稿不可见")

	_, ok = r.ProjectDocRaw("nope")
	assert.False(t, ok)

	// 可见但 project_doc 为空（坏种子）→ 不可用，404 优于 200 空体。
	fs.mu.Lock()
	noDoc := fs.rows["room_shell_B"]
	noDoc.ProjectDoc = nil
	fs.rows["room_shell_B"] = noDoc
	fs.mu.Unlock()
	_, ok = r.ProjectDocRaw("room_shell_B")
	assert.False(t, ok)
}

// TestRegistryBadManifest：坏 manifest（非法 JSON / 缺 faces）零值兜底——
// faces 恒非 nil（JSON {} 而非 null），不 panic、不拒绝投影。
func TestRegistryBadManifest(t *testing.T) {
	fs := newFakeStore(Theme{ID: "broken", Name: "坏种子", Source: SourceBuiltin,
		Status: StatusPublished, Manifest: json.RawMessage(`{not-json`)})
	r := NewRegistry(fs)
	tpl, ok := r.Get("broken")
	require.True(t, ok)
	require.NotNil(t, tpl.Faces)
	assert.Empty(t, tpl.Faces)
	assert.Empty(t, tpl.PreviewURL)
}

// ---- 工作区四端点：认证/授权 ----

// TestAllEndpointsRequireAuth：四个工作区端点都是登录面——匿名一律 401
// E_UNAUTHENTICATED；公开模板面同 mux 匿名可读（200），证明公开端点不挂
// wsMW/authz。
func TestAllEndpointsRequireAuth(t *testing.T) {
	h := newDefaultHarness(t)
	mux := webx.NewMux()
	Mount(mux, h.deps, func(h http.Handler) http.Handler { return injectPrincipal(nil)(h) })
	id := "3f2b8c1e-1111-4111-8111-111111111111"
	for _, tc := range []struct{ method, path, body string }{
		{"POST", "/api/v1/themes", `{"sourceText":"温暖的木屋"}`},
		{"GET", "/api/v1/themes", ""},
		{"GET", "/api/v1/themes/" + id, ""},
		{"DELETE", "/api/v1/themes/" + id, ""},
	} {
		w := doJSON(t, mux, tc.method, tc.path, tc.body)
		require.Equal(t, http.StatusUnauthorized, w.Code, "%s %s", tc.method, tc.path)
		assert.Equal(t, "E_UNAUTHENTICATED", jsonField(t, w.Body.Bytes(), "error"), "%s %s", tc.method, tc.path)
	}

	// 公开三端点匿名可读（同一 mux：无 wsMW 注入、无 authz 门）。
	w := doJSON(t, mux, "GET", "/api/v1/templates", "")
	require.Equal(t, http.StatusOK, w.Code)
	w = doJSON(t, mux, "GET", "/api/v1/templates/room_shell_A", "")
	require.Equal(t, http.StatusNotFound, w.Code, "空库 404（而非 401）")
	w = doJSON(t, mux, "GET", "/api/v1/templates/room_shell_A/project_doc", "")
	require.Equal(t, http.StatusNotFound, w.Code, "空库 404（而非 401）")
}

// TestRouteForbiddenForRoleWithoutCreate：member 无 create 权限 → 403
// E_FORBIDDEN（POST 专有；read 端点 member 可过）。
func TestRouteForbiddenForRoleWithoutCreate(t *testing.T) {
	h := newDefaultHarness(t)
	member := &webx.Principal{WorkspaceID: testWsA, UserID: testUserA, Role: authz.RoleMember}
	mux := webx.NewMux()
	Mount(mux, h.deps, func(h http.Handler) http.Handler { return injectPrincipal(member)(h) })

	w := doJSON(t, mux, "POST", "/api/v1/themes", `{"sourceText":"温暖的木屋"}`)
	require.Equal(t, http.StatusForbidden, w.Code)
	assert.Equal(t, "E_FORBIDDEN", jsonField(t, w.Body.Bytes(), "error"))
	assert.Empty(t, h.q.reserved, "权限拒绝不预扣配额")
}

// ---- 工作区四端点：输入与配额闸门 ----

// TestCreateEmptyInput：空串/纯空白输入 400 E_INVALID_INPUT（路由预检先于
// 配额与分析器；AnalyzeTheme 内部闸门对空串是同码同形，双闸兜底）。
func TestCreateEmptyInput(t *testing.T) {
	for name, body := range map[string]string{
		"空对象":    `{}`,
		"空串":     `{"sourceText":""}`,
		"纯空白":    `{"sourceText":"   \n\t "}`,
		"未知字段":   `{"sourceText":"x","extra":1}`,
		"坏 JSON": `not-json`,
	} {
		t.Run(name, func(t *testing.T) {
			h := newDefaultHarness(t)
			w := doJSON(t, h.muxA, "POST", "/api/v1/themes", body)
			require.Equal(t, http.StatusBadRequest, w.Code, "body=%s", w.Body.String())
			code := jsonField(t, w.Body.Bytes(), "error")
			if name == "坏 JSON" || name == "未知字段" {
				assert.Equal(t, "E_BAD_JSON", code)
			} else {
				assert.Equal(t, "E_INVALID_INPUT", code)
			}
			assert.Empty(t, h.q.reserved, "垃圾输入不预扣配额")
			assert.Empty(t, h.q.granted, "垃圾输入不发 lazyGrant")
		})
	}
}

// TestCreateBannedInput：违禁词（IP 词表）在 AnalyzeTheme 输入闸门 → 400
// E_INVALID_INPUT；预扣已发生 → 返还轨迹完整；无落库。
func TestCreateBannedInput(t *testing.T) {
	h := newDefaultHarness(t)
	w := doJSON(t, h.muxA, "POST", "/api/v1/themes", `{"sourceText":"a disney castle theme"}`)
	require.Equal(t, http.StatusBadRequest, w.Code, "body=%s", w.Body.String())
	assert.Equal(t, "E_INVALID_INPUT", jsonField(t, w.Body.Bytes(), "error"))

	require.Len(t, h.q.reserved, 1, "违禁在预扣之后才判定（分析器输入闸门）")
	require.Len(t, h.q.released, 1, "失败路径返还预留")
	assert.Equal(t, "res-"+h.q.reserved[0], h.q.released[0])
	assert.Empty(t, h.q.settled, "失败不结算")
	w = doJSON(t, h.muxA, "GET", "/api/v1/themes", "")
	assert.Empty(t, decodeMap(t, w.Body.Bytes())["themes"], "违禁输入不落库")
}

// TestCreateDegradedNoStore：合法输入但 Store 未装配 → 500；配额在 Store
// 检查之后，未被触碰（projects create 契约同款：写面无降级空态）。
func TestCreateDegradedNoStore(t *testing.T) {
	d := &Deps{Authz: testAuthorizer(), Quota: &quotaStub{}}
	w := httptest.NewRecorder()
	r := httptest.NewRequest("POST", "/api/v1/themes",
		strings.NewReader(`{"sourceText":"温暖的木屋"}`))
	d.create(w, r, ownerPrincipal())
	require.Equal(t, http.StatusInternalServerError, w.Code)
	assert.Empty(t, d.Quota.(*quotaStub).reserved, "无 store 不预扣配额")
	assert.Empty(t, d.Quota.(*quotaStub).granted, "无 store 不发 lazyGrant")
}

// TestCreateThemeLimit：存量 ≥ MaxThemesPerWS → 400 E_THEME_LIMIT（在
// lazyGrant/配额预扣之前拒绝，不消耗额度）。
func TestCreateThemeLimit(t *testing.T) {
	h := newDefaultHarness(t)
	h.fs.count = MaxThemesPerWS

	w := doJSON(t, h.muxA, "POST", "/api/v1/themes", `{"sourceText":"第 51 个主题"}`)
	require.Equal(t, http.StatusBadRequest, w.Code, "body=%s", w.Body.String())
	assert.Equal(t, "E_THEME_LIMIT", jsonField(t, w.Body.Bytes(), "error"))
	assert.Empty(t, h.q.granted, "超限拒绝不发 lazyGrant")
	assert.Empty(t, h.q.reserved, "超限拒绝不预扣配额")
}

// TestCreateQuotaExhausted：配额耗尽 → 402 QUOTA_EXCEEDED，无主题落库、
// 无返还轨迹（根本没有预扣成功）；lazyGrant 已发出（授予在预扣之前）。
func TestCreateQuotaExhausted(t *testing.T) {
	h := newDefaultHarness(t)
	h.q.exhausted = true

	w := doJSON(t, h.muxA, "POST", "/api/v1/themes", `{"sourceText":"一个主题"}`)
	require.Equal(t, http.StatusPaymentRequired, w.Code, "body=%s", w.Body.String())
	assert.Equal(t, "QUOTA_EXCEEDED", jsonField(t, w.Body.Bytes(), "error"))
	require.Len(t, h.q.granted, 1, "lazyGrant 在 Reserve 之前")
	assert.Empty(t, h.q.reserved)
	assert.Empty(t, h.q.released)
	w = doJSON(t, h.muxA, "GET", "/api/v1/themes", "")
	assert.Empty(t, decodeMap(t, w.Body.Bytes())["themes"], "配额拒绝不落库")
}

// ---- 工作区四端点：CRUD happy path ----

// TestThemeCRUDFlow：nil LLM（词表兜底）全链——POST 201（fallback spec、
// status=review/source=user）→ lazyGrant 周期断言 → 列表（DTO 形状）→ 详情
// （prompts 装配）→ DELETE 204 → 详情 404 → 列表归零。配额结算轨迹同步断言。
func TestThemeCRUDFlow(t *testing.T) {
	h := newDefaultHarness(t)

	w := doJSON(t, h.muxA, "POST", "/api/v1/themes", `{"sourceText":"一个温暖的姜饼小屋主题"}`)
	require.Equal(t, http.StatusCreated, w.Code, "body=%s", w.Body.String())
	created := decodeMap(t, w.Body.Bytes())
	th, ok := created["theme"].(map[string]any)
	require.True(t, ok, "响应含 theme 对象")
	assert.Equal(t, []string{"createdAt", "id", "name", "sourceText", "spec", "updatedAt"},
		mapKeys(th), "DTO 字段形状不变")
	id, _ := th["id"].(string)
	require.NotEmpty(t, id)
	assert.Equal(t, "一个温暖的姜饼小屋主题", th["sourceText"])
	// lazyGrant：Reserve 之前按月惰性授予，refID 以当期 Period 收尾（新月自动续发）。
	require.Len(t, h.q.granted, 1, "创建前先补发当期 allowance")
	assert.True(t, strings.HasSuffix(h.q.granted[0], ":"+quota.Period(time.Now().UTC())),
		"refID 以 period 收尾: %s", h.q.granted[0])
	assert.Equal(t, testWsA+":"+QuotaKeyThemes+":"+quota.Period(time.Now().UTC()),
		h.q.granted[0], "refID = ws:key:period（幂等键契约）")
	assert.NotEmpty(t, th["createdAt"])
	assert.NotEmpty(t, th["name"], "兜底 spec 也有展示名")
	spec, ok := th["spec"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, true, spec["fallback"], "nil LLM → 词表兜底标记")
	// 预扣 → 成功即结算，无悬挂预留；幂等键 = themeID。
	require.Len(t, h.q.reserved, 1)
	assert.Equal(t, id, h.q.reserved[0], "Reserve 幂等键 = themeID")
	require.Len(t, h.q.settled, 1, "创建成功即结算")
	assert.Equal(t, "res-"+id, h.q.settled[0], "Settle 作用于该预留")
	assert.Empty(t, h.q.released)

	// fake store 记录的写入形状：status=review、source=user、归属当期工作区、
	// spec JSON 与 DTO 往返一致。
	row, err := h.fs.GetForWorkspace(context.Background(), uuid.MustParse(testWsA), id)
	require.NoError(t, err)
	assert.Equal(t, StatusReview, row.Status, "用户主题 status=review")
	assert.Equal(t, SourceUser, row.Source, "用户主题 source=user")
	require.NotNil(t, row.WorkspaceID)
	assert.Equal(t, testWsA, row.WorkspaceID.String())

	// 列表：轻列表（themes 数组，DTO 无 prompts）。
	w = doJSON(t, h.muxA, "GET", "/api/v1/themes", "")
	require.Equal(t, http.StatusOK, w.Code)
	lst := decodeMap(t, w.Body.Bytes())
	entries, ok := lst["themes"].([]any)
	require.True(t, ok)
	require.Len(t, entries, 1)
	assert.NotContains(t, entries[0], "prompts", "轻列表不含 prompts")

	// 详情：DTO + prompts（背景段 + 5 张图纸，每张 prompt 非空）+ 私有缓存头。
	w = doJSON(t, h.muxA, "GET", "/api/v1/themes/"+id, "")
	require.Equal(t, http.StatusOK, w.Code)
	detail := decodeMap(t, w.Body.Bytes())
	assert.Equal(t, []string{"prompts", "theme"}, mapKeys(detail))
	thDetail, ok := detail["theme"].(map[string]any)
	require.True(t, ok, "详情含 theme 对象")
	assert.Equal(t, id, thDetail["id"])
	pr, ok := detail["prompts"].(map[string]any)
	require.True(t, ok, "详情含 prompts（body=%s）", w.Body.String())
	assert.NotEmpty(t, pr["background"], "背景 t2i prompt 非空")
	sheets, ok := pr["sheets"].([]any)
	require.True(t, ok)
	assert.Len(t, sheets, SheetCount, "五张图纸 prompt")
	for _, s := range sheets {
		assert.NotEmpty(t, s.(map[string]any)["prompt"], "每张图纸 prompt 非空")
	}
	assert.Equal(t, "private, no-store", w.Header().Get("Cache-Control"), "云私有数据防串户")

	// DELETE：204；随后详情 404、列表归零。
	w = doJSON(t, h.muxA, "DELETE", "/api/v1/themes/"+id, "")
	require.Equal(t, http.StatusNoContent, w.Code)
	w = doJSON(t, h.muxA, "GET", "/api/v1/themes/"+id, "")
	require.Equal(t, http.StatusNotFound, w.Code)
	assert.Equal(t, "THEME_NOT_FOUND", jsonField(t, w.Body.Bytes(), "error"))
	w = doJSON(t, h.muxA, "GET", "/api/v1/themes", "")
	require.Equal(t, http.StatusOK, w.Code)
	assert.Empty(t, decodeMap(t, w.Body.Bytes())["themes"])
}

// TestListDegradedEmpty：无 store 列表回空态而非 500（前端列表页有自己的
// 空态；projects list 降级契约同构）。
func TestListDegradedEmpty(t *testing.T) {
	mux := webx.NewMux()
	Mount(mux, &Deps{Authz: testAuthorizer()}, injectPrincipal(ownerPrincipal()))
	w := doJSON(t, mux, "GET", "/api/v1/themes", "")
	require.Equal(t, http.StatusOK, w.Code)
	var body struct {
		Themes []themeDTO `json:"themes"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	assert.Empty(t, body.Themes)
}

// TestGetDelete404NoStore：无 store 时读/删与「不存在」同形 404（不泄露
// 装配状态）。
func TestGetDelete404NoStore(t *testing.T) {
	mux := webx.NewMux()
	Mount(mux, &Deps{Authz: testAuthorizer()}, injectPrincipal(ownerPrincipal()))
	id := "3f2b8c1e-1111-4111-8111-111111111111"
	w := doJSON(t, mux, "GET", "/api/v1/themes/"+id, "")
	require.Equal(t, http.StatusNotFound, w.Code)
	assert.Equal(t, "THEME_NOT_FOUND", jsonField(t, w.Body.Bytes(), "error"))

	w2 := doJSON(t, mux, "DELETE", "/api/v1/themes/"+id, "")
	require.Equal(t, http.StatusNotFound, w2.Code)
	assert.Equal(t, "THEME_NOT_FOUND", jsonField(t, w2.Body.Bytes(), "error"))
}

// TestCrossWorkspace404：B 工作区身份读/删 A 的主题 → 404 同口径（不泄露
// 存在性）；A 侧完好、B 列表为空。
func TestCrossWorkspace404(t *testing.T) {
	h := newDefaultHarness(t)
	w := doJSON(t, h.muxA, "POST", "/api/v1/themes", `{"sourceText":"A 的主题"}`)
	require.Equal(t, http.StatusCreated, w.Code)
	id := decodeMap(t, w.Body.Bytes())["theme"].(map[string]any)["id"].(string)

	for _, tc := range []struct{ method, path string }{
		{"GET", "/api/v1/themes/" + id},
		{"DELETE", "/api/v1/themes/" + id},
	} {
		wB := doJSON(t, h.muxB, tc.method, tc.path, "")
		require.Equal(t, http.StatusNotFound, wB.Code, "%s", tc.method)
		assert.Equal(t, "THEME_NOT_FOUND", jsonField(t, wB.Body.Bytes(), "error"))
	}
	wB := doJSON(t, h.muxB, "GET", "/api/v1/themes", "")
	require.Equal(t, http.StatusOK, wB.Code)
	assert.Empty(t, decodeMap(t, wB.Body.Bytes())["themes"])
	wA := doJSON(t, h.muxA, "GET", "/api/v1/themes/"+id, "")
	require.Equal(t, http.StatusOK, wA.Code)
}

// TestRouteShape：注册面形状（未注册方法 405、未注册路径 404）。
func TestRouteShape(t *testing.T) {
	h := newDefaultHarness(t)
	w := doJSON(t, h.muxA, "PATCH", "/api/v1/themes/3f2b8c1e-1111-4111-8111-111111111111", "{}")
	assert.Equal(t, http.StatusMethodNotAllowed, w.Code, "themes 无 PATCH")

	w = doJSON(t, h.muxA, "DELETE", "/api/v1/themes", "")
	assert.Equal(t, http.StatusMethodNotAllowed, w.Code, "列表端点只有 GET")

	w = doJSON(t, h.muxA, "POST", "/api/v1/templates", `{}`)
	assert.Equal(t, http.StatusMethodNotAllowed, w.Code, "templates 是公开只读面")

	w = doJSON(t, h.muxA, "GET", "/api/v1/nonexistent", "")
	assert.Equal(t, http.StatusNotFound, w.Code)
}

// ---- fake LLM 被采纳的契约路径 ----

// validLLMOutput 构造一份能通过 clampValidate 全部硬校验的 LLM 输出 JSON
// （形状照 analyze.go 钉版系统提示词第 1 条：五张图纸 sheet1..sheet5 各 6 件；
// sheet5 全部平铺词根；desc_en 全局去重、正面措辞、无调色板短语；style_phrase
// 无窗/开口词）。
func validLLMOutput(t *testing.T) string {
	t.Helper()
	type item struct {
		DescEn  string `json:"desc_en"`
		LabelZh string `json:"label_zh"`
	}
	type sheet struct {
		ID    string `json:"id"`
		Items []item `json:"items"`
	}
	seeds := map[string][ItemsPerSheet]string{
		"sheet1": {"wooden bunk bed", "oak wardrobe", "painted toy chest", "cozy armchair", "tall bookshelf", "small nightstand"},
		"sheet2": {"pine writing desk", "cushioned rocking chair", "striped sofa", "round side table", "woven basket stand", "maple dresser"},
		"sheet3": {"round wall clock", "framed family sketch", "dried flower wreath", "brass wall lamp", "cork memo board", "hanging plant pot"},
		"sheet4": {"stuffed teddy bear", "rocking horse", "stack of storybooks", "copper telescope", "sleepy cat figurine", "toy train set"},
		"sheet5": {"round braided rug", "striped wool carpet", "checkered doormat", "quilted floor blanket", "jute floor mat", "plaid seat pad"},
	}
	labels := map[string][ItemsPerSheet]string{
		"sheet1": {"双层木床", "橡木衣柜", "彩绘玩具箱", "单人扶手椅", "高书架", "小床头柜"},
		"sheet2": {"松木书桌", "摇椅", "条纹沙发", "圆边几", "编织花架", "枫木斗柜"},
		"sheet3": {"圆挂钟", "相框素描", "干花花环", "铜壁灯", "软木板", "吊盆绿植"},
		"sheet4": {"泰迪熊", "摇马", "故事书堆", "铜望远镜", "睡猫摆件", "玩具火车"},
		"sheet5": {"编织圆毯", "条纹羊毛毯", "格纹门垫", "拼花地毯", "黄麻地垫", "格纹坐垫"},
	}
	sheets := make([]sheet, 0, SheetCount)
	for _, sp := range Layout() {
		items := make([]item, 0, ItemsPerSheet)
		for j := 0; j < ItemsPerSheet; j++ {
			items = append(items, item{DescEn: seeds[sp.ID][j], LabelZh: labels[sp.ID][j]})
		}
		sheets = append(sheets, sheet{ID: sp.ID, Items: items})
	}
	out := struct {
		Name             string   `json:"name"`
		Keywords         []string `json:"keywords"`
		Mood             string   `json:"mood"`
		CharactersPolicy string   `json:"characters_policy"`
		Style            struct {
			StylePhrase string   `json:"style_phrase"`
			PaletteText string   `json:"palette_text"`
			Materials   []string `json:"materials"`
		} `json:"style"`
		Brief  string  `json:"brief"`
		Sheets []sheet `json:"sheets"`
	}{
		Name:             "cozy ginger cottage",
		Keywords:         []string{"cottage", "cozy", "wooden"},
		Mood:             "warm and cozy",
		CharactersPolicy: "none",
		Brief:            "a cozy ginger cottage corner with warm wooden furniture and soft textiles",
		Sheets:           sheets,
	}
	out.Style.StylePhrase = "warm honey wood walls, cream plaster, sage green accents"
	out.Style.PaletteText = "sage green, honey wood, cream"
	out.Style.Materials = []string{"wood", "wool"}
	b, err := json.Marshal(out)
	require.NoError(t, err)
	return string(b)
}

// TestCreateWithValidFakeLLM：fake ChatJSONer 返回可通过 clampValidate 的合法
// LLM JSON → 201，LLM 产出被采纳（spec.name = fake 的名，非兜底）。
func TestCreateWithValidFakeLLM(t *testing.T) {
	h := newHarness(t, &fakeLLM{data: validLLMOutput(t)})

	w := doJSON(t, h.muxA, "POST", "/api/v1/themes", `{"sourceText":"a fake theme"}`)
	require.Equal(t, http.StatusCreated, w.Code, "body=%s", w.Body.String())
	th := decodeMap(t, w.Body.Bytes())["theme"].(map[string]any)
	spec := th["spec"].(map[string]any)
	assert.Equal(t, "cozy ginger cottage", spec["name"], "合法 LLM 输出应被分析器采纳")
	_, hasFallback := spec["fallback"]
	assert.False(t, hasFallback, "LLM 输出被采纳 → 无兜底标记")
}

// TestCreateWithInvalidFakeLLM：fake 输出非法 JSON → 分析器按词表兜底契约
// 处理（ChatJSONer 注释：LLM 失败走词表兜底，不报错）→ 201 fallback spec。
func TestCreateWithInvalidFakeLLM(t *testing.T) {
	h := newHarness(t, &fakeLLM{data: "not-json"})

	w := doJSON(t, h.muxA, "POST", "/api/v1/themes", `{"sourceText":"a fake theme"}`)
	require.Equal(t, http.StatusCreated, w.Code, "body=%s", w.Body.String())
	spec := decodeMap(t, w.Body.Bytes())["theme"].(map[string]any)["spec"].(map[string]any)
	assert.Equal(t, true, spec["fallback"], "非法 LLM 输出 → 兜底")
}

// ---- 审核面（admin 三端点） ----

// adminMux 构造审核面测试 mux：admin 端点不挂 wsMW（跨工作区管理面），身份
// 模拟生产全局 webx.Authenticate——principal 注入器包在整个 mux 外层（
// authz.Require 与 webx.P 都从请求上下文读 principal）。p=nil = 匿名链。
func adminMux(t *testing.T, h *routeHarness, p *webx.Principal) http.Handler {
	t.Helper()
	mux := webx.NewMux()
	Mount(mux, h.deps, func(h http.Handler) http.Handler { return h })
	if p == nil {
		return mux
	}
	return injectPrincipal(p)(mux)
}

// adminSeedRows 种入三种状态各一行：review 用户主题（私有归属）、draft 全局
// 草稿行、published 内置行——status 过滤与 workspaceId 投影断言的数据面。
func adminSeedRows(t *testing.T, fs *fakeStore) {
	t.Helper()
	wsID := uuid.MustParse(testWsA)
	now := time.Now().UTC()
	fs.mu.Lock()
	fs.rows["t_review"] = Theme{ID: "t_review", Source: SourceUser, Status: StatusReview,
		Name: "待审主题", WorkspaceID: &wsID, SourceText: "一个温暖的木屋",
		CreatedAt: now, UpdatedAt: now}
	fs.rows["t_draft"] = Theme{ID: "t_draft", Source: SourceBuiltin, Status: StatusDraft,
		Name: "全局草稿", CreatedAt: now, UpdatedAt: now}
	fs.rows["t_published"] = builtinMustSeed("t_published", now)
	fs.mu.Unlock()
}

// builtinMustSeed 是测试直入行用的内置行（builtinSeed 的行投影便捷版）。
func builtinMustSeed(id string, at time.Time) Theme {
	th, _ := builtinSeed(id, at)
	return th
}

// TestAdminListByStatus：GET /api/v1/admin/themes 缺省 status=review；显式
// draft/published 各自过滤（fake 记录的过滤值如实传递）；AdminDTO 契约形状
// （九字段，workspaceId 私有行=字符串、全局行=null）。
func TestAdminListByStatus(t *testing.T) {
	h := newDefaultHarness(t)
	adminSeedRows(t, h.fs)
	mh := adminMux(t, h, adminPrincipal())

	// 缺省 = review（审核队列默认视图）。
	w := doJSON(t, mh, "GET", "/api/v1/admin/themes", "")
	require.Equal(t, http.StatusOK, w.Code, "body=%s", w.Body.String())
	var body struct {
		Themes []map[string]any `json:"themes"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	require.Len(t, body.Themes, 1, "只有 review 行：body=%s", w.Body.String())
	assert.Equal(t, "t_review", body.Themes[0]["id"])
	assert.Equal(t, []Status{StatusReview}, h.fs.listStatusCalls, "缺省过滤 review 传到 Store")

	// AdminDTO 契约形状（九字段精确匹配）。
	assert.Equal(t,
		[]string{"createdAt", "hasProjectDoc", "id", "name", "source", "sourceText", "status", "updatedAt", "workspaceId"},
		mapKeys(body.Themes[0]), "AdminDTO 字段形状（model.go 契约）")
	assert.Equal(t, "user", body.Themes[0]["source"])
	assert.Equal(t, "review", body.Themes[0]["status"])
	assert.Equal(t, "一个温暖的木屋", body.Themes[0]["sourceText"])
	assert.Equal(t, testWsA, body.Themes[0]["workspaceId"], "私有行 workspaceId=工作区字符串")
	assert.Equal(t, false, body.Themes[0]["hasProjectDoc"])

	// 显式 status=draft / published：各自过滤；全局行 workspaceId=null。
	w = doJSON(t, mh, "GET", "/api/v1/admin/themes?status=draft", "")
	require.Equal(t, http.StatusOK, w.Code)
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	require.Len(t, body.Themes, 1)
	assert.Equal(t, "t_draft", body.Themes[0]["id"])
	assert.Nil(t, body.Themes[0]["workspaceId"], "全局草稿行 workspaceId=null")

	w = doJSON(t, mh, "GET", "/api/v1/admin/themes?status=published", "")
	require.Equal(t, http.StatusOK, w.Code)
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	require.Len(t, body.Themes, 1)
	assert.Equal(t, "t_published", body.Themes[0]["id"])

	assert.Equal(t, []Status{StatusReview, StatusDraft, StatusPublished},
		h.fs.listStatusCalls, "三次过滤值如实传递")
}

// TestAdminListInvalidStatus：非枚举 status → 400 E_VALIDATION（webx 惯例），
// 不触达 Store。
func TestAdminListInvalidStatus(t *testing.T) {
	h := newDefaultHarness(t)
	adminSeedRows(t, h.fs)
	mh := adminMux(t, h, adminPrincipal())

	for _, bad := range []string{"archived", "REVIEW", "publish"} {
		w := doJSON(t, mh, "GET", "/api/v1/admin/themes?status="+bad, "")
		require.Equal(t, http.StatusBadRequest, w.Code, "status=%q body=%s", bad, w.Body.String())
		assert.Equal(t, "E_VALIDATION", jsonField(t, w.Body.Bytes(), "error"), "status=%q", bad)
	}
	assert.Empty(t, h.fs.listStatusCalls, "非法 status 不触达 Store")
}

// TestAdminGetDetail：GET /api/v1/admin/themes/{id}——Store.Get 裸取（跨
// 工作区私有行可见）；有 spec → spec 原文 + prompts 装配（背景 + 五张图纸）；
// 无 spec（builtin 常态）→ spec/prompts 双 null；不存在 404。
func TestAdminGetDetail(t *testing.T) {
	h := newDefaultHarness(t)
	adminSeedRows(t, h.fs)

	// review 用户行带 spec（合法 LLM 输出形状）+ 管线回写的 project_doc。
	var spec ThemeSpec
	require.NoError(t, json.Unmarshal([]byte(validLLMOutput(t)), &spec))
	specJSON, err := json.Marshal(spec)
	require.NoError(t, err)
	doc := json.RawMessage(`{"background":{"image":"/bg.png"},"points":{}}`)
	h.fs.mu.Lock()
	rv := h.fs.rows["t_review"]
	rv.Spec = specJSON
	rv.ProjectDoc = doc
	h.fs.rows["t_review"] = rv
	h.fs.mu.Unlock()

	mh := adminMux(t, h, adminPrincipal())
	w := doJSON(t, mh, "GET", "/api/v1/admin/themes/t_review", "")
	require.Equal(t, http.StatusOK, w.Code, "body=%s", w.Body.String())
	detail := decodeMap(t, w.Body.Bytes())
	assert.Equal(t, []string{"prompts", "spec", "theme"}, mapKeys(detail), "详情三键形状")

	// spec 原文往返（typed decode 拿 raw，JSONEq 断言——raw 直传不重排形状）。
	var typed struct {
		Theme   adminDTO        `json:"theme"`
		Spec    json.RawMessage `json:"spec"`
		Prompts *Prompts        `json:"prompts"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &typed))
	assert.JSONEq(t, string(specJSON), string(typed.Spec), "spec 原文直传")
	require.NotNil(t, typed.Prompts, "有 spec → prompts 装配")

	th, ok := detail["theme"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, []string{"createdAt", "hasProjectDoc", "id", "name", "source", "sourceText", "status", "updatedAt", "workspaceId"},
		mapKeys(th), "theme 是 AdminDTO 形状")
	assert.Equal(t, true, th["hasProjectDoc"], "管线回写后 hasProjectDoc=true")
	pr, ok := detail["prompts"].(map[string]any)
	require.True(t, ok, "有 spec → prompts 非空（body=%s）", w.Body.String())
	assert.NotEmpty(t, pr["background"])
	sheets, ok := pr["sheets"].([]any)
	require.True(t, ok)
	assert.Len(t, sheets, SheetCount)
	for _, s := range sheets {
		assert.NotEmpty(t, s.(map[string]any)["prompt"], "每张图纸 prompt 非空")
	}
	assert.Equal(t, "private, no-store", w.Header().Get("Cache-Control"), "跨工作区数据防串户")

	// builtin 行（无 spec）：spec/prompts 双 null；workspaceId=null。
	w = doJSON(t, mh, "GET", "/api/v1/admin/themes/t_published", "")
	require.Equal(t, http.StatusOK, w.Code)
	detail = decodeMap(t, w.Body.Bytes())
	assert.Nil(t, detail["spec"], "无 spec → null")
	assert.Nil(t, detail["prompts"], "无 spec → prompts null")
	th = detail["theme"].(map[string]any)
	assert.Nil(t, th["workspaceId"])
	assert.Equal(t, true, th["hasProjectDoc"], "builtin 种子行自带 project_doc → true")

	// 不存在 → 404 THEME_NOT_FOUND。
	w = doJSON(t, mh, "GET", "/api/v1/admin/themes/no_such", "")
	require.Equal(t, http.StatusNotFound, w.Code)
	assert.Equal(t, "THEME_NOT_FOUND", jsonField(t, w.Body.Bytes(), "error"))
}

// TestAdminPromote：POST /api/v1/admin/themes/{id}/promote——成功 200 带
// 晋升后投影（status=published、workspaceId=null、幂等重放同形）；无
// project_doc → 400 E_NO_PROJECT_DOC（行状态不变）；不存在 → 404。
func TestAdminPromote(t *testing.T) {
	h := newDefaultHarness(t)
	adminSeedRows(t, h.fs)
	doc := json.RawMessage(`{"background":{"image":"/bg.png"},"points":{}}`)
	h.fs.mu.Lock()
	rv := h.fs.rows["t_review"]
	rv.ProjectDoc = doc
	h.fs.rows["t_review"] = rv
	h.fs.mu.Unlock()

	mh := adminMux(t, h, adminPrincipal())
	w := doJSON(t, mh, "POST", "/api/v1/admin/themes/t_review/promote", "")
	require.Equal(t, http.StatusOK, w.Code, "body=%s", w.Body.String())
	th, ok := decodeMap(t, w.Body.Bytes())["theme"].(map[string]any)
	require.True(t, ok, "响应含 theme 对象")
	assert.Equal(t, []string{"createdAt", "hasProjectDoc", "id", "name", "source", "sourceText", "status", "updatedAt", "workspaceId"},
		mapKeys(th), "promote 返回 AdminDTO 形状")
	assert.Equal(t, "published", th["status"], "晋升 → published")
	assert.Nil(t, th["workspaceId"], "晋升 → workspace_id=NULL（全局行）")
	assert.Equal(t, true, th["hasProjectDoc"])

	// fake 行已变更：status=published、归属清除（DB 侧 UPDATE 语义投影）。
	row, err := h.fs.Get(context.Background(), "t_review")
	require.NoError(t, err)
	assert.Equal(t, StatusPublished, row.Status)
	assert.Nil(t, row.WorkspaceID)

	// 幂等：已发布再 promote = no-op 成功（同投影）。
	w = doJSON(t, mh, "POST", "/api/v1/admin/themes/t_review/promote", "")
	require.Equal(t, http.StatusOK, w.Code, "body=%s", w.Body.String())
	th = decodeMap(t, w.Body.Bytes())["theme"].(map[string]any)
	assert.Equal(t, "published", th["status"])

	// 无 project_doc 的 review 行 → 400 E_NO_PROJECT_DOC，行状态不变。
	w = doJSON(t, mh, "POST", "/api/v1/admin/themes/t_draft/promote", "")
	require.Equal(t, http.StatusBadRequest, w.Code, "body=%s", w.Body.String())
	assert.Equal(t, "E_NO_PROJECT_DOC", jsonField(t, w.Body.Bytes(), "error"))
	row, err = h.fs.Get(context.Background(), "t_draft")
	require.NoError(t, err)
	assert.Equal(t, StatusDraft, row.Status, "拒绝晋升不改行")

	// 不存在 → 404 THEME_NOT_FOUND。
	w = doJSON(t, mh, "POST", "/api/v1/admin/themes/no_such/promote", "")
	require.Equal(t, http.StatusNotFound, w.Code)
	assert.Equal(t, "THEME_NOT_FOUND", jsonField(t, w.Body.Bytes(), "error"))
}

// TestAdminRequireAuthAndPerm：审核面三端点——匿名 401 E_UNAUTHENTICATED；
// 登录但非平台管理员（IsPlatformAdmin=false，任何工作区角色都不行——个人
// Owner ≠ 运营权）403 E_FORBIDDEN；拒绝不触达 Store。挂法证明：请求不带
// X-Workspace-Id 也通（不挂 wsMW），身份只能来自模拟全局链的注入器。
func TestAdminRequireAuthAndPerm(t *testing.T) {
	h := newDefaultHarness(t)
	adminSeedRows(t, h.fs)
	targets := []struct{ method, path string }{
		{"GET", "/api/v1/admin/themes"},
		{"GET", "/api/v1/admin/themes/t_review"},
		{"POST", "/api/v1/admin/themes/t_review/promote"},
	}

	// 匿名（无注入器 = 无全局 Authenticate）：一律 401。
	anon := adminMux(t, h, nil)
	for _, tc := range targets {
		w := doJSON(t, anon, tc.method, tc.path, "")
		require.Equal(t, http.StatusUnauthorized, w.Code, "%s %s", tc.method, tc.path)
		assert.Equal(t, "E_UNAUTHENTICATED", jsonField(t, w.Body.Bytes(), "error"),
			"%s %s", tc.method, tc.path)
	}

	// 登录但非平台管理员（workspace Owner 也不行——门是身份级不是角色级）：一律 403。
	member := &webx.Principal{WorkspaceID: testWsA, UserID: testUserA,
		Role: authz.RoleOwner, Source: webx.SourceSession}
	memberMux := adminMux(t, h, member)
	for _, tc := range targets {
		w := doJSON(t, memberMux, tc.method, tc.path, "")
		require.Equal(t, http.StatusForbidden, w.Code, "%s %s", tc.method, tc.path)
		assert.Equal(t, "E_FORBIDDEN", jsonField(t, w.Body.Bytes(), "error"),
			"%s %s", tc.method, tc.path)
	}
	assert.Empty(t, h.fs.listStatusCalls, "权限拒绝不触达 Store")
}

// TestAdminDegraded：零值 Deps（无 Store/Registry）——admin 读面降级空态/404
// 而非 500（同工作区读面惯例）；写面 promote 显式 500。
func TestAdminDegraded(t *testing.T) {
	h := &routeHarness{deps: &Deps{Authz: testAuthorizer()}}
	mh := adminMux(t, h, adminPrincipal())

	w := doJSON(t, mh, "GET", "/api/v1/admin/themes", "")
	require.Equal(t, http.StatusOK, w.Code)
	var body struct {
		Themes []adminDTO `json:"themes"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	assert.Empty(t, body.Themes, "降级为空列表")

	w = doJSON(t, mh, "GET", "/api/v1/admin/themes/t_review", "")
	require.Equal(t, http.StatusNotFound, w.Code)

	w = doJSON(t, mh, "POST", "/api/v1/admin/themes/t_review/promote", "")
	require.Equal(t, http.StatusInternalServerError, w.Code, "写面无降级空态")
}
