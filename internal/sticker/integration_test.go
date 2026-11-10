package sticker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/migrations"
	"github.com/haozing/ploykit/platform/pgmigrate"
	"github.com/haozing/ploykit/platform/storagex"
	"github.com/haozing/ploykit/platform/webx"
	"github.com/haozing/ploykit/platform/wsx"
	"github.com/haozing/ploykit/quota"

	"myproduct/internal/devtenant"
)

// ---- DB 集成测试（TEST_DATABASE_URL 门控；对照 internal/task 的测试样式）----
// 覆盖：create→runTask→get 全链路（三表 + 事件落库 + storagex 产物 + quota
// Reserve/Settle/Release）、capped 失败返还、cancel 返还、wsx 广播 scope。

const testDSNEnv = "TEST_DATABASE_URL"

var prodMigrationRe = regexp.MustCompile(`^(\d{3,})_[a-z0-9_]+\.up\.sql$`)

func applyProductMigrations(ctx context.Context, t *testing.T, pool *pgxpool.Pool) error {
	t.Helper()
	const dir = "../../cmd/app/migrations"
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("read %s: %w", dir, err)
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && prodMigrationRe.MatchString(e.Name()) {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	for _, name := range names {
		version := prodMigrationRe.FindStringSubmatch(name)[1]
		var applied bool
		if err := pool.QueryRow(ctx,
			`SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version = $1)`, version).Scan(&applied); err != nil {
			return err
		}
		if applied {
			continue
		}
		body, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return fmt.Errorf("read %s: %w", name, err)
		}
		script := fmt.Sprintf("BEGIN;\n%s\nINSERT INTO schema_migrations(version) VALUES ('%s');\nCOMMIT;", string(body), version)
		conn, err := pool.Acquire(ctx)
		if err != nil {
			return err
		}
		_, execErr := conn.Conn().PgConn().Exec(ctx, script).ReadAll()
		conn.Release()
		if execErr != nil {
			return fmt.Errorf("apply %s: %w", name, execErr)
		}
	}
	return nil
}

// hubStub 记录 wsx 广播（scope/event/payload）。
type hubStub struct {
	mu     sync.Mutex
	frames []string // "scope|event|payload"
}

func (h *hubStub) BroadcastEvent(_ context.Context, scope, event string, payload []byte, _ string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.frames = append(h.frames, scope+"|"+event+"|"+string(payload))
	return nil
}

func (h *hubStub) all() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string{}, h.frames...)
}

type stickerEnv struct {
	d        *Deps
	pool     *pgxpool.Pool
	wsID     string
	userID   string
	store    *storagex.LocalBackend
	hub      *hubStub
	gen      *fakeGen
	cut      *fakeCut
	styleGen *fakeStyleGen // v2 风格生图假件（nil = 不接线，默认路径）
	llm      *fakeLLM      // v2 LLM 假件（nil = 不接线，默认路径）
	prompts  promptLog     // 宫格 prompt 记录（S1 计划驱动断言）
	cancelF  func() bool
}

