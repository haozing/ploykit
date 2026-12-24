package scriptgen

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	videoapp "myproduct/internal/video/app"
)

// composeSampleScript 覆盖 cover/listicle/feature/endcard 四种版式的完整样例。
const composeSampleScript = `三分钟看懂视频工作室

这是我们最新推出的 Agent 视频能力，转化率提升了 87%。

## 为什么快

从剧本到成片只需要一步。
- 自动分卡
- 自动配时间窗
- 自动配关键词

## 怎么用

把文案粘进来，选择模板，点击合成，渲染走既有队列。

开始创作吧`

func TestCompose_PassesValidate(t *testing.T) {
	ir, err := Compose(composeSampleScript, "cover", "ink", nil)
	require.NoError(t, err)
	require.NoError(t, videoapp.Validate(&ir), "Compose 产物必须过 videoapp.Validate")
	// meta 用模板画布/FPS
	assert.Equal(t, 1080, ir.Meta.Width)
	assert.Equal(t, 1920, ir.Meta.Height)
	assert.Equal(t, 30, ir.Meta.FPS)
	assert.Equal(t, composeSampleScript, ir.Script)
	// 元素窗口衔接：按 StartFrame 排序后互不越界、首窗起 0、末窗终 = durationFrames
	require.NotEmpty(t, ir.Elements)
	maxEnd := 0
	for _, el := range ir.Elements {
		require.NotNil(t, el.StartFrame)
		require.NotNil(t, el.EndFrame)
		if *el.EndFrame > maxEnd {
			maxEnd = *el.EndFrame
		}
	}
	assert.Equal(t, videoapp.DurationFrames(&ir, ir.Meta.FPS), maxEnd,
		"末窗终点 = DurationFrames（单一真源口径）")
	// 动效由注册表展开（cardMotion）：首卡只有出场（F0 不能是 from 态），
	// 末卡只有入场（退场会让片子黑屏收尾），中间卡入场+出场。每个动画都带
	// 显式 atFrame（展开器自己锚定窗口，不走 builder 回退）。
	lastStart := 0
	for _, el := range ir.Elements {
		if el.StartFrame != nil && *el.StartFrame > lastStart {
			lastStart = *el.StartFrame
		}
	}
	for _, el := range ir.Elements {
		isFirst := el.StartFrame != nil && *el.StartFrame == 0
		isStage := el.Type == videoapp.ElementShape && el.W >= 1080 && el.H >= 1920
		if isFirst && isStage {
			require.Empty(t, el.Animations, "%s 是首卡的舞台：不能有任何动效", el.ID)
			continue
		}
		require.NotEmpty(t, el.Animations, "每元素至少带一个动效（首卡舞台除外）")
		isLast := el.StartFrame != nil && *el.StartFrame == lastStart
		var types []string
		for _, an := range el.Animations {
			require.NotNil(t, an.AtFrame, "%s 必须带显式 atFrame", an.ID)
			assert.Nil(t, an.StartAnchor, "StartAnchor 留空（展开器按窗口锚定）")
			types = append(types, an.Type)
		}
		if isLast || isStage {
			assert.NotContains(t, types, "fadeOut", "%s 不得退场（末卡会黑屏收尾；舞台淡出会露底）", el.ID)
		} else {
			assert.Contains(t, types, "fadeOut", "%s 必须退场", el.ID)
		}
		if isFirst {
			assert.NotContains(t, types, "fadeIn", "%s 是首卡，不得入场", el.ID)
		}
	}
}

func TestCompose_KeywordAnchorsResolveExact(t *testing.T) {
	words := videoapp.EstimateWords(composeSampleScript, 24.0)
	ir, err := Compose(composeSampleScript, "cover", "midnight", words)
	require.NoError(t, err)
	require.NoError(t, videoapp.Validate(&ir))
	require.NotEmpty(t, ir.Effects, "含 87%% 的样例应产出高亮效果")
	for _, fx := range ir.Effects {
		assert.Equal(t, videoapp.EffectHighlight, fx.Type)
		// 锚文本必须 ∈ script 原词（resolve 不 missing 的前提）
		assert.True(t, strings.Contains(composeSampleScript, fx.Anchor.Text),
			"锚文本 %q 必须是 script 原词", fx.Anchor.Text)
		require.NotNil(t, fx.ResolvedFrom)
		assert.NotEqual(t, videoapp.AnchorMissing, fx.ResolvedFrom.Reason,
			"词表由 EstimateWords 派生时锚必须可解析（reason=%s text=%s）", fx.ResolvedFrom.Reason, fx.Anchor.Text)
	}
}

