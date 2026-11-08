package sticker

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/haozing/ploykit/platform/pg"

	"myproduct/internal/providers/llm"
)

// S1 规划（docs/10 v2 §3）：brief 非空 + LLM 通道可用时，DeepSeek 一次调用
// 产出 30 件物品计划 {desc_en,label_zh}。校验失败（五张不齐/件数不符/去重
// 违例）重试 ≤2，仍败回退静态清单（事件 plan_fallback，任务不失败）；成功
// 落库 generation_sheets.planned_items（JSONB 快照）+ 每张 sheet_planned 事件，
// 并以 planned desc_en 顶替图纸静态清单驱动 S3 生成（内容随任务动态化）。

// PlannedItem 是计划里的一件物品（planned_items JSONB 数组元素）。
type PlannedItem struct {
	DescEn  string `json:"desc_en"`
	LabelZh string `json:"label_zh"`
}

// planResponse 是 LLM 的输出 schema：{sheets:[{id,items:[{desc_en,label_zh}]}]}。
type planResponse struct {
	Sheets []struct {
		ID    string `json:"id"`
		Items []struct {
			DescEn  string `json:"desc_en"`
			LabelZh string `json:"label_zh"`
		} `json:"items"`
	} `json:"sheets"`
}

// planSystemPrompt 规划器约束（docs/10 v2 §3 S1 的五条规则，原文钉版勿改写）。
const planSystemPrompt = `你是室内贴纸物品规划器。给定房间主题与风格化房间图，为五张图纸规划物品。规则：
1. 只输出 JSON 对象，形状为 {"sheets":[{"id":"<图纸id>","items":[{"desc_en":"...","label_zh":"..."}]}]}，不要输出任何其他文字。
2. sheets 必须恰好覆盖给定的五张图纸 id，一张不缺、一张不多。
3. 每张图纸的 items 恰好为给定件数，顺序即槽位顺序。
4. 所有物品的 desc_en 全局去重：任何两件物品不得是同一种物品（允许同类的不同变体，描述必须可区分）。
5. 贴合主题与风格：物品应能出现在该风格的房间里；地毯类图纸的物品必须是地毯/垫子（rug/mat/carpet）等平铺物。`

// buildSheetPlan 调 LLM 产出并校验 30 件计划：attempts = 1 + PlanRetries 次重试。
// shellPNG 非空时随请求注入（VLM 看风格壳取主题元素）。全部失败返回 nil+err。
func buildSheetPlan(ctx context.Context, llmC ChatJSONClient, tpl Template, brief, styleText string,
	shellPNG []byte) (map[string][]PlannedItem, error) {
	if brief == "" {
		brief = "Derive the item list yourself: choose household objects whose theme, " +
			"mood and color story match the room interior shown in the attached image."
	}
	user := planUserPrompt(tpl, brief, styleText)
	var lastErr error
	for attempt := 0; attempt <= PlanRetries; attempt++ {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		req := llm.ChatRequest{System: planSystemPrompt, User: user, MaxTokens: 4096}
		if len(shellPNG) > 0 {
			req.Images = []llm.ImagePart{{PNG: shellPNG}}
		}
		var out planResponse
		if err := llmC.ChatJSON(ctx, req, &out); err != nil {
			lastErr = err
			continue
		}
		plan, err := validatePlan(tpl, &out)
		if err != nil {
			lastErr = err
			continue
		}
		return plan, nil
	}
	return nil, lastErr
}

// rugSoftWarnings 报告 rug 类图纸中不像平铺物的计划件（docs/10 v2 §3：
// rug 类平铺词为软校验——只告警不拒绝，计划仍接受）。
func rugSoftWarnings(tpl Template, plan map[string][]PlannedItem) []string {
	var out []string
	for _, sp := range tpl.Sheets {
		if sp.Class != SheetClassRugFloor {
			continue
		}
		for _, it := range plan[sp.ID] {
			if !rugLike(it.DescEn) {
				out = append(out, sp.ID+":"+it.DescEn)
			}
		}
	}
	return out
}

