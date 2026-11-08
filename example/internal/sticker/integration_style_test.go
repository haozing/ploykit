package sticker

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ---- docs/10 v2 动态物品流水线：DB 集成测试（TEST_DATABASE_URL 门控）----
// 覆盖：风格输入落库（1013 列）、S0 缓存与回退、S1 计划落库与回退、D0 命名
// 落库与低置信回退、S3 参考路由、默认路径回归锁（零额外调用）。
// 通道全 fake：StyleGen=fakeStyleGen、LLM=fakeLLM；hiapi/DeepSeek 真通道探针
// 由 I2 负责（本任务零真实调用授权）。

// useRealSheetPNGs 让宫格假件落真实 PNG 文件（D0 识图钩子要 os.ReadFile）；
// 路径放临时目录，键进文件名（sanitized）。
func (e *stickerEnv) useRealSheetPNGs(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	e.gen.onCall = func(n int, prompt, dedupeKey string) (string, error) {
		e.prompts.record(dedupeKey, prompt)
		name := strings.Map(func(r rune) rune {
			switch {
			case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
				return r
			default:
				return '_'
			}
		}, dedupeKey)
		path := filepath.Join(dir, fmt.Sprintf("%s-%d.png", name, n))
		if err := writeRectPNG(path, 512, 512); err != nil {
			return "", err
		}
		return path, nil
	}
}

// createTaskWithStyle 走真实 create handler（v2 风格输入形状）。
func (e *stickerEnv) createTaskWithStyle(t *testing.T, templateID, styleID, styleBrief, brief string) string {
	t.Helper()
	body := map[string]string{"templateId": templateID}
	if styleID != "" {
		body["styleId"] = styleID
	}
	if styleBrief != "" {
		body["styleBrief"] = styleBrief
	}
	if brief != "" {
		body["brief"] = brief
	}
	raw, err := json.Marshal(body)
	require.NoError(t, err)
	w := httptest.NewRecorder()
	r := httptest.NewRequest("POST", "/api/v1/generations", strings.NewReader(string(raw)))
	e.d.create(w, r, e.principal())
	require.Equal(t, 202, w.Code, "body=%s", w.Body.String())
	var resp createResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	return resp.TaskID
}

// getTask 走真实 GET handler（全量对账端点）。
func (e *stickerEnv) getTask(t *testing.T, taskID string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/api/v1/generations/"+taskID, nil)
	r.SetPathValue("id", taskID)
	e.d.get(w, r, e.principal())
	require.Equal(t, 200, w.Code, "body=%s", w.Body.String())
	return w
}

// namingJSON 是 D0 视觉通道的 canned 输出：1/4 recognized、2 空 label、3 低置信、
// 5/6 空槽 null——四条回退分支一次覆盖（fakeLLM 耗尽后重复最后一条，五张宫格
// 共用同一份输出）。
const namingJSON = `[` +
	`{"idx":1,"label_zh":"名一","desc_en":"one","confidence":0.95},` +
	`{"idx":2,"label_zh":"","desc_en":"two","confidence":0.9},` +
	`{"idx":3,"label_zh":"低置信","desc_en":"three","confidence":0.3},` +
	`{"idx":4,"label_zh":"名四","desc_en":"four","confidence":0.8},` +
	`null,null]`

