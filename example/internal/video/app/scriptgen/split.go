// Package scriptgen 把一段剧本文案 + 模板 + 主题合成为完整可渲染 IR 的
// 服务端管线（零 IR 手写）：分卡 → 关键词高亮 → 时间窗口 → 组装。
//
// 依赖方向（受 Go 包环约束）：scriptgen → {template, videoapp}。
// videoapp 自身不反向 import 本包（template/scriptgen 都 import videoapp，
// 反向依赖即成环），service 侧的集成通过 app/compose.go 的 ScriptComposer
// 函数形态注入：handler / MCP 一行 scriptgen.Prepare(...) 即可接线。
package scriptgen

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/haozing/ploykit/platform/webx"

	"myproduct/internal/video/app/template"
)

// 分卡数量边界（案例库：卡片数 2-20，超限报可读错误）。
const (
	MinCards = 2
	MaxCards = 20
)

// inval 把管线参数错误映射为既有错误码族 E_VIDEO_IR_INVALID（不新增码族）。
func inval(msg string) error {
	return webx.NewError(400, "E_VIDEO_IR_INVALID", msg)
}

// block 是分卡的中间形态：一个空行分隔的段落组。
type block struct {
	title  string   // 首行（去 markdown 符号后）
	body   []string // 其余非 bullet 行
	items  []string // bullet 行（-/·/1. 列表项，去符号后）
	weight int      // 非空白 rune 数（词表按比例分配的权重）
}

// parseBlocks 按空行把剧本文案分组为段落块。中文 aware：逐行处理，
// 行内去 markdown 符号（#/## 标题、-/*/数字. 列表符、**粗体**、`代码`），
// 空白行切块，空块丢弃。
func parseBlocks(script string) []block {
	lines := strings.Split(strings.ReplaceAll(script, "\r\n", "\n"), "\n")
	var blocks []block
	var cur *block
	flush := func() {
		if cur != nil {
			blocks = append(blocks, *cur)
			cur = nil
		}
	}
	for _, line := range lines {
		text, isBullet := stripMarkdownLine(line)
		if text == "" {
			flush()
			continue
		}
		if cur == nil {
			cur = &block{}
		}
		if isBullet {
			cur.items = append(cur.items, text)
		} else if cur.title == "" {
			cur.title = text
		} else {
			cur.body = append(cur.body, text)
		}
	}
	flush()
	for i := range blocks {
		b := &blocks[i]
		b.weight = runeWeight(b.title) + runeWeight(strings.Join(b.body, "")) + runeWeight(strings.Join(b.items, ""))
	}
	return blocks
}

// stripMarkdownLine 去掉一行的 markdown 结构符号，返回 (纯文本, 是否列表项)。
func stripMarkdownLine(line string) (string, bool) {
	s := strings.TrimSpace(line)
	if s == "" {
		return "", false
	}
	isBullet := false
	// ATX 标题：# / ## / ### ...
	trimmed := strings.TrimLeft(s, "#")
	if len(trimmed) < len(s) {
		s = strings.TrimSpace(trimmed)
	}
	// 无序列表：- / * / + ·
	for _, marker := range []string{"- ", "* ", "+ ", "· "} {
		if strings.HasPrefix(s, marker) {
			s = strings.TrimSpace(strings.TrimPrefix(s, marker))
			isBullet = true
			break
		}
	}
	// 有序列表：1. / 1) / 1、（顿号是全角 rune——按 rune 扫描，不做字节比较）
	if !isBullet {
		runes := []rune(s)
		i := 0
		for i < len(runes) && runes[i] >= '0' && runes[i] <= '9' {
			i++
		}
		if i > 0 && i < len(runes) {
			mark := runes[i]
			// ASCII 标记（./)）后须跟空白（避免吃掉「3.5 版本」这类小数）；
			// 全角顿号是中文排版独有，后跟文字（无空格）也算列表。
			afterOK := i+1 < len(runes) && (runes[i+1] == ' ' || runes[i+1] == '\t')
			if (mark == '.' || mark == ')') && afterOK {
				s = strings.TrimSpace(string(runes[i+1:]))
				isBullet = true
			} else if mark == '、' {
				s = strings.TrimSpace(string(runes[i+1:]))
				isBullet = true
			}
		}
	}
	// 行内标记：粗体/斜体星号、行内代码反引号
	s = strings.ReplaceAll(s, "*", "")
	s = strings.ReplaceAll(s, "`", "")
	return strings.TrimSpace(s), isBullet
}

func runeWeight(s string) int {
	n := 0
	for _, r := range s {
		if r == ' ' || r == '\t' || r == '\n' {
			continue
		}
		n++
	}
	return n
}

func joinBody(b block) string { return strings.Join(b.body, "\n") }

