package sticker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/png" // 注册 PNG 解码器（pngAspect 只读 IHDR）
	"math"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"myproduct/internal/pipeline/prompt"
)

// 生成策略常量（docs/09 §5.3，2026-11-07 钉版）：
// 每面 4 张宫格 = 1 张 2×3（6 件）+ 3 张 2×2（4 件）→ 18 件/面 × 3 面 = 54 件，
// 主链 12 次调用；单张失败重试每面预算 +2（三面共 6）；任务硬上限 = 18 次生图调用。
// （2026-11-11 图纸化：Template.Sheets 非空时走下方图纸常量，本组保留为回退路径。）
const (
	FacesCount         = 3 // left|right|floor
	SheetsPerFace      = 4
	SheetFirstExpected = 6 // sheet 1：2×3 六宫格
	SheetSmallExpected = 4 // sheet 2..4：2×2 四宫格
	FaceMainCalls      = SheetsPerFace
	MainChainCalls     = FacesCount * FaceMainCalls                                // 12
	RetryBudgetPerFace = 2                                                         // 每面重试/补采预算（+2）
	TotalCallCap       = MainChainCalls + FacesCount*RetryBudgetPerFace            // 18（熔断线）
	DefaultSlots       = SheetFirstExpected + (SheetsPerFace-1)*SheetSmallExpected // 18
)

// 图纸化生成策略常量（2026-11-11 三次真通道探针钉版）：
// 按类 5 张图纸 × 6 件 = 30 件（5 次主链调用）；单张失败重试预算 +1
// （5 张共 5）；任务硬上限 = len(Sheets)+len(Sheets) = 10 次生图调用
// （callCapFor）。每张带双参考（白膜角度基准 + 验收彩图风格基准）。
const (
	SheetGridCols       = 3 // 图纸宫格列数（BuildSheetPrompt(Items, 3, 2)）
	SheetGridRows       = 2 // 图纸宫格行数
	DefaultSheetCount   = 6 // 每张图纸期望件数
	RetryBudgetPerSheet = 1 // 每张图纸的重试预算（+1）
)

// sheetExpected 返回一张宫格的期望件数：sheet 1 → 6，其余 → 4。
func sheetExpected(sheet int) int {
	if sheet == 1 {
		return SheetFirstExpected
	}
	return SheetSmallExpected
}

// sheetSlotSpan 把 generation_sheets 的 (face, sheet) 行映射到槽位区间：
// 图纸模式 face=sheet.ID、槽位 1..Count；旧模式 sheet 1..4 按面内布局
// （1×6 + 3×4）切分。映射不上（模板与落库形状不符）返回 ok=false。
func sheetSlotSpan(tpl Template, face string, sheet int) (start, end int, ok bool) {
	if len(tpl.Sheets) > 0 {
		if sheet >= 1 && sheet <= len(tpl.Sheets) && tpl.Sheets[sheet-1].ID == face {
			c := tpl.Sheets[sheet-1].Count
			if c <= 0 {
				c = DefaultSheetCount
			}
			return 1, c, true
		}
		return 0, 0, false
	}
	if sheet < 1 || sheet > SheetsPerFace {
		return 0, 0, false
	}
	start = 1
	for k := 1; k < sheet; k++ {
		start += sheetExpected(k)
	}
	return start, start + sheetExpected(sheet) - 1, true
}

// 任务状态机词表（§5.2）：pending → generating → cutting → done|partial|failed|canceled。
const (
	StatusPending    = "pending"
	StatusGenerating = "generating"
	StatusCutting    = "cutting"
	StatusDone       = "done"
	StatusPartial    = "partial"
	StatusFailed     = "failed"
	StatusCanceled   = "canceled"
)

// generation_sheets.state 词表。
const (
	SheetPending    = "pending"
	SheetGenerating = "generating"
	SheetCutting    = "cutting"
	SheetDone       = "done"
	SheetFailed     = "failed"
)

// generation_stickers.status / missing_reason 词表。
const (
	StickerOK      = "ok"
	StickerMissing = "missing"

	MissingGenFailed     = "gen_failed"
	MissingCountMismatch = "count_mismatch"
)

// Event 是一次状态迁移的进度事件（§5.6）。Type 取 events.go 的事件名常量；
// Fields 即 payload 字段（落库与 wsx 广播共用同一段 JSON）。
type Event struct {
	Type   string
	Fields map[string]any
}

// SheetSnapshot 是一次宫格状态迁移的落点（generation_sheets 行）。
type SheetSnapshot struct {
	Face    string
	Sheet   int
	State   string // SheetPending|SheetGenerating|SheetCutting|SheetDone|SheetFailed
	Attempt int
}

// SlotResult 是一个贴纸槽位的终态（54 个之一）。
type SlotResult struct {
	Face   string
	Index  int // 1..slots
	OK     bool
	PNG    []byte // OK 时为透明 RGBA PNG 字节
	Wpx    int
	Reason string // missing 时：MissingGenFailed|MissingCountMismatch
}

// ExistingSlot 是断点续跑时灌入的既有槽位终态（前次进程的落库结果）。
// Naming 是前次 D0 识图命名的落库结果（docs/10 v2：label/planned_desc/
// label_source 列；done 宫格跳过重生成时槽位名沿用落库值）。
type ExistingSlot struct {
	OK     bool
	File   string
	Thumb  string
	Wpx    int
	Reason string
	Naming SlotNaming
}

// planSheet 是执行计划里的一张宫格：旧模式一面 4 张、图纸模式一"面"一张。
// 非空 budgetKey = 图纸模式（预算按 sheet.ID、dedupeKey=task:sheetID:attempt、
// prompt 引擎内拼装）；空 = 旧模式（预算按面、dedupeKey=task:face:sN:aN、
// prompt 走 Hooks.Prompt/缺省组装）。
type planSheet struct {
	sheetNo   int      // generation_sheets.sheet 列（旧模式 1..4；图纸模式 1..N）
	expected  int      // 期望件数
	segment   []string // 物件描述段（与槽位 idx 对齐）
	refs      []string // 本次生图参考图（白膜在前、彩图在后）
	prompt    string   // 非空直接用（图纸模式）；空走 promptFor（旧模式）
	budgetKey string   // 图纸预算键（= sheet.ID）；旧模式为空
	retryCap  int      // 本张重试预算上限

	styled bool // 风格化任务：prompt 用 styled 变体
}

