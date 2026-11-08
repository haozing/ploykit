package sticker

import (
	"context"
	"os"
	"strconv"
	"strings"

	"github.com/haozing/ploykit/platform/pg"

	"myproduct/internal/providers/llm"
)

// D0 识图命名（docs/10 v2 §3 S5/§8）：每张宫格 1 次 DeepSeek 视觉调用——
// 整张宫格 PNG 进 Images，按阅读序（cutout.SortReadingOrder 同源）识别每件，
// 输出 {idx,label_zh,desc_en,confidence}，空槽 null。confidence≥0.6 且非空
// → label 落库（label_source=recognized）；否则回退 planned（planned_desc）。
// 调用失败全回退 planned，任务不失败。

// NamingConfidenceMin 是识图命名的置信门槛（docs/10 v2 §8：<0.6 回退 planned）。
const NamingConfidenceMin = 0.6

// namingSystemPrompt 识图器约束（docs/10 v2 §3 钉版原文 + 输出 schema 说明）。
const namingSystemPrompt = "你是贴纸识别器，3列×2行网格从左上到右下按阅读序列出每件物品。" +
	"只输出 JSON 数组（按槽位序），形状为 " +
	`[{"idx":1,"label_zh":"≤8字中文物品名","desc_en":"short english name","confidence":0.87}]，` +
	"空槽位输出 null。不要输出任何其他文字。"

// namedItem 是识图输出的单件；空槽 = null（指针为 nil）。
type namedItem struct {
	Idx        int      `json:"idx"`
	LabelZh    string   `json:"label_zh"`
	DescEn     string   `json:"desc_en"`
	Confidence *float64 `json:"confidence"`
}

// nameSheetStickers 是引擎 NameSheet 钩子的编排实现：读宫格 PNG → 1 次视觉
// 调用 → 逐槽命名决策 → label/planned_desc/label_source 落库（含 missing 槽位
// 的 planned_desc）→ stickers_named 事件 → 返回 idx→SlotNaming 供 manifest
// 组装。LLM 通道为 nil 或调用/解析失败 → 全回退 planned（不阻断任务，无事件）。
func (d *Deps) nameSheetStickers(ctx context.Context, id pg.Identity, wsID, taskID, face string,
	sp SheetSpec, expected int, pngPath string, plan map[string][]PlannedItem) map[int]SlotNaming {
	done := d.stageSpan(taskID, "S5_naming")
	outcome, recognizedN := "planned_fallback", 0
	defer func() { done("outcome", outcome, "recognized", recognizedN, "total", expected) }()
	fallback := func(source string) map[int]SlotNaming {
		out := make(map[int]SlotNaming, expected)
		for idx := 1; idx <= expected; idx++ {
			out[idx] = SlotNaming{Planned: planLabel(plan, sp, idx), Source: source}
		}
		return out
	}
	if d.LLM == nil || ctx.Err() != nil {
		return fallback(LabelSourcePlanned)
	}
	png, err := os.ReadFile(pngPath)
	if err != nil {
		d.log().Warn("sticker: naming skipped, sheet png unreadable", "task_id", taskID,
			"face", face, "err", err)
		return fallback(LabelSourcePlanned)
	}

	var items []*namedItem // 数组元素可为 null（空槽）→ 指针 nil
	err = d.LLM.ChatJSON(ctx, llm.ChatRequest{
		System:    namingSystemPrompt,
		User:      namingUserPrompt(face, sp, expected),
		Images:    []llm.ImagePart{{PNG: png}},
		MaxTokens: 2048,
	}, &items)
	if err != nil {
		d.log().Warn("sticker: naming call failed, all slots fall back to planned",
			"task_id", taskID, "face", face, "err", err)
		return fallback(LabelSourcePlanned)
	}
	naming := resolveNaming(items, expected, func(idx int) string {
		return planLabel(plan, sp, idx)
	})
	if err := d.saveNaming(ctx, id, taskID, face, naming); err != nil {
		// 落库失败不影响 manifest 命名（DB 列是加速对账面，任务真相在 manifest）。
		d.log().Warn("sticker: persist naming", "task_id", taskID, "face", face, "err", err)
	}
	recognized := 0
	for _, n := range naming {
		if n.Source == LabelSourceRecognized {
			recognized++
		}
	}
	outcome, recognizedN = "recognized", recognized
	d.recordEvent(ctx, wsID, taskID, EvStickersNamed, map[string]any{
		"face": face, "recognized": recognized, "total": expected,
	})
	return naming
}

// namingUserPrompt 组装识图 user 消息：图纸语境（类/朝向）+ 件数 + 阅读序提醒。
func namingUserPrompt(face string, sp SheetSpec, expected int) string {
	var b strings.Builder
	b.WriteString("识别这张贴纸宫格图。")
	if sp.Label != "" {
		b.WriteString("图纸「" + sp.Label + "」（" + face + "，" + sp.Class + "）。")
	}
	b.WriteString("期望恰好 " + strconv.Itoa(expected) + " 件，从左上到右下按阅读序逐件命名；")
	b.WriteString("空槽位（无物品的格子）对应元素输出 null。")
	return b.String()
}

// resolveNaming 纯函数命名决策（docs/10 v2 §8）：idx 命中、confidence≥0.6 且
// label_zh 非空 → recognized；否则 planned（planned = 计划 label_zh，无计划 =
// 静态 desc_en）。低置信/缺位在测试锁死。
func resolveNaming(items []*namedItem, expected int, planned func(idx int) string) map[int]SlotNaming {
	out := make(map[int]SlotNaming, expected)
	for idx := 1; idx <= expected; idx++ {
		n := SlotNaming{Planned: planned(idx), Source: LabelSourcePlanned}
		for _, it := range items {
			if it == nil {
				continue
			}
			if it.Idx != idx {
				continue
			}
			if it.Confidence != nil && *it.Confidence >= NamingConfidenceMin &&
				strings.TrimSpace(it.LabelZh) != "" {
				n.Label = strings.TrimSpace(it.LabelZh)
				n.Source = LabelSourceRecognized
			}
			break
		}
		out[idx] = n
	}
	return out
}

// saveNaming 把一组的命名落库：recognized → label 列；否则 label 置空、
// label_source=planned；planned_desc 一并写入（missing 槽位同样覆盖）。
// 单语句 unnest 批量更新（5 图纸 × 6 槽，各一次调用）。
func (d *Deps) saveNaming(ctx context.Context, id pg.Identity, taskID, face string,
	naming map[int]SlotNaming) error {
	idxs := make([]int, 0, len(naming))
	planned := make([]string, 0, len(naming))
	labels := make([]string, 0, len(naming))
	sources := make([]string, 0, len(naming))
	for idx := 1; idx <= len(naming); idx++ {
		n := naming[idx]
		idxs = append(idxs, idx)
		planned = append(planned, n.Planned)
		if n.Source == LabelSourceRecognized {
			labels = append(labels, n.Label)
			sources = append(sources, LabelSourceRecognized)
		} else {
			labels = append(labels, "")
			sources = append(sources, LabelSourcePlanned)
		}
	}
	_, err := pg.TenantExec(ctx, d.Pool, id, `
		UPDATE generation_stickers s
		SET planned_desc = v.planned,
		    label = nullif(v.label, ''),
		    label_source = v.src
		FROM unnest($3::int[], $4::text[], $5::text[], $6::text[]) AS v(idx, planned, label, src)
		WHERE s.task_id = $1 AND s.face = $2 AND s.idx = v.idx`,
		taskID, face, idxs, planned, labels, sources)
	return err
}