func TestIntegrationStylePresetFlow(t *testing.T) {
	e := newStickerEnv(t, nil)
	e.useRealSheetPNGs(t)
	e.llm.steps = []llmStep{
		{content: goodPlanJSON()},
		{content: namingJSON},
	}
	ctx := context.Background()

	taskID := e.createTaskWithStyle(t, "sheet_room", "ocean", "", "海底城堡")
	require.NoError(t, e.d.runTask(ctx, taskID))

	// 1013 落库：style_source/style_id/style_brief（JSON{brief}）。
	var styleSource, styleID, styleBrief string
	require.NoError(t, e.pool.QueryRow(ctx,
		`SELECT style_source, style_id, COALESCE(style_brief,'') FROM generations WHERE id = $1`, taskID).
		Scan(&styleSource, &styleID, &styleBrief))
	assert.Equal(t, presetStyleSource("ocean"), styleSource)
	assert.Equal(t, "ocean", styleID)
	siStyle, siBrief := parseStyleInputs(styleBrief)
	assert.Empty(t, siStyle, "预设卡不落自定义风格原文")
	assert.Equal(t, "海底城堡", siBrief)

	// S0：预设卡缓存写入（共享 key + 任务壳 key）。
	for _, key := range []string{styleShellCacheKey("sheet_room", "ocean"), shellKey(taskID)} {
		rc, _, err := e.store.Open(ctx, key)
		require.NoError(t, err, "key=%s", key)
		_ = rc.Close()
	}
	require.Len(t, e.styleGen.all(), 2, "S0 风格壳 + S2 风格样本各一次")
	rc, _, err := e.store.Open(ctx, styleSampleKey(taskID))
	require.NoError(t, err, "S2 样本落 gen/{task}/style_sample.png")
	_ = rc.Close()

	// S1：planned_items 落库（5 行 JSONB 快照）。
	var plannedRows int
	require.NoError(t, e.pool.QueryRow(ctx,
		`SELECT count(*) FROM generation_sheets WHERE task_id = $1 AND planned_items IS NOT NULL`, taskID).
		Scan(&plannedRows))
	assert.Equal(t, 5, plannedRows)

	// S3：宫格 prompt 用计划 desc_en（内容随任务动态化）。
	p := e.prompts.of(taskID + ":wall_left_furniture:a1")
	assert.Contains(t, p, "coral bed", "planned desc_en 驱动生成 prompt")
	assert.NotContains(t, p, "wooden bed with patchwork quilt", "静态清单被顶替")

	// D0：label/planned_desc/label_source 落库（wall_left_furniture 逐槽对账，
	// 与纯函数 resolveNaming 的期望一致）。
	rows, err := e.pool.Query(ctx, `
		SELECT idx, label, planned_desc, label_source FROM generation_stickers
		WHERE task_id = $1 AND face = $2 ORDER BY idx`, taskID, "wall_left_furniture")
	require.NoError(t, err)
	type slotRow struct {
		Label    *string
		Planned  *string
		LabelSrc string
	}
	got := map[int]slotRow{}
	for rows.Next() {
		var idx int
		var r slotRow
		require.NoError(t, rows.Scan(&idx, &r.Label, &r.Planned, &r.LabelSrc))
		got[idx] = r
	}
	rows.Close()
	require.NoError(t, rows.Err())
	require.Len(t, got, 6)

	tpl, _ := testRegistry().Get("sheet_room")
	var wallLeft SheetSpec
	for _, sp := range tpl.Sheets {
		if sp.ID == "wall_left_furniture" {
			wallLeft = sp
		}
	}
	var planOut planResponse
	require.NoError(t, json.Unmarshal([]byte(goodPlanJSON()), &planOut))
	plan, err := validatePlan(tpl, &planOut)
	require.NoError(t, err)
	var namingOut []*namedItem
	require.NoError(t, json.Unmarshal([]byte(namingJSON), &namingOut))
	want := resolveNaming(namingOut, 6, func(idx int) string {
		return planLabel(plan, wallLeft, idx)
	})
	for idx := 1; idx <= 6; idx++ {
		r := got[idx]
		if want[idx].Source == LabelSourceRecognized {
			require.NotNil(t, r.Label, "idx %d 应 recognized", idx)
			assert.Equal(t, want[idx].Label, *r.Label)
			assert.Equal(t, LabelSourceRecognized, r.LabelSrc)
		} else {
			assert.Nil(t, r.Label, "idx %d 应回退 planned", idx)
			require.NotNil(t, r.Planned)
			assert.Equal(t, want[idx].Planned, *r.Planned)
			assert.Equal(t, LabelSourcePlanned, r.LabelSrc)
		}
	}

	// manifest label 组装序（recognized → planned）与 DB 一致。
	w := e.getTask(t, taskID)
	var gr getResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &gr))
	require.NotNil(t, gr.Manifest)
	var m manifest
	require.NoError(t, json.Unmarshal(gr.Manifest, &m))
	for _, s := range m.Stickers {
		if !strings.HasPrefix(s.ID, "wall_left_furniture-") {
			continue
		}
		// manifest label 组装序：recognized 名优先，否则 planned 名。
		wantLabel := want[s.Index].Label
		if wantLabel == "" {
			wantLabel = want[s.Index].Planned
		}
		assert.Equal(t, wantLabel, s.Label, "%s label", s.ID)
	}
	rcDoc, _, err := e.store.Open(ctx, projectDocKey(taskID))
	require.NoError(t, err, "ProjectDoc 产出（label 透传契约见 projectdoc_contract_test）")
	_ = rcDoc.Close()

	// 事件首见序（v2 阶段事件先于引擎事件：S0/S1 在 Run 前执行；D0 命名在
	// 切图后、逐件落库前——face_started 与 sticker_done 之间）。
	assertEventTypeOrder(t, e.pool, taskID, []string{
		EvTaskCreated, EvStyleShellReady, EvSheetPlanned, EvTaskStarted,
		EvFaceStarted, EvStickersNamed, EvStickerDone, EvFaceDone, EvTaskCutting, EvTaskDone,
	})
	var namedRows int
	require.NoError(t, e.pool.QueryRow(ctx,
		`SELECT count(*) FROM generation_events WHERE task_id = $1 AND type = $2`, taskID, EvStickersNamed).
		Scan(&namedRows))
	assert.Equal(t, 5, namedRows, "每图纸一条 stickers_named")

	var status string
	require.NoError(t, e.pool.QueryRow(ctx,
		`SELECT status FROM quota_reservation WHERE idempotency_key = $1`, taskID).Scan(&status))
	assert.Equal(t, "settled", status)
}

