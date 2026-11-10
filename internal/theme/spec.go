// Package theme 是用户自定义主题域（docs/template-themes-art-prompt-2026-11-09.md
// §5.6 用户自定义主题流 + 裁决 5 存储边界：公共模板 = assets 文件，用户私有主题 =
// 数据库）。用户输入一句话主题 → 分析器产出 ThemeSpec（LLM 规划照 sticker/plan.go
// 模式：钉版系统提示词 + 校验 + 重试≤2 + 词表兜底）→ 落库 user_themes → 提示词
// 装配复用 internal/pipeline/prompt 的生产常量（固定结构段 / Styled 尾 / 五朝向）。
//
// 本文件是域内公共契约（类型 / 上限 / 固定布局 / 常量），analyze.go（分析器）、
// store.go / routes.go（存储与 API）都以它为准。系统限制原则：结构层（5 张图纸
// 布局、class/orientation、固定结构段、Styled 尾）全部代码写死，用户输入与 LLM
// 输出都只能落在自由文本槽位内，越界一律校验拒绝或兜底。
package theme

import (
	"context"

	"myproduct/internal/providers/llm"
)

// 输入与产物的长度上限（越界处理：源文本超长截断，产物超长截断到词边界，
// 结构不合法 → 校验失败走重试/兜底）。
const (
	MaxSourceText  = 500 // 用户原始输入上限（超出截断后仍分析）
	MaxName        = 80  // 主题展示名（英文，SEO 词位风格）
	MaxKeywords    = 6   // 关键词条数
	MaxMood        = 120
	MaxStylePhrase = 400 // 主题风格段（背景 t2i prompt 的自由槽）
	MaxPaletteText = 200 // 调色板文字（只允许出现在背景 prompt）
	MaxMaterials   = 8
	MaxBrief       = 200 // 净化浓缩的内容主题 brief（对齐 validateStyleInputs ≤200 纪律）
	MaxDescEn      = 120 // 单件英文描述
	MaxLabelZh     = 40  // 单件中文名

	SheetCount     = 5 // 图纸张数（写死：5×6=30 件）
	ItemsPerSheet  = 6
	PlanRetries    = 2  // LLM 校验失败重试次数（对齐 sticker.PlanRetries）
	MaxThemesPerWS = 50 // 每工作区主题存量上限（store 层强制）
)

// ChatJSONer 是 LLM 通道最小端口（同 sticker.ChatJSONClient，*llm.Client 满足；
// 独立定义避免跨域 import）。nil = DeepSeek 未配置，分析走词表兜底，不报错。
type ChatJSONer interface {
	ChatJSON(ctx context.Context, req llm.ChatRequest, out any) error
}

// ThemeSpec 是用户自定义主题的分析产物（user_themes.spec JSONB 的形状，v1）。
// 结构性字段（Version/SceneDomain/Sheets 的 id/class/orientation/件数）由分析器
// 按固定布局填，LLM 只产出自由文本槽位（name/keywords/mood/style/brief/items）。
type ThemeSpec struct {
	Version          int          `json:"version"` // 恒 1
	Name             string       `json:"name"`
	Keywords         []string     `json:"keywords,omitempty"`
	Mood             string       `json:"mood,omitempty"`
	SceneDomain      string       `json:"scene_domain"`      // v1 恒 "indoor_room"
	CharactersPolicy string       `json:"characters_policy"` // none | animals | stylized_human
	Style            ThemeStyle   `json:"style"`
	Brief            string       `json:"brief"` // 净化浓缩 brief（≤MaxBrief），供生成管线 S1
	Sheets           []ThemeSheet `json:"sheets"`
	Fallback         bool         `json:"fallback,omitempty"` // true = LLM 失败走词表兜底
}

// ThemeStyle 是风格层：style_phrase 是主题风格段（接在固定结构段之后拼成背景
// t2i prompt）；palette_text 只允许出现在背景 prompt（贴纸 prompt 文字层零调色
// 板，prompt.go:27-29 实测教训）。
type ThemeStyle struct {
	StylePhrase string   `json:"style_phrase"`
	PaletteText string   `json:"palette_text,omitempty"`
	Materials   []string `json:"materials,omitempty"`
}