// planFace 是执行计划里的一个"面"：事件/落库的 face 值（旧模式
// left|right|floor；图纸模式 = sheet.ID）、槽位平面与单件补采参数。
type planFace struct {
	face        string
	slots       int
	class       string   // 图纸模式的 SheetClass；旧模式为空
	orientation string   // 单件补采朝向（prompt 包五朝向词表）
	items       []string // 单件补采描述源（槽位 idx ← items[idx-1]）
	refs        []string // 单件补采参考图（旧模式 = Template.RefImages）
	sheets      []planSheet

	styled bool // 风格化任务：prompt 用 styled 变体
}

// genPlan 是一次任务的执行计划：图纸模式按 Template.Sheets 展开（5 张 × 6 件
// = 30 槽），旧模式按三面 × 18 槽展开。Run/assembleSlots/topUpSingles 只认
// plan，面/图纸两套布局在此分叉。
type genPlan struct {
	sheetMode bool
	faces     []planFace
	total     int
}

// buildGenPlan 把 RunInput 展开为执行计划（见 genPlan）。
func buildGenPlan(in RunInput) genPlan {
	if n := len(in.Template.Sheets); n > 0 {
		p := genPlan{sheetMode: true}
		for si, sp := range in.Template.Sheets {
			count := sp.Count
			if count <= 0 {
				count = DefaultSheetCount
			}
			refs := sp.Refs
			if len(refs) == 0 {
				refs = in.Template.RefImages // 图纸未给参考时回退模板级参考
			}
			p.faces = append(p.faces, planFace{
				face:        sp.ID,
				slots:       count,
				class:       sp.Class,
				orientation: sp.Orientation,
				items:       sp.Items,
				refs:        refs,
				sheets: []planSheet{{
					sheetNo:   si + 1,
					expected:  count,
					segment:   sp.Items,
					refs:      refs,
					styled:    sp.Styled,
					prompt:    sheetSpecPrompt(sp),
					budgetKey: sp.ID,
					retryCap:  RetryBudgetPerSheet,
				}},
			})
			p.total += count
		}
		return p
	}
	p := genPlan{}
	for _, face := range FaceNames {
		slots := in.Slots[face]
		if slots <= 0 {
			slots = DefaultSlots
		}
		items := in.Template.Items[face]
		pf := planFace{
			face:        face,
			slots:       slots,
			orientation: faceOrientation(face),
			items:       items,
			styled:      in.Styled,
		}
		start := 1
		for sheetNo := 1; sheetNo <= SheetsPerFace; sheetNo++ {
			expected := sheetExpected(sheetNo)
			if start > slots { // 模板槽位数小于 18：多余宫格不再生成（达标即停）
				break
			}
			spanEnd := start + expected - 1
			if spanEnd > slots {
				spanEnd = slots
			}
			span := spanEnd - start + 1
			pf.sheets = append(pf.sheets, planSheet{
				sheetNo:  sheetNo,
				expected: expected,
				segment:  sheetItems(items, start, span),
				refs:     in.Template.RefImages,
				retryCap: RetryBudgetPerFace,
			})
			start = spanEnd + 1
		}
		p.faces = append(p.faces, pf)
		p.total += slots
	}
	return p
}

// callCapFor 任务级生图调用熔断线：图纸模式 = len(Sheets) 主链 +
// len(Sheets)×RetryBudgetPerSheet 重试（5+5=10）；旧面模式回退常量
// TotalCallCap（12 主链 + 6 重试 = 18）。
func callCapFor(tpl Template) int {
	if n := len(tpl.Sheets); n > 0 {
		return n + n*RetryBudgetPerSheet
	}
	return TotalCallCap
}

// RunInput 是一次任务执行的全部输入。
type RunInput struct {
	TaskID      string
	WorkspaceID string
	StyleID     string
	// ThemeID 是任务绑定的用户主题 id（2026-11-10 Phase 2，契约 model.go
	// 「管线回写」：claim 行的 theme_id 经编排器透传，BuildProjectDoc 成功后由
	// 编排器凭它直写 themes 行）。空 = 经典路径（不绑定主题，无回写）。
	ThemeID  string
	Styled   bool
	Template Template
	// TemplateJSON 是 ProjectDocBuilder 的第二输入：模板 projectDocBase 指向的
	// project.template.json 原始字节（壳图 + 七点几何，pipeline/projectdoc.Build
	// 的输入 schema）——不是 template.json 本身（审计 P1-6 修正）。
	TemplateJSON []byte
	Slots        map[string]int
	// Existing 是已完成宫格的既有槽位（断点续跑：state=done 的 sheet 整张跳过，
	// 其槽位直接沿用落库结果，不重复计费——§5.5 幂等要求）。
	Existing map[string]ExistingSlot // key: "face/idx"
}

// RunOutcome 是引擎跑完后的终态产物。
type RunOutcome struct {
	TaskID string
	Status string // done|partial|failed|canceled
	Capped bool   // 触发 18 次熔断（预算烧满仍缺槽）
	OK     int    // ok 槽位数
	Total  int    // 总槽位数

	Manifest   []byte // manifest JSON（终态真相源）
	ProjectDoc []byte // ProjectDoc JSON（任一 ok 槽位时产出）

	ManifestURL   string
	ProjectDocURL string

	Errors     []string
	TotalCalls int // 实际生图调用次数（熔断测试断言 ≤18）
}

