package sticker

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/webx"
	"github.com/haozing/ploykit/quota"

	"myproduct/internal/devtenant"
)

// ---- P0-1d：非 BYPASSRLS 角色全链路集成探针（2026-11-07 审计）----
//
// dev 库角色 pk 是 superuser+BYPASSRLS——RLS 对它静默失效，只用 pk 跑的测试
// 证明不了任何租户隔离。本文件在测试内自建 NOBYPASSRLS 探针角色
// （sticker_rls_test，自建自清理），用它驱动：
//   - worker 服务通道全链路（claim SECURITY DEFINER → 租户 GUC 读写 → finalize）；
//   - 用户通道（create/get/贴纸与产物读取）；
//   - 认领租约互斥（他例持新租约不可认领，过期可接管）与清扫候选口径。

// rlsProbeRole 是探针角色名（固定名 + 幂等重建，测试结束删除）。
const rlsProbeRole = "sticker_rls_test"

// dropRLSRole 彻底清理探针角色（先踢连接、再回收全部授权，最后删角色；
// 漏掉 sequences 的 REVOKE 会让 DROP ROLE 因依赖失败、残留角色污染后续测试）。
func dropRLSRole(admin *pgxpool.Pool) {
	ctx := context.Background()
	_, _ = admin.Exec(ctx,
		`SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE usename = $1`, rlsProbeRole)
	for _, stmt := range []string{
		`REVOKE ALL ON ALL TABLES IN SCHEMA public FROM ` + rlsProbeRole,
		`REVOKE ALL ON ALL SEQUENCES IN SCHEMA public FROM ` + rlsProbeRole,
		`REVOKE ALL ON SCHEMA public, app FROM ` + rlsProbeRole,
		`DROP ROLE ` + rlsProbeRole,
	} {
		_, _ = admin.Exec(ctx, stmt)
	}
}

// newRLSRolePool 自建 NOBYPASSRLS 探针角色并返回其连接池（自清理）。
func newRLSRolePool(t *testing.T, admin *pgxpool.Pool) *pgxpool.Pool {
	t.Helper()
	ctx := context.Background()
	dsn := os.Getenv(testDSNEnv)
	u, err := url.Parse(dsn)
	require.NoError(t, err, "TEST_DATABASE_URL 应为合法 DSN")

	// 幂等重建：上次崩溃遗留的角色（含授权依赖）先彻底清掉。
	dropRLSRole(admin)
	_, err = admin.Exec(ctx,
		fmt.Sprintf(`CREATE ROLE %s LOGIN PASSWORD '%s' NOBYPASSRLS`, rlsProbeRole, rlsProbeRole))
	require.NoError(t, err, "探针角色需要 CREATEROLE/superuser（检查 TEST_DATABASE_URL 用户）")
	for _, stmt := range []string{
		`GRANT USAGE ON SCHEMA public, app TO ` + rlsProbeRole,
		`GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO ` + rlsProbeRole,
		`GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO ` + rlsProbeRole,
	} {
		_, err := admin.Exec(ctx, stmt)
		require.NoError(t, err, "stmt=%s", stmt)
	}

	u.User = url.UserPassword(rlsProbeRole, rlsProbeRole)
	pool, err := pgxpool.New(ctx, u.String())
	require.NoError(t, err)
	t.Cleanup(func() {
		pool.Close()
		dropRLSRole(admin)
	})
	return pool
}

// rlsDeps 用探针角色连接池装配一份 Deps（worker 身份可指定）。
func rlsDeps(e *stickerEnv, rpool *pgxpool.Pool, workerID string) *Deps {
	return &Deps{
		Pool:         rpool,
		Quota:        quota.NewService(rpool),
		Hub:          e.hub,
		Store:        e.store,
		Templates:    testRegistry(),
		TemplatesDir: filepath.Join("testdata", "templates"),
		Gen:          &fakeGen{},
		Cutter:       &fakeCut{},
		Docs:         FakeProjectDocBuilder{},
		WorkerID:     workerID,
	}
}

// rlsSecondTenant 在测试里再建一个独立工作区（B 租户，互读探针对照）。
func rlsSecondTenant(t *testing.T, e *stickerEnv) *webx.Principal {
	t.Helper()
	ctx := context.Background()
	uniq := fmt.Sprintf("stk-rls-%d", time.Now().UnixNano())
	res, err := devtenant.Ensure(ctx, e.pool, slog.Default(), &devtenant.Options{
		Email:         uniq + "@test.local",
		WorkspaceSlug: uniq,
		WorkspaceName: "Sticker RLS Test B",
	})
	require.NoError(t, err)
	t.Cleanup(func() {
		cctx := context.Background()
		_, _ = e.pool.Exec(cctx, `DELETE FROM workspace WHERE id = $1`, res.WorkspaceID)
		_, _ = e.pool.Exec(cctx, `DELETE FROM "user" WHERE id = $1`, res.UserID)
	})
	return &webx.Principal{WorkspaceID: res.WorkspaceID, UserID: res.UserID, Role: "owner"}
}

