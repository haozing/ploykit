package sticker

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	_ "image/png" // 注册 PNG 解码器（宽松验收只读 IHDR）
	// 2026-11-11 WebP 化：模板壳/refs 构建期已转 .webp（ffmpeg q80）。宽松
	// 验收与未来可能直接产出 webp 的提供方路径都吃 image 全局注册表——补注册
	// 纯 Go webp 解码器（x/image 已是依赖，零新包）。
	_ "golang.org/x/image/webp"
	"math"
	"os"
	"path/filepath"
	"strings"

	// 【2026-11-14 奶油圈修复】S0 壳落库前去底（同框版）——管线域的去底
	// 实现（flood-fill 奶油外底 → 四角 alpha=0），sticker 此前零调用。
	"myproduct/internal/pipeline/detrim"
)

// S0 风格壳 / S2 风格样本（docs/10 v2 §3/§4/§7）。编排侧（execute）在引擎
// Run 前执行；端口（StyleImageGen）为 nil 或 style_source=template 时整段
// 跳过——默认路径零改动、零额外调用。
//
// 产物序（先图后事件，与 saveSlot 同纪律）：生成 → 宽松验收 → 落 storagex →
// 事件。失败重 roll ≤1（S0），仍败回退模板原壳（任务不失败，记
// style_shell_fallback）；S2 失败直接回退模板静态彩图（无独立事件，日志可查）。

// S0 prompt 模板（docs/10 v2 §3：自定义风格原文注入；预设卡用自带 promptEn）。
const styleShellPromptTemplate = "Repaint this exact room in this style: %s. " +
	"Keep identical structure, camera view and dimensions; change only colors, " +
	"materials and decorative finish. No new objects."

// S2 prompt（docs/10 v2 §3：白膜物件 × styled shell 双参考，与已验证双参考
// 格式完全一致——参考图顺序即语义：前者是形状基准，后者是风格源）。
const styleSamplePrompt = "Repaint the exact object from the first image so that every " +
	"surface fully adopts the color palette, materials and illustration style of the room " +
	"interior shown in the second image; replace all white clay surfaces with finished " +
	"painted materials; transparent background, same shape, size and camera angle, " +
	"single object centered"

// S0/S2 的 hiapi input 参数：壳 4:3 不透明底（auto 交由模型按参考图决定），
// 样本 1:1 透明底（贴纸用途）。S0 宽松验收（docs/10 v2 §7）：4:3±5% 且
// ≥1024×768。
const (
	styleShellAspect      = "4:3"
	styleShellBackground  = "auto"
	styleSampleAspect     = "1:1"
	styleSampleBackground = "transparent"

	shellAspectTolerance = 0.05
	shellMinWidth        = 1024
	shellMinHeight       = 768
)

// styleShell 是 S0 的产出（也承载回退态）。
type styleShell struct {
	styled bool   // true = 真·风格化壳（S2/S3/S6 才有意义）
	url    string // 对外 URL（ProjectDoc.background.src 覆盖用）
	png    []byte // 壳图字节（S1 VLM 输入）
	ref    string // S2 i2i 的第二参考图（data: URI，与白膜物件组成双参考）
}

// storage key 布局（docs/10 v2 §4/§6）：任务壳与样本挂 gen/{taskId}/，预设卡
// 缓存跨任务共享 style-shell/{tpl}/{card}.png（S6：编辑器背景即任务壳；预设卡
// 命中/首生成均直接复用缓存 URL，不重复拷贝）。
func shellKey(taskID string) string       { return "gen/" + taskID + "/shell.png" }
func styleSampleKey(taskID string) string { return "gen/" + taskID + "/style_sample.png" }

func styleShellCacheKey(tplID, cardID string) string {
	return fmt.Sprintf("style-shell/%s/%s.png", tplID, cardID)
}