// EngineHooks 是引擎对外的全部副作用落点。生产适配器（orchestrator.go）把它
// 接到 DB/storagex/事件/quota；测试接内存假件即可覆盖全状态机路径。
type EngineHooks struct {
	// Canceled 非空时，每次生图调用前轮询任务是否已被取消。
	Canceled func() bool
	// Emit 每次状态迁移事件（落库 + wsx 广播由适配器完成）。
	Emit func(Event)
	// Sheet 每次宫格状态迁移（generation_sheets 落库）。
	Sheet func(SheetSnapshot)
	// Slot 每个槽位终态落点；返回该槽位的 file/thumb URL（missing 槽位返回空）。
	// 返回 error 视为产物存储失败：该槽位降级 missing（gen_failed），任务继续。
	Slot func(SlotResult) (fileURL, thumbURL string, err error)
	// Finalize 终态落点（DB manifest/status + quota 结算）；整个任务只调用一次。
	Finalize func(RunOutcome) error
	// Prompt 按面/宫格拼装生图 prompt；nil 用 defaultSheetPrompt 占位。
	Prompt func(face string, sheetNo, expected int, items []string) string
	// NameSheet 在一张宫格切割完整成功后做识图命名（D0，docs/10 v2 §8）：
	// pngPath 是刚下载的宫格 PNG 临时文件（调用后引擎即删除）。返回槽位
	// idx → 命名（低置信/缺位由适配器回退 planned 后仍返回）。nil = 无识图
	// 通道（默认路径，全部 planned/现状逻辑）。只在件数完整匹配时调用——
	// salvage/re-roll 的残张不命名（重 roll 成功的那张会再走到这里）。
	NameSheet func(face string, sheetNo, expected int, pngPath string) map[int]SlotNaming
}

// Engine 是生成任务状态机（纯逻辑，不碰 DB/存储/网络）。并发模型：三面并行，
// 面内宫格串行（面级独立 attempt 与重试预算，§5.5）。
type Engine struct {
	Gen    SheetGenerator
	Cutter StickerCutter
	Docs   ProjectDocBuilder
	Hooks  EngineHooks
	Log    Logger // 可选；引擎不硬绑 slog 便于纯测

	// RetryBackoff 是单张重试的指数退避基数（§5.5 ≤2 次退避；测试置 0/极小）。
	RetryBackoff time.Duration
	// URLFor 把存储 key 换成对外 URL（manifest/project_doc 事件字段用）。
	URLFor func(key string) string

	freshMu sync.Mutex
	fresh   map[string]savedSlot  // 本次运行新落定的槽位（key "face/idx"）
	naming  map[string]SlotNaming // 本次运行识图命名的槽位名（key "face/idx"，D0）
}

// savedSlot 是本次运行新产出的槽位终态（与 ExistingSlot 对偶）。aspect 是
// 切割件 PNG 的宽高比（rug_floor decal 的 UV 微调输入；missing 件为 0）。
type savedSlot struct {
	ok     bool
	file   string
	thumb  string
	wpx    int
	reason string
	aspect float64
}

var errCanceled = errors.New("sticker: task canceled")

// callBudget 是任务级调用预算：旧模式 12 主链 + 6 重试/补采（每面 2），硬上限
// 18；图纸模式 5 主链 + 5 重试（每张 1），硬上限 10（cap 由 callCapFor 给出）。
type callBudget struct {
	mu      sync.Mutex
	cap     int
	total   int
	retries [FacesCount]int // 按面索引的重试计数（旧模式）
	sheetR  map[string]int  // 按图纸 ID 的重试计数（图纸模式）
}

// newCallBudget 建一个任务级预算（cap = callCapFor(tpl)）。
func newCallBudget(capacity int) *callBudget {
	return &callBudget{cap: capacity, sheetR: map[string]int{}}
}

// takeMain 消耗一次主链调用；顶到熔断线返回 false。
func (b *callBudget) takeMain(face int) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.total >= b.cap {
		return false
	}
	b.total++
	return true
}

// takeRetry 消耗一次重试/补采预算：面预算 ≤2 且总调用 ≤熔断线（旧模式）。
func (b *callBudget) takeRetry(face int) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.retries[face] >= RetryBudgetPerFace {
		return false
	}
	if b.total >= b.cap {
		return false
	}
	b.retries[face]++
	b.total++
	return true
}

// takeMainSheet 消耗一次图纸模式主链调用（按 sheet.ID 计）。
func (b *callBudget) takeMainSheet(sheetID string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.total >= b.cap {
		return false
	}
	b.total++
	return true
}

// takeRetrySheet 消耗一次图纸模式重试预算：每张 ≤RetryBudgetPerSheet 且总调用
// ≤熔断线（len(Sheets) 主链 + len(Sheets) 重试 = 2N）。
func (b *callBudget) takeRetrySheet(sheetID string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.sheetR[sheetID] >= RetryBudgetPerSheet {
		return false
	}
	if b.total >= b.cap {
		return false
	}
	b.sheetR[sheetID]++
	b.total++
	return true
}

// takeSingle 消耗一次单件补采调用（预算末尾补采阶段）：只受任务总熔断线
// 约束——补采发生在全部主链/重 roll 之后，剩余预算即补采预算。
func (b *callBudget) takeSingle() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.total >= b.cap {
		return false
	}
	b.total++
	return true
}

func (b *callBudget) used() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.total
}

// faceResult 汇总一面的产出。
type faceResult struct {
	ok          int
	missing     []string // 缺槽贴纸 id（"left-07"）
	regenerated int      // 重试后补上的件数
}

