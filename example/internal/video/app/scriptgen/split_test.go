package scriptgen

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	videoapp "myproduct/internal/video/app"
	"myproduct/internal/video/app/template"
)

// sampleScript 是典型中文剧本样例：封面段 + 两个小标题段 + 结尾段。
const sampleScript = `三分钟看懂视频工作室

这是我们最新推出的 Agent 视频能力，转化率提升了 87%。

## 为什么快

从剧本到成片只需要一步，过去要手摆几十个元素。
- 自动分卡
- 自动配时间窗

## 怎么用

把文案粘进来，选择模板，点击合成。

开始创作吧`

func TestSplitCards_ChineseSample(t *testing.T) {
	cards, err := SplitCards(sampleScript, "")
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(cards), 3)
	// 首卡 cover：标题取首段，次段进 Body
	assert.Equal(t, "cover", cards[0].Role)
	assert.Equal(t, "三分钟看懂视频工作室", cards[0].Title)
	assert.Contains(t, cards[0].Body, "87%")
	// bullet 段 → listicle
	foundListicle := false
	for _, c := range cards[1 : len(cards)-1] {
		if c.Role == "listicle" {
			foundListicle = true
			assert.Contains(t, c.Items, "自动分卡")
		}
	}
	assert.True(t, foundListicle, "bullet 段应产出 listicle 卡")
	// 末卡 endcard
	assert.Equal(t, "endcard", cards[len(cards)-1].Role)
	assert.Equal(t, "开始创作吧", cards[len(cards)-1].Title)
}