// runStyleStages 依序执行 S0 → S2 → S3 参考路由，并按 S6 覆盖 ProjectDoc
// 背景为任务风格壳。返回壳状态供 S1 使用。全部阶段失败一律降级默认行为
// （任务不失败）。tpl 为 execute 内的模板拷贝（Sheets 切片已与注册器缓存隔离）。
func (d *Deps) runStyleStages(ctx context.Context, taskID string, c claim,
	tpl *Template, tplJSON *[]byte) styleShell {
	if c.styleSource == StyleSourceTemplate || d.StyleGen == nil {
		return styleShell{}
	}
	shell := d.ensureStyleShell(ctx, taskID, c, *tpl)
	if !shell.styled {
		return styleShell{} // 回退模板原壳 = 无风格化，S1 带图/S2/S3/背景覆盖全跳过
	}
	// S6：编辑器背景 = 任务风格壳（projectdoc 透传，编辑器零改码）。
	if src, ok := overrideBackgroundSrc(*tplJSON, shell.url); ok {
		*tplJSON = src
	}
	// S2：风格样本贴纸（顶替模板静态彩图成为图纸 style 参考）。
	sampleRef, sampleOK := d.ensureStyleSample(ctx, taskID, *tpl, shell)
	if !sampleOK {
		return shell // 失败：五张图纸 style 参考回退模板静态彩图（S3 不改 refs）
	}
	// S3 参考路由：styled shell 存在 → [白膜角度基准(模板 refs[0]), 风格样本]；
	// 否则模板 refs 原样。
	for i := range tpl.Sheets {
		if len(tpl.Sheets[i].Refs) > 0 {
			tpl.Sheets[i].Refs = []string{tpl.Sheets[i].Refs[0], sampleRef}
		}
	}
	return shell
}