// Run 执行完整状态机：pending→generating（三面/五图纸并行）→cutting→终态。
// 面内失败一律转为 partial/failed 产物；error 仅在取消语义外无法收尾时出现
// （当前实现总可收尾，error 恒为 nil，保留签名给真实现让路）。
func (e *Engine) Run(ctx context.Context, in RunInput) (RunOutcome, error) {
	e.freshMu.Lock()
	e.fresh = map[string]savedSlot{}
	e.naming = map[string]SlotNaming{}
	e.freshMu.Unlock()

	plan := buildGenPlan(in)
	out := RunOutcome{TaskID: in.TaskID, Total: plan.total}
	e.emit(Event{Type: EvTaskStarted, Fields: map[string]any{
		"taskId": in.TaskID, "templateId": in.Template.ID, "styleId": in.StyleID,
	}})

	cap := callCapFor(in.Template)
	budget := newCallBudget(cap)
	var wg sync.WaitGroup
	var mu sync.Mutex
	results := map[string]faceResult{}
	cancelled := false
	for _, pf := range plan.faces {
		wg.Add(1)
		go func(pf planFace) {
			defer wg.Done()
			res, err := e.runFacePlan(ctx, in, pf, budget)
			mu.Lock()
			defer mu.Unlock()
			results[pf.face] = res
			if errors.Is(err, errCanceled) {
				cancelled = true
			}
		}(pf)
	}
	wg.Wait()

	if cancelled {
		out.Status = StatusCanceled
		out.TotalCalls = budget.used()
		// P1-3：事件在 finalize（真相落库）之后才发——取消终态由 Cancel() 写行。
		if finErr := e.finalize(in, out); finErr == nil {
			e.emit(Event{Type: EvTaskCanceled, Fields: map[string]any{"taskId": in.TaskID}})
		}
		return out, nil
	}

	// 预算末尾单件补采（§5.3/审计 11）：重 roll 后仍 count_mismatch 的缺槽，
	// 用 prompt.BuildSinglePrompt 逐件补采（仍属 generating 阶段，吃剩余预算）。
	e.topUpSingles(ctx, in, plan, budget)
	out.TotalCalls = budget.used()

	// generating → cutting：全部宫格生成/抠图结束，进入切分汇编（manifest/ProjectDoc）。
	e.emit(Event{Type: EvTaskCutting, Fields: map[string]any{"taskId": in.TaskID}})

	slots := e.assembleSlots(in, plan, &out)
	out.OK = countOK(slots)
	// 熔断判定：调用预算烧满（旧模式 12 主链 + 6 重试；图纸模式 5+5=10）且仍缺槽
	// → capped。
	out.Capped = out.TotalCalls >= cap && out.OK < out.Total

	switch {
	case out.Capped:
		// 熔断：超限转 failed(capped)，已有产出按 partial 上架（manifest 已含全部槽位）。
		out.Status = StatusFailed
		out.Errors = append(out.Errors,
			fmt.Sprintf("generation budget capped at %d image calls", cap))
	case out.OK == out.Total:
		out.Status = StatusDone
	case out.OK > 0:
		out.Status = StatusPartial
	default:
		out.Status = StatusFailed
	}

	manifest := e.buildManifest(in, out, slots)
	out.Manifest = manifest

	if out.OK > 0 && e.Docs != nil {
		if doc, err := e.Docs.BuildProjectDoc(manifest, in.TemplateJSON); err != nil {
			// e2e T3：此失败曾静默进 out.Errors（DB/日志无痕迹），任务 done 但
			// 编辑器「任务失败」只能靠端点 404 反推——落一行 WARN。
			if e.Log != nil { // 域 Logger 只有 Printf（sticker.go:104）——前缀标级别
				e.Log.Printf("[WARN] sticker: project doc build failed task_id=%s err=%v", in.TaskID, err)
			}
			out.Errors = append(out.Errors, "project_doc_build_failed: "+err.Error())
		} else {
			out.ProjectDoc = doc
			out.ProjectDocURL = e.urlFor("gen/" + in.TaskID + "/project_doc.json")
		}
	}
	out.ManifestURL = e.urlFor("gen/" + in.TaskID + "/manifest.json")

	// P1-3：task_done/task_failed 在 finalize（manifest/行落库）成功后才 emit
	// ——事件不得先于 DB 终态真相到达；finalize 失败时无终态事件（清扫重投）。
	finErr := e.finalize(in, out)
	switch out.Status {
	case StatusDone, StatusPartial:
		if finErr == nil {
			e.emit(Event{Type: EvTaskDone, Fields: map[string]any{
				"status": out.Status, "projectDocUrl": out.ProjectDocURL, "manifestUrl": out.ManifestURL,
			}})
		}
	default: // failed（含 capped）
		if finErr == nil {
			e.emit(Event{Type: EvTaskFailed, Fields: map[string]any{
				"reason": taskFailedReason(out), "retriable": false,
			}})
		}
	}
	return out, nil
}

// finalize 是终态统一出口：Finalize 钩子失败返回错误（调用方据此不发终态
// 事件；worker 清扫会重投任务），只记日志不再吞掉结果。
func (e *Engine) finalize(in RunInput, out RunOutcome) error {
	if e.Hooks.Finalize == nil {
		return nil
	}
	if err := e.Hooks.Finalize(out); err != nil {
		if e.Log != nil {
			e.Log.Printf("sticker: finalize task %s: %v", in.TaskID, err)
		}
		return err
	}
	return nil
}

// runFacePlan 执行一个"面"的全部宫格（旧模式 4 张、图纸模式 1 张）：张内串行；
// 单张失败重试（预算内），预算内仍缺槽记 missing（§5.3 第 2/4 条）；
// count_mismatch 缺槽由预算末尾的单件补采接管。图纸模式的 face 值是 sheet.ID
// （事件/落库同形状，前端按 face=sheetID 适配）。
func (e *Engine) runFacePlan(ctx context.Context, in RunInput, pf planFace, budget *callBudget) (faceResult, error) {
	var res faceResult
	start := 1
	for _, ps := range pf.sheets {
		spanEnd := start + ps.expected - 1
		if spanEnd > pf.slots {
			spanEnd = pf.slots
		}
		span := spanEnd - start + 1

		if e.isCanceled(ctx) {
			return res, errCanceled
		}

		// 断点续跑：该张已 done → 槽位沿用既有落库结果，不再调用（防重复计费）。
		if e.sheetDone(in, pf.face, start, spanEnd) {
			for idx := start; idx <= spanEnd; idx++ {
				ex := in.Existing[slotKey(pf.face, idx)]
				if ex.OK {
					res.ok++
				} else {
					res.missing = append(res.missing, slotID(pf.face, idx))
				}
			}
			start = spanEnd + 1
			continue
		}

		got, reason, regenerated := e.runSheet(ctx, in, pf, ps, span, budget)
		res.regenerated += regenerated
		for k := 0; k < span; k++ {
			idx := start + k
			if k < len(got) {
				if e.commitSlot(SlotResult{Face: pf.face, Index: idx, OK: true, PNG: got[k].PNG, Wpx: got[k].Wpx}) {
					res.ok++
				} else {
					// 产物存储失败：槽位降级 missing（gen_failed），任务继续。
					res.missing = append(res.missing, slotID(pf.face, idx))
				}
			} else {
				e.recordMissing(pf.face, idx, reason)
				res.missing = append(res.missing, slotID(pf.face, idx))
			}
		}
		start = spanEnd + 1

		if e.isCanceled(ctx) {
			return res, errCanceled
		}
	}

	missingIDs := append([]string{}, res.missing...)
	sort.Strings(missingIDs)
	e.emit(Event{Type: EvFaceDone, Fields: map[string]any{
		"face": pf.face, "ok": res.ok, "missing": missingIDs, "regenerated": res.regenerated,
	}})
	return res, nil
}

