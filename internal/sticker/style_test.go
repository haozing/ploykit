package sticker

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/storagex"

	"myproduct/internal/pipeline/detrim"
	"myproduct/internal/providers/llm"
)

// ---- docs/10 v2 动态物品流水线：单元测试（全 fake，不碰 DB/网络）----
// 覆盖：风格卡 loader、POST 风格输入校验、style_brief 结构化编解码、S0 宽松
// 验收/缓存/回退、S1 规划校验与重试、D0 命名决策（低置信回退）、引擎 label
// 组装与默认路径回归锁。DB 全链路见 integration_style_test.go。

func testStyleCards() *StyleCardSet {
	return NewStyleCards(filepath.Join("testdata", "templates"), nil)
}

// fakeStyleGen 是 StyleImageGen 的内存假件：记录每次调用（prompt/refs/aspect/
// background/key），产出指定尺寸的占位 PNG；failFirst 控制前 N 次失败。
// 【2026-11-14 去底测试】paint 非空时用自定义画图函数产出 PNG（模拟 t2i 的
// "奶油外底+房间内容"双区图，走真实 detrim flood-fill）。
type fakeStyleGen struct {
	mu        sync.Mutex
	calls     []styleCall
	width     int // 产出 PNG 尺寸；0 → 1024×768（过宽松验收）
	height    int
	failFirst int
	dir       string
	paint     func(path string, w, h int) error // nil → 默认 writeRectPNG
}

type styleCall struct {
	prompt     string
	refs       []string
	aspect     string
	background string
	key        string
}

func newFakeStyleGen(t *testing.T) *fakeStyleGen {
	f := &fakeStyleGen{dir: t.TempDir()}
	t.Cleanup(func() { _ = os.RemoveAll(f.dir) })
	return f
}

func (f *fakeStyleGen) GenerateStyleImage(_ context.Context, prompt string, refs []string,
	aspect, background, key string) (string, error) {
	f.mu.Lock()
	f.calls = append(f.calls, styleCall{
		prompt: prompt, refs: append([]string{}, refs...),
		aspect: aspect, background: background, key: key,
	})
	n := len(f.calls)
	w, h, failFirst, dir, paint := f.width, f.height, f.failFirst, f.dir, f.paint
	f.mu.Unlock()
	if failFirst > 0 && n <= failFirst {
		return "", fmt.Errorf("fake style gen failure #%d", n)
	}
	if w == 0 {
		w, h = 1024, 768
	}
	path := filepath.Join(dir, fmt.Sprintf("style-%d.png", n))
	if paint != nil {
		if err := paint(path, w, h); err != nil {
			return "", err
		}
		return path, nil
	}
	if err := writeRectPNG(path, w, h); err != nil {
		return "", err
	}
	return path, nil
}

func (f *fakeStyleGen) all() []styleCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]styleCall{}, f.calls...)
}

// writeRectPNG 生成纯色矩形 PNG（测试内联，不依赖 fixture）。
func writeRectPNG(path string, w, h int) error {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for x := 0; x < w; x++ {
		for y := 0; y < h; y++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 200, G: 210, B: 220, A: 255})
		}
	}
	fh, err := os.Create(path)
	if err != nil {
		return err
	}
	defer fh.Close()
	return png.Encode(fh, img)
}

// fakeLLM 是 ChatJSONClient 的内存假件：记录请求、按序消费 canned 响应
// （耗尽后重复最后一条）；err 非空 = 通道失败。
type fakeLLM struct {
	mu    sync.Mutex
	reqs  []llm.ChatRequest
	steps []llmStep
}

type llmStep struct {
	content string
	err     error
}

func (f *fakeLLM) ChatJSON(_ context.Context, req llm.ChatRequest, out any) error {
	f.mu.Lock()
	f.reqs = append(f.reqs, req)
	i := len(f.reqs) - 1
	if i >= len(f.steps) {
		i = len(f.steps) - 1
	}
	step := llmStep{}
	if i >= 0 {
		step = f.steps[i]
	}
	f.mu.Unlock()
	if step.err != nil {
		return step.err
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal([]byte(step.content), out)
}

func (f *fakeLLM) all() []llm.ChatRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]llm.ChatRequest{}, f.reqs...)
}

// ---- 风格卡 loader ----

func TestStyleCardsLoader(t *testing.T) {
	cards := testStyleCards()
	c, ok := cards.Get("ocean")
	require.True(t, ok)
	assert.Equal(t, "海洋", c.Label)
	assert.Contains(t, c.PromptEn, "ocean style")
	_, ok = cards.Get("forest")
	assert.True(t, ok)
	_, ok = cards.Get("ghost")
	assert.False(t, ok, "未登记卡不存在")
}

// ---- POST 风格输入校验（docs/10 v2 §4）----