func newStickerEnv(t *testing.T, genOnCall func(n int, prompt, dedupeKey string) (string, error)) *stickerEnv {
	t.Helper()
	dsn := os.Getenv(testDSNEnv)
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set, skipping integration test")
	}
	ctx := context.Background()

	pool, err := pgxpool.New(ctx, dsn)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	require.NoError(t, pgmigrate.Up(ctx, pool, migrations.FS, "."), "框架迁移链")
	require.NoError(t, applyProductMigrations(ctx, t, pool), "产品迁移链 1001+")

	uniq := fmt.Sprintf("stk-%d", time.Now().UnixNano())
	res, err := devtenant.Ensure(ctx, pool, slog.Default(), &devtenant.Options{
		Email:         uniq + "@test.local",
		WorkspaceSlug: uniq,
		WorkspaceName: "Sticker Test",
	})
	require.NoError(t, err)

	// 配额套餐：generations_monthly = 5（quota.Reserve 的 plan 事实源）。
	planCode := uniq + "-plan"
	_, err = pool.Exec(ctx, `INSERT INTO plan (code, name, limits, sort_no)
		VALUES ($1, 'sticker test', '{"generations_monthly":5}'::jsonb, 999)
		ON CONFLICT (code) DO NOTHING`, planCode)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE workspace SET plan_code = $1 WHERE id = $2`, planCode, res.WorkspaceID)
	require.NoError(t, err)
	t.Cleanup(func() {
		cctx := context.Background()
		_, _ = pool.Exec(cctx, `DELETE FROM workspace WHERE id = $1`, res.WorkspaceID)
		_, _ = pool.Exec(cctx, `DELETE FROM plan WHERE code = $1`, planCode)
		_, _ = pool.Exec(cctx, `DELETE FROM "user" WHERE id = $1`, res.UserID)
	})

	store, err := storagex.NewLocal(t.TempDir())
	require.NoError(t, err)
	hub := &hubStub{}
	env := &stickerEnv{
		pool:   pool,
		wsID:   res.WorkspaceID,
		userID: res.UserID,
		store:  store,
		hub:    hub,
		cut:    &fakeCut{},
	}
	env.gen = &fakeGen{onCall: func(n int, prompt, dedupeKey string) (string, error) {
		env.prompts.record(dedupeKey, prompt)
		if genOnCall != nil {
			return genOnCall(n, prompt, dedupeKey)
		}
		return genPath(prompt, dedupeKey), nil
	}}
	env.styleGen = newFakeStyleGen(t)
	env.llm = &fakeLLM{}
	env.d = &Deps{
		Pool:         pool,
		Quota:        quota.NewService(pool),
		Hub:          hub,
		Store:        store,
		Templates:    testRegistry(),
		TemplatesDir: filepath.Join("testdata", "templates"),
		StyleCards:   testStyleCards(),
		StyleGen:     env.styleGen,
		LLM:          env.llm,
		Gen:          env.gen,
		Cutter:       env.cut,
		Docs:         FakeProjectDocBuilder{},
	}
	return env
}

func (e *stickerEnv) principal() *webx.Principal {
	return &webx.Principal{WorkspaceID: e.wsID, UserID: e.userID, Role: "owner"}
}

// createTask 走真实 create handler（quota 预扣 + 三表初始行 + 入队）。
func (e *stickerEnv) createTask(t *testing.T, templateID string) string {
	t.Helper()
	w := httptest.NewRecorder()
	// styleId 可选（按类图纸方案）：缺省即 "default"，断言走通 202。
	body := fmt.Sprintf(`{"templateId":%q}`, templateID)
	r := httptest.NewRequest("POST", "/api/v1/generations", strings.NewReader(body))
	e.d.create(w, r, e.principal())
	require.Equal(t, 202, w.Code, "body=%s", w.Body.String())
	var resp createResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.Equal(t, StatusPending, resp.Status)
	assert.Equal(t, "ws:///ws?scope=workspace", resp.Events)
	return resp.TaskID
}

func TestIntegrationFullFlowDone(t *testing.T) {
	e := newStickerEnv(t, nil)
	ctx := context.Background()

	taskID := e.createTask(t, "room_shell_B")

	// 预扣已落库（reserved），事件表已有 task_created。
	var status, resID string
	require.NoError(t, e.pool.QueryRow(ctx,
		`SELECT status, id FROM quota_reservation WHERE idempotency_key = $1`, taskID).
		Scan(&status, &resID))
	assert.Equal(t, "reserved", status)
	assertEventTypeOrder(t, e.pool, taskID, []string{EvTaskCreated})

	// 执行（worker 的 runTask 直调，确定性）。
	require.NoError(t, e.d.runTask(ctx, taskID))

	// GET 全量对账：done + manifest 54 ok + projectDocUrl。
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/api/v1/generations/"+taskID, nil)
	r.SetPathValue("id", taskID)
	e.d.get(w, r, e.principal())
	require.Equal(t, 200, w.Code, "body=%s", w.Body.String())
	var gr getResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &gr))
	assert.Equal(t, taskID, gr.TaskID)
	assert.Equal(t, StatusDone, gr.Status)
	require.NotNil(t, gr.ProjectDocURL)
	// P1-1：产物 URL 收敛为域内鉴权路由（不再 302 匿名 /uploads/）。
	assert.Equal(t, "/api/v1/generations/"+taskID+"/project_doc.json", *gr.ProjectDocURL)
	require.NotNil(t, gr.Manifest)
	var m manifest
	require.NoError(t, json.Unmarshal(gr.Manifest, &m))
	assert.Equal(t, StatusDone, m.Status)
	require.Len(t, m.Stickers, 54)
	nOK := 0
	for _, s := range m.Stickers {
		if s.Status == StickerOK {
			nOK++
		}
	}
	assert.Equal(t, 54, nOK)
	for _, face := range FaceNames {
		fp := gr.Progress[face]
		require.NotNil(t, fp)
		assert.Equal(t, SheetsPerFace, fp.SheetsDone)
		assert.Equal(t, 18, fp.OK)
	}

	// 产物：先图后 manifest（§5.8 key 布局）。
	for _, key := range []string{
		"gen/" + taskID + "/manifest.json",
		"gen/" + taskID + "/project_doc.json",
		"gen/" + taskID + "/stickers/left-01.png",
		"gen/" + taskID + "/thumbs/floor-18.png",
	} {
		rc, _, err := e.store.Open(ctx, key)
		if rc != nil {
			_ = rc.Close() // Windows：句柄不关会卡住 TempDir 清理
		}
		assert.NoError(t, err, "key=%s", key)
	}

	// 事件落库：完整迁移序（创建→启动→面/件→切分→完成）。
	assertEventTypeOrder(t, e.pool, taskID, []string{
		EvTaskCreated, EvTaskStarted, EvFaceStarted, EvStickerDone, EvFaceDone, EvTaskCutting, EvTaskDone,
	})
	// face_started payload 带 sheet 1..4（§5.6）。
	var sheetSeats []int
	rows, err := e.pool.Query(ctx, `SELECT payload FROM generation_events
		WHERE task_id = $1 AND type = $2 ORDER BY id`, taskID, EvFaceStarted)
	require.NoError(t, err)
	for rows.Next() {
		var raw []byte
		require.NoError(t, rows.Scan(&raw))
		var p map[string]any
		require.NoError(t, json.Unmarshal(raw, &p))
		assert.Equal(t, taskID, p["taskId"])
		assert.Equal(t, EvFaceStarted, p["event"])
		sheetSeats = append(sheetSeats, int(p["sheet"].(float64)))
	}
	rows.Close()
	require.Len(t, sheetSeats, MainChainCalls)
	counts := map[int]int{}
	for _, s := range sheetSeats {
		counts[s]++
	}
	for s := 1; s <= SheetsPerFace; s++ {
		assert.Equal(t, 3, counts[s], "sheet %d 三面各一次", s)
	}

	// quota：done → Settle(1)。
	require.NoError(t, e.pool.QueryRow(ctx,
		`SELECT status FROM quota_reservation WHERE idempotency_key = $1`, taskID).Scan(&status))
	assert.Equal(t, "settled", status)

	// wsx 广播：workspace scope + 统一事件名 + payload 契约。
	frames := e.hub.all()
	require.NotEmpty(t, frames)
	for _, f := range frames {
		parts := strings.SplitN(f, "|", 3)
		assert.Equal(t, wsx.WorkspaceScope(e.wsID), parts[0])
		assert.Equal(t, WSEventTaskProgress, parts[1])
		var p map[string]any
		require.NoError(t, json.Unmarshal([]byte(parts[2]), &p))
		assert.Equal(t, taskID, p["taskId"])
		assert.Contains(t, p, "event")
	}

	// 贴纸域内流式返回（P1-1）：200 + image/png 字节，不再 302 匿名 /uploads/。
	w2 := httptest.NewRecorder()
	r2 := httptest.NewRequest("GET", "/api/v1/generations/"+taskID+"/stickers/left-01.png", nil)
	r2.SetPathValue("id", taskID)
	r2.SetPathValue("file", "left-01.png")
	e.d.stickerPNG(w2, r2, e.principal())
	require.Equal(t, 200, w2.Code, "body=%s", w2.Body.String())
	assert.Contains(t, w2.Header().Get("Content-Type"), "image/png")
	assert.Greater(t, w2.Body.Len(), 0, "应流式返回贴纸字节（测试假件是占位字节，非真 PNG）")

	// manifest / project_doc 域内路由：200 + application/json。
	for _, path := range []string{"manifest.json", "project_doc.json"} {
		w3 := httptest.NewRecorder()
		r3 := httptest.NewRequest("GET", "/api/v1/generations/"+taskID+"/"+path, nil)
		r3.SetPathValue("id", taskID)
		if path == "manifest.json" {
			e.d.manifestJSON(w3, r3, e.principal())
		} else {
			e.d.projectDocJSON(w3, r3, e.principal())
		}
		require.Equal(t, 200, w3.Code, "path=%s body=%s", path, w3.Body.String())
		assert.Contains(t, w3.Header().Get("Content-Type"), "application/json", "path=%s", path)
	}

	// P1-1 纵深防御：/uploads/gen/ 前缀匿名直连被守卫 404（未登录）。
	w4 := httptest.NewRecorder()
	guard := e.d.ProtectUploads(http.NotFoundHandler())
	guard.ServeHTTP(w4, httptest.NewRequest("GET", "/uploads/gen/"+taskID+"/manifest.json", nil))
	assert.Equal(t, 404, w4.Code, "匿名读 gen/ 前缀必须 404")

	// 域内路由对他人工作区 404（租户谓词，见 TestIntegrationTenantIsolation）。
}

func TestIntegrationTenantIsolation(t *testing.T) {
	// P0-1 黑盒口径：用户 B（另一工作区）读用户 A 的任务 → 404（显式
	// workspace_id 谓词；pk 是 superuser+BYPASSRLS，RLS 对其静默失效，
	// 所以谓词必须在 SQL 里显式存在）。非 BYPASSRLS 角色探针见 rls_test.go。
	e := newStickerEnv(t, nil)
	ctx := context.Background()
	taskID := e.createTask(t, "room_shell_B")
	require.NoError(t, e.d.runTask(ctx, taskID))

	// B 租户：独立工作区。
	uniq := fmt.Sprintf("stk-b-%d", time.Now().UnixNano())
	res, err := devtenant.Ensure(ctx, e.pool, slog.Default(), &devtenant.Options{
		Email:         uniq + "@test.local",
		WorkspaceSlug: uniq,
		WorkspaceName: "Sticker Test B",
	})
	require.NoError(t, err)
	t.Cleanup(func() {
		cctx := context.Background()
		_, _ = e.pool.Exec(cctx, `DELETE FROM workspace WHERE id = $1`, res.WorkspaceID)
		_, _ = e.pool.Exec(cctx, `DELETE FROM "user" WHERE id = $1`, res.UserID)
	})
	bPrincipal := &webx.Principal{WorkspaceID: res.WorkspaceID, UserID: res.UserID, Role: "owner"}

	// GET 全量对账：B 读 A 的任务 → 404。
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/api/v1/generations/"+taskID, nil)
	r.SetPathValue("id", taskID)
	e.d.get(w, r, bPrincipal)
	assert.Equal(t, 404, w.Code, "body=%s", w.Body.String())

	// 贴纸文件：B 读 A 的 → 404。
	w2 := httptest.NewRecorder()
	r2 := httptest.NewRequest("GET", "/api/v1/generations/"+taskID+"/stickers/left-01.png", nil)
	r2.SetPathValue("id", taskID)
	r2.SetPathValue("file", "left-01.png")
	e.d.stickerPNG(w2, r2, bPrincipal)
	assert.Equal(t, 404, w2.Code)

	// 产物（manifest/project_doc）：B 读 A 的 → 404。
	for _, h := range []func(http.ResponseWriter, *http.Request, *webx.Principal){
		e.d.manifestJSON, e.d.projectDocJSON,
	} {
		w3 := httptest.NewRecorder()
		r3 := httptest.NewRequest("GET", "/api/v1/generations/"+taskID+"/x", nil)
		r3.SetPathValue("id", taskID)
		h(w3, r3, bPrincipal)
		assert.Equal(t, 404, w3.Code)
	}

	// ProtectUploads 携 B 的身份（通过 Authenticate 注入的 principal）→ 404。
	w4 := httptest.NewRecorder()
	guard := e.d.ProtectUploads(http.NotFoundHandler())
	r4 := httptest.NewRequest("GET", "/uploads/gen/"+taskID+"/manifest.json", nil)
	guard.ServeHTTP(w4, r4.WithContext(webx.WithPrincipal(r4.Context(), bPrincipal)))
	assert.Equal(t, 404, w4.Code)

	// 拥有者仍可读全量（对照）。
	w5 := httptest.NewRecorder()
	r5 := httptest.NewRequest("GET", "/api/v1/generations/"+taskID, nil)
	r5.SetPathValue("id", taskID)
	e.d.get(w5, r5, e.principal())
	assert.Equal(t, 200, w5.Code)
}

func TestIntegrationCappedFailureReleasesQuota(t *testing.T) {
	// 每张都失败（可重试）→ 18 次熔断 → failed(capped) → quota Release。
	e := newStickerEnv(t, func(n int, prompt, dedupeKey string) (string, error) {
		return "", fmt.Errorf("upstream 500")
	})
	ctx := context.Background()
	taskID := e.createTask(t, "room_shell_B")

	require.NoError(t, e.d.runTask(ctx, taskID))

	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/api/v1/generations/"+taskID, nil)
	r.SetPathValue("id", taskID)
	e.d.get(w, r, e.principal())
	require.Equal(t, 200, w.Code)
	var gr getResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &gr))
	assert.Equal(t, StatusFailed, gr.Status)
	require.NotNil(t, gr.Manifest, "熔断任务也应有 manifest（已有产出按 partial 上架）")
	var m manifest
	require.NoError(t, json.Unmarshal(gr.Manifest, &m))
	assert.True(t, m.Capped)

	assert.Equal(t, TotalCallCap, e.gen.calls(), "18 次硬上限")

	var status string
	require.NoError(t, e.pool.QueryRow(ctx,
		`SELECT status FROM quota_reservation WHERE idempotency_key = $1`, taskID).Scan(&status))
	assert.Equal(t, "released", status, "failed/capped → Release")

	// 终态事件：task_failed（reason=capped）。
	var typ string
	require.NoError(t, e.pool.QueryRow(ctx, `SELECT type FROM generation_events
		WHERE task_id = $1 ORDER BY id DESC LIMIT 1`, taskID).Scan(&typ))
	assert.Equal(t, EvTaskFailed, typ)
}

func TestIntegrationCancelReleasesQuota(t *testing.T) {
	e := newStickerEnv(t, nil)
	ctx := context.Background()
	taskID := e.createTask(t, "room_shell_B")

	ok, err := e.d.Cancel(ctx, e.wsID, taskID)
	require.NoError(t, err)
	assert.True(t, ok)

	var status string
	require.NoError(t, e.pool.QueryRow(ctx,
		`SELECT status FROM generations WHERE id = $1`, taskID).Scan(&status))
	assert.Equal(t, StatusCanceled, status)
	require.NoError(t, e.pool.QueryRow(ctx,
		`SELECT status FROM quota_reservation WHERE idempotency_key = $1`, taskID).Scan(&status))
	assert.Equal(t, "released", status, "canceled → Release")

	// worker 认领不到已取消任务（幂等空转），状态与配额不被二次改写。
	require.NoError(t, e.d.runTask(ctx, taskID))
	require.NoError(t, e.pool.QueryRow(ctx,
		`SELECT status FROM generations WHERE id = $1`, taskID).Scan(&status))
	assert.Equal(t, StatusCanceled, status)

	// 二次取消：幂等 false。
	ok, err = e.d.Cancel(ctx, e.wsID, taskID)
	require.NoError(t, err)
	assert.False(t, ok)
}

func TestIntegrationTaskIsolationByPolicy(t *testing.T) {
	// 三表就位 + 租户策略生效（generations 有 RLS 策略，与 task 同款 GUC 门）。
	e := newStickerEnv(t, nil)
	ctx := context.Background()
	var policies int
	require.NoError(t, e.pool.QueryRow(ctx, `SELECT count(*) FROM pg_policies
		WHERE tablename = 'generations' AND policyname = 'p_generations_tenant_isolation'`).Scan(&policies))
	assert.Equal(t, 1, policies, "租户隔离策略就位")

	taskID := e.createTask(t, "room_shell_B")
	require.NoError(t, e.d.runTask(ctx, taskID))

	// WithTenant（租户通道）可见自己的行。
	var n int
	require.NoError(t, e.pool.QueryRow(ctx,
		`SELECT count(*) FROM generations WHERE id = $1`, taskID).Scan(&n))
	assert.Equal(t, 1, n)
}

// assertEventTypeOrder 断言事件表中按 id 序出现给定的「首见事件类型」。
func assertEventTypeOrder(t *testing.T, pool *pgxpool.Pool, taskID string, wantTypes []string) {
	t.Helper()
	rows, err := pool.Query(context.Background(),
		`SELECT type FROM generation_events WHERE task_id = $1 ORDER BY id`, taskID)
	require.NoError(t, err)
	defer rows.Close()
	var seen []string
	seenSet := map[string]bool{}
	for rows.Next() {
		var typ string
		require.NoError(t, rows.Scan(&typ))
		if !seenSet[typ] {
			seenSet[typ] = true
			seen = append(seen, typ)
		}
	}
	require.NoError(t, rows.Err())
	assert.Equal(t, wantTypes, seen, "任务 %s 的事件首见序", taskID)
}

func TestIntegrationSheetModeFlow(t *testing.T) {
	// 图纸化模式全链路（2026-11-11）：5 张图纸 × 6 件 = 30 件。generation_sheets
	// face 列存 sheet.ID（schema 不动）；manifest face=sheetID + 类映射；进度
	// key=sheetID；贴纸文件名 {sheetID}-{idx}.png 走域内路由。
	e := newStickerEnv(t, nil)
	ctx := context.Background()

	taskID := e.createTask(t, "sheet_room")
	require.NoError(t, e.d.runTask(ctx, taskID))

	// generation_sheets：5 行，face=sheet.ID、sheet=1..5、expected=6、done。
	type sheetRow struct {
		Face     string
		Sheet    int
		Expected int
		State    string
	}
	var rows []sheetRow
	dbRows, err := e.pool.Query(ctx, `
		SELECT face, sheet, expected, state FROM generation_sheets
		WHERE task_id = $1 ORDER BY sheet`, taskID)
	require.NoError(t, err)
	for dbRows.Next() {
		var r sheetRow
		require.NoError(t, dbRows.Scan(&r.Face, &r.Sheet, &r.Expected, &r.State))
		rows = append(rows, r)
	}
	dbRows.Close()
	require.NoError(t, dbRows.Err())
	require.Len(t, rows, 5, "图纸模式 5 行宫格")
	wantIDs := []string{"wall_left_furniture", "wall_right_furniture", "wall_decor", "free_standing", "rug_floor"}
	for i, r := range rows {
		assert.Equal(t, wantIDs[i], r.Face, "face 列应存 sheet.ID")
		assert.Equal(t, i+1, r.Sheet)
		assert.Equal(t, 6, r.Expected)
		assert.Equal(t, SheetDone, r.State)
	}

	// GET 全量对账：done + manifest 30 ok + 进度 key=sheetID。
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/api/v1/generations/"+taskID, nil)
	r.SetPathValue("id", taskID)
	e.d.get(w, r, e.principal())
	require.Equal(t, 200, w.Code, "body=%s", w.Body.String())
	var gr getResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &gr))
	assert.Equal(t, StatusDone, gr.Status)
	require.NotNil(t, gr.Manifest)
	var m manifest
	require.NoError(t, json.Unmarshal(gr.Manifest, &m))
	require.Len(t, m.Stickers, 30)
	nOK := 0
	for _, s := range m.Stickers {
		if s.Status == StickerOK {
			nOK++
		}
	}
	assert.Equal(t, 30, nOK)
	for i, sp := range wantIDs {
		fp := gr.Progress[sp]
		require.NotNil(t, fp, "progress.%s", sp)
		assert.Equal(t, 1, fp.SheetsDone)
		assert.Equal(t, 1, fp.SheetsTotal)
		assert.Equal(t, 6, fp.OK)
		_ = i
	}

	// manifest 类映射：rug_floor → decal+floor+w/h；wall_decor → 物品名 label
	// （docs/10 v2：识图命名时代去掉「墙饰·」前缀）。
	for _, s := range m.Stickers {
		if s.Face == "rug_floor" {
			assert.Equal(t, "decal", s.RenderMode)
			assert.Equal(t, "floor", s.MountType)
			assert.Equal(t, 0.26, s.W)
			assert.Equal(t, 0.16, s.H)
		}
		if s.Face == "wall_decor" {
			assert.NotEmpty(t, s.Label, "label=%q", s.Label)
			assert.False(t, strings.HasPrefix(s.Label, "墙饰·"), "label 不应再带「墙饰·」前缀: %q", s.Label)
		}
	}

	// 贴纸文件路由（图纸 ID 文件名）+ 产物落库。
	for _, key := range []string{
		"gen/" + taskID + "/manifest.json",
		"gen/" + taskID + "/project_doc.json",
		"gen/" + taskID + "/stickers/wall_left_furniture-01.png",
		"gen/" + taskID + "/stickers/rug_floor-06.png",
	} {
		rc, _, err := e.store.Open(ctx, key)
		if rc != nil {
			_ = rc.Close()
		}
		assert.NoError(t, err, "key=%s", key)
	}
	w2 := httptest.NewRecorder()
	r2 := httptest.NewRequest("GET", "/api/v1/generations/"+taskID+"/stickers/rug_floor-06.png", nil)
	r2.SetPathValue("id", taskID)
	r2.SetPathValue("file", "rug_floor-06.png")
	e.d.stickerPNG(w2, r2, e.principal())
	require.Equal(t, 200, w2.Code, "body=%s", w2.Body.String())

	// 主链 5 次调用（5 张图纸），断点键 task:sheetID:a1。
	assert.Equal(t, 5, e.gen.calls())
	keys := e.gen.DedupeKeys()
	for _, sp := range wantIDs {
		assert.Contains(t, keys, taskID+":"+sp+":a1")
	}

	// quota：done → Settle；事件完整序。
	var status string
	require.NoError(t, e.pool.QueryRow(ctx,
		`SELECT status FROM quota_reservation WHERE idempotency_key = $1`, taskID).Scan(&status))
	assert.Equal(t, "settled", status)
	assertEventTypeOrder(t, e.pool, taskID, []string{
		EvTaskCreated, EvTaskStarted, EvFaceStarted, EvStickerDone, EvFaceDone, EvTaskCutting, EvTaskDone,
	})
}

func TestIntegrationSheetModeCappedAt10(t *testing.T) {
	// 图纸模式熔断：5 主链 + 5 重试 = 10 次硬上限 → failed(capped) → Release。
	e := newStickerEnv(t, func(n int, prompt, dedupeKey string) (string, error) {
		return "", fmt.Errorf("upstream 500")
	})
	ctx := context.Background()
	taskID := e.createTask(t, "sheet_room")
	require.NoError(t, e.d.runTask(ctx, taskID))

	assert.Equal(t, 10, e.gen.calls(), "5 主链 + 5 重试 = 10 次熔断线")
	var status string
	require.NoError(t, e.pool.QueryRow(ctx,
		`SELECT status FROM generations WHERE id = $1`, taskID).Scan(&status))
	assert.Equal(t, StatusFailed, status)
	require.NoError(t, e.pool.QueryRow(ctx,
		`SELECT status FROM quota_reservation WHERE idempotency_key = $1`, taskID).Scan(&status))
	assert.Equal(t, "released", status, "capped → Release")
}

// createTaskWithTheme 带绑定主题创建任务（Phase 2：body.themeId；guard/sink 由
// 用例自行接线到 env.d）。
func (e *stickerEnv) createTaskWithTheme(t *testing.T, templateID, themeID string) string {
	t.Helper()
	w := httptest.NewRecorder()
	body := fmt.Sprintf(`{"templateId":%q,"themeId":%q}`, templateID, themeID)
	r := httptest.NewRequest("POST", "/api/v1/generations", strings.NewReader(body))
	e.d.create(w, r, e.principal())
	require.Equal(t, 202, w.Code, "body=%s", w.Body.String())
	var resp createResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	return resp.TaskID
}

// TestIntegrationThemeBindingAndWriteBack：themeId 全链路（迁移 1018，契约
// model.go「generations API 增补」/「管线回写」）——create 落 generations.theme_id
// （guard 校验本工作区 source=user 行）→ EvTaskCreated payload 带 themeId →
// claim 读出 theme_id（1010 SD 函数增补列）→ BuildProjectDoc 成功后经 sink 回写
// （theme_doc_written ok=true）→ 不绑定主题的经典任务不回写。
func TestIntegrationThemeBindingAndWriteBack(t *testing.T) {
	e := newStickerEnv(t, nil)
	ctx := context.Background()

	const themeID = "thm-user-1"
	guard := &themeGuardStub{owned: map[string]string{themeID: e.wsID}}
	sink := &themeDocSinkStub{}
	e.d.ThemeGuard = guard
	e.d.ThemeDocSink = sink

	taskID := e.createTaskWithTheme(t, "room_shell_B", themeID)

	// 行落库：theme_id 原样落 generations（迁移 1018 列）。
	var rowTheme string
	require.NoError(t, e.pool.QueryRow(ctx,
		`SELECT COALESCE(theme_id,'') FROM generations WHERE id = $1`, taskID).Scan(&rowTheme))
	assert.Equal(t, themeID, rowTheme)
	// EvTaskCreated payload 带 themeId。
	var payload []byte
	require.NoError(t, e.pool.QueryRow(ctx,
		`SELECT payload FROM generation_events WHERE task_id = $1 AND type = $2 ORDER BY id LIMIT 1`,
		taskID, EvTaskCreated).Scan(&payload))
	var ev map[string]any
	require.NoError(t, json.Unmarshal(payload, &ev))
	assert.Equal(t, themeID, ev["themeId"], "task_created payload 带 themeId")

	// 执行：claim（1010 函数增补 theme_id 列）→ 引擎 → 回写。
	require.NoError(t, e.d.runTask(ctx, taskID))

	require.Len(t, sink.calls, 1, "BuildProjectDoc 成功后回写恰好一次")
	assert.Equal(t, themeID, sink.calls[0].themeID)
	assert.NotEmpty(t, sink.calls[0].doc, "回写文档非空")
	assert.Contains(t, string(sink.calls[0].doc), "scene", "回写的是 ProjectDoc JSON")

	// theme_doc_written 事件（ok=true，payload 含 themeId）。
	require.NoError(t, e.pool.QueryRow(ctx,
		`SELECT payload FROM generation_events WHERE task_id = $1 AND type = $2 ORDER BY id DESC LIMIT 1`,
		taskID, EvThemeDocWritten).Scan(&payload))
	require.NoError(t, json.Unmarshal(payload, &ev))
	assert.Equal(t, themeID, ev["themeId"])
	assert.Equal(t, true, ev["ok"])

	// 任务本身 done（回写不影响终态）。
	var status string
	require.NoError(t, e.pool.QueryRow(ctx,
		`SELECT status FROM generations WHERE id = $1`, taskID).Scan(&status))
	assert.Equal(t, StatusDone, status)

	// 对照：经典任务（不带 themeId）→ 不回写、无 theme_doc_written。
	classicID := e.createTask(t, "room_shell_B")
	require.NoError(t, e.d.runTask(ctx, classicID))
	assert.Len(t, sink.calls, 1, "经典任务不回写")
	var nEvents int
	require.NoError(t, e.pool.QueryRow(ctx,
		`SELECT count(*) FROM generation_events WHERE task_id = $1 AND type = $2`,
		classicID, EvThemeDocWritten).Scan(&nEvents))
	assert.Equal(t, 0, nEvents)
}

// TestIntegrationThemeWriteBackFailureBestEffort：sink 失败 = best-effort——
// theme_doc_written 失败事件（ok=false）+ log 告警，任务终态照常 done（契约：
// 回写失败不影响任务终态）。
func TestIntegrationThemeWriteBackFailureBestEffort(t *testing.T) {
	e := newStickerEnv(t, nil)
	ctx := context.Background()

	const themeID = "thm-user-2"
	e.d.ThemeGuard = &themeGuardStub{owned: map[string]string{themeID: e.wsID}}
	e.d.ThemeDocSink = &themeDocSinkStub{err: errors.New("db write failed")}

	taskID := e.createTaskWithTheme(t, "room_shell_B", themeID)
	require.NoError(t, e.d.runTask(ctx, taskID))

	var status string
	require.NoError(t, e.pool.QueryRow(ctx,
		`SELECT status FROM generations WHERE id = $1`, taskID).Scan(&status))
	assert.Equal(t, StatusDone, status, "回写失败不影响任务终态")

	var payload []byte
	require.NoError(t, e.pool.QueryRow(ctx,
		`SELECT payload FROM generation_events WHERE task_id = $1 AND type = $2 ORDER BY id DESC LIMIT 1`,
		taskID, EvThemeDocWritten).Scan(&payload))
	var ev map[string]any
	require.NoError(t, json.Unmarshal(payload, &ev))
	assert.Equal(t, themeID, ev["themeId"])
	assert.Equal(t, false, ev["ok"], "失败事件 ok=false")
	assert.NotEmpty(t, ev["reason"], "失败事件带 reason")

	// 配额照常结算（终态未被回写失败牵连）。
	require.NoError(t, e.pool.QueryRow(ctx,
		`SELECT status FROM quota_reservation WHERE idempotency_key = $1`, taskID).Scan(&status))
	assert.Equal(t, "settled", status)
}