// commitSlot 落一个成功槽位：先存储后 emit（先图后事件）；存储失败降级
// missing（gen_failed）返回 false，任务继续。
func (e *Engine) commitSlot(sr SlotResult) bool {
	file, thumb, err := e.saveSlot(sr)
	if err != nil {
		e.recordMissing(sr.Face, sr.Index, MissingGenFailed)
		return false
	}
	e.recordSaved(sr.Face, sr.Index, file, thumb, sr.Wpx, pngAspect(sr.PNG))
	e.emit(Event{Type: EvStickerDone, Fields: map[string]any{
		"face": sr.Face, "index": sr.Index, "stickerId": slotID(sr.Face, sr.Index),
		"w": sr.Wpx, "h": sr.Wpx,
	}})
	return true
}

// runSheet 生成并切分一张宫格，返回切出的件（≤expected）、缺槽原因与重试补上的件数。
// 重试语义（§5.3/§5.5）：件数不符（ErrCountMismatch）或生图失败 → 该张重 roll，
// 预算旧模式每面 +2、图纸模式每张 +1；预算耗尽后 salvage（有几件收几件，其余记
// count_mismatch，留给预算末尾的单件补采）。重 roll 每次传新 dedupeKey——
// 旧模式 task:face:sheet:attempt，图纸模式 task:sheetID:attempt（2026-11-11
// 图纸化契约）；进程重启后同键复用既有 hiapi 任务，不重复计费（§5.5）。
func (e *Engine) runSheet(ctx context.Context, in RunInput, pf planFace, ps planSheet, expected int,
	budget *callBudget,
) (got []CutSticker, reason string, regenerated int) {
	face := pf.face
	attempt := 0
	retries := 0
	started := time.Now()
	if e.Log != nil {
		e.Log.Printf("sticker.stage.start task_id=%s stage=S3_sheet sheet=%d face=%s",
			in.TaskID, ps.sheetNo, face)
		defer func() {
			e.Log.Printf("sticker.stage.done task_id=%s stage=S3_sheet sheet=%d face=%s dur_ms=%d stickers=%d attempts=%d reason=%q",
				in.TaskID, ps.sheetNo, face, time.Since(started).Milliseconds(), len(got), attempt, reason)
		}()
	}
	setState := func(state string) {
		if e.Hooks.Sheet != nil {
			e.Hooks.Sheet(SheetSnapshot{Face: face, Sheet: ps.sheetNo, State: state, Attempt: attempt})
		}
	}
	// charge 按模式取预算：图纸模式按 sheet.ID，旧模式按面索引。
	charge := func(isRetry bool) bool {
		if ps.budgetKey != "" {
			if isRetry {
				return budget.takeRetrySheet(ps.budgetKey)
			}
			return budget.takeMainSheet(ps.budgetKey)
		}
		if isRetry {
			return budget.takeRetry(faceIndex(face))
		}
		return budget.takeMain(faceIndex(face))
	}
	for {
		isRetry := retries > 0
		if !charge(isRetry) {
			if isRetry {
				return got, reason, regenerated // 面预算/图纸预算或总熔断线耗尽
			}
			return nil, MissingGenFailed, regenerated
		}
		if e.isCanceled(ctx) {
			return got, reason, regenerated
		}

		attempt++
		setState(SheetGenerating)
		e.emit(Event{Type: EvFaceStarted, Fields: map[string]any{
			"face": face, "sheet": ps.sheetNo, "attempt": attempt,
		}})

		key := fmt.Sprintf("%s:%s:s%d:a%d", in.TaskID, face, ps.sheetNo, attempt)
		if ps.budgetKey != "" {
			key = fmt.Sprintf("%s:%s:a%d", in.TaskID, face, attempt)
		}
		promptText := ps.prompt
		if promptText == "" {
			promptText = promptFor(e.Hooks.Prompt, face, ps.sheetNo, expected, ps.segment)
		}
		pngPath, err := e.Gen.GenerateSheet(ctx, promptText, ps.refs, key)
		if err != nil {
			setState(SheetFailed)
			reason = MissingGenFailed
			if !retryable(err) || e.isCanceled(ctx) {
				return nil, reason, regenerated
			}
			if !e.backoff(attempt) || retries >= ps.retryCap {
				return nil, reason, regenerated
			}
			retries++
			continue
		}
		setState(SheetCutting)
		cuts, cerr := e.Cutter.CutSheet(pngPath, expected)
		// D0 识图命名（docs/10 v2 §8）：整张切割完整成功才命名——宫格 PNG
		// 字节进视觉通道按阅读序对账；在 removeTempSheet 之前调（钩子读文件）。
		if cerr == nil && len(cuts) == expected && e.Hooks.NameSheet != nil {
			e.recordNaming(face, e.Hooks.NameSheet(face, ps.sheetNo, expected, pngPath))
		}
		removeTempSheet(pngPath) // 临时宫格 PNG 用完即删（P2）
		switch {
		case cerr == nil && len(cuts) == expected:
			setState(SheetDone)
			if isRetry {
				regenerated = len(cuts)
			}
			return cuts, "", regenerated
		case errors.Is(cerr, ErrCountMismatch):
			// 件数不符 → 该张重 roll（重试粒度是张不是面）；预算耗尽后 salvage：
			// 有几件收几件，其余缺槽记 count_mismatch（粘连三道闸 ①③，§5.4）。
			setState(SheetFailed)
			reason = MissingCountMismatch
			if len(cuts) > expected {
				cuts = cuts[:expected]
			}
			got = cuts
			if e.backoff(attempt) && retries < ps.retryCap && !e.isCanceled(ctx) {
				retries++
				continue
			}
			return cuts, reason, regenerated
		default:
			setState(SheetFailed)
			reason = MissingGenFailed
			if e.backoff(attempt) && retries < ps.retryCap && !e.isCanceled(ctx) {
				retries++
				continue
			}
			return nil, reason, regenerated
		}
	}
}