func TestValidateStyleInputs(t *testing.T) {
	cards := testStyleCards()
	// 都不传 → 默认路径。
	id, source, style, brief, err := validateStyleInputs(cards, "", "", "")
	require.NoError(t, err)
	assert.Equal(t, "default", id)
	assert.Equal(t, StyleSourceTemplate, source)
	assert.Empty(t, style)
	assert.Empty(t, brief)

	// 只传 brief → 默认风格 + 内容规划。
	_, source, style, brief, err = validateStyleInputs(cards, "", "", "海底城堡")
	require.NoError(t, err)
	assert.Equal(t, StyleSourceTemplate, source)
	assert.Empty(t, style)
	assert.Equal(t, "海底城堡", brief)

	// 预设卡。
	_, source, style, brief, err = validateStyleInputs(cards, "ocean", "", "主题")
	require.NoError(t, err)
	assert.Equal(t, presetStyleSource("ocean"), source)
	assert.Empty(t, style, "预设卡不落自定义风格原文")
	assert.Equal(t, "主题", brief)

	// custom。
	_, source, style, _, err = validateStyleInputs(cards, "custom", "赛博朋克", "")
	require.NoError(t, err)
	assert.Equal(t, StyleSourceCustom, source)
	assert.Equal(t, "赛博朋克", style)

	// 失败分支。
	for _, tc := range []struct {
		name                string
		styleID, styleBrief string
		brief               string
	}{
		{"custom 缺 styleBrief", "custom", "", ""},
		{"未知卡", "vaporwave", "", ""},
		{"styleBrief 只属 custom", "ocean", "赛博朋克", ""},
		{"styleBrief 超长", "custom", strings.Repeat("风", 201), ""},
		{"brief 超长", "", "", strings.Repeat("主", 201)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, _, _, err := validateStyleInputs(cards, tc.styleID, tc.styleBrief, tc.brief)
			require.Error(t, err)
		})
	}

	// 卡集缺失（未装配）→ 预设全拒；custom 仍可用。
	_, _, _, _, err = validateStyleInputs(nil, "ocean", "", "")
	require.Error(t, err)
	_, _, _, _, err = validateStyleInputs(nil, "custom", "赛博朋克", "")
	require.NoError(t, err)
}

// ---- style_brief 结构化编解码（generations 列契约）----

func TestStyleInputsEncodeParseRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		style, brief string
		null         bool
	}{
		{"", "", true},
		{"赛博朋克", "", false},
		{"", "海底城堡", false},
		{"赛博朋克", "海底城堡", false},
	} {
		enc := encodeStyleInputs(tc.style, tc.brief)
		if tc.null {
			assert.Empty(t, enc, "两文本全空 → NULL（空串）")
			continue
		}
		style, brief := parseStyleInputs(enc)
		assert.Equal(t, tc.style, style)
		assert.Equal(t, tc.brief, brief)
	}
	// 纯文本（历史/手工行）按整串 = 自定义风格原文兼容读取。
	style, brief := parseStyleInputs("handwritten style text")
	assert.Equal(t, "handwritten style text", style)
	assert.Empty(t, brief)
}

// ---- S0 宽松验收（docs/10 v2 §7）----

func TestLooseShellAcceptance(t *testing.T) {
	ok4x3 := func(t *testing.T, w, h int) []byte {
		t.Helper()
		path := filepath.Join(t.TempDir(), "a.png")
		require.NoError(t, writeRectPNG(path, w, h))
		png, err := os.ReadFile(path)
		require.NoError(t, err)
		return png
	}
	ok, why := looseShellAcceptance(ok4x3(t, 1024, 768))
	assert.True(t, ok, "4:3 基准尺寸应通过: %s", why)
	ok, _ = looseShellAcceptance(ok4x3(t, 2048, 1536))
	assert.True(t, ok, "4:3 放大版应通过")
	ok, why = looseShellAcceptance(ok4x3(t, 1024, 1024))
	assert.False(t, ok, "1:1 宽高比应拒")
	assert.Contains(t, why, "aspect_mismatch")
	ok, why = looseShellAcceptance(ok4x3(t, 512, 384))
	assert.False(t, ok, "小于 1024×768 应拒")
	assert.Contains(t, why, "too_small")
	ok, _ = looseShellAcceptance([]byte("not a png"))
	assert.False(t, ok, "不可解码应拒")
}

// ---- S0 去底（2026-11-14 奶油圈修复：docs/template-themes-art-prompt §5.4）----
// 根因：ensureStyleShell 落存储前没接 detrim——t2i/i2i 原图四角不透明奶油，
// S6 把它铺成编辑器背景后画布一圈奶油底。修后契约：生成壳 → detrim（flood-
// fill 去底，取同框版）→ 落库产物四角 alpha=0；detrim 失败降级存原图（warn，
// 不阻断会话）。

// writeShellWithBorder 生成"内容 + 四周奶油外底"的 4:3 PNG（模拟 t2i 原图四角
// 不透明）：w×h 全幅铺 border 色，中央 inset 矩形铺内容色。两色对比足够大，
// detrim 的边界 flood-fill 应清掉整圈外底。
func writeShellWithBorder(t *testing.T, path string, w, h, inset int, border, content color.NRGBA) {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for x := 0; x < w; x++ {
		for y := 0; y < h; y++ {
			inContent := x >= inset && x < w-inset && y >= inset && y < h-inset
			if inContent {
				img.SetNRGBA(x, y, content)
			} else {
				img.SetNRGBA(x, y, border)
			}
		}
	}
	f, err := os.Create(path)
	require.NoError(t, err)
	defer f.Close()
	require.NoError(t, png.Encode(f, img))
}

