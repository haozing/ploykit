package videoapp

import (
	"context"
	"fmt"
	"unicode/utf8"

	"github.com/haozing/ploykit/platform/webx"
)

// Motion names how a composition's cards enter and leave. The names refer to
// the effects registry (app/effects); params override each effect's defaults.
// An empty name means no animation on that side. It lives here, at the IR
// layer, because it crosses the ScriptComposer boundary — the service hands
// it to scriptgen, which expands it into atoms.
type Motion struct {
	Enter      string             `json:"enter,omitempty"`
	EnterParam map[string]float64 `json:"enterParam,omitempty"`
	Exit       string             `json:"exit,omitempty"`
	ExitParam  map[string]float64 `json:"exitParam,omitempty"`
}

// ScriptComposer 是"剧本文案 + 模板 + 主题 + 词表 + 动效 → 完整 IR"的纯函数契约
// （剧本→视频生成器，2026-11 批次）。实现位于 app/scriptgen（scriptgen
// import app——app 不能反向 import scriptgen，否则包环），boot 时通过
// WithScriptComposer 注入。words 是 SetScript 同款降级链
// （TTS → Aligner → EstimateWords）派生的词表，可为 nil（composer 内部
// 按字数比例估算窗口）。返回的 IR 必须通过 Validate（scriptgen.Compose
// 内部已跑；Mutate 会再跑一次作为最终门）。
type ScriptComposer func(script, templateKey, themeKey string, words []Word, motion Motion) (IR, error)

// CardSplitter 是分卡摘要投影：输入与 ScriptComposer 的剧本/模板选择相同
// （词表无关），返回每张卡的 role/title 摘要，供响应体 cards 字段使用。
// 与 composer 一同注入（scriptgen 同时暴露两者，摘要与合成永远同源——
// 含 templateKey 对中间卡版式的强制，freefilm P1-1）。
type CardSplitter func(script, templateKey string) ([]CardInfo, error)

// WithScriptComposer 注入剧本→IR 合成器 + 分卡摘要（boot / 测试接线点，
// 幂等覆盖；splitter 可为 nil——nil 时响应的 cards 为空数组）。
func (s *ProjectService) WithScriptComposer(compose ScriptComposer, split CardSplitter) {
	s.composer = compose
	s.cardSplitter = split
}

// TemplateInfo / ThemeInfo 是模板/主题目录的 REST 投影（GET
// /api/video/templates 一次返回两目录，前端画模板选择卡片用）。
type TemplateInfo struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	Description string `json:"description"`
	CanvasW     int    `json:"canvas_w"`
	CanvasH     int    `json:"canvas_h"`
	FPS         int    `json:"fps"`
	SafeMargin  int    `json:"safe_margin"`
	// Layout describes the版式 (card structure) in words so an agent can pick
	// a template deliberately instead of composing blind and screenshotting to
	// find out (plan G-08a: "video_list_templates 仅文字描述 + 尺寸参数").
	Layout string `json:"layout"`
}

type ThemeInfo struct {
	Key       string  `json:"key"`
	Name      string  `json:"name"`
	BG        string  `json:"bg"`
	FG        string  `json:"fg"`
	Accent    string  `json:"accent"`
	Muted     string  `json:"muted"`
	FontScale float64 `json:"font_scale"`
}

// TemplateCatalogResponse 是目录端点的响应体。
type TemplateCatalogResponse struct {
	Templates []TemplateInfo `json:"templates"`
	Themes    []ThemeInfo    `json:"themes"`
}

// TemplateCatalogEntry / ThemeCatalogEntry 是目录数据源的行类型：目录数据
// 由 template 包提供（同包环约束——app 不 import template），
// internal/video/feature.go 一行注入 func() []Entry。
type TemplateCatalogEntry = struct {
	Key, Name, Description string
	CanvasW, CanvasH, FPS  int
	SafeMargin             int
	Layout                 string
}

type ThemeCatalogEntry = struct {
	Key, Name, BG, FG, Accent, Muted string
	FontScale                        float64
}

// WithTemplateCatalog 注入模板/主题目录数据源（nil = 空目录响应）。
func (s *ProjectService) WithTemplateCatalog(templates func() []TemplateCatalogEntry, themes func() []ThemeCatalogEntry) {
	s.templateCatalog = templates
	s.themeCatalog = themes
}

// TemplateCatalog 委托给 CatalogService（Task 17：目录职责集中在
// catalog_service.go；compose 批次的注入字段与本文件的目录行类型不变）。
func (s *ProjectService) TemplateCatalog(ctx context.Context) TemplateCatalogResponse {
	return s.catalogOf().TemplateCatalog(ctx)
}