// ensureStyleShell 取得/生成 S0 风格壳。预设卡走缓存（style-shell/{tpl}/{card}.png，
// 命中直接复用 URL）；自定义落 gen/{taskId}/shell.png。宽松验收失败重 roll 1 次，
// 仍败回退模板原壳（styled=false + style_shell_fallback 事件）。
func (d *Deps) ensureStyleShell(ctx context.Context, taskID string, c claim, tpl Template) styleShell {
	done := d.stageSpan(taskID, "S0_style_shell")
	outcome, reason := "generated", ""
	cardID, isPreset := presetCardID(c.styleSource)
	source := StyleSourceCustom
	if isPreset {
		source = "preset"
		// 预设卡：缓存命中直接复用（跨任务共享，零成本，docs/10 v2 §4）。
		cacheKey := styleShellCacheKey(tpl.ID, cardID)
		if png, ok := d.storePNG(ctx, cacheKey); ok {
			url := d.publicURL(cacheKey)
			outcome = "cache_hit"
			done("outcome", outcome, "url", url)
			d.recordEvent(ctx, c.wsID, taskID, EvStyleShellReady, map[string]any{
				"source": source, "url": url, "cached": true,
			})
			return styleShell{styled: true, url: url, png: png, ref: dataURI(png)}
		}
	} else if png, ok := d.storePNG(ctx, shellKey(taskID)); ok {
		// 自定义：断点续跑（任务壳已在 storagex）→ 复用，不再生成/重发事件。
		url := d.publicURL(shellKey(taskID))
		outcome = "resumed"
		done("outcome", outcome, "url", url)
		return styleShell{styled: true, url: url, png: png, ref: dataURI(png)}
	}
	prompt := fmt.Sprintf(styleShellPromptTemplate, c.styleText)
	if isPreset {
		card, ok := d.styleCard(cardID)
		if !ok {
			d.fallbackShell(ctx, c.wsID, taskID, source, "style_card_missing")
			return styleShell{}
		}
		prompt = card.PromptEn
	}
	ref, ok := d.shellRefPath(tpl)
	if !ok {
		d.log().Warn("sticker: style shell skipped, no shell reference asset",
			"task_id", taskID, "template", tpl.ID)
		d.fallbackShell(ctx, c.wsID, taskID, source, "shell_ref_missing")
		return styleShell{}
	}

	var png []byte
	reason = ""
	for attempt := 1; attempt <= 2; attempt++ { // 首次 + 重 roll 1 次（docs/10 v2 §7）
		if ctx.Err() != nil {
			return styleShell{}
		}
		key := fmt.Sprintf("style-shell:%s:%s:a%d", taskID, c.styleID, attempt)
		path, err := d.StyleGen.GenerateStyleImage(ctx, prompt, []string{ref},
			styleShellAspect, styleShellBackground, key)
		if err == nil {
			png, err = os.ReadFile(path)
			_ = os.Remove(path) // 临时文件用完即删（字节已入内存/待落 storagex）
		}
		if err == nil {
			var why string
			if ok, why = looseShellAcceptance(png); ok {
				reason = ""
				break
			}
			err = fmt.Errorf("%s", why)
		}
		reason = err.Error()
		png = nil
	}
	if png == nil {
		done("outcome", "fallback", "reason", reason)
		d.fallbackShell(ctx, c.wsID, taskID, source, reason)
		return styleShell{}
	}

	// 【2026-11-14 奶油圈修复】落库前去底（docs/template-themes-art-prompt-2026-11-09.md
	// §5.4 口径：去底产物 = 编辑器场景背景，四角 alpha=0）——t2i/i2i 原图四角不
	// 透明奶油，S6 铺成编辑器背景后画布一圈奶油底。只取同框版（画布原尺寸，编辑
	// 器背景是 crop-able 全景；紧裁切版是营销位产物，S0 不消费）。失败降级 = 存
	// 原图 + warn（不阻断会话——历史任务本就带底跑通，去底是画质增强不是硬门槛）。
	shellPNG := png
	if same, _, _, derr := detrim.Detrim(png, 0); derr != nil {
		d.log().Warn("sticker: style shell detrim failed, store original (backdrop may keep cream border)",
			"task_id", taskID, "err", derr)
	} else {
		shellPNG = same
	}
	// 四角 alpha 软门禁（缩放采样四角；不 fail——兼容历史 task，新会话经 detrim
	// 后应全 0，残留即留痕排查）。
	if why := shellCornerAlphaWarning(shellPNG); why != "" {
		d.log().Warn("sticker: style shell corner alpha check", "task_id", taskID, "why", why)
	}

	// 先图后事件：落 storagex 成功才发 style_shell_ready。预设卡写共享缓存
	// （首生成写入，此后 S0 跳过）+ 背景复用缓存 URL；自定义写任务壳 key。
	urlTarget := shellKey(taskID)
	if isPreset {
		urlTarget = styleShellCacheKey(tpl.ID, cardID)
	}
	if _, err := d.Store.Put(ctx, urlTarget, "image/png", bytes.NewReader(shellPNG)); err != nil {
		d.log().Warn("sticker: put style shell failed, fallback to template shell",
			"task_id", taskID, "key", urlTarget, "err", err)
		d.fallbackShell(ctx, c.wsID, taskID, source, "store_failed")
		return styleShell{}
	}
	if urlTarget != shellKey(taskID) {
		// 预设卡同时落任务壳 key（S6/对账以任务为锚点；失败不影响任务——
		// 背景 URL 已指向缓存）。
		if _, err := d.Store.Put(ctx, shellKey(taskID), "image/png", bytes.NewReader(shellPNG)); err != nil {
			d.log().Warn("sticker: put task shell copy failed (background uses cache url)",
				"task_id", taskID, "err", err)
		}
	}
	url := d.publicURL(urlTarget)
	d.recordEvent(ctx, c.wsID, taskID, EvStyleShellReady, map[string]any{
		"source": source, "url": url, "cached": false,
	})
	return styleShell{styled: true, url: url, png: shellPNG, ref: dataURI(shellPNG)}
}

// fallbackShell 记 S0 失败回退事件（回退态 = 模板原壳，无风格化产物）。
func (d *Deps) fallbackShell(ctx context.Context, wsID, taskID, source, reason string) {
	d.log().Warn("sticker: style shell fallback to template shell",
		"task_id", taskID, "source", source, "reason", reason)
	d.recordEvent(ctx, wsID, taskID, EvStyleShellFallback, map[string]any{
		"source": source, "reason": reason,
	})
}