// readCornerAlpha 解码 PNG 并采样四角（2,2 内缩与 detrim 参考色采样点一致）。
func readCornerAlpha(t *testing.T, pngBytes []byte) [4]uint8 {
	t.Helper()
	img, err := png.Decode(bytes.NewReader(pngBytes))
	require.NoError(t, err)
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	at := func(x, y int) uint8 {
		_, _, _, a := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
		return uint8(a >> 8)
	}
	return [4]uint8{at(2, 2), at(w-3, 2), at(2, h-3), at(w-3, h-3)}
}

func TestEnsureStyleShellDetrimClearsCorners(t *testing.T) {
	gen := newFakeStyleGen(t)
	// fakeStyleGen 产满幅单色矩形（四角不透明）——用 paint 换成"奶油外底+房间
	// 内容"双区图，走真实 detrim flood-fill。
	gen.paint = func(path string, w, h int) error {
		writeShellWithBorder(t, path, w, h, 40,
			color.NRGBA{R: 254, G: 245, B: 226, A: 255}, // 奶油外底 ≈#fef5e2
			color.NRGBA{R: 58, G: 42, B: 26, A: 255})    // 房间内容（深棕）
		return nil
	}
	d, hub, store := shellDeps(t, gen, &fakeLLM{})
	tpl, _ := testRegistry().Get("sheet_room")

	shell := d.ensureStyleShell(context.Background(), "task-detrim", presetClaim("ws1", "ocean"), tpl)
	require.True(t, shell.styled)

	// 落库产物（任务壳 key）四角 alpha=0（去底后 = 编辑器场景背景口径）。
	rc, _, err := store.Open(context.Background(), shellKey("task-detrim"))
	require.NoError(t, err)
	stored, err := io.ReadAll(rc)
	require.NoError(t, err)
	require.NoError(t, rc.Close()) // Windows：句柄不关会卡住 TempDir 清理
	for i, a := range readCornerAlpha(t, stored) {
		assert.Zero(t, a, "落库产物四角 #%d 应透明（去底），got alpha=%d", i, a)
	}
	// 内存里的 shell.png（S1 VLM 输入）与落库一致（去底版）。
	assert.Equal(t, stored, shell.png)

	// 内容仍在：中心点不透明（房间没被误清）。
	img, err := png.Decode(bytes.NewReader(stored))
	require.NoError(t, err)
	b := img.Bounds()
	_, _, _, a := img.At(b.Min.X+b.Dx()/2, b.Min.Y+b.Dy()/2).RGBA()
	assert.NotZero(t, a, "中心内容应保留（flood-fill 不渗漏）")

	_ = hubFrame(t, hub, EvStyleShellReady)
}

func TestEnsureStyleShellDetrimFailureStoresOriginal(t *testing.T) {
	gen := newFakeStyleGen(t)
	// 产出垃圾字节：宽松验收前 decode 失败？不行——宽松验收先拒。要触发
	// detrim 失败需产出"可过宽松验收但 detrim 失败"的图：全图单色（detrim 会
	// 把整图判为外底 → "全图皆为外底"错误）。writeRectPNG 的 200/210/220 满幅
	// 单色恰好如此（边界参考色 = 该色，flood-fill 清光全图）。
	d, _, store := shellDeps(t, gen, &fakeLLM{})
	tpl, _ := testRegistry().Get("sheet_room")

	shell := d.ensureStyleShell(context.Background(), "task-dt-fail", presetClaim("ws1", "ocean"), tpl)
	require.True(t, shell.styled, "detrim 失败降级：会话不失败")

	// 降级路径：原图（未去底）落库。
	rc, _, err := store.Open(context.Background(), shellKey("task-dt-fail"))
	require.NoError(t, err)
	stored, err := io.ReadAll(rc)
	require.NoError(t, err)
	require.NoError(t, rc.Close())
	assert.Equal(t, shell.png, stored, "detrim 失败 → 原图落库")
	for i, a := range readCornerAlpha(t, stored) {
		assert.Equal(t, uint8(255), a, "降级产物四角 #%d 保持原图不透明 alpha", i)
	}
}

// 四角 alpha 软门禁单元测试：去底产物（四角透明）通过；原图（四角不透明）
// warn；坏字节 warn（不 panic）。
func TestShellCornerAlphaWarning(t *testing.T) {
	path := filepath.Join(t.TempDir(), "shell.png")
	writeShellWithBorder(t, path, 256, 192, 20,
		color.NRGBA{R: 254, G: 245, B: 226, A: 255},
		color.NRGBA{R: 58, G: 42, B: 26, A: 255})
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	same, _, _, err := detrim.Detrim(raw, 0)
	require.NoError(t, err)
	assert.Empty(t, shellCornerAlphaWarning(same), "去底产物四角全透明 → 无 warn")
	assert.Contains(t, shellCornerAlphaWarning(raw), "corner_alpha:opaque", "原图四角不透明 → warn")
	assert.Contains(t, shellCornerAlphaWarning([]byte("junk")), "corner_alpha:decode_failed", "坏字节 warn 不 panic")
}