// ComposeInput 是 ComposeProject 的参数包（REST body / MCP tool input 同构）。
type ComposeInput struct {
	Script          string `json:"script"`
	TemplateKey     string `json:"template"`
	ThemeKey        string `json:"theme"`
	ExpectedVersion *int   `json:"expected_version,omitempty"`
	// Motion selects the cards' enter/exit effects (effects registry names).
	// Zero value = the composer's default (a plain fade both ways).
	Motion Motion `json:"motion,omitempty"`
}

// CardInfo 是一张合成卡片的摘要（role/title 给前端/agent 验视用）。
// 有意做成 struct 别名：scriptgen.CardInfo 字段一致（跨包结构化类型等价），
// feature.go 的适配闭包可直接构造，无需 scriptgen 反向依赖本包。
type CardInfo = struct {
	Role  string `json:"role"`
	Title string `json:"title"`
}

// ComposeResult 是 ComposeProject 的响应投影：新版本号 + 卡片摘要 +
// 词表来源（沿 SetScript 语义 tts|aligner|estimated）+ 锚点解析审计。
type ComposeResult struct {
	Version     int                `json:"version"`
	Cards       []CardInfo         `json:"cards"`
	WordsSource string             `json:"words_source"`
	Resolutions []AnchorResolution `json:"resolutions,omitempty"`
}

// carryAudio 把旧 IR 的音频轨迁移到合成产物上（G-01b compose 保音频补丁）：
// composer 组装的 IR 不含 Audio 字段，整体替换会把已挂的 BGM/配音静默抹掉
// （每次 set_card 即 compose——BGM 在每次文案修改后丢失，与 SetScript 保留
// audio 的行为不一致）。合成产物自己带音频时以产物为准（未来 composer
// 派生配音的场景）。纯函数：Mutate 闭包在 *ir = composed 前调用。
func carryAudio(old, composed *IR) {
	if composed.Audio == nil && old.Audio != nil {
		composed.Audio = old.Audio
	}
	// Reconcile the film length with the carried voice track. The composer
	// derives Meta.DurationSec from the WORD TABLE, while DurationFrames()
	// takes max(meta, voice). A carried voice longer than the spell-out (the
	// normal case here: this example never wires TTS/aligner, and an uploaded
	// narration keeps its real duration) made the render longer than every
	// element's window — the elements were hidden and the tail decoded as pure
	// black (delivery audit P1). Raising meta and stretching the last window
	// makes both formulas agree.
	if composed.Audio == nil || composed.Audio.Voice == nil {
		return
	}
	voice := composed.Audio.Voice.DurationSec
	if voice <= composed.Meta.DurationSec {
		return
	}
	composed.Meta.DurationSec = voice
	last := DurationFrames(composed, composed.Meta.FPS) - 1
	if last < 0 {
		last = 0
	}
	// Stretch the element that ends latest (usually the full-canvas background
	// or the final card) to the new film end.
	target := -1
	for i := range composed.Elements {
		e := &composed.Elements[i]
		if e.EndFrame == nil {
			continue
		}
		if target < 0 || *e.EndFrame > *composed.Elements[target].EndFrame {
			target = i
		}
	}
	if target >= 0 && *composed.Elements[target].EndFrame < last {
		composed.Elements[target].EndFrame = &last
	}
}