// PlanRetries 是 S1 校验失败的重试上限（docs/10 v2：失败重试 ≤2）。
const PlanRetries = 2

// planUserPrompt 组装 user 消息：brief（主题）+ 槽位结构（图纸 id/类/朝向/件数）
// + 静态清单作参考 + 自定义风格提示。
func planUserPrompt(tpl Template, brief, styleText string) string {
	var b strings.Builder
	b.WriteString("主题：" + brief + "\n")
	if styleText != "" {
		b.WriteString("房间风格：" + styleText + "\n")
	}
	b.WriteString("参考风格图见附图（如有）。\n")
	b.WriteString("五张图纸（id | 类别 | 每张件数 | 静态清单仅作风格与数量参考，输出应贴合主题）：\n")
	for _, sp := range tpl.Sheets {
		count := sp.Count
		if count <= 0 {
			count = DefaultSheetCount
		}
		fmt.Fprintf(&b, "- %s | %s | %d 件 | 参考: %s\n",
			sp.ID, sp.Class, count, strings.Join(sp.Items, "; "))
	}
	return b.String()
}

// validatePlan 校验 LLM 计划（docs/10 v2 §3）：五张齐、每张 6 件、desc_en 非空、
// 全局去重（小写归一）；rug 类平铺词为软校验（违例只告警不拒绝）。
// 返回按图纸 id 索引的计划。
func validatePlan(tpl Template, out *planResponse) (map[string][]PlannedItem, error) {
	plan := make(map[string][]PlannedItem, len(tpl.Sheets))
	for _, s := range out.Sheets {
		plan[s.ID] = make([]PlannedItem, 0, len(s.Items))
		for _, it := range s.Items {
			plan[s.ID] = append(plan[s.ID], PlannedItem{DescEn: strings.TrimSpace(it.DescEn), LabelZh: strings.TrimSpace(it.LabelZh)})
		}
	}
	seen := map[string]bool{}
	for _, sp := range tpl.Sheets {
		items, ok := plan[sp.ID]
		if !ok {
			return nil, fmt.Errorf("缺图纸 %s", sp.ID)
		}
		if len(items) != sp.Count {
			return nil, fmt.Errorf("图纸 %s 件数 %d != %d", sp.ID, len(items), sp.Count)
		}
		isRug := sp.Class == SheetClassRugFloor
		for i, it := range items {
			if it.DescEn == "" {
				return nil, fmt.Errorf("图纸 %s 第 %d 件 desc_en 为空", sp.ID, i+1)
			}
			key := strings.ToLower(it.DescEn)
			if seen[key] {
				return nil, fmt.Errorf("desc_en 重复: %s", it.DescEn)
			}
			seen[key] = true
			_ = isRug // rug 类平铺词为软校验（rugSoftWarnings），不在硬校验拒绝
		}
	}
	if len(plan) != len(tpl.Sheets) {
		return nil, fmt.Errorf("sheets 出现未知图纸 id")
	}
	return plan, nil
}

// rugLike 是 rug 类平铺词软校验的词表匹配。
func rugLike(desc string) bool {
	d := strings.ToLower(desc)
	for _, w := range []string{"rug", "mat", "carpet", "blanket", "towel"} {
		if strings.Contains(d, w) {
			return true
		}
	}
	return false
}