// ensureStyleSample 生成 S2 风格样本贴纸（白膜物件 × styled shell）。命中既有
// 任务产物（断点续跑）直接复用。失败返回 ok=false（图纸 style 参考回退模板
// 静态彩图，任务不失败）。
func (d *Deps) ensureStyleSample(ctx context.Context, taskID string, tpl Template, shell styleShell) (ref string, ok bool) {
	done := d.stageSpan(taskID, "S2_style_sample")
	defer func() { done("outcome", map[bool]string{true: "ok", false: "fallback"}[ok]) }()
	if ctx.Err() != nil {
		return "", false
	}
	// 断点续跑：任务样本已落 storagex → 复用（data: URI 进参考链，免临时文件）。
	if png, hit := d.storePNG(ctx, styleSampleKey(taskID)); hit {
		return dataURI(png), true
	}
	whiteRef, ok := d.whiteObjectRef(tpl)
	if !ok {
		d.log().Warn("sticker: style sample skipped, no white object reference",
			"task_id", taskID, "template", tpl.ID)
		return "", false
	}
	key := fmt.Sprintf("style-sample:%s:a1", taskID)
	path, err := d.StyleGen.GenerateStyleImage(ctx, styleSamplePrompt,
		[]string{whiteRef, shell.ref}, styleSampleAspect, styleSampleBackground, key)
	if err != nil {
		d.log().Warn("sticker: style sample failed, sheets fall back to template refs",
			"task_id", taskID, "err", err)
		return "", false
	}
	png, err := os.ReadFile(path)
	_ = os.Remove(path)
	if err != nil {
		d.log().Warn("sticker: style sample unreadable, sheets fall back to template refs",
			"task_id", taskID, "err", err)
		return "", false
	}
	// 先图后路由：样本落 storagex（S6 对账/续跑锚点）；本地临时件即删，参考链
	// 用 data: URI（hiapi data: 透传语义）。
	if _, err := d.Store.Put(ctx, styleSampleKey(taskID), "image/png", bytes.NewReader(png)); err != nil {
		d.log().Warn("sticker: put style sample failed, sheets fall back to template refs",
			"task_id", taskID, "err", err)
		return "", false
	}
	return dataURI(png), true
}

// looseShellAcceptance 是 S0 宽松几何验收（docs/10 v2 §7 首版两件便宜事）：
// ①图像可解码；②宽高比 4:3±5%；③尺寸 ≥1024×768。七点精确比对暂不启用。
func looseShellAcceptance(png []byte) (bool, string) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(png))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return false, "decode_failed"
	}
	aspect := float64(cfg.Width) / float64(cfg.Height)
	if math.Abs(aspect-4.0/3.0)/(4.0/3.0) > shellAspectTolerance {
		return false, fmt.Sprintf("aspect_mismatch:%.3f", aspect)
	}
	if cfg.Width < shellMinWidth || cfg.Height < shellMinHeight {
		return false, fmt.Sprintf("too_small:%dx%d", cfg.Width, cfg.Height)
	}
	return true, ""
}