// ---- S0 风格壳：预设缓存命中 / 回退 / 自定义落点 ----

// shellDeps 组装带 Store/Hub/注册器/风格卡的 Deps（Pool 为 nil：事件只进 hub
// 广播，不落库——recordEvent 对 nil Pool 静默跳过）。
func shellDeps(t *testing.T, gen StyleImageGen, llmC ChatJSONClient) (*Deps, *hubStub, *storagex.LocalBackend) {
	t.Helper()
	store, err := storagex.NewLocal(t.TempDir())
	require.NoError(t, err)
	hub := &hubStub{}
	d := &Deps{
		Store:        store,
		Hub:          hub,
		Templates:    testRegistry(),
		TemplatesDir: filepath.Join("testdata", "templates"),
		StyleCards:   testStyleCards(),
		StyleGen:     gen,
		LLM:          llmC,
	}
	return d, hub, store
}

func presetClaim(wsID, cardID string) claim {
	return claim{wsID: wsID, templateID: "sheet_room", styleID: cardID, styleSource: presetStyleSource(cardID)}
}

func TestEnsureStyleShellPresetCacheMissThenHit(t *testing.T) {
	gen := newFakeStyleGen(t)
	d, hub, store := shellDeps(t, gen, &fakeLLM{})
	tpl, ok := testRegistry().Get("sheet_room")
	require.True(t, ok)

	ctx := context.Background()
	c := presetClaim("ws1", "ocean")
	shell := d.ensureStyleShell(ctx, "task-1", c, tpl)
	require.True(t, shell.styled)
	assert.Equal(t, "/uploads/style-shell/sheet_room/ocean.png", shell.url, "预设卡背景复用缓存 URL")
	assert.NotEmpty(t, shell.png, "S1 VLM 输入就绪")
	assert.True(t, strings.HasPrefix(shell.ref, "data:image/png;base64,"), "S2 第二参考 = data URI")

	// 首生成写入共享缓存 + 任务壳 key。
	for _, key := range []string{styleShellCacheKey("sheet_room", "ocean"), shellKey("task-1")} {
		rc, _, err := store.Open(ctx, key)
		require.NoError(t, err, "key=%s", key)
		_ = rc.Close()
	}
	// prompt = 卡 promptEn；4:3 + auto；断点键带任务与 attempt。
	calls := gen.all()
	require.Len(t, calls, 1)
	assert.Equal(t, "Repaint this exact room in a fresh ocean style", firstN(calls[0].prompt, 46))
	assert.Equal(t, styleShellAspect, calls[0].aspect)
	assert.Equal(t, styleShellBackground, calls[0].background)
	assert.Equal(t, "style-shell:task-1:ocean:a1", calls[0].key)
	require.Len(t, calls[0].refs, 1)
	assert.True(t, filepath.IsAbs(calls[0].refs[0]), "参考壳 = 本地绝对路径（模板原壳兜底）")
	assert.True(t, strings.HasSuffix(filepath.ToSlash(calls[0].refs[0]), "sheet_room/shell.png"),
		"shell_white.png 缺失 → 回退模板原壳")

	// 事件：style_shell_ready cached=false（payload 平铺）。
	frame := hubFrame(t, hub, EvStyleShellReady)
	assert.Equal(t, "preset", frame["source"])
	assert.Equal(t, shell.url, frame["url"])
	assert.Equal(t, false, frame["cached"])

	// 二次（另一任务/重启续跑）：缓存命中 → 零生成。
	shell2 := d.ensureStyleShell(ctx, "task-2", presetClaim("ws1", "ocean"), tpl)
	require.True(t, shell2.styled)
	assert.Equal(t, shell.url, shell2.url)
	assert.Len(t, gen.all(), 1, "缓存命中不再调用生图")
	frame2 := hubFrame(t, hub, EvStyleShellReady)
	assert.Equal(t, true, frame2["cached"], "命中事件 cached=true")
}