func TestCompose_UnknownKeys(t *testing.T) {
	_, err := Compose(composeSampleScript, "no-such-template", "ink", nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "未知模板")

	_, err = Compose(composeSampleScript, "cover", "no-such-theme", nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "未知主题")
}

func TestCompose_DurationFromWordTable(t *testing.T) {
	words := videoapp.EstimateWords(composeSampleScript, 40.0)
	ir, err := Compose(composeSampleScript, "cover", "ink", words)
	require.NoError(t, err)
	assert.InDelta(t, 40.0, ir.Meta.DurationSec, 1e-9, "durationSec 取词表末词 end")
	assert.Equal(t, videoapp.WordSourceEstimated, ir.Words[0].Source)
}

func TestCompose_NoWordTable_DurationEstimated(t *testing.T) {
	ir, err := Compose(composeSampleScript, "cover", "ink", nil)
	require.NoError(t, err)
	assert.Greater(t, ir.Meta.DurationSec, 0.0)
	require.NoError(t, videoapp.Validate(&ir))
}

func TestPrepare_MatchesCompose(t *testing.T) {
	// an empty motion means the default: Prepare must equal Compose
	irA, errA := Prepare(composeSampleScript, "cover", "ink", nil, videoapp.Motion{})
	irB, errB := Compose(composeSampleScript, "cover", "ink", nil)
	require.NoError(t, errA)
	require.NoError(t, errB)
	assert.Equal(t, irB, irA, "空 motion 的 Prepare 是 Compose 的绑定别名")
	// a named motion reaches the composition
	irC, errC := Prepare(composeSampleScript, "cover", "ink", nil, videoapp.Motion{Enter: "popIn", Exit: "dissolveOut"})
	require.NoError(t, errC)
	assert.NotEqual(t, irB, irC, "带效果的 Prepare 产物应与默认不同")
	// an unknown name is refused before anything is composed
	_, errD := Prepare(composeSampleScript, "cover", "ink", nil, videoapp.Motion{Enter: "wobble"})
	require.Error(t, errD)
	assert.Contains(t, errD.Error(), "未知效果")
}

func TestSplitCards_BulletOnlyMiddleRoles(t *testing.T) {
	cards, err := SplitCards(composeSampleScript, "")
	require.NoError(t, err)
	require.Equal(t, "cover", cards[0].Role)
	require.Equal(t, "endcard", cards[len(cards)-1].Role)
	// 中间卡：listicle（bullet 段）与 feature 混合，全部 role ∈ 模板目录
	roles := map[string]bool{"cover": true, "feature": true, "listicle": true, "chart": true, "quote": true, "endcard": true}
	for _, c := range cards {
		assert.True(t, roles[c.Role], "卡 role %q 必须在模板目录内", c.Role)
	}
}

// freefilm P1-1：templateKey 此前对版式零影响（六个模板只被取画布/fps，
// 选项被静默忽略，同一段剧本六个模板产出逐字节相同的 cards/elements）。
// 现在 listicle/feature/quote/chart 强制决定中间卡版式；内容撑不起时报
// 可读错误；cover/endcard（首/末卡版式）维持自动推导。
func TestCompose_TemplateKeyDrivesLayout(t *testing.T) {
	// quote：中间卡全部 quote，Body/Title 换位（正文=引言、标题=署名）。
	irQuote, err := Compose(composeSampleScript, "quote", "ink", nil)
	require.NoError(t, err)
	quoteRoles := map[string]bool{}
	for _, el := range irQuote.Elements {
		if strings.HasPrefix(el.ID, "tpl_") {
			quoteRoles[strings.SplitN(el.ID, "_", 3)[1]] = true
		}
	}
	assert.True(t, quoteRoles["quote"], "quote 模板必须产出 quote 版式卡片，实际: %v", quoteRoles)
	assert.False(t, quoteRoles["feature"], "选了 quote 后中间卡不应再是 feature")

	// feature：全部中间卡 feature（即使段落带列表行也不升 listicle）。
	irFeature, err := Compose(composeSampleScript, "feature", "ink", nil)
	require.NoError(t, err)
	featureRoles := map[string]bool{}
	for _, el := range irFeature.Elements {
		if strings.HasPrefix(el.ID, "tpl_") {
			featureRoles[strings.SplitN(el.ID, "_", 3)[1]] = true
		}
	}
	assert.False(t, featureRoles["listicle"], "feature 模板压制 listicle 自动推导")

	// listicle：有列表行的样例剧本可用；quote 换位后 chart 无数据行报可读错误。
	_, err = Compose(composeSampleScript, "listicle", "ink", nil)
	require.Error(t, err, "样例剧本存在无列表行的正文段，listicle 强制应报错")
	assert.Contains(t, err.Error(), "listicle")
	_, err = Compose(composeSampleScript, "chart", "ink", nil)
	require.Error(t, err, "无数据行的剧本在 chart 模板下应报错")
	assert.Contains(t, err.Error(), "chart")
}