// topUpSingles 预算末尾单件补采：遍历本次运行仍为 count_mismatch 的缺槽，
// 用 prompt.BuildSinglePrompt（按所属面/图纸的朝向——图纸模式取 sheet 的
// Orientation，旧模式按面推导）逐件补采。只吃任务总熔断线以内的剩余预算
// （主链/重 roll 已收尾），gen_failed 缺槽不补——上游不可用时单件调用只会
// 白烧付费额度。成功件经 commitSlot 正常落库/广播。
func (e *Engine) topUpSingles(ctx context.Context, in RunInput, plan genPlan, budget *callBudget) {
	if e.Gen == nil || e.Cutter == nil {
		return
	}
	for _, pf := range plan.faces {
		for idx := 1; idx <= pf.slots; idx++ {
			e.freshMu.Lock()
			f, known := e.fresh[slotKey(pf.face, idx)]
			e.freshMu.Unlock()
			if !known || f.ok || f.reason != MissingCountMismatch {
				continue
			}
			if e.isCanceled(ctx) {
				return
			}
			if !budget.takeSingle() {
				return // 任务预算烧满：剩余缺槽按 count_mismatch 收尾（capped 判定接管）
			}
			cut, ok := e.generateSingle(ctx, in, pf, idx)
			if !ok {
				continue // 补采失败：槽位保持 count_mismatch
			}
			e.commitSlot(SlotResult{Face: pf.face, Index: idx, OK: true, PNG: cut.PNG, Wpx: cut.Wpx})
		}
	}
}

// generateSingle 单件补采一次：BuildSinglePrompt（朝向 + 槽位物件描述；朝向
// 由 planFace 给出——旧模式按面、图纸模式按 sheet.Orientation）→
// GenerateSheet → CutSheet(expected=1)；临时 PNG 用完即删。失败返回 false。
func (e *Engine) generateSingle(ctx context.Context, in RunInput, pf planFace, idx int) (CutSticker, bool) {
	desc := singleDesc(pf.items, idx)
	p := desc
	if pf.styled {
		if q, err := prompt.BuildSinglePromptStyled(desc, pf.orientation); err == nil {
			p = q
		}
	} else if q, err := prompt.BuildSinglePrompt(desc, pf.orientation); err == nil {
		p = q
	}
	key := fmt.Sprintf("%s:%s:single%02d", in.TaskID, pf.face, idx)
	refs := pf.refs
	if refs == nil {
		refs = in.Template.RefImages
	}
	pngPath, err := e.Gen.GenerateSheet(ctx, p, refs, key)
	if err != nil {
		return CutSticker{}, false
	}
	cuts, cerr := e.Cutter.CutSheet(pngPath, 1)
	removeTempSheet(pngPath)
	if cerr != nil || len(cuts) != 1 {
		return CutSticker{}, false
	}
	return cuts[0], true
}

// removeTempSheet 尽力删除引擎用完的临时宫格 PNG（P2）。
// 测试假件给的是不存在的路径，删除失败一律静默——临时文件残留有 tmpswEEP
// 与续跑重下载兜底，不值得为它打断生成链路。
func removeTempSheet(path string) {
	if path != "" {
		_ = os.Remove(path)
	}
}

// sheetItems 取一张宫格对应的物件清单段（槽位 idx ← items[idx-1]，与单件
// 补采的描述映射一致）；清单为空/已耗尽返回 nil（BuildSheetPrompt 报错 →
// 引擎退回通用文案，编排绝不因 prompt 组装失败而中断）。
func sheetItems(items []string, start, span int) []string {
	if len(items) == 0 || start-1 >= len(items) {
		return nil
	}
	end := start - 1 + span
	if end > len(items) {
		end = len(items)
	}
	return items[start-1 : end]
}

// singleDesc 单件补采的物件描述（槽位 idx ← items[idx-1]；越界给通用描述）。
func singleDesc(items []string, idx int) string {
	if idx >= 1 && idx <= len(items) {
		return items[idx-1]
	}
	return "cozy storybook prop"
}

// faceOrientation 面名 → 单件补采朝向（prompt 包五朝向词表）。
func faceOrientation(face string) string {
	switch face {
	case FaceLeft:
		return "wall_left"
	case FaceRight:
		return "wall_right"
	case FaceFloor:
		return "flat_top"
	}
	return "center"
}

// backoff 决定是否退避后重试：单张指数退避 ≤2 次（§5.5）。
func (e *Engine) backoff(attempt int) bool {
	if attempt > RetryBudgetPerFace {
		return false
	}
	if e.RetryBackoff > 0 {
		time.Sleep(e.RetryBackoff * time.Duration(attempt))
	}
	return true
}

// isCanceled 汇合两种取消信号：DB 状态（Hooks.Canceled）与 ctx 取消。
func (e *Engine) isCanceled(ctx context.Context) bool {
	if ctx.Err() != nil {
		return true
	}
	return e.Hooks.Canceled != nil && e.Hooks.Canceled()
}

// sheetDone 报告 [start,end] 槽位是否全部来自已完成宫格（断点续跑跳过）。
func (e *Engine) sheetDone(in RunInput, face string, start, end int) bool {
	if len(in.Existing) == 0 {
		return false
	}
	for idx := start; idx <= end; idx++ {
		if _, ok := in.Existing[slotKey(face, idx)]; !ok {
			return false
		}
	}
	return true
}

func (e *Engine) saveSlot(sr SlotResult) (file, thumb string, err error) {
	if e.Hooks.Slot == nil {
		return "", "", nil
	}
	return e.Hooks.Slot(sr)
}

func (e *Engine) recordSaved(face string, idx int, file, thumb string, wpx int, aspect float64) {
	e.freshMu.Lock()
	defer e.freshMu.Unlock()
	if e.fresh == nil {
		e.fresh = map[string]savedSlot{}
	}
	e.fresh[slotKey(face, idx)] = savedSlot{ok: true, file: file, thumb: thumb, wpx: wpx, aspect: aspect}
}