func TestEnsureStyleShellFallbackAfterReroll(t *testing.T) {
	tests := []struct {
		name       string
		w, h       int
		failFirst  int
		wantReason string
	}{
		{"验收不过重 roll 仍败（宽高比）", 800, 800, 0, "aspect_mismatch"},
		{"验收不过重 roll 仍败（尺寸）", 640, 480, 0, "too_small"},
		{"生图通道连续失败", 0, 0, 2, "fake style gen failure"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gen := newFakeStyleGen(t)
			gen.width, gen.height, gen.failFirst = tc.w, tc.h, tc.failFirst
			d, hub, store := shellDeps(t, gen, &fakeLLM{})
			tpl, _ := testRegistry().Get("sheet_room")

			shell := d.ensureStyleShell(context.Background(), "task-1", presetClaim("ws1", "ocean"), tpl)
			assert.False(t, shell.styled, "回退模板原壳 = 无风格化")
			assert.Len(t, gen.all(), 2, "首次 + 重 roll 1 次")
			// 无产物落库。
			for _, key := range []string{styleShellCacheKey("sheet_room", "ocean"), shellKey("task-1")} {
				_, _, err := store.Open(context.Background(), key)
				assert.Error(t, err, "key=%s 回退不留半成品", key)
			}
			// 事件：style_shell_fallback（reason 平铺）。
			frame := hubFrame(t, hub, EvStyleShellFallback)
			assert.Equal(t, "preset", frame["source"])
			assert.Contains(t, frame["reason"], tc.wantReason)
		})
	}
}

func TestEnsureStyleShellCustomWritesTaskShell(t *testing.T) {
	gen := newFakeStyleGen(t)
	d, hub, store := shellDeps(t, gen, &fakeLLM{})
	tpl, _ := testRegistry().Get("sheet_room")

	c := claim{wsID: "ws1", templateID: "sheet_room", styleID: StyleIDCustom,
		styleSource: StyleSourceCustom, styleText: "赛博朋克霓虹"}
	shell := d.ensureStyleShell(context.Background(), "task-9", c, tpl)
	require.True(t, shell.styled)
	assert.Equal(t, "/uploads/gen/task-9/shell.png", shell.url, "自定义壳落任务 key")

	calls := gen.all()
	require.Len(t, calls, 1)
	assert.Equal(t, fmt.Sprintf(styleShellPromptTemplate, "赛博朋克霓虹"), calls[0].prompt,
		"自定义风格原文注入钉版 prompt 模板")

	rc, _, err := store.Open(context.Background(), shellKey("task-9"))
	require.NoError(t, err)
	_ = rc.Close()
	frame := hubFrame(t, hub, EvStyleShellReady)
	assert.Equal(t, StyleSourceCustom, frame["source"])
}

// ---- S2 风格样本 + S3 参考路由 + S6 背景覆盖（runStyleStages 一段式）----

func TestRunStyleStagesRoutesRefsAndBackground(t *testing.T) {
	gen := newFakeStyleGen(t)
	d, hub, store := shellDeps(t, gen, &fakeLLM{})
	tpl, _ := testRegistry().Get("sheet_room")
	d.resolveSheetRefs(&tpl)
	rawDoc, ok := testRegistry().ProjectDocRaw("sheet_room")
	require.True(t, ok)
	tplJSON := []byte(rawDoc)

	ctx := context.Background()
	c := presetClaim("ws1", "ocean")
	c.brief = "海底城堡"
	shell := d.runStyleStages(ctx, "task-1", c, &tpl, &tplJSON)
	require.True(t, shell.styled)

	// S2：样本 = 白膜物件（free_standing refs[0]）× styled shell，1:1 透明底。
	calls := gen.all()
	require.Len(t, calls, 2, "S0 + S2 各一次")
	sample := calls[1]
	assert.Equal(t, styleSamplePrompt, sample.prompt)
	require.Len(t, sample.refs, 2)
	assert.True(t, strings.HasSuffix(filepath.ToSlash(sample.refs[0]), "refs/white_fs.png"),
		"白膜物件参考 = free_standing refs[0]")
	assert.True(t, strings.HasPrefix(sample.refs[1], "data:image/png;base64,"), "styled shell 参考 = data URI")
	assert.Equal(t, styleSampleAspect, sample.aspect)
	assert.Equal(t, styleSampleBackground, sample.background)
	rc, _, err := store.Open(ctx, styleSampleKey("task-1"))
	require.NoError(t, err, "样本落 gen/{task}/style_sample.png")
	_ = rc.Close() // Windows：句柄不关会卡住 TempDir 清理

	// S3：五张图纸 refs = [白膜角度基准(refs[0]), 风格样本]。
	for _, sp := range tpl.Sheets {
		require.Len(t, sp.Refs, 2, "sheet %s", sp.ID)
		assert.True(t, strings.HasPrefix(sp.Refs[1], "data:image/png;base64,"), "sheet %s 第二参考 = 风格样本", sp.ID)
	}
	// S6：ProjectDoc 背景覆盖为任务风格壳。
	var doc struct {
		Background struct {
			Src string `json:"src"`
		} `json:"background"`
	}
	require.NoError(t, json.Unmarshal(tplJSON, &doc))
	assert.Equal(t, "/uploads/style-shell/sheet_room/ocean.png", doc.Background.Src)

	// S0 ready 事件恰好一次。
	_ = hubFrame(t, hub, EvStyleShellReady)
}

