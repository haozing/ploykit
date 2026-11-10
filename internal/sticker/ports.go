package sticker

import (
	"context"
	"errors"

	"github.com/google/uuid"

	"myproduct/internal/providers/llm"
)

// 本文件是贴纸生成域的端口层（docs/09-tool-site-dev-plan.md §5.1）。
// 签名即契约：internal/pipeline（prompt/alpha/cutout/projectdoc）与
// internal/providers/hiapi 将按这些接口提供真实现；接入前由 fake.go 提供
// 可运行的占位实现。**签名不得改动**——适配层去凑接口，不改接口凑实现。

// SheetGenerator 提交一次宫格生图并等待完成，下载为本地 PNG 临时文件并返回路径。
// 真实现 = providers/hiapi（submit/get/wait、pace 6s、断点续跑都在其内部）。
type SheetGenerator interface {
	// GenerateSheet 提交一次宫格生图并等待完成，下载为本地 PNG 临时文件并返回路径。
	//
	// dedupeKey 是断点续跑键（2026-11-07 端口契约）：
	//   - 非空 = 以该键做 EnsureTask 幂等（重 roll / 重试 / 单件补采各自传新键，
	//     形如 "taskID:left:s1:a2"；进程重启后同键复用已完成的 hiapi 任务，
	//     不重复计费）；
	//   - 空串 = 旧语义（hash(prompt+refImages) 自动去重）。
	GenerateSheet(ctx context.Context, prompt string, refImages []string, dedupeKey string) (pngPath string, err error)
}

// StyleImageGen 是 docs/10 v2 §3 的 S0 风格壳 / S2 风格样本生图端口
// （真实现 = pipeline.StyleService，hiapi i2i + EnsureTask 断点续跑）。
// 与 SheetGenerator 的差异：aspect/background 逐次传入（宫格主链固定
// 1:1/transparent，风格壳 4:3/auto、风格样本 1:1/transparent）。
// pngPath 为本地 PNG 临时文件，归调用方所有（读取后自行清理或留给进程退出）。
type StyleImageGen interface {
	GenerateStyleImage(ctx context.Context, prompt string, refImages []string,
		aspect, background, dedupeKey string) (pngPath string, err error)
}

// ChatJSONClient 是 LLM/VLM 通道的最小端口（docs/10 v2 §5；*llm.Client 满足，
// 测试用 llm.NewClient + httptest 构造）。S1 规划与 D0 识图命名共用。
type ChatJSONClient interface {
	ChatJSON(ctx context.Context, req llm.ChatRequest, out any) error
}

// CutSticker 是一张抠好的独立贴纸：透明 RGBA PNG 字节 + 原始宽度。
type CutSticker struct {
	PNG []byte // 透明 RGBA PNG 字节
	Wpx int    // 原始宽度 px
}

// StickerCutter 对一张宫格 PNG 做 alpha 预处理 + 连通域抠图。
// 真实现 = pipeline/alpha + pipeline/cutout（crush≤64→0、×255/max 归一化、
// 8 邻接 BFS、speck 过滤、bbox 裁切、羽化）。
type StickerCutter interface {
	// CutSheet 对一张宫格 PNG 做 alpha 预处理+连通域抠图，期望 expected 件；
	// 件数不符返回 ErrCountMismatch（需导出该哨兵错误）。
	// 件数不符时仍可返回已切出的件（引擎按 salvage 处理），nil 表示无可用产出。
	CutSheet(pngPath string, expected int) (stickers []CutSticker, err error)
}

// ProjectDocBuilder 由 manifest JSON 与模板 JSON 组装编辑器可用的 ProjectDoc JSON。
// 真实现 = pipeline/projectdoc（模板七点几何 + assets 54 条，applyProject 直用）。
type ProjectDocBuilder interface {
	// BuildProjectDoc 由 manifest JSON 与模板 JSON 组装编辑器可用的 ProjectDoc JSON。
	BuildProjectDoc(manifestJSON, templateJSON []byte) ([]byte, error)
}

// SlotNaming 是一个槽位的最终命名（docs/10 v2：D0 识图 + S1 计划的落点）。
// Label = 识图 recognized 名（低置信/缺位为空）；Planned = 计划名（label_zh，
// 无计划 = 静态清单 desc_en）；Source = recognized|planned。
// manifest label 组装序：Label → Planned → 现状逻辑（图纸类映射）。
type SlotNaming struct {
	Label   string
	Planned string
	Source  string
}

// 命名来源词表（generation_stickers.label_source）。
const (
	LabelSourceRecognized = "recognized"
	LabelSourcePlanned    = "planned"
)

// ErrCountMismatch 是件数校验失败的哨兵错误（该张重 roll 的信号，§5.3 第 2 条）。
// 真实现（pipeline/cutout.ErrCountMismatch）以 errors.Is 汇合到本哨兵即可。
var ErrCountMismatch = errors.New("sticker: sheet component count mismatch")

// ---- Phase 2 主题绑定端口（2026-11-10，契约 internal/theme/model.go
// 「generations API 增补」与「管线回写」两段；consumer-side 接口，照
// TemplateSource 先例——sticker 不 import theme，装配侧适配 theme.Store）----

// ThemeGuard 校验 themeId 可用于本次生成（create 的非空 themeId 走它）：
// 真实现（cmd/app themeGuard 适配 theme.Store）要求行命中 + workspace_id==wsID
// + source=='user'；不满足返回错误（路由层统一映射 400 E_INVALID_THEME）。
type ThemeGuard interface {
	ValidateForGeneration(ctx context.Context, wsID uuid.UUID, themeID string) error
}

// ThemeDocSink 回写编辑器文档（worker 侧 BuildProjectDoc 成功后直写 themes 行，
// 用户主题闭环到「可晋升」）。真实现 = theme.Store.SetProjectDoc 直通适配。
// best-effort 调用点：失败只 log.Warn + 失败事件，不影响任务终态。
type ThemeDocSink interface {
	SetProjectDoc(ctx context.Context, themeID string, doc []byte) error
}