// blockRestText returns every non-title line of a block (body prose + bullet
// items) joined in source-ish order. Slots that do not consume Items (cover
// subtitle, feature body, quote body, endcard CTA) must receive these lines
// or the input text is silently dropped from the film.
func blockRestText(b block) string {
	lines := make([]string, 0, len(b.body)+len(b.items))
	lines = append(lines, b.body...)
	lines = append(lines, b.items...)
	return strings.Join(lines, "\n")
}

// paragraphText 一个块的整段文本：标题行 + 正文行 + bullet 行。任何不单独
// 消费 Items 的槽位都必须用本函数（或 blockRestText）把 bullet 一并带走，
// 否则含列表行的段落会把 bullet 文案静默丢掉。
func paragraphText(b block) string {
	parts := make([]string, 0, 1+len(b.body)+len(b.items))
	if b.title != "" {
		parts = append(parts, b.title)
	}
	parts = append(parts, b.body...)
	parts = append(parts, b.items...)
	return strings.Join(parts, "\n")
}

// isMiddlePreference reports whether preferredRole asks for a middle-card
// layout (feature/listicle/quote/chart). cover/endcard/"" describe the fixed
// first/last cards and carry no middle preference.
func isMiddlePreference(preferred string) bool {
	switch preferred {
	case "feature", "listicle", "quote", "chart":
		return true
	}
	return false
}

// SplitCards 把剧本文案分成为模板 Apply 准备的卡片序列：
// 首卡 Role=cover（Title=首段标题，Body=首段剩余正文/列表行；段落数 ≥4 时
// 再吸收次段整段文本；仅有 3 段时次段是正文卡而不是封面副标题）；
// 中段每段一张正文卡（blocks[1:] 中除末段）——版式由 preferredRole 决定：
// 空串/cover/endcard = 按剧本结构自动推导（listicle（有 ≥2 个列表项）/
// feature）；listicle/feature/quote/chart = 强制该版式（freefilm P1-1：
// 模板选择此前对版式零影响——六个模板键里只有画布尺寸被消费，用户的选择
// 被静默忽略）。内容撑不起所选版式时报可读错误而不是悄悄换版式。
// 末卡 Role=endcard（Body 取该段正文+列表行，空则用标题回填）。
// 卡片数 2-20，超限报可读错误（E_VIDEO_IR_INVALID）。每个输入非空行都会
// 进入某张卡的 Title/Body/Items（或 chart 的标签/数值），版式装不下时显式
// 报错，绝不静默吞字。
func SplitCards(script, preferredRole string) ([]template.Card, error) {
	blocks := parseBlocks(script)
	if len(blocks) < MinCards {
		return nil, inval(fmt.Sprintf(
			"script: 剧本分卡后仅 %d 个段落，至少需要 %d 段（封面 + 结尾；带正文卡时至少 3 段：封面 + 正文 + 结尾）——请按空行分段后重试",
			len(blocks), MinCards))
	}
	if len(blocks) > MaxCards {
		return nil, inval(fmt.Sprintf(
			"script: 剧本分卡后共 %d 个段落，超出上限 %d——请压缩文案或拆分为多个项目",
			len(blocks), MaxCards))
	}
	if preferredRole != "" && preferredRole != "cover" && preferredRole != "endcard" && !isMiddlePreference(preferredRole) {
		return nil, inval("script: 未知模板偏好 " + preferredRole)
	}
	endCard := func(b block) template.Card {
		// Body 取正文行与列表行（不含标题行）：paragraphText 会把标题混进
		// CTA 文案，单行尾段时 Title 与 CTA 同文重复显示两遍（freefilm P1-4
		// 实测）。正文为空时以标题回填——「到此结束」本身就是号召语；同文时
		// 版式层只画 CTA 不画标题（layout.go endcard）。
		c := template.Card{Role: "endcard", Title: b.title, Body: blockRestText(b)}
		if strings.TrimSpace(c.Body) == "" {
			c.Body = b.title
		}
		return c
	}
	var cards []template.Card
	if len(blocks) == 2 {
		if isMiddlePreference(preferredRole) {
			return nil, inval(fmt.Sprintf(
				"script: 模板 %s 需要一张正文卡，但剧本只有 2 段（封面 + 结尾）——写至少 3 段（封面 + 正文 + 结尾）", preferredRole))
		}
		// 两段：封面吃首段（含首段剩余正文/列表行），次段留给结尾卡。
		cards = append(cards,
			template.Card{Role: "cover", Title: blocks[0].title, Body: blockRestText(blocks[0])},
			endCard(blocks[1]),
		)
		return cards, nil
	}
	// 3 段及以上：首段封面 + 中间每段一张正文卡 + 末段结尾卡。封面 Body
	// 只承接首段自己的剩余文本；仅在段落数 ≥4 时吸收次段，因为 3 段剧本的
	// 次段就是唯一的正文卡（吸收它会退回 0 正文卡的旧缺陷）。
	coverBody := blockRestText(blocks[0])
	middleStart := 1
	if len(blocks) >= 4 {
		second := paragraphText(blocks[1])
		if strings.TrimSpace(coverBody) == "" {
			coverBody = second
		} else if strings.TrimSpace(second) != "" {
			coverBody += "\n" + second
		}
		middleStart = 2
	}
	cards = append(cards, template.Card{Role: "cover", Title: blocks[0].title, Body: coverBody})
	for _, b := range blocks[middleStart : len(blocks)-1] {
		mc, err := middleCard(b, preferredRole)
		if err != nil {
			return nil, err
		}
		cards = append(cards, mc)
	}
	last := blocks[len(blocks)-1]
	cards = append(cards, endCard(last))
	return cards, nil
}