func TestRunStyleStagesSampleFailureKeepsTemplateRefs(t *testing.T) {
	gen := newFakeStyleGen(t)
	gen.failFirst = 2 // S0 两连败 → 回退；S0 回退则 S2 不发生
	d, hub, _ := shellDeps(t, gen, &fakeLLM{})
	tpl, _ := testRegistry().Get("sheet_room")
	d.resolveSheetRefs(&tpl)
	rawDoc, ok := testRegistry().ProjectDocRaw("sheet_room")
	require.True(t, ok)
	tplJSON := []byte(rawDoc)
	orig := append([]byte(nil), tplJSON...)
	wantRefs := make([][]string, len(tpl.Sheets))
	for i, sp := range tpl.Sheets {
		wantRefs[i] = append([]string{}, sp.Refs...)
	}

	shell := d.runStyleStages(context.Background(), "task-1", presetClaim("ws1", "ocean"), &tpl, &tplJSON)
	assert.False(t, shell.styled)
	_ = hubFrame(t, hub, EvStyleShellFallback)
	for i, sp := range tpl.Sheets {
		assert.Equal(t, wantRefs[i], sp.Refs, "S0 回退 → 图纸 refs 原样（模板静态彩图）")
	}
	assert.Equal(t, orig, tplJSON, "无壳 → 模板背景原样")
	assert.Len(t, gen.all(), 2, "S2 不再发生")
}

// ---- S1 规划：校验与重试（docs/10 v2 §3）----

func goodPlanJSON() string {
	return `{"sheets":[` +
		`{"id":"wall_left_furniture","items":[{"desc_en":"coral bed","label_zh":"珊瑚床"},{"desc_en":"shell bookshelf","label_zh":"贝壳书架"},{"desc_en":"driftwood wardrobe","label_zh":"浮木衣柜"},{"desc_en":"pearl mirror dresser","label_zh":"珍珠镜柜"},{"desc_en":"kelp coat rack","label_zh":"海藻衣架"},{"desc_en":"sandbag bench","label_zh":"沙袋长凳"}]},` +
		`{"id":"wall_right_furniture","items":[{"desc_en":"clam desk","label_zh":"蛤壳书桌"},{"desc_en":"bubble cupboard","label_zh":"泡泡柜"},{"desc_en":"starfish nightstand","label_zh":"海星床头柜"},{"desc_en":"anchor chair","label_zh":"船锚椅"},{"desc_en":"net shoe rack","label_zh":"渔网鞋架"},{"desc_en":"boat sewing table","label_zh":"小船缝纫台"}]},` +
		`{"id":"wall_decor","items":[{"desc_en":"coral painting","label_zh":"珊瑚画"},{"desc_en":"shell clock","label_zh":"贝壳钟"},{"desc_en":"wave mirror","label_zh":"波浪镜"},{"desc_en":"seaweed tapestry","label_zh":"海藻挂毯"},{"desc_en":"pearl shelf","label_zh":"珍珠搁板"},{"desc_en":"sea star wreath","label_zh":"海星花环"}]},` +
		`{"id":"free_standing","items":[{"desc_en":"anemone plant pot","label_zh":"海葵盆栽"},{"desc_en":"shell basket","label_zh":"贝壳篮"},{"desc_en":"dolphin plush","label_zh":"海豚玩偶"},{"desc_en":"message bottle vase","label_zh":"漂流瓶花插"},{"desc_en":"coral stool","label_zh":"珊瑚凳"},{"desc_en":"ship log books","label_zh":"航海日志书堆"}]},` +
		`{"id":"rug_floor","items":[{"desc_en":"round wave rug","label_zh":"波浪圆毯"},{"desc_en":"striped beach rug","label_zh":"海滩条纹毯"},{"desc_en":"shell shag rug","label_zh":"贝壳长毛毯"},{"desc_en":"sand doormat","label_zh":"沙地门垫"},{"desc_en":"diamond tide rug","label_zh":"潮汐菱纹毯"},{"desc_en":"checkered sail rug","label_zh":"帆布格纹毯"}]}]}`
}

func TestBuildSheetPlanSuccess(t *testing.T) {
	tpl, _ := testRegistry().Get("sheet_room")
	fl := &fakeLLM{steps: []llmStep{{content: goodPlanJSON()}}}
	shellPNG := []byte("fake-png")
	plan, err := buildSheetPlan(context.Background(), fl, tpl, "海底城堡", "海洋风", shellPNG)
	require.NoError(t, err)
	require.Len(t, plan, 5)
	require.Len(t, plan["wall_decor"], 6)
	assert.Equal(t, "珊瑚画", plan["wall_decor"][0].LabelZh)

	// 请求契约：system=规划器五条规则；user 带 brief + 图纸结构 + 静态清单；
	// 风格壳 PNG 注入 Images（VLM 取主题元素）。
	reqs := fl.all()
	require.Len(t, reqs, 1)
	assert.Contains(t, reqs[0].System, "恰好覆盖给定的五张图纸")
	assert.Contains(t, reqs[0].User, "海底城堡")
	assert.Contains(t, reqs[0].User, "wall_left_furniture")
	assert.Contains(t, reqs[0].User, "wooden bed with patchwork quilt", "静态清单作参考")
	require.Len(t, reqs[0].Images, 1)
	assert.Equal(t, shellPNG, reqs[0].Images[0].PNG)
}