// ThemeSheet 是一张图纸（30 件集的一张 3×2 宫格）。ID/Class/Orientation 恒取
// sheetLayout 固定值，LLM 与用户输入都不可触碰。
type ThemeSheet struct {
	ID          string      `json:"id"`
	Label       string      `json:"label"`
	Class       string      `json:"class"`       // billboard | wall_decor | free_standing | rug_floor
	Orientation string      `json:"orientation"` // wall_left | wall_right | wall_back | center | flat_top
	Items       []ThemeItem `json:"items"`
}

// ThemeItem 是一件物品（照 generation_sheets.planned_items 约定 desc_en/label_zh）。
type ThemeItem struct {
	DescEn  string `json:"desc_en"`
	LabelZh string `json:"label_zh"`
}

// SheetSpec 是固定布局里一张图纸的结构位（跨主题不变量，docs 文档裁决 2）。
type SheetSpec struct {
	ID          string
	Label       string
	Class       string
	Orientation string
}

// sheetLayout 是五张图纸的固定结构布局（三主题实战稿同构：家具两张 billboard
// 贴墙、墙面装饰、独立摆件居中、地毯平铺）。LLM 只填 items，布局永不派生。
var sheetLayout = []SheetSpec{
	{ID: "sheet1", Label: "wall-left furniture", Class: "billboard", Orientation: "wall_left"},
	{ID: "sheet2", Label: "wall-right furniture", Class: "billboard", Orientation: "wall_right"},
	{ID: "sheet3", Label: "wall decor", Class: "wall_decor", Orientation: "wall_left"},
	{ID: "sheet4", Label: "free-standing props", Class: "free_standing", Orientation: "center"},
	{ID: "sheet5", Label: "rugs & floor", Class: "rug_floor", Orientation: "flat_top"},
}

// Layout 返回固定布局的副本（调用方不可改动原表）。
func Layout() []SheetSpec {
	out := make([]SheetSpec, len(sheetLayout))
	copy(out, sheetLayout)
	return out
}

// FixedStructureSection 是主题背景 t2i prompt 的固定结构段（docs 文档裁决 2 逐字
// 稿，跨主题不变；其中 "no windows or openings" 属实测配方原文豁免，负面词禁令
// 只约束用户/LLM 内容层）。裸墙角盒零窗：窗景一律走 wall_decor 贴纸。
const FixedStructureSection = "An open isometric room corner with two bare walls meeting at a corner and a wooden plank floor, " +
	"with no ceiling and no windows or openings, shown in a flat isometric 3/4 view from above at 45 degrees. " +
	"Cozy hand-drawn storybook illustration style, thick dark outlines, plain cream background around the room, " +
	"walls and floor left completely clear and bare as an empty stage ready for stickers."

// WallDecorAppendix 是 wall_decor 类图纸的附加句（docs 文档 §3 组装序，class=
// wall_decor 时拼在朝向描述之后）。
const WallDecorAppendix = "Each object is drawn as hanging on the left wall."

// SheetPrompt 是装配好的一张图纸完整提示词（详情接口输出）。
type SheetPrompt struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Class       string `json:"class"`
	Orientation string `json:"orientation"`
	Prompt      string `json:"prompt"`
}

// Prompts 是一个主题的全部装配产物：背景 t2i prompt（固定结构段+风格段）+ 五张
// 图纸 prompt（BuildSheetPromptStyled + 朝向 + wall_decor 附加句）。
type Prompts struct {
	Background string        `json:"background"`
	Sheets     []SheetPrompt `json:"sheets"`
}

// InputError 是输入闸门拒绝（HTTP 400 映射）。Kind: empty | banned_ip |
// banned_nsfw | banned_word。
type InputError struct {
	Kind    string
	Message string
}

func (e *InputError) Error() string { return e.Kind + ": " + e.Message }