// A keyword that lands on a card without a title element must NOT produce a
// highlight. A target-less highlight is not "no highlight": the builder turns
// it into a z=10000 full-canvas accent overlay, and on the end card (which
// has no title once its text equals the CTA) that was an 82%-opaque red veil
// over the whole frame — measured at frame 270 of the first popIn/dissolveOut
// render (#84110F across every pixel).
func TestCompose_NoTargetlessHighlight(t *testing.T) {
	// the last paragraph is one line: the end card's title == its CTA, so the
	// layout draws the CTA only and there is no title element to target
	script := "把想法变成视频\n\n写一段文案\n\n三十秒后，你得到一条竖屏短片"
	ir, err := Compose(script, "feature", "vigoro", nil)
	require.NoError(t, err)
	for _, fx := range ir.Effects {
		require.NotEmpty(t, fx.TargetElementID, "%s (anchor %q) has no target and would become a full-canvas veil", fx.ID, fx.Anchor.Text)
	}
}

// TestMotionRecipesExpandThroughThePort (delivery audit R-08): the adapter
// hands the SceneSpec lowering the registry's real expansions — popIn is a
// scaleIn + fadeIn pinned to the window's opening frame, an exit ends on the
// closing frame, the duration token reaches the recipe, and an unknown name
// is an error.
func TestMotionRecipesExpandThroughThePort(t *testing.T) {
	r := MotionRecipes{}
	el := videoapp.MotionPlacement{ID: "title", Type: "text", X: 60, Y: 200, Start: 12, End: 80}

	enter, err := r.ExpandMotion("popIn", videoapp.MotionPhaseEnter, el, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(enter) != 2 || enter[0].Type != "scaleIn" || enter[1].Type != "fadeIn" {
		t.Fatalf("popIn must expand to scaleIn + fadeIn, got %+v", enter)
	}
	for _, an := range enter {
		if an.AtFrame == nil || *an.AtFrame != 12 {
			t.Fatalf("enter atoms pin to the window's opening frame 12, got %+v", an)
		}
	}

	exit, err := r.ExpandMotion("dissolveOut", videoapp.MotionPhaseExit, el, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, an := range exit {
		if an.AtFrame == nil || *an.AtFrame+an.DurationFrames != 80 {
			t.Fatalf("exit atoms end on the window's closing frame 80, got %+v", an)
		}
	}

	long, err := r.ExpandMotion("fadeIn", videoapp.MotionPhaseEnter, el, 24)
	if err != nil {
		t.Fatal(err)
	}
	if len(long) != 1 || long[0].DurationFrames != 24 {
		t.Fatalf("the duration token reaches the recipe, got %+v", long)
	}

	if _, err := r.ExpandMotion("spinIn", videoapp.MotionPhaseEnter, el, 0); err == nil {
		t.Fatal("an unknown recipe must be an error")
	}
	if _, err := r.ExpandMotion("popIn", "sideways", el, 0); err == nil {
		t.Fatal("an unknown phase must be an error")
	}
	if names := r.MotionNames(); !contains(names, "popIn") || !contains(names, "riseIn") {
		t.Fatalf("MotionNames must list the registry: %v", names)
	}
}

func contains(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}