func TestBuildSheetPlanValidationFailures(t *testing.T) {
	tpl, _ := testRegistry().Get("sheet_room")
	invalid := []struct {
		name    string
		content string
		want    string
	}{
		{"缺一张图纸", strings.Replace(goodPlanJSON(), `"id":"rug_floor"`, `"id":"ghost_sheet"`, 1), "缺图纸"},
		{"件数不符", strings.Replace(goodPlanJSON(), "sandbag bench", "", 1), "desc_en 为空"},
		{"desc_en 重复", strings.Replace(goodPlanJSON(), "shell basket", "coral bed", 1), "重复"},
		{"坏 JSON", "not json", "invalid character"},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			// 三次全败（1 + 重试 2）→ 回退静态清单。
			fl := &fakeLLM{steps: []llmStep{
				{content: tc.content}, {content: tc.content}, {content: tc.content},
			}}
			plan, err := buildSheetPlan(context.Background(), fl, tpl, "海底城堡", "", nil)
			require.Error(t, err)
			assert.Nil(t, plan)
			assert.Len(t, fl.all(), 1+PlanRetries, "失败重试 ≤2")
			assert.Contains(t, err.Error(), tc.want)
		})
	}
}

func TestBuildSheetPlanSecondAttemptSucceeds(t *testing.T) {
	tpl, _ := testRegistry().Get("sheet_room")
	fl := &fakeLLM{steps: []llmStep{
		{content: `{"sheets":[{"id":"wall_decor","items":[]}]}`}, // 首次校验失败
		{content: goodPlanJSON()},                                // 重试成功
	}}
	plan, err := buildSheetPlan(context.Background(), fl, tpl, "海底城堡", "", nil)
	require.NoError(t, err)
	require.Len(t, plan, 5)
	assert.Len(t, fl.all(), 2)
}

func TestRugSoftCheck(t *testing.T) {
	tpl, _ := testRegistry().Get("sheet_room")
	bad := strings.Replace(goodPlanJSON(), "round wave rug", "tall wardrobe", 1)
	fl := &fakeLLM{steps: []llmStep{{content: bad}}}
	plan, err := buildSheetPlan(context.Background(), fl, tpl, "海底城堡", "", nil)
	require.NoError(t, err, "rug 平铺词为软校验：违例不拒绝计划")
	soft := rugSoftWarnings(tpl, plan)
	require.Len(t, soft, 1)
	assert.Contains(t, soft[0], "tall wardrobe")
}

// ---- D0 识图命名决策（docs/10 v2 §8）----

func named(idx int, label string, conf float64) *namedItem {
	return &namedItem{Idx: idx, LabelZh: label, Confidence: &conf}
}

func TestResolveNaming(t *testing.T) {
	static := func(idx int) string {
		if idx <= 6 {
			return fmt.Sprintf("static-item-%d", idx)
		}
		return ""
	}
	items := []*namedItem{
		named(1, "珊瑚床", 0.92),
		named(2, "", 0.95),    // 空 label → planned
		named(3, "低置信名", 0.4), // 低置信 → planned
		nil,                   // 空槽 null → planned
		named(5, "浮木衣柜", 0.6), // 恰好达标 → recognized
	}
	out := resolveNaming(items, 6, static)
	assert.Equal(t, LabelSourceRecognized, out[1].Source)
	assert.Equal(t, "珊瑚床", out[1].Label)
	assert.Equal(t, "static-item-2", out[2].Planned)
	assert.Equal(t, LabelSourcePlanned, out[2].Source)
	assert.Equal(t, LabelSourcePlanned, out[3].Source)
	assert.Equal(t, "static-item-4", out[4].Planned)
	assert.Equal(t, LabelSourceRecognized, out[5].Source)
	assert.Equal(t, "浮木衣柜", out[5].Label)
	assert.Equal(t, LabelSourcePlanned, out[6].Source)
	assert.Equal(t, "static-item-6", out[6].Planned)
}

func TestResolveNamingPlansFromSheet(t *testing.T) {
	tpl, _ := testRegistry().Get("sheet_room")
	sp := tpl.Sheets[0]
	plan := map[string][]PlannedItem{sp.ID: {
		{DescEn: "coral bed", LabelZh: "珊瑚床"},
		{DescEn: "shell bookshelf", LabelZh: ""}, // 空 label_zh → desc_en
	}}
	out := resolveNaming(nil, 2, func(idx int) string { return planLabel(plan, sp, idx) })
	assert.Equal(t, "珊瑚床", out[1].Planned)
	assert.Equal(t, "shell bookshelf", out[2].Planned, "计划 label_zh 为空回退 desc_en")
	// 无计划 → 静态清单 desc_en。
	out = resolveNaming(nil, 1, func(idx int) string { return planLabel(nil, sp, idx) })
	assert.Equal(t, sp.Items[0], out[1].Planned)
}

// ---- 引擎接线：NameSheet 钩子 + label 组装 ----