// ComposeProject 把一段剧本文案合成为完整 IR 并持久化（剧本→视频生成器
// 主入口；HTTP POST /api/video/projects/{id}/compose 与 MCP 工具
// video_compose / video_generate_video 共用本方法）。
//
// 两阶段化思路复用 SetScript（audit P6）：
//
//	阶段 0：Get（无锁读）拿 IR 快照 + 乐观锁预检；
//	阶段 1：deriveWordsUnlocked 跑外部调用（TTS/Aligner，无行锁）；
//	阶段 2：Mutate 短锁——composer(script, keys, words) 合成 IR 并整体替换，
//	        随后走 Mutate 的全量 Validate / 锚点重解析 / version++ / 审计 /
//	        committed WS push。
//
// 永不因 TTS/Aligner 缺失失败（§8.5a 裁定沿用）：词表降级到 estimated，
// words_source 如实反映来源。composer 未接线 → E_NOT_CONFIGURED（503，
// 不新增错误码族）。expected_version 语义与 SetScript/SubmitRender 一致。
func (s *ProjectService) ComposeProject(ctx context.Context, p *webx.Principal, projectID string, in ComposeInput) (ComposeResult, error) {
	if s.composer == nil {
		return ComposeResult{}, ErrNotConfigured
	}
	if utf8.RuneCountInString(in.Script) > MaxScriptChars {
		return ComposeResult{}, irInvalid(ve("script", fmt.Sprintf("script exceeds %d characters", MaxScriptChars)))
	}
	// 阶段 0：无锁快照 + 乐观锁预检（与 SetScript 相同的门序）。
	pr, err := s.Get(ctx, p, projectID)
	if err != nil {
		return ComposeResult{}, err
	}
	if in.ExpectedVersion != nil && *in.ExpectedVersion != pr.Version {
		return ComposeResult{}, conflict(pr.Version)
	}

	// 阶段 1：外部调用（TTS/Aligner）不持行锁；失败降级 estimated。
	pre, source, derr := s.deriveWordsUnlocked(ctx, pr.IR, in.Script, p.WorkspaceID)
	if derr != nil {
		return ComposeResult{}, derr
	}

	// 阶段 2：短锁合成 + 整体替换。
	wordsSource := source
	adoptedTTS := false
	newVersion, resolutions, err := s.Mutate(ctx, p, projectID, in.ExpectedVersion, func(ir *IR) error {
		words := pre.words
		if pre.staleAgainst(ir) {
			// 阶段间隙换过配音轨：aligner 词钉在旧音频上——降级 estimated
			//（时长按剧本字数估，不再回灌 Meta.DurationSec——freefilm P1-2 自锁）。
			s.log.Info("compose: voice changed during derivation; falling back to estimate", "project_id", projectID)
			words = estimateWordsForAudio(in.Script, ir.Audio)
			wordsSource = WordSourceEstimated
		}
		composed, cerr := s.composer(in.Script, in.TemplateKey, in.ThemeKey, words, in.Motion)
		if cerr != nil {
			return cerr
		}
		// G-01b：合成产物不覆盖已挂音频（carryAudio 的契约见上方注释）。
		carryAudio(ir, &composed)
		*ir = composed
		adoptedTTS = pre.ttsAsset != nil && ir.Audio != nil && ir.Audio.Voice != nil &&
			ir.Audio.Voice.Key == pre.ttsAsset.key
		return nil
	})
	if err != nil {
		if pre.ttsAsset != nil {
			if derr := s.ports.Store.Delete(ctx, pre.ttsAsset.key); derr != nil {
				s.log.Warn("compose: orphan tts object cleanup failed", "key", pre.ttsAsset.key, "err", derr)
			}
		}
		return ComposeResult{}, err
	}
	// 卡片摘要（合成已成功；分卡失败不可能——同一输入刚通过了合成）。
	// 摘要带 templateKey：所选模板现在决定中间版式（freefilm P1-1），
	// 摘要与合成必须同源。
	cards := []CardInfo{}
	if s.cardSplitter != nil {
		if ci, cerr := s.cardSplitter(in.Script, in.TemplateKey); cerr == nil {
			cards = ci
		}
	}
	// TTS 新配音 key 的登记：只有提交后的 IR 真正引用该 key 才登记，
	// 否则删除未采用的 scratch 对象（不留孤儿登记/存储对象）。
	if pre.ttsAsset != nil {
		if !adoptedTTS {
			if derr := s.ports.Store.Delete(ctx, pre.ttsAsset.key); derr != nil {
				s.log.Warn("compose: unused tts object cleanup failed", "key", pre.ttsAsset.key, "err", derr)
			}
		} else if rerr := s.registerAsset(ctx, nil, p.WorkspaceID, projectID,
			pre.ttsAsset.key, AssetKindAudio, pre.ttsAsset.size, pre.ttsAsset.sha,
			pre.ttsAsset.contentType); rerr != nil {
			s.log.Warn("compose: tts voice asset registration failed", "project_id", projectID, "err", rerr)
		}
	}
	return ComposeResult{
		Version:     newVersion,
		Cards:       cards,
		WordsSource: wordsSource,
		Resolutions: resolutions,
	}, nil
}

// EffectParamInfo describes one tunable of an effect.
type EffectParamInfo struct {
	Type    string  `json:"type"`
	Default float64 `json:"default"`
	Min     float64 `json:"min"`
	Max     float64 `json:"max"`
}

// EffectInfo is one entry of the effects menu (GET /api/video/effects): what
// the website and the MCP tool show. The recipe itself is NOT exposed — it is
// the engine's business; clients pick a name and optional params.
type EffectInfo struct {
	Name      string                     `json:"name"`
	Phase     string                     `json:"phase"`
	Summary   string                     `json:"summary"`
	AppliesTo []string                   `json:"appliesTo"`
	Target    string                     `json:"target"`
	Params    map[string]EffectParamInfo `json:"params"`
}

// EffectCatalogEntry is the row type the effects package provides (same
// package-cycle constraint as the template catalog: app does not import
// effects, main.go injects a func).
type EffectCatalogEntry = struct {
	Name, Phase, Summary, Target string
	AppliesTo                    []string
	Params                       map[string]EffectParamInfo
}

// WithEffectsCatalog injects the effects menu source (nil = empty menu).
func (s *ProjectService) WithEffectsCatalog(menu func() []EffectCatalogEntry) {
	s.effectsCatalog = menu
}

// EffectsCatalog 委托给 CatalogService（Task 17：同上，效果选单的读取面）。
func (s *ProjectService) EffectsCatalog() []EffectInfo {
	return s.catalogOf().EffectsCatalog()
}