func (e *Engine) recordMissing(face string, idx int, reason string) {
	if e.Hooks.Slot != nil {
		_, _, _ = e.Hooks.Slot(SlotResult{Face: face, Index: idx, OK: false, Reason: reason})
	}
	e.freshMu.Lock()
	defer e.freshMu.Unlock()
	if e.fresh == nil {
		e.fresh = map[string]savedSlot{}
	}
	e.fresh[slotKey(face, idx)] = savedSlot{ok: false, reason: reason}
}

// recordNaming 收录一次识图调用的命名结果（D0 钩子返回值，idx → SlotNaming）。
func (e *Engine) recordNaming(face string, naming map[int]SlotNaming) {
	if len(naming) == 0 {
		return
	}
	e.freshMu.Lock()
	defer e.freshMu.Unlock()
	if e.naming == nil {
		e.naming = map[string]SlotNaming{}
	}
	for idx, n := range naming {
		e.naming[slotKey(face, idx)] = n
	}
}

// namingOf 汇合本次识图命名与断点续跑既有命名（既有槽位以前次落库为准）。
func (e *Engine) namingOf(in RunInput, face string, idx int, isNew bool) (SlotNaming, bool) {
	e.freshMu.Lock()
	n, ok := e.naming[slotKey(face, idx)]
	e.freshMu.Unlock()
	if ok {
		return n, true
	}
	if !isNew {
		if ex, had := in.Existing[slotKey(face, idx)]; had {
			return ex.Naming, true
		}
	}
	return SlotNaming{}, false
}

// assembleSlots 把既有槽位与本次新产出汇总为 manifest 槽位数组（§6 契约）。
// 图纸模式的 face 值 = sheet.ID，renderMode/mountType/w/h/label 按图纸类映射
// （applySheetClass）；旧模式维持 billboard + mountTypeFor(face)。
func (e *Engine) assembleSlots(in RunInput, plan genPlan, out *RunOutcome) []manifestSticker {
	e.freshMu.Lock()
	fresh := e.fresh
	e.freshMu.Unlock()

	stickers := make([]manifestSticker, 0, out.Total)
	for _, pf := range plan.faces {
		for idx := 1; idx <= pf.slots; idx++ {
			ms := manifestSticker{
				ID:         slotID(pf.face, idx),
				Face:       pf.face,
				Index:      idx,
				Status:     StickerMissing,
				Anchor:     [2]float64{0.5, 1},
				RenderMode: "billboard",
				MountType:  mountTypeFor(pf.face),
			}
			aspect := 0.0
			if plan.sheetMode {
				ms.RenderMode, ms.MountType, ms.Label = sheetClassFields(pf, idx)
			}
			if f, isNew := fresh[slotKey(pf.face, idx)]; isNew {
				// D0 命名组装（docs/10 v2：label 列 recognized 优先 → planned_desc
				// → 现状逻辑）。
				if n, ok := e.namingOf(in, pf.face, idx, true); ok {
					ms.Label = resolveStickerLabel(n, pf, idx)
				}
				if f.ok {
					ms.Status = StickerOK
					ms.Wpx = f.wpx
					ms.File = f.file
					ms.Thumb = f.thumb
					aspect = f.aspect
				} else {
					r := f.reason
					if r == "" {
						r = MissingGenFailed
					}
					ms.MissingReason = &r
				}
			} else if ex, had := in.Existing[slotKey(pf.face, idx)]; had {
				// 断点续跑：槽位名沿用前次落库（done 宫格不重生成/重命名）。
				if n, ok := e.namingOf(in, pf.face, idx, false); ok {
					ms.Label = resolveStickerLabel(n, pf, idx)
				}
				if ex.OK {
					ms.Status = StickerOK
					ms.Wpx = ex.Wpx
					ms.File = ex.File
					ms.Thumb = ex.Thumb
					// 断点续跑的既有槽位无 PNG 字节（schema 不动，宽高比不落库）
					// → aspect 0，decal UV 回基准值。
				} else {
					r := ex.Reason
					if r == "" {
						r = MissingGenFailed
					}
					ms.MissingReason = &r
				}
			} else {
				r := MissingGenFailed
				ms.MissingReason = &r
			}
			if plan.sheetMode && pf.class == SheetClassRugFloor {
				ms.W, ms.H = decalUV(aspect)
			}
			stickers = append(stickers, ms)
		}
	}
	return stickers
}

// sheetClassFields 图纸模式按类映射 manifest 字段（2026-11-11 探针配方）：
//   - billboard / wall_decor / free_standing → renderMode billboard +
//     mountType wall_decor（ProjectDoc 组装器对 billboard 不产 mountType）；
//   - wall_decor 资产 label = 物品真名（docs/10 v2：识图命名时代不再需要
//     「墙饰·」假名前缀，用户可 flip 用于右墙）；
//   - rug_floor → renderMode decal + mountType floor（UV w/h 由 decalUV 按
//     切割件长宽比给出，assembleSlots 末段按 aspect 重算）。
func sheetClassFields(pf planFace, idx int) (renderMode, mountType, label string) {
	switch pf.class {
	case SheetClassRugFloor:
		return "decal", "floor", ""
	case SheetClassWallDecor:
		return "billboard", "wall_decor", singleDesc(pf.items, idx)
	default: // billboard / free_standing
		return "billboard", "wall_decor", ""
	}
}

// resolveStickerLabel 是 manifest label 的组装序（docs/10 v2 §6 数据模型 /
// 任务契约第 7 条）：识图 recognized 名 → 计划名（planned_desc）→ 现状逻辑
// （图纸类映射，wall_decor = 物品描述，无前缀）。
func resolveStickerLabel(n SlotNaming, pf planFace, idx int) string {
	if n.Label != "" {
		return n.Label
	}
	if n.Planned != "" {
		return n.Planned
	}
	_, _, label := sheetClassFields(pf, idx)
	return label
}