func TestIntegrationRLSRoleFullChain(t *testing.T) {
	// 非 BYPASSRLS 角色下：用户通道创建 → 服务通道认领/执行/落库/结算全绿；
	// A/B 互读 404（RLS + 显式谓词双闸都在闸位上）。
	e := newStickerEnv(t, nil)
	ctx := context.Background()
	rpool := newRLSRolePool(t, e.pool)
	rd := rlsDeps(e, rpool, "rls-worker-1")

	// 用户通道（探针角色）：create 全链路（quota 预扣 + 租户通道三表初始行）。
	taskID := createVia(t, rd, e.wsID, e.userID)

	// 服务通道（探针角色 worker）：认领 → 执行 → 终态。
	require.NoError(t, rd.runTask(ctx, taskID))

	var status string
	require.NoError(t, e.pool.QueryRow(ctx,
		`SELECT status FROM generations WHERE id = $1`, taskID).Scan(&status))
	assert.Equal(t, StatusDone, status, "非 BYPASSRLS worker 全链路应完成任务")

	var sheetsDone, stickersOK int
	require.NoError(t, e.pool.QueryRow(ctx,
		`SELECT count(*) FROM generation_sheets WHERE task_id = $1 AND state = $2`,
		taskID, SheetDone).Scan(&sheetsDone))
	require.NoError(t, e.pool.QueryRow(ctx,
		`SELECT count(*) FROM generation_stickers WHERE task_id = $1 AND status = $2`,
		taskID, StickerOK).Scan(&stickersOK))
	assert.Equal(t, FacesCount*SheetsPerFace, sheetsDone)
	assert.Equal(t, 54, stickersOK)

	require.NoError(t, e.pool.QueryRow(ctx,
		`SELECT status FROM quota_reservation WHERE idempotency_key = $1`, taskID).Scan(&status))
	assert.Equal(t, "settled", status, "探针角色下 quota 结算应成功")

	// 用户通道（探针角色）：owner 可读全量。
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/api/v1/generations/"+taskID, nil)
	r.SetPathValue("id", taskID)
	rd.get(w, r, &webx.Principal{WorkspaceID: e.wsID, UserID: e.userID, Role: "owner"})
	require.Equal(t, 200, w.Code, "body=%s", w.Body.String())

	// A/B 互读：B（独立工作区，探针角色）读 A 的任务/贴纸/产物 → 404。
	bp := rlsSecondTenant(t, e)
	for name, call := range map[string]func(*httptest.ResponseRecorder){
		"get": func(w *httptest.ResponseRecorder) {
			r := httptest.NewRequest("GET", "/api/v1/generations/"+taskID, nil)
			r.SetPathValue("id", taskID)
			rd.get(w, r, bp)
		},
		"sticker": func(w *httptest.ResponseRecorder) {
			r := httptest.NewRequest("GET", "/api/v1/generations/"+taskID+"/stickers/left-01.png", nil)
			r.SetPathValue("id", taskID)
			r.SetPathValue("file", "left-01.png")
			rd.stickerPNG(w, r, bp)
		},
		"manifest": func(w *httptest.ResponseRecorder) {
			r := httptest.NewRequest("GET", "/api/v1/generations/"+taskID+"/manifest.json", nil)
			r.SetPathValue("id", taskID)
			rd.manifestJSON(w, r, bp)
		},
		"project_doc": func(w *httptest.ResponseRecorder) {
			r := httptest.NewRequest("GET", "/api/v1/generations/"+taskID+"/project_doc.json", nil)
			r.SetPathValue("id", taskID)
			rd.projectDocJSON(w, r, bp)
		},
	} {
		w := httptest.NewRecorder()
		call(w)
		assert.Equal(t, 404, w.Code, "B 读 A 的 %s 应 404（body=%s）", name, w.Body.String())
	}

	// 心跳/取消检查（探针角色，任务处于 generating 租约内）：
	// 本 worker 心跳 → 续租成功不误判取消；他例 worker 心跳（claimed_by 不匹配）
	// → 0 行 → 视为取消（租约易主即弃跑，杜绝双跑双计费）。
	heartbeatTask := createVia(t, rd, e.wsID, e.userID)
	_, ok, err := rd.claimTask(ctx, heartbeatTask)
	require.NoError(t, err)
	require.True(t, ok)
	idA, err := serviceIdentity(e.wsID)
	require.NoError(t, err)
	rd2 := rlsDeps(e, rpool, "rls-worker-2")
	assert.True(t, rd2.claimLost(ctx, idA, heartbeatTask), "他例 worker 心跳（claimed_by 不匹配）应报告取消")
	assert.False(t, rd.claimLost(ctx, idA, heartbeatTask), "本 worker（claimed_by 同值）心跳不应误判取消")
}

