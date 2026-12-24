package scriptgen

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	videoapp "myproduct/internal/video/app"
	"myproduct/internal/video/app/template"
)

// elementTexts applies every card with the ink theme and concatenates all
// element text (newlines stripped — titleLines pre-wraps at visual width).
func elementTexts(t *testing.T, cards []template.Card) (string, []videoapp.Element) {
	t.Helper()
	tpl, ok := template.Get("cover")
	require.True(t, ok)
	th, ok := template.GetTheme("ink")
	require.True(t, ok)
	var all []videoapp.Element
	var b strings.Builder
	total := len(cards)
	for i, c := range cards {
		roleTpl := tpl
		if rt, ok := template.Get(c.Role); ok {
			roleTpl = rt
		}
		elems, err := template.Apply(roleTpl, th, c, i+1, total, [2]int{i * 100, (i + 1) * 100})
		require.NoError(t, err, "card %d (%s)", i+1, c.Role)
		for _, el := range elems {
			all = append(all, el)
			if el.Text != "" {
				b.WriteString(strings.ReplaceAll(strings.ReplaceAll(el.Text, "\n", ""), " ", ""))
				b.WriteByte('\n')
			}
		}
	}
	return b.String(), all
}

// scriptLines returns every non-empty input line after markdown stripping.
func scriptLines(script string) []string {
	var out []string
	for _, raw := range strings.Split(strings.ReplaceAll(script, "\r\n", "\n"), "\n") {
		if text, _ := stripMarkdownLine(raw); text != "" {
			out = append(out, strings.ReplaceAll(text, " ", ""))
		}
	}
	return out
}

const mixedFiveParagraphScript = `开场标题
封面副行A
封面副行B

这是我们最新推出的 Agent 视频能力，转化率提升了 87%。

## 为什么快

从剧本到成片只需要一步。
- 自动分卡
- 自动配时间窗

## 怎么用

把文案粘进来，选择模板，点击合成。

开始创作吧`

// Every input script line must appear in some rendered element text (the old
// splitter silently dropped cover body lines, listicle prose, feature bullets
// and the absorbed paragraph's bullets). Checked for the auto layout and the
// forced feature layout (which merges bullets into Body).
func TestSplitCards_EveryInputLineIsRendered(t *testing.T) {
	for _, pref := range []string{"", "feature"} {
		t.Run("template="+pref, func(t *testing.T) {
			cards, err := SplitCards(mixedFiveParagraphScript, pref)
			require.NoError(t, err)
			require.Equal(t, "cover", cards[0].Role)
			require.Equal(t, "endcard", cards[len(cards)-1].Role)
			require.Contains(t, cards[0].Body, "封面副行A")
			require.Contains(t, cards[0].Body, "封面副行B")

			rendered, _ := elementTexts(t, cards)
			for _, line := range scriptLines(mixedFiveParagraphScript) {
				assert.Contains(t, rendered, line, "input line %q vanished from every element", line)
			}
		})
	}
}

// 3-paragraph scripts get ONE middle card (the old flow absorbed paragraph 2
// into the cover and returned cover/endcard only, so forced templates never
// produced a body card or a missing-content error).
func TestSplitCards_ThreeParagraphsProducesMiddleCard(t *testing.T) {
	featureScript := "封面标题\n\n中段正文内容\n\n结尾标题"
	cards, err := SplitCards(featureScript, "feature")
	require.NoError(t, err)
	require.Len(t, cards, 3)
	assert.Equal(t, "cover", cards[0].Role)
	assert.Empty(t, cards[0].Body, "3-paragraph cover must not swallow the only middle paragraph")
	assert.Equal(t, "feature", cards[1].Role)
	assert.Equal(t, "endcard", cards[2].Role)

	// Forced listicle / chart on a prose-only middle paragraph fail loudly.
	_, err = SplitCards(featureScript, "listicle")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "listicle")
	_, err = SplitCards(featureScript, "chart")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "chart")

	// Quote works on prose.
	qCards, err := SplitCards(featureScript, "quote")
	require.NoError(t, err)
	require.Len(t, qCards, 3)
	assert.Equal(t, "quote", qCards[1].Role)
}