func TestEngineNameSheetLabels(t *testing.T) {
	in := resolvedSheetInput(t)
	var log promptLog
	g := &fakeGen{onCall: sheetModeGen(in.Template, &log)}
	rec := newRecorder()
	var namedSheets []string
	var mu sync.Mutex
	e := &Engine{
		Gen: g, Cutter: &fakeCut{}, Docs: &fakeDocs{},
		Hooks:  rec.hooks(),
		URLFor: testPublicURL,
	}
	e.Hooks.NameSheet = func(face string, sheetNo, expected int, pngPath string) map[int]SlotNaming {
		mu.Lock()
		namedSheets = append(namedSheets, face)
		mu.Unlock()
		out := map[int]SlotNaming{}
		for idx := 1; idx <= expected; idx++ {
			if face == "wall_decor" {
				out[idx] = SlotNaming{Label: fmt.Sprintf("装饰%d", idx), Source: LabelSourceRecognized}
			} else {
				// 非 wall_decor 图纸全回退 planned（空 label）。
				out[idx] = SlotNaming{Planned: fmt.Sprintf("计划%d", idx), Source: LabelSourcePlanned}
			}
		}
		return out
	}
	out, err := e.Run(context.Background(), in)
	require.NoError(t, err)
	require.Equal(t, StatusDone, out.Status)

	var m manifest
	require.NoError(t, json.Unmarshal(out.Manifest, &m))
	for _, s := range m.Stickers {
		switch {
		case strings.HasPrefix(s.ID, "wall_decor-"):
			assert.True(t, strings.HasPrefix(s.Label, "装饰"), "recognized 优先: %q", s.Label)
		default:
			// 非 wall_decor 图纸的钩子全回退 planned → label = 计划名
			// （planned_desc 回退链第二位，decal/rug 同样适用）。
			assert.Equal(t, fmt.Sprintf("计划%d", s.Index), s.Label, "planned 名回退: %s", s.ID)
		}
	}
	require.Len(t, namedSheets, 5, "5 张图纸各命名 1 次")
}

func TestEngineDefaultPathNoNamingHooks(t *testing.T) {
	// 默认路径回归锁（docs/10 v2 任务第 8 条）：nil NameSheet（无 LLM 通道）
	// → 无命名调用，label 走现状逻辑（wall_decor = 物品名、其余空）。
	in := resolvedSheetInput(t)
	var log promptLog
	g := &fakeGen{onCall: sheetModeGen(in.Template, &log)}
	out, rec := runEngine(t, g, &fakeCut{}, in)
	require.Equal(t, StatusDone, out.Status)
	assert.Empty(t, rec.eventsOf(EvStyleShellReady))
	assert.Empty(t, rec.eventsOf(EvSheetPlanned))
	assert.Empty(t, rec.eventsOf(EvStickersNamed))

	var m manifest
	require.NoError(t, json.Unmarshal(out.Manifest, &m))
	for _, s := range m.Stickers {
		if strings.HasPrefix(s.ID, "wall_decor-") {
			assert.NotEmpty(t, s.Label)
			assert.False(t, strings.HasPrefix(s.Label, "墙饰·"), "label=%q", s.Label)
		} else {
			assert.Empty(t, s.Label)
		}
	}
}

// ---- ProjectDoc 背景覆盖（S6）----

func TestOverrideBackgroundSrc(t *testing.T) {
	doc := []byte(`{"background":{"src":"/templates/x/shell.png","w":1280},"points":{"a":{"x":1,"y":2}}}`)
	out, ok := overrideBackgroundSrc(doc, "/uploads/gen/t1/shell.png")
	require.True(t, ok)
	var got struct {
		Background struct {
			Src string `json:"src"`
			W   int    `json:"w"`
		} `json:"background"`
		Points map[string]struct {
			X float64 `json:"x"`
		} `json:"points"`
	}
	require.NoError(t, json.Unmarshal(out, &got))
	assert.Equal(t, "/uploads/gen/t1/shell.png", got.Background.Src)
	assert.Equal(t, 1280, got.Background.W, "其余 background 字段保留")
	assert.Len(t, got.Points, 1, "points 原样保留")

	_, ok = overrideBackgroundSrc([]byte(`{"points":{}}`), "x")
	assert.False(t, ok, "无 background 对象 → 不覆盖")
	_, ok = overrideBackgroundSrc(nil, "x")
	assert.False(t, ok)
}

// ---- 断言小助手 ----

// hubFrame 取 hub 最近一条指定类型事件的 payload（平铺 map；taskId/event 字段
// 由 recordEvent 注入。注意 wsx 帧的 event 名统一为 sticker.task.progress，
// 具体类型在 payload.event 字段）。
func hubFrame(t *testing.T, hub *hubStub, eventType string) map[string]any {
	t.Helper()
	var found map[string]any
	for _, f := range hub.all() {
		parts := strings.SplitN(f, "|", 3)
		if len(parts) != 3 {
			continue
		}
		p := map[string]any{}
		require.NoError(t, json.Unmarshal([]byte(parts[2]), &p))
		if p["event"] == eventType {
			found = p
		}
	}
	require.NotNil(t, found, "事件 %s 未广播", eventType)
	return found
}

func firstN(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