func TestIntegrationRLSRoleClaimLease(t *testing.T) {
	// P1-4 认领租约：pending 恒可领；generating 新租约他例不可领（双跑闸门）；
	// 租约过期/本人可领。清扫候选同口径（P1-5）。
	e := newStickerEnv(t, nil)
	ctx := context.Background()
	rpool := newRLSRolePool(t, e.pool)
	w1 := rlsDeps(e, rpool, "lease-worker-1")
	w2 := rlsDeps(e, rpool, "lease-worker-2")

	taskID := createVia(t, w1, e.wsID, e.userID)

	// w1 认领 pending → 成功；回读租约列。
	c1, ok, err := w1.claimTask(ctx, taskID)
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, e.wsID, c1.wsID)

	var claimedBy string
	var claimedAt time.Time
	require.NoError(t, e.pool.QueryRow(ctx,
		`SELECT claimed_by, claimed_at FROM generations WHERE id = $1`, taskID).
		Scan(&claimedBy, &claimedAt))
	assert.Equal(t, "lease-worker-1", claimedBy)

	// w2 认领 generating + 新租约 → 拒绝（双实例双跑闸门）。
	_, ok, err = w2.claimTask(ctx, taskID)
	require.NoError(t, err)
	assert.False(t, ok, "他例不得认领持有效租约的 generating 任务")

	// w1 自己重入（重启续跑）→ 允许。
	_, ok, err = w1.claimTask(ctx, taskID)
	require.NoError(t, err)
	assert.True(t, ok, "本 worker 凭同 id 续跑自己的租约")

	// 租约过期 → w2 可接管。
	_, err = e.pool.Exec(ctx,
		`UPDATE generations SET claimed_at = now() - interval '1 hour' WHERE id = $1`, taskID)
	require.NoError(t, err)
	_, ok, err = w2.claimTask(ctx, taskID)
	require.NoError(t, err)
	assert.True(t, ok, "租约过期后他例可接管（崩溃任务重投）")

	// 清扫候选口径（P1-5）：canceled 不在列；pending 恒在列。
	_, err = e.pool.Exec(ctx, `UPDATE generations SET status = 'canceled' WHERE id = $1`, taskID)
	require.NoError(t, err)
	assert.NotContains(t, sweepCandidates(t, rpool, "lease-worker-2", time.Hour), taskID)

	taskID2 := createVia(t, w1, e.wsID, e.userID)
	assert.Contains(t, sweepCandidates(t, rpool, "lease-worker-2", time.Hour), taskID2,
		"pending 恒为清扫候选")

	// 他人新租约的 generating 不在他人清扫候选；过期后在列。
	_, ok, err = w1.claimTask(ctx, taskID2)
	require.NoError(t, err)
	require.True(t, ok)
	assert.NotContains(t, sweepCandidates(t, rpool, "lease-worker-2", time.Hour), taskID2,
		"他例有效租约不重投")
	_, err = e.pool.Exec(ctx,
		`UPDATE generations SET claimed_at = now() - interval '2 hour' WHERE id = $1`, taskID2)
	require.NoError(t, err)
	assert.Contains(t, sweepCandidates(t, rpool, "lease-worker-2", time.Hour), taskID2,
		"租约过期的 generating 进清扫候选（P1-5）")
}

// sweepCandidates 直查清扫候选函数（服务通道合法面，非 BYPASSRLS 角色经
// EXECUTE 调用）。
func sweepCandidates(t *testing.T, pool *pgxpool.Pool, worker string, lease time.Duration) []string {
	t.Helper()
	rows, err := pool.Query(context.Background(),
		`SELECT id FROM app.sticker_sweep_candidates($1, $2, $3)`, worker, lease, 50)
	require.NoError(t, err)
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		require.NoError(t, rows.Scan(&id))
		ids = append(ids, id)
	}
	require.NoError(t, rows.Err())
	return ids
}

// createVia 走真实 create handler 建任务（dep 决定走哪个角色的通道）。
func createVia(t *testing.T, d *Deps, wsID, userID string) string {
	t.Helper()
	w := httptest.NewRecorder()
	body := `{"templateId":"room_shell_B"}`
	r := httptest.NewRequest("POST", "/api/v1/generations", strings.NewReader(body))
	d.create(w, r, &webx.Principal{WorkspaceID: wsID, UserID: userID, Role: "owner"})
	require.Equal(t, 202, w.Code, "body=%s", w.Body.String())
	var resp createResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	return resp.TaskID
}