// decalUV 计算 rug_floor decal 的 UV 域尺寸：面积锚 = 0.26×0.16（编辑器
// gesture.json 的 asset_rug 验收条目），按切割件长宽比等面积微调——长图
// w 大 h 小；参考长宽比 0.26/0.16 恰好还原基准值。aspect ≤0（缺图/续跑件）
// 回退基准值。
func decalUV(aspect float64) (w, h float64) {
	const refW, refH = 0.26, 0.16
	if aspect <= 0 {
		return refW, refH
	}
	area := refW * refH
	return math.Sqrt(area * aspect), math.Sqrt(area / aspect)
}

// pngAspect 读 PNG 头取宽高比（image.DecodeConfig 只读 IHDR，代价可忽略）；
// 解析失败/非法返回 0（调用方回退基准值）。
func pngAspect(png []byte) float64 {
	if len(png) == 0 {
		return 0
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(png))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return 0
	}
	return float64(cfg.Width) / float64(cfg.Height)
}

// buildManifest 组装终态 manifest JSON（§6 manifest 契约）。
func (e *Engine) buildManifest(in RunInput, out RunOutcome, slots []manifestSticker) []byte {
	m := manifest{
		TaskID:     in.TaskID,
		TemplateID: in.Template.ID,
		Status:     out.Status,
		Stickers:   slots,
		Errors:     out.Errors,
		Capped:     out.Capped,
	}
	if m.Errors == nil {
		m.Errors = []string{}
	}
	b, err := json.Marshal(m)
	if err != nil { // 结构全为可序列化类型；走到这里说明契约字段被破坏
		return []byte("{}")
	}
	return b
}

func (e *Engine) emit(ev Event) {
	if e.Hooks.Emit != nil {
		e.Hooks.Emit(ev)
	}
}

func (e *Engine) urlFor(key string) string {
	if e.URLFor == nil {
		return "/" + key
	}
	return e.URLFor(key)
}

func faceIndex(face string) int {
	for i, f := range FaceNames {
		if f == face {
			return i
		}
	}
	return 0
}

func slotKey(face string, idx int) string { return face + "/" + strconv.Itoa(idx) }
func slotID(face string, idx int) string  { return fmt.Sprintf("%s-%02d", face, idx) }

// mountTypeFor 把面映射到编辑器挂点类型（left/right 贴墙，floor 落地）。
func mountTypeFor(face string) string {
	if face == FaceFloor {
		return "floor_decor"
	}
	return "wall_decor"
}

// retryable 报告生图调用错误是否值得重试。上下文取消/超时不重试；
// 其余（网络、5xx、限流）默认可重试——真实现（hiapi）内部先做外层重试，
// 这里的重试是编排层的最后兜底。
func retryable(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	return true
}

func taskFailedReason(out RunOutcome) string {
	if out.Capped {
		return "capped"
	}
	return "all_faces_failed"
}

func countOK(slots []manifestSticker) int {
	n := 0
	for _, s := range slots {
		if s.Status == StickerOK {
			n++
		}
	}
	return n
}

// promptFor 组装单张宫格 prompt：优先走注入钩子（测试确定性）；缺省用
// internal/pipeline/prompt 的真实现（PROMPT_TAIL 原文 + 宫格排版指令 +
// 只写正面措辞，docs/09 §5.3）。
func promptFor(fn func(face string, sheetNo, expected int, items []string) string,
	face string, sheetNo, expected int, items []string) string {
	if fn != nil {
		return fn(face, sheetNo, expected, items)
	}
	return defaultSheetPrompt(face, sheetNo, expected, items)
}

// sheetGrid 由期望件数推宫格布局：6 件 → 3×2，4 件 → 2×2，其余单行铺。
func sheetGrid(expected int) (cols, rows int) {
	switch {
	case expected >= 6:
		return 3, 2
	case expected == 4:
		return 2, 2
	default:
		return expected, 1
	}
}

// defaultSheetPrompt 真实现优先；构造失败退回极简占位，绝不让编排因
// prompt 组装失败而中断（生成质量不属后端职责，可用性优先）。
func defaultSheetPrompt(face string, sheetNo, expected int, items []string) string {
	cols, rows := sheetGrid(expected)
	if p, err := prompt.BuildSheetPrompt(items, cols, rows); err == nil && p != "" {
		return p
	}
	list := "assorted cozy storybook props"
	if len(items) > 0 {
		list = strings.Join(items, ", ")
	}
	return fmt.Sprintf(
		"A sticker sheet of %d separate hand-drawn storybook objects (%s), "+
			"arranged in an evenly spaced grid, generous spacing, pieces never touching each other, "+
			"each piece isolated on a transparent background, front view wording only, "+
			"45-degree isometric view, thick outlines, warm brown and cream palette.",
		expected, list)
}

// sheetSpecPrompt 图纸模式 prompt（2026-11-11 三次真通道探针钉版配方）：
// BuildSheetPrompt(Items, 3, 2) 宫格文案 + 朝向注入（prompt.OrientationDesc
// 五朝向表，原文照搬勿改写）——
//   - billboard / free_standing：注入 sheet.Orientation 的朝向描述；
//   - rug_floor：用 flat_top 的朝向描述（正俯视菱形，引擎贴地 decal 变形）；
//   - wall_decor：注入朝向描述后追加 "drawn as hanging on the left wall"
//     措辞（验收探针③原话；右墙由编辑器 flip）。
//
// 组装失败退回通用文案（与 defaultSheetPrompt 同口径，可用性优先）。
func sheetSpecPrompt(sp SheetSpec) string {
	// 风格化任务：调色/材质短语锚定风格参考图，不写死模板配色（docs/10 v2——
	// 实测 SheetTail 的 "warm brown and cream palette" 会在文字层压过任务风格样本）。
	build := prompt.BuildSheetPrompt
	if sp.Styled {
		build = prompt.BuildSheetPromptStyled
	}
	base, err := build(sp.Items, SheetGridCols, SheetGridRows)
	if err != nil || base == "" {
		base = defaultSheetPrompt("", 0, sp.Count, sp.Items)
	}
	ori := sp.Orientation
	if sp.Class == SheetClassRugFloor {
		ori = "flat_top"
	}
	if d := prompt.OrientationDesc[ori]; d != "" {
		base += " " + d
	}
	if sp.Class == SheetClassWallDecor {
		base += " Each object is drawn as hanging on the left wall."
	}
	return base
}