func TestSplitCards_ThreeParagraphListicleAndChart(t *testing.T) {
	listScript := "封面标题\n\n清单标题\n- 第一条\n- 第二条\n\n结尾标题"
	cards, err := SplitCards(listScript, "listicle")
	require.NoError(t, err)
	require.Len(t, cards, 3)
	assert.Equal(t, "listicle", cards[1].Role)
	assert.Equal(t, []string{"第一条", "第二条"}, cards[1].Items)
	rendered, _ := elementTexts(t, cards)
	for _, line := range scriptLines(listScript) {
		assert.Contains(t, rendered, line)
	}

	chartScript := "封面标题\n\n季度销量\n- 一月: 10\n- 二月: 20\n- 三月: 30\n\n结尾标题"
	chartCards, err := SplitCards(chartScript, "chart")
	require.NoError(t, err)
	require.Len(t, chartCards, 3)
	assert.Equal(t, "chart", chartCards[1].Role)
	rendered, elems := elementTexts(t, chartCards)
	for _, want := range []string{"一月", "二月", "三月", "10", "20", "30"} {
		assert.Contains(t, rendered, want)
	}
	assert.NotEmpty(t, elems)
}

func TestSplitCards_TwoParagraphForcedTemplateErrors(t *testing.T) {
	script := "封面标题\n\n结尾标题"
	cards, err := SplitCards(script, "")
	require.NoError(t, err)
	require.Len(t, cards, 2)
	for _, pref := range []string{"feature", "listicle", "quote", "chart"} {
		_, err := SplitCards(script, pref)
		require.Error(t, err, pref)
		assert.Contains(t, err.Error(), pref)
	}
}

// A 4-paragraph script still absorbs paragraph 2 into the cover, and the
// absorbed bullets are part of the cover body (paragraphText includes items).
func TestSplitCards_FourParagraphCoverAbsorbsSecond(t *testing.T) {
	script := "封面标题\n\n次段说明\n- 次段要点\n\n中段正文\n\n结尾标题"
	cards, err := SplitCards(script, "")
	require.NoError(t, err)
	require.Len(t, cards, 3, "cover + one middle + endcard")
	assert.Equal(t, "cover", cards[0].Role)
	assert.Contains(t, cards[0].Body, "次段说明")
	assert.Contains(t, cards[0].Body, "次段要点")
	assert.Equal(t, "feature", cards[1].Role)
}

// chart must refuse extra prose lines instead of dropping them.
func TestSplitCards_ChartRejectsProseLines(t *testing.T) {
	script := "封面\n\n销量\n说明文字\n- 一月: 10\n- 二月: 20\n- 三月: 30\n\n结尾"
	_, err := SplitCards(script, "chart")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "正文说明")
}

// Listicle layout draws the prose body above the items (mixed paragraphs
// otherwise lost their explanatory sentence).
func TestTemplate_ListicleRendersBody(t *testing.T) {
	tpl, _ := template.Get("listicle")
	th, _ := template.GetTheme("ink")
	elems, err := template.Apply(tpl, th, template.Card{
		Role: "listicle", Title: "为什么快", Body: "从剧本到成片只需要一步。",
		Items: []string{"自动分卡", "自动配时间窗"},
	}, 2, 4, [2]int{30, 90})
	require.NoError(t, err)
	foundBody := false
	for _, el := range elems {
		if strings.HasSuffix(el.ID, "_body") {
			foundBody = true
			assert.Equal(t, "从剧本到成片只需要一步。", el.Text)
		}
	}
	assert.True(t, foundBody, "listicle body prose must be rendered as an element")
}

// Cover subtitle overflow is an explicit error now, never a silent [:4] cut.
func TestTemplate_CoverSubtitleTooLongErrors(t *testing.T) {
	tpl, _ := template.Get("cover")
	th, _ := template.GetTheme("ink")
	_, err := template.Apply(tpl, th, template.Card{
		Role: "cover", Title: "标题", Body: strings.Repeat("很长的副标题文案", 200),
	}, 1, 3, [2]int{0, 60})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "subtitle too long")
}