func TestIntegrationStyleShellFallback(t *testing.T) {
	// S0 两连败 → 回退模板原壳：无 S2/背景覆盖，S3 走模板 refs，任务不失败。
	e := newStickerEnv(t, nil)
	e.styleGen.failFirst = 2
	ctx := context.Background()

	taskID := e.createTaskWithStyle(t, "sheet_room", "ocean", "", "")
	require.NoError(t, e.d.runTask(ctx, taskID))

	frame := hubFrame(t, e.hub, EvStyleShellFallback)
	assert.Equal(t, "preset", frame["source"])
	_, _, err := e.store.Open(ctx, styleShellCacheKey("sheet_room", "ocean"))
	assert.Error(t, err, "回退不写缓存")
	_, _, err = e.store.Open(ctx, shellKey(taskID))
	assert.Error(t, err)
	_, _, err = e.store.Open(ctx, styleSampleKey(taskID))
	assert.Error(t, err, "无壳则 S2 不发生")
	assert.Len(t, e.styleGen.all(), 2, "只重 roll，不做样本")

	// S3：图纸 refs 原样（模板静态彩图）——prompt 不受影响，任务照常 done。
	w := e.getTask(t, taskID)
	var gr getResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &gr))
	assert.Equal(t, StatusDone, gr.Status)
	assert.NotContains(t, e.prompts.of(taskID+":wall_left_furniture:a1"), "coral bed", "无 brief 无规划 → 静态清单")
}

func TestIntegrationStyleCustomShell(t *testing.T) {
	e := newStickerEnv(t, nil)
	e.useRealSheetPNGs(t)
	e.llm.steps = []llmStep{{content: goodPlanJSON()}, {content: namingJSON}}
	ctx := context.Background()

	taskID := e.createTaskWithStyle(t, "sheet_room", "custom", "赛博朋克霓虹", "星际小屋")
	require.NoError(t, e.d.runTask(ctx, taskID))

	var styleSource, styleBrief string
	require.NoError(t, e.pool.QueryRow(ctx,
		`SELECT style_source, COALESCE(style_brief,'') FROM generations WHERE id = $1`, taskID).
		Scan(&styleSource, &styleBrief))
	assert.Equal(t, StyleSourceCustom, styleSource)
	siStyle, siBrief := parseStyleInputs(styleBrief)
	assert.Equal(t, "赛博朋克霓虹", siStyle)
	assert.Equal(t, "星际小屋", siBrief)

	// 自定义壳落任务 key（无共享缓存）；S0 prompt 注入钉版模板。
	rc, _, err := e.store.Open(ctx, shellKey(taskID))
	require.NoError(t, err)
	_ = rc.Close()
	calls := e.styleGen.all()
	require.GreaterOrEqual(t, len(calls), 1)
	assert.Equal(t, fmt.Sprintf(styleShellPromptTemplate, "赛博朋克霓虹"), calls[0].prompt)

	// S1 计划照常（brief 驱动）。
	assert.Contains(t, e.prompts.of(taskID+":wall_left_furniture:a1"), "coral bed")
	_ = hubFrame(t, e.hub, EvStyleShellReady)
}