// middleCard 产出一个中间卡。preferred 语义见 SplitCards 文档：quote/feature
// 对任意散文段都成立（quote 做正文/署名换位）；listicle 需要列表行、chart
// 需要「标签:数值」数据行——缺料即报错，模板选择不再静默失效。
// 版式读取的字段必须覆盖该段全部文本：feature/quote 把列表行并入 Body，
// listicle 保留 Body（版式层会在条目上方绘制说明句），chart 遇到额外散文行
// 显式报错而不是静默丢弃。
func middleCard(b block, preferred string) (template.Card, error) {
	auto := "feature"
	if len(b.items) >= 2 {
		auto = "listicle"
	}
	switch preferred {
	case "", "cover", "endcard":
		// cover/endcard 描述的是首/末卡（生成器固定），对中间卡无偏好语义。
		if auto == "listicle" {
			return template.Card{Role: "listicle", Title: b.title, Body: joinBody(b), Items: b.items}, nil
		}
		// feature 版式不消费 Items：把它们并入 Body，避免 1 条 bullet 或
		// 自动降级为 feature 的段静默丢行。
		return template.Card{Role: "feature", Title: b.title, Body: blockRestText(b)}, nil
	case "feature":
		return template.Card{Role: "feature", Title: b.title, Body: blockRestText(b)}, nil
	case "listicle":
		if len(b.items) < 2 {
			return template.Card{}, inval(
				"script: listicle 模板要求每个正文段至少 2 条列表行（- / · / 1. 开头）——把文案改成列表行，或改用 feature 模板")
		}
		return template.Card{Role: "listicle", Title: b.title, Body: joinBody(b), Items: b.items}, nil
	case "quote":
		// 引言版式换位：Body=引言（正文行 + 列表行，单行段退回标题），Title=署名。
		body, sig := blockRestText(b), b.title
		if strings.TrimSpace(body) == "" {
			body, sig = b.title, ""
		}
		return template.Card{Role: "quote", Title: sig, Body: body}, nil
	case "chart":
		if len(b.items) < 3 || len(b.items) > 6 {
			return template.Card{}, inval(
				"script: chart 模板要求正文段带 3-6 条数据行（「- 标签:数值」形式的列表行）——把数据写成列表行，或改用 feature 模板")
		}
		if strings.TrimSpace(joinBody(b)) != "" {
			return template.Card{}, inval(
				"script: chart 模板的数据段只能包含标题与「标签:数值」列表行——当前段还有正文说明行，会把说明文字画到柱状图上；请把说明并入标题或改用 feature 模板")
		}
		labels, values, ok := splitChartItems(b.items)
		if !ok {
			return template.Card{}, inval(
				"script: chart 模板的列表行须是「标签:数值」形式（如 - 月活: 1200）——当前行缺数值或格式不对")
		}
		return template.Card{Role: "chart", Title: b.title, Items: labels, Values: values}, nil
	}
	return template.Card{}, inval("script: 未知模板偏好 " + preferred)
}

// splitChartItems 把「标签:数值」列表行拆成 chart 版式要的标签/数值两组。
func splitChartItems(items []string) (labels []string, values []float64, ok bool) {
	for _, it := range items {
		kv := strings.SplitN(strings.Replace(it, "：", ":", 1), ":", 2)
		if len(kv) != 2 {
			return nil, nil, false
		}
		v, err := strconv.ParseFloat(strings.TrimSpace(kv[1]), 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || math.Abs(v) > 1e15 {
			return nil, nil, false
		}
		labels = append(labels, strings.TrimSpace(kv[0]))
		values = append(values, v)
	}
	return labels, values, true
}

// cardWeights 每卡的非空白 rune 权重（词表→卡片按比例分配的依据，
// 与 videoapp.EstimateWords 的字数权重口径一致）。
func cardWeights(cards []template.Card) []int {
	out := make([]int, len(cards))
	for i, c := range cards {
		w := runeWeight(c.Title) + runeWeight(c.Body)
		for _, it := range c.Items {
			w += runeWeight(it)
		}
		if w <= 0 {
			w = 1
		}
		out[i] = w
	}
	return out
}

// cardText 返回参与关键词抽取的正文（Body 优先，空则退回 Title——封面/结尾卡常无正文）。
func cardText(c template.Card) string {
	if strings.TrimSpace(c.Body) != "" {
		return c.Body
	}
	return c.Title
}