// shellCornerAlphaWarning 四角 alpha 软门禁（【2026-11-14 奶油圈修复】配套，非
// looseShellAcceptance 的一部分——去底不合格**不 fail**：兼容历史 task；新会话
// 经 detrim 后四角应全 0，残留只 warn 留痕）。缩放采样四角：整图解码后取四角
// 2px 内缩点（与 detrim 参考色采样点一致）逐点验 alpha。返回 warn 文案（"" =
// 通过）。全解码开销可接受：该检查只在 S0 生成路径每任务跑一次（1024×768 量级
// 解码 ~10ms），不在请求热路径。
func shellCornerAlphaWarning(png []byte) string {
	img, _, err := image.Decode(bytes.NewReader(png))
	if err != nil {
		return fmt.Sprintf("corner_alpha:decode_failed:%v", err)
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w < 5 || h < 5 {
		return fmt.Sprintf("corner_alpha:too_small:%dx%d", w, h)
	}
	corners := [4][2]int{{2, 2}, {w - 3, 2}, {2, h - 3}, {w - 3, h - 3}}
	opaque := 0
	for _, p := range corners {
		if _, _, _, a := img.At(b.Min.X+p[0], b.Min.Y+p[1]).RGBA(); a > 0 {
			opaque++
		}
	}
	if opaque > 0 {
		return fmt.Sprintf("corner_alpha:opaque:%d/4（四角应透明=编辑器场景背景口径 §5.4）", opaque)
	}
	return ""
}

// shellRefPath 解析 i2i 参考壳：模板白膜壳 shell_white.png 存在则用（I2 资产
// 未就绪时自然回退）；否则模板原壳（先试 previewUrl 基名，再试约定名
// shell.png）。全部缺失 = 无参考资产，S0 整段跳过。
func (d *Deps) shellRefPath(tpl Template) (string, bool) {
	dir := d.templateDir(tpl.ID)
	if dir == "" {
		return "", false
	}
	if p, ok := existingFile(filepath.Join(dir, "shell_white.png")); ok {
		return p, true
	}
	if tpl.PreviewURL != "" && strings.Contains(tpl.PreviewURL, "/") {
		if p, ok := existingFile(filepath.Join(dir, filepath.Base(tpl.PreviewURL))); ok {
			return p, true
		}
	}
	return existingFile(filepath.Join(dir, "shell.png"))
}

// whiteObjectRef 解析 S2 的白膜物件参考：docs/10 v2 §3 钉版用 free_standing
// 图纸的 refs[0]（room_shell_B = refs/plant_center.png）。图纸缺失时回退该类
// 首张图纸 / 字面路径 refs/plant_center.png。
func (d *Deps) whiteObjectRef(tpl Template) (string, bool) {
	for _, sp := range tpl.Sheets {
		if sp.ID == "free_standing" && len(sp.Refs) > 0 {
			return sp.Refs[0], true
		}
	}
	for _, sp := range tpl.Sheets {
		if sp.Class == SheetClassFreeStanding && len(sp.Refs) > 0 {
			return sp.Refs[0], true
		}
	}
	if dir := d.templateDir(tpl.ID); dir != "" {
		// 2026-11-11 WebP 化：模板 refs 构建期已转 .webp，字面回退跟随（上面
		// sp.Refs[0] 主路径吃 template.json 数据，天然跟随）。
		return existingFile(filepath.Join(dir, "refs", "plant_center.webp"))
	}
	return "", false
}

// templateDir 返回模板所在目录（模板资产根目录 TemplatesDir + 模板 id，id 键
// 控约定见 theme/model.go）；TemplatesDir 未装配返回空（磁盘回退全关）。
func (d *Deps) templateDir(tplID string) string {
	if d.TemplatesDir == "" {
		return ""
	}
	return filepath.Join(d.TemplatesDir, tplID)
}

// styleCard 取预设卡（卡集缺失 = 无预设风格面）。
func (d *Deps) styleCard(cardID string) (StyleCard, bool) {
	if d.StyleCards == nil {
		return StyleCard{}, false
	}
	return d.StyleCards.Get(cardID)
}

// storePNG 读回一个 storagex 对象的字节（存在且非空才算命中）。
func (d *Deps) storePNG(ctx context.Context, key string) ([]byte, bool) {
	if d.Store == nil {
		return nil, false
	}
	rc, _, err := d.Store.Open(ctx, key)
	if err != nil {
		return nil, false
	}
	defer rc.Close()
	var buf bytes.Buffer
	if _, err := buf.ReadFrom(rc); err != nil || buf.Len() == 0 {
		return nil, false
	}
	return buf.Bytes(), true
}

// existingFile 返回存在的常规文件绝对路径。
func existingFile(path string) (string, bool) {
	st, err := os.Stat(path)
	if err != nil || st.IsDir() {
		return "", false
	}
	if abs, err := filepath.Abs(path); err == nil {
		return abs, true
	}
	return path, true
}

// dataURI 把 PNG 字节编码为 data: URI（hiapi / 参考链透传语义）。
func dataURI(png []byte) string {
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)
}

// presetCardID 从 style_source（preset:<cardId>）解析卡 id。
func presetCardID(styleSource string) (string, bool) {
	rest, ok := strings.CutPrefix(styleSource, "preset:")
	if !ok || rest == "" {
		return "", false
	}
	return rest, true
}

// overrideBackgroundSrc 把 ProjectDocBuilder 输入（平铺形状 docBase）的
// background.src 覆盖为任务风格壳 URL（S6：编辑器背景 = 任务壳，编辑器零改码）。
// 形状不符（无 background 对象）返回 ok=false，模板原背景原样透传。
func overrideBackgroundSrc(docJSON []byte, src string) ([]byte, bool) {
	if len(docJSON) == 0 || src == "" {
		return nil, false
	}
	var doc map[string]any
	if err := json.Unmarshal(docJSON, &doc); err != nil {
		return nil, false
	}
	bg, ok := doc["background"].(map[string]any)
	if !ok {
		return nil, false
	}
	bg["src"] = src
	out, err := json.Marshal(doc)
	if err != nil {
		return nil, false
	}
	return out, true
}