func TestIntegrationPlanFallback(t *testing.T) {
	// S1 三连败 → plan_fallback → 静态清单驱动；D0 命名照常（视觉通道独立）。
	// fakeLLM 步骤耗尽后重复最后一条：前三条 err 供 S1 的 1+2 次尝试，第四条
	// 起 namingJSON 供 D0（五张宫格共用，覆盖逐槽回退分支）。
	e := newStickerEnv(t, nil)
	e.useRealSheetPNGs(t)
	e.llm.steps = []llmStep{
		{err: fmt.Errorf("llm down")},
		{err: fmt.Errorf("llm down")},
		{err: fmt.Errorf("llm down")},
		{content: namingJSON},
	}
	ctx := context.Background()

	taskID := e.createTaskWithStyle(t, "sheet_room", "ocean", "", "海底城堡")
	require.NoError(t, e.d.runTask(ctx, taskID))

	frame := hubFrame(t, e.hub, EvPlanFallback)
	assert.Contains(t, frame["reason"], "llm down")

	var plannedRows int
	require.NoError(t, e.pool.QueryRow(ctx,
		`SELECT count(*) FROM generation_sheets WHERE task_id = $1 AND planned_items IS NOT NULL`, taskID).
		Scan(&plannedRows))
	assert.Equal(t, 0, plannedRows, "回退不落计划快照")

	p := e.prompts.of(taskID + ":wall_left_furniture:a1")
	assert.Contains(t, p, "wooden bed with patchwork quilt", "静态清单兜底")
	assert.NotContains(t, p, "coral bed")

	// 任务照常 done；D0 命名仍生效（wall_decor recognized）。
	w := e.getTask(t, taskID)
	var gr getResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &gr))
	assert.Equal(t, StatusDone, gr.Status)
	var m manifest
	require.NoError(t, json.Unmarshal(gr.Manifest, &m))
	for _, s := range m.Stickers {
		if strings.HasPrefix(s.ID, "wall_decor-01") {
			assert.Equal(t, "名一", s.Label, "识图命名与规划解耦")
		}
	}
}

func TestIntegrationDefaultPathRegressionLock(t *testing.T) {
	// 默认路径回归锁（任务第 8 条）：不传 styleId/styleBrief/brief →
	// 行为与现状完全一致（静态清单、模板壳、无 S0/S1/S2/D0，零额外调用）。
	e := newStickerEnv(t, nil)
	ctx := context.Background()

	taskID := e.createTask(t, "sheet_room")
	require.NoError(t, e.d.runTask(ctx, taskID))

	// 1013 列：template + NULL。
	var styleSource string
	var styleBrief *string
	require.NoError(t, e.pool.QueryRow(ctx,
		`SELECT style_source, style_brief FROM generations WHERE id = $1`, taskID).
		Scan(&styleSource, &styleBrief))
	assert.Equal(t, StyleSourceTemplate, styleSource)
	assert.Nil(t, styleBrief)

	// 零额外调用：风格生图与 LLM 通道均未被触碰。
	assert.Empty(t, e.styleGen.all(), "默认路径零生图额外调用")
	assert.Empty(t, e.llm.all(), "默认路径零 LLM 调用")

	// 无 v2 事件、无风格产物。
	for _, typ := range []string{EvStyleShellReady, EvStyleShellFallback, EvSheetPlanned, EvPlanFallback, EvStickersNamed} {
		var n int
		require.NoError(t, e.pool.QueryRow(ctx,
			`SELECT count(*) FROM generation_events WHERE task_id = $1 AND type = $2`, taskID, typ).Scan(&n))
		assert.Equal(t, 0, n, "事件 %s 不应出现", typ)
	}
	for _, key := range []string{shellKey(taskID), styleSampleKey(taskID)} {
		_, _, err := e.store.Open(ctx, key)
		assert.Error(t, err, "key=%s 默认路径无风格产物", key)
	}

	// 行为与现状一致：30 件、静态清单 prompt、label 现状逻辑（无前缀）。
	w := e.getTask(t, taskID)
	var gr getResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &gr))
	assert.Equal(t, StatusDone, gr.Status)
	var m manifest
	require.NoError(t, json.Unmarshal(gr.Manifest, &m))
	require.Len(t, m.Stickers, 30)
	for _, s := range m.Stickers {
		if strings.HasPrefix(s.ID, "wall_decor-") {
			assert.NotEmpty(t, s.Label)
			assert.False(t, strings.HasPrefix(s.Label, "墙饰·"), "label=%q", s.Label)
		} else {
			assert.Empty(t, s.Label)
		}
	}
	assert.Equal(t, 5, e.gen.calls(), "主链 5 次")
	assert.Contains(t, e.prompts.of(taskID+":wall_left_furniture:a1"), "wooden bed with patchwork quilt")
	var status string
	require.NoError(t, e.pool.QueryRow(ctx,
		`SELECT status FROM quota_reservation WHERE idempotency_key = $1`, taskID).Scan(&status))
	assert.Equal(t, "settled", status)
}