// planSheetItems 是 execute 的 S1 接线：调 buildSheetPlan → 成功则 planned_items
// 落库 + sheet_planned 事件 + 计划返回；失败记 plan_fallback 返回 nil（静态清单
// 兜底，任务不失败）。
func (d *Deps) planSheetItems(ctx context.Context, id pg.Identity, taskID string, c claim,
	tpl Template, brief string, shell styleShell) map[string][]PlannedItem {
	// 门控（docs/10 v2）：brief 非空 → 主题规划；styled 任务无 brief → 由
	// 风格壳图推导主题（用户只选风格卡也应得到主题化物品清单）；两者皆无 →
	// 静态清单（经典路径，零额外调用）。
	if d.LLM == nil || (brief == "" && !shell.styled) {
		return nil
	}
	// 断点续跑：planned_items 已落库的部分直接复用（与已生成图纸的 prompt
	// 内容保持一致；全空 = 首跑）。sheet_planned 事件不重发（前次已落）。
	if existing := d.loadExistingPlan(ctx, id, taskID); existing != nil {
		return existing
	}
	plan, err := buildSheetPlan(ctx, d.LLM, tpl, brief, c.styleText, shell.png)
	if err != nil {
		d.log().Warn("sticker: sheet plan failed, fallback to static items",
			"task_id", taskID, "err", err)
		d.recordEvent(ctx, c.wsID, taskID, EvPlanFallback, map[string]any{
			"reason": err.Error(),
		})
		return nil
	}
	if soft := rugSoftWarnings(tpl, plan); len(soft) > 0 {
		d.log().Warn("sticker: rug sheet has non-flat planned items (soft check)",
			"task_id", taskID, "items", strings.Join(soft, ", "))
	}
	for _, sp := range tpl.Sheets {
		items := plan[sp.ID]
		raw, err := json.Marshal(items)
		if err == nil {
			if _, err := pg.TenantExec(ctx, d.Pool, id, `
				UPDATE generation_sheets SET planned_items = $3
				WHERE task_id = $1 AND face = $2`,
				taskID, sp.ID, raw); err != nil {
				d.log().Warn("sticker: persist planned_items", "task_id", taskID,
					"face", sp.ID, "err", err)
			}
		}
		d.recordEvent(ctx, c.wsID, taskID, EvSheetPlanned, map[string]any{
			"face": sp.ID, "count": len(items),
		})
	}
	return plan
}

// planDescs 把一张图纸的计划展开为 desc_en 清单（S3 prompt 输入；计划缺失
// 返回 nil → 引擎用模板静态清单）。
func planDescs(plan map[string][]PlannedItem, sheetID string) []string {
	items, ok := plan[sheetID]
	if !ok {
		return nil
	}
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, it.DescEn)
	}
	return out
}

// loadExistingPlan 读回本任务已落库的 planned_items（断点续跑复用，防二次
// LLM 调用与内容漂移）；一条都没有返回 nil。
func (d *Deps) loadExistingPlan(ctx context.Context, id pg.Identity, taskID string) map[string][]PlannedItem {
	var plan map[string][]PlannedItem
	err := pg.WithTenant(ctx, d.Pool, id, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT face, planned_items FROM generation_sheets
			WHERE task_id = $1 AND planned_items IS NOT NULL`, taskID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var face string
			var raw []byte
			if err := rows.Scan(&face, &raw); err != nil {
				return err
			}
			var items []PlannedItem
			if err := json.Unmarshal(raw, &items); err != nil {
				continue // 坏快照按缺失处理（该图纸回退静态清单）
			}
			if plan == nil {
				plan = map[string][]PlannedItem{}
			}
			plan[face] = items
		}
		return rows.Err()
	})
	if err != nil {
		d.log().Warn("sticker: load existing plan", "task_id", taskID, "err", err)
		return nil
	}
	return plan
}

// planLabel 槽位 idx 的计划名（D0 planned_desc 兜底）：计划 label_zh 优先，
// 空 label_zh 或无计划回退静态清单 desc_en（docs/10 v2：无计划 = 静态 desc_en）。
func planLabel(plan map[string][]PlannedItem, sp SheetSpec, idx int) string {
	if items, ok := plan[sp.ID]; ok && idx >= 1 && idx <= len(items) {
		if items[idx-1].LabelZh != "" {
			return items[idx-1].LabelZh
		}
		return items[idx-1].DescEn
	}
	if idx >= 1 && idx <= len(sp.Items) {
		return sp.Items[idx-1]
	}
	return ""
}