func TestSplitCards_TooFewParagraphs(t *testing.T) {
	_, err := SplitCards("只有一段的剧本", "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "至少")
}

func TestSplitCards_TooManyParagraphs(t *testing.T) {
	// 21 段（上限 20 + 1）报可读错误
	blocks := make([]string, 21)
	for i := range blocks {
		blocks[i] = "段落"
	}
	_, err := SplitCards(strings.Join(blocks, "\n\n"), "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "超出上限")
}

func TestStripMarkdownLine(t *testing.T) {
	cases := []struct {
		in, want string
		bullet   bool
	}{
		{"## 标题", "标题", false},
		{"### 三级标题", "三级标题", false},
		{"- 列表项", "列表项", true},
		{"* 星号列表", "星号列表", true},
		{"1. 有序列表", "有序列表", true},
		{"2、顿号列表", "顿号列表", true},
		{"**粗体**文字", "粗体文字", false},
		{"`代码`", "代码", false},
		{"普通一行", "普通一行", false},
		{"   ", "", false},
	}
	for _, c := range cases {
		got, bullet := stripMarkdownLine(c.in)
		assert.Equal(t, c.want, got, c.in)
		assert.Equal(t, c.bullet, bullet, c.in)
	}
}

func TestKeywordAnchors_TextIsScriptSubstring(t *testing.T) {
	cards, err := SplitCards(sampleScript, "")
	require.NoError(t, err)
	// 锚文本必须 ∈ script 原词（否则 resolve 会 missing）
	anchors := KeywordAnchors(sampleScript, cards)
	require.NotEmpty(t, anchors, "含 87% 的样例必须抽出至少一个关键词")
	for _, a := range anchors {
		assert.True(t, strings.Contains(sampleScript, a.Text),
			"锚文本 %q 必须是 script 原词的 substring", a.Text)
	}
	// 数字/百分比优先：87% 应在集合中
	found := false
	for _, a := range anchors {
		if a.Text == "87%" {
			found = true
		}
	}
	assert.True(t, found, "百分比 87%% 应优先抽出，anchors=%v", anchors)
}

func TestKeywordRunner_CJKNumberish(t *testing.T) {
	kws := keywordRunner("转化率提升了三倍，成本只有五折。")
	require.NotEmpty(t, kws)
	assert.Contains(t, kws, "三倍")
	assert.Contains(t, kws, "五折")
	// 「三体」不应误标（第二位不是量词）
	assert.NotContains(t, keywordRunner("推荐阅读三体"), "三体")
}

func TestSplitTokens(t *testing.T) {
	toks := splitTokens("转化率 87%，提升了三倍")
	assert.Contains(t, toks, "87%")
	assert.Contains(t, toks, "转化率")
	assert.Contains(t, toks, "提升了三倍")
}

func TestComputeWindows_WordTableCeilFrames(t *testing.T) {
	// 词表：2 个词，0-1s、1-2.5s @30fps → ceil: [0,30) [30,75)
	words := []videoapp.Word{
		{Index: 0, Text: "第一段文案", Start: 0, End: 1},
		{Index: 1, Text: "第二段文案更长一些", Start: 1, End: 2.5},
	}
	cards := []template.Card{{Role: "cover", Title: "第一段文案"}, {Role: "endcard", Title: "第二段文案更长一些"}}
	weights := cardWeights(cards)
	ws := computeWindows(cards, weights, words, 30, 75)
	require.Len(t, ws, 2)
	// 首窗起点 = ceil(0×30) = 0
	assert.Equal(t, 0, ws[0][0])
	// 末窗终点 = ceil(2.5×30) = 75
	assert.Equal(t, 75, ws[1][1])
	// 交叉溶解口径（freefilm P1-3）：后窗起点前移 fadeFrames 落进前窗
	// fadeOut 区间（两窗均足够宽时重叠恰为 fadeFrames）。
	assert.LessOrEqual(t, ws[1][0], ws[0][1])
	assert.GreaterOrEqual(t, ws[0][1]-ws[1][0], fadeFrames-1, "重叠量 ≈ fadeFrames（钳制时略小）")
}

func TestComputeWindows_NoWordTable_Proportional(t *testing.T) {
	cards := []template.Card{{Role: "cover", Title: "短"}, {Role: "feature", Title: "长一些的内容"}, {Role: "endcard", Title: "结尾"}}
	weights := cardWeights(cards)
	ws := computeWindows(cards, weights, nil, 30, 300)
	require.Len(t, ws, 3)
	assert.Equal(t, 0, ws[0][0], "首窗起点归 0")
	assert.Equal(t, 300, ws[len(ws)-1][1], "末窗终点归 durationFrames")
	for i := 1; i < len(ws); i++ {
		assert.Greater(t, ws[i][0], ws[i-1][0], "窗口起点严格递增（文档序/z 序）")
		assert.LessOrEqual(t, ws[i][0], ws[i-1][1], "后窗起点落进前窗（交叉溶解重叠）")
		assert.LessOrEqual(t, ws[i-1][1]-ws[i][0], fadeFrames, "重叠不超过 fadeFrames")
	}
}

var testCanvas = videoapp.Meta{FPS: 30, Width: 1080, Height: 1920, DurationSec: 10}

// The stage rule: a full-canvas background is the card's paper, not an actor.
// It must never scale or move under popIn, and it must never fade OUT: two
// semi-transparent layers composite to a1 + a2*(1-a1), not 1, so a cross-fade
// of two backgrounds always shows the bare canvas between them (measured as
// a 43-luma dip on every theme by the render gate). The next stage fades in
// over the previous one, which stays opaque until its window closes.
func TestCardMotion_StageOnlyFades(t *testing.T) {
	stage := &videoapp.Element{ID: "tpl_endcard_03_bg", Type: videoapp.ElementShape, X: 0, Y: 0, W: 1080, H: 1920}
	pop := videoapp.Motion{Enter: "popIn", Exit: "dissolveOut"}
	// first card: nothing (a fade anchored at 0 would blank the poster frame)
	ans, err := cardMotion(stage, 0, 3, [2]int{0, 120}, pop, testCanvas)
	require.NoError(t, err)
	require.Empty(t, ans)
	// middle and last cards: exactly one fadeIn, never a fadeOut
	for _, idx := range []int{1, 2} {
		ans, err = cardMotion(stage, idx, 3, [2]int{108, 201}, pop, testCanvas)
		require.NoError(t, err)
		require.Len(t, ans, 1, "card %d", idx)
		assert.Equal(t, "fadeIn", ans[0].Type, "card %d: the stage fades in only", idx)
	}
	// no enter motion selected = the stage cuts with the card
	ans, err = cardMotion(stage, 1, 3, [2]int{108, 201}, videoapp.Motion{Exit: "dissolveOut"}, testCanvas)
	require.NoError(t, err)
	require.Empty(t, ans)
	// an actor-sized shape on the same card still gets the full effect
	actor := &videoapp.Element{ID: "tpl_endcard_03_cta_box", Type: videoapp.ElementShape, X: 240, Y: 1152, W: 600, H: 180}
	ans, err = cardMotion(actor, 2, 3, [2]int{255, 360}, pop, testCanvas)
	require.NoError(t, err)
	types := []string{}
	for _, an := range ans {
		types = append(types, an.Type)
	}
	assert.Contains(t, types, "scaleIn", "the actor still pops in")
	assert.NotContains(t, types, "fadeOut", "the last card's actor does not exit")
}

func TestCardMotion_DefaultFade(t *testing.T) {
	// 有窗卡、非首卡：fadeIn 锚窗口开帧、fadeOut 结束在窗口关帧，均为
	// 显式 atFrame（展开器自己锚定，不依赖 builder 的 per-atom 回退）。
	el := &videoapp.Element{ID: "e", Type: videoapp.ElementShape, X: 10, Y: 20}
	fades, err := cardMotion(el, 1, 3, [2]int{30, 300}, DefaultMotion(), testCanvas)
	require.NoError(t, err)
	require.Len(t, fades, 2)
	assert.Equal(t, "fadeIn", fades[0].Type)
	assert.Equal(t, "fadeOut", fades[1].Type)
	assert.Equal(t, 30, *fades[0].AtFrame, "fadeIn 从窗口开帧起")
	assert.Equal(t, 300-fades[1].DurationFrames, *fades[1].AtFrame, "fadeOut 结束在窗口关帧（含尾）")
	// 首卡（窗口起 0）不发入场：锚在 0 的 fromTo 会把 F0 压黑（batch-6
	// F0 黑帧同类病灶）——对任何入场效果都成立，不只是 fade。
	fades, err = cardMotion(el, 0, 3, [2]int{0, 300}, DefaultMotion(), testCanvas)
	require.NoError(t, err)
	require.Len(t, fades, 1)
	assert.Equal(t, "fadeOut", fades[0].Type)
	// 末卡不发退场：后面没有卡可以交叠，退场只会把画面淡到黑、片子黑屏收尾
	//（实测末 4 帧 luma 0-6）。
	fades, err = cardMotion(el, 2, 3, [2]int{30, 300}, DefaultMotion(), testCanvas)
	require.NoError(t, err)
	require.Len(t, fades, 1, "末卡入场（从上一卡交叠进来）但不退场")
	assert.Equal(t, "fadeIn", fades[0].Type)
	// 窗口宽 ≤1 帧不发（没有渐变空间）。
	fades, err = cardMotion(el, 1, 3, [2]int{5, 5}, DefaultMotion(), testCanvas)
	require.NoError(t, err)
	require.Empty(t, fades)
	// 节点元素跳过：IR 校验禁止 node 带宿主动画。
	nodeEl := &videoapp.Element{ID: "n", Type: videoapp.ElementNode}
	fades, err = cardMotion(nodeEl, 1, 3, [2]int{30, 300}, DefaultMotion(), testCanvas)
	require.NoError(t, err)
	require.Empty(t, fades)
}

func TestCardMotion_RegistryEffects(t *testing.T) {
	el := &videoapp.Element{ID: "card", Type: videoapp.ElementShape, X: 100, Y: 500}
	m := videoapp.Motion{Enter: "popIn", Exit: "dissolveOut"}
	require.NoError(t, ValidateMotion(m))
	ans, err := cardMotion(el, 1, 3, [2]int{60, 200}, m, testCanvas)
	require.NoError(t, err)
	// popIn = scaleIn + fadeIn; dissolveOut = fadeOut + blur
	types := make([]string, 0, len(ans))
	for _, a := range ans {
		types = append(types, a.Type)
	}
	assert.Equal(t, []string{"scaleIn", "fadeIn", "fadeOut", "blur"}, types)
	// 入场锚窗口开帧
	assert.Equal(t, 60, *ans[0].AtFrame)
	assert.Equal(t, 60, *ans[1].AtFrame)
	// 出场结束在窗口关帧（200）
	for _, a := range ans[2:] {
		assert.Equal(t, 200, *a.AtFrame+a.DurationFrames, "%s must end on the window's last frame", a.Type)
	}
	// 未知效果名是可读错误
	bad := videoapp.Motion{Enter: "wobble"}
	err = ValidateMotion(bad)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "未知效果")
}

func TestComposeWith_Motion(t *testing.T) {
	ir, err := ComposeWith(composeSampleScript, "cover", "ink", nil, videoapp.Motion{Enter: "riseIn", Exit: "sinkOut"})
	require.NoError(t, err)
	require.NoError(t, videoapp.Validate(&ir), "带动效的产物必须过 Validate")
	var moves, fades int
	for _, el := range ir.Elements {
		for _, an := range el.Animations {
			switch an.Type {
			case "move":
				moves++
			case "fadeIn", "fadeOut":
				fades++
			}
		}
	}
	assert.Greater(t, moves, 0, "riseIn/sinkOut 都含 move")
	assert.Greater(t, fades, 0)
	// 默认 Compose 与 DefaultMotion 等价
	a, _ := Compose(composeSampleScript, "cover", "ink", nil)
	b, _ := ComposeWith(composeSampleScript, "cover", "ink", nil, DefaultMotion())
	assert.Equal(t, a, b)
}

func TestNormalizeWindows_FloorGuarantee(t *testing.T) {
	// 真调案例：4 段文案 → cover 吸收次段 = 3 卡，末卡 CTA 字符权重极小，
	// 比例分配只拿到 1 帧（[299,300]）。保底后末卡必须有 ≥45 帧可读时长。
	cards := []template.Card{
		{Role: "cover", Title: "三分钟看懂视频工作室", Body: "这是我们最新推出的 Agent 视频能力，转化率提升了百分之八十七"},
		{Role: "feature", Title: "为什么快", Body: "从剧本到成片只需要一步，自动分卡自动配时间窗自动配关键词"},
		{Role: "endcard", Title: "开始创作", Body: "现在就打开工作台试试吧"},
	}
	weights := cardWeights(cards)
	ws := computeWindows(cards, weights, nil, 30, 300)
	require.Len(t, ws, 3)
	floor := minCardFrames(30)
	for i, w := range ws {
		assert.GreaterOrEqual(t, w[1]-w[0], floor,
			"卡 %d 窗口宽 %d 帧低于保底 %d", i, w[1]-w[0], floor)
	}
	assert.Equal(t, 0, ws[0][0])
	assert.Equal(t, 300, ws[2][1])
}

func TestNormalizeWindows_CrossfadeOverlap(t *testing.T) {
	// 交叉溶解口径（freefilm P1-3）：相邻窗口按 fadeFrames 重叠——前卡
	// fadeOut [end-12, end] 与后卡 fadeIn [start, start+12] 同区间互补，
	// 取代「共享交界帧硬切 + 串行淡入淡出」之间的黑帧带（此前实测每次
	// 卡切换黑 3-5 帧）。两窗均宽时重叠恰为 fadeFrames。
	cards := []template.Card{
		{Role: "cover", Title: "封面标题"},
		{Role: "feature", Title: "中段内容比封面长一些"},
		{Role: "feature", Title: "第二中段内容也不短"},
		{Role: "endcard", Title: "结尾"},
	}
	weights := cardWeights(cards)
	ws := computeWindows(cards, weights, nil, 30, 300)
	require.Len(t, ws, 4)
	for i := 1; i < len(ws); i++ {
		assert.Greater(t, ws[i][0], ws[i-1][0], "窗口起点严格递增（文档序/z 序）")
		assert.Equal(t, ws[i-1][1]-fadeFrames, ws[i][0],
			"相邻窗口重叠 fadeFrames（前卡 fadeOut 与后卡 fadeIn 同区间互补）")
	}
}

// freefilm P1-4：末卡 CTA 文案不再混入标题行。单行尾段（标题回填路径）
// Title==Body 由版式层只画一个；多行尾段 Body 只含正文行。
func TestSplitCards_EndCardBodyExcludesTitle(t *testing.T) {
	single := "开场段落\n\n中段正文\n\n三十秒后你得到一条成片"
	cards, err := SplitCards(single, "")
	require.NoError(t, err)
	last := cards[len(cards)-1]
	require.Equal(t, "endcard", last.Role)
	assert.Equal(t, "三十秒后你得到一条成片", last.Title)
	assert.Equal(t, last.Title, last.Body, "单行尾段回填：Body=Title（版式层据此只画 CTA）")

	multi := "开场段落\n\n中段正文\n\n收尾标题\n现在就动手试试"
	cards, err = SplitCards(multi, "")
	require.NoError(t, err)
	last = cards[len(cards)-1]
	assert.Equal(t, "收尾标题", last.Title)
	assert.Equal(t, "现在就动手试试", last.Body, "多行尾段：CTA 只取正文行，标题不再复读")
}

func TestComputeWindows_TinyDurationNeverExceedsTimeline(t *testing.T) {
	// Regression: the old final consistency sweep pushed the last window past
	// durationFrames (tiny word table with durationFrames=1 produced
	// [[0,1],[1,2],[2,3]]).
	words := []videoapp.Word{
		{Index: 0, Text: "a", Start: 0, End: 0.005},
		{Index: 1, Text: "b", Start: 0.005, End: 0.01},
		{Index: 2, Text: "c", Start: 0.01, End: 0.02},
	}
	cards := []template.Card{{Role: "cover", Title: "a"}, {Role: "feature", Title: "b"}, {Role: "endcard", Title: "c"}}
	ws := computeWindows(cards, cardWeights(cards), words, 30, 1)
	require.Len(t, ws, 3)
	assert.Equal(t, 0, ws[0][0])
	assert.Equal(t, 1, ws[len(ws)-1][1], "last window ends at durationFrames")
	for i, w := range ws {
		assert.GreaterOrEqualf(t, w[0], 0, "window %d start >= 0", i)
		assert.LessOrEqualf(t, w[1], 1, "window %d end <= durationFrames", i)
		assert.LessOrEqualf(t, w[0], w[1], "window %d is ordered", i)
	}
}

func TestComputeWindows_LongPauseKeepsFloor(t *testing.T) {
	// Regression: a word table with a long silent gap collapsed trailing
	// windows to 1 frame. Every window keeps the readability floor when the
	// timeline has room.
	words := []videoapp.Word{
		{Index: 0, Text: "开头", Start: 0, End: 1},
		{Index: 1, Text: "中间", Start: 50, End: 50.5},
		{Index: 2, Text: "后面", Start: 51, End: 51.5},
		{Index: 3, Text: "收尾", Start: 52, End: 52.5},
	}
	cards := []template.Card{
		{Role: "cover", Title: "开头"},
		{Role: "feature", Title: "中间"},
		{Role: "feature", Title: "后面"},
		{Role: "endcard", Title: "收尾"},
	}
	ws := computeWindows(cards, cardWeights(cards), words, 30, 3000)
	require.Len(t, ws, 4)
	floor := minCardFrames(30)
	assert.Equal(t, 0, ws[0][0])
	assert.Equal(t, 3000, ws[3][1])
	for i, w := range ws {
		assert.GreaterOrEqual(t, w[1]-w[0], floor, "window %d keeps the floor", i)
	}
}
