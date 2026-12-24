package template

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	videoapp "myproduct/internal/video/app"
)

// 版式基准字号（1080 宽画布，FontScale=1.0）。实际字号 = 基准 × th.FontScale。
const (
	baseCoverTitle   = 110.0 // cover 特大标题（契约上限）
	baseCoverSub     = 40.0  // cover 副标题
	baseSectionTitle = 64.0  // listicle/feature/chart/endcard 通用标题
	baseBody         = 40.0  // feature 正文
	baseListTitle    = 30.0  // listicle 条目文字
	baseChartLabel   = 30.0  // chart 柱底类目标签
	baseChartValue   = 34.0  // chart 柱顶数值
	baseQuote        = 68.0  // 引言大字
	baseQuoteMark    = 140.0 // 装饰引号
	baseSignature    = 34.0  // quote 署名
	baseCTA          = 48.0  // endcard CTA 文案
)

// maxCoverTitleLines / maxQuoteLines：自动缩行的行数硬上限，超出报错。
const (
	maxCoverTitleLines = 3
	// maxQuoteLines is generous enough to carry a mixed prose+bullets
	// paragraph merged into the quote body; the Apply exit safe-area assertion
	// still rejects a block that cannot physically fit the canvas.
	maxQuoteLines = 8
)

// Apply 把一张卡片渲染成可直接塞进 IR.Elements 的元素数组。
//
// idx 为 1 基（首张 idx=1），total 为总卡片数，恒有 1 <= idx <= total；
// window 是该卡片的帧窗口（含首含尾），输出的每个元素
// StartFrame/EndFrame 都等于该窗口。z 分层：背景 0 / 内容 10 / 强调 20
// （endcard 的 CTA 文字同为 20，靠切片内文档序保证画在色块之上）。
//
// 全画布背景 shape（z=0）是安全区的唯一例外：它必须铺满整个画布，
// 否则四周会露出播放器默认黑底（projector 的 #stage 是 #000）；
// 其余元素全部严格落在 SafeMargin 内。
// 返回前统一断言：z>0 元素几何 ⊆ 安全区、W/H 均为偶数。
func Apply(t Template, th Theme, card Card, idx, total int, window [2]int) ([]videoapp.Element, error) {
	if err := Validate(th); err != nil {
		return nil, err
	}
	if total < 1 {
		return nil, fmt.Errorf("template: total must be >= 1, got %d", total)
	}
	if idx < 1 || idx > total {
		return nil, fmt.Errorf("template: idx %d out of range [1, %d]", idx, total)
	}
	if t.CanvasW <= 0 || t.CanvasH <= 0 {
		return nil, fmt.Errorf("template %s: canvas %dx%d must be positive", t.Key, t.CanvasW, t.CanvasH)
	}
	if t.SafeMargin < 0 || t.SafeMargin*2 >= t.CanvasW || t.SafeMargin*2 >= t.CanvasH {
		return nil, fmt.Errorf("template %s: SafeMargin %d leaves no drawable area on %dx%d",
			t.Key, t.SafeMargin, t.CanvasW, t.CanvasH)
	}
	if window[0] < 0 || window[1] < window[0] {
		return nil, fmt.Errorf("template: invalid window [%d, %d]", window[0], window[1])
	}

	r := &renderer{t: t, th: th, card: card, idx: idx, total: total}
	var err error
	switch card.Role {
	case "cover":
		err = r.cover()
	case "listicle":
		err = r.listicle()
	case "feature":
		err = r.feature()
	case "chart":
		err = r.chart()
	case "quote":
		err = r.quote()
	case "endcard":
		err = r.endcard()
	default:
		return nil, fmt.Errorf("template: unknown role %q (must be one of cover|listicle|feature|chart|quote|endcard)", card.Role)
	}
	if err != nil {
		return nil, err
	}

	// 出口统一收尾：窗口指针 + 偶数宽高 + 安全区断言（z>0）。
	for i := range r.elems {
		el := &r.elems[i]
		start, end := window[0], window[1]
		el.StartFrame = &start
		el.EndFrame = &end
		el.W = evenUp(el.W)
		el.H = evenUp(el.H)
		if el.Z > 0 {
			if err := insideSafe(i, el, t); err != nil {
				return nil, err
			}
		}
	}
	return r.elems, nil
}

// renderer 累积一张卡片的元素。
type renderer struct {
	t     Template
	th    Theme
	card  Card
	idx   int
	total int
	elems []videoapp.Element
}

// landscape reports that the canvas runs wider than tall. The builtin
// templates are authored for BOTH canvases of their shape (delivery audit r3,
// T3-06): the vertical rhythm that is absolute at 1080x1920 scales with the
// canvas height (fractions of 1920), and the widths derive from the canvas
// width, so the same template reflows at 1920x1080 — the caller hands Apply a
// canvas-swapped copy (compileNative does).
func (r *renderer) landscape() bool {
	return r.t.CanvasW > r.t.CanvasH
}

// vh is a vertical measure authored on the portrait canvas (1080x1920),
// scaled to this canvas's height: 160 at 1920 stays 160, at 1080 it is 90.
// It is used for both positions and sizes, so it never clamps.
func (r *renderer) vh(portraitY float64) float64 {
	return portraitY * float64(r.t.CanvasH) / 1920
}

// vhAt is vh for a TOP ANCHOR: a y that was inside the portrait safe band
// stays inside the shorter landscape band (160 -> 90 would undercut 96).
func (r *renderer) vhAt(portraitY float64) float64 {
	y := r.vh(portraitY)
	if s := float64(r.t.SafeMargin); y < s {
		y = s
	}
	return y
}

// add 追加元素并按「tpl_<role>_<idx 二位>_<name>」赋全局唯一 ID。
// 多张卡片拼进同一份 IR 时不撞 ID（effect.targetElementId / DOM id 按 ID 寻址）。
// 同时写入语义角色（Task 9）：roleFor(name) 查 elementRoles 表，显式颜色
// 照旧输出——Role 只是元数据，投影端不读它，风格降层与 SceneSpec 作者层读。
func (r *renderer) add(name string, el videoapp.Element) {
	el.ID = fmt.Sprintf("tpl_%s_%02d_%s", r.card.Role, r.idx, name)
	el.Role = roleFor(name)
	r.elems = append(r.elems, el)
}

// elementRoles（Task 9 语义角色表）：键 = 元素 name 段（精确或 `_` 前缀，
// 如 dot_3 → dot）。语义对齐现主题用色：bg 铺底 → background；标题族 →
// title；正文/条目/引言/副标题 → body；大号强调数字与图表数据（num/bar_/
// value_）→ data；小注（idx/label_）→ label；署名 → muted；accent 色
// 装饰（underline/dash_/mark/cta 系）→ accent；分隔与进度 chrome
// （divider/dot_）→ decoration。
var elementRoles = map[string]string{
	"bg": "background", "title": "title", "subtitle": "body", "body": "body",
	"num": "data", "idx": "label", "label": "label", "value": "data",
	"bar": "data", "underline": "accent", "divider": "decoration",
	"dash": "accent", "mark": "accent", "quote": "body", "signature": "muted",
	"cta_box": "accent", "cta_text": "accent", "dot": "decoration",
	"item": "body",
}

// roleFor 把元素 name 段映射成语义角色：先精确匹配，再取 `_` 前缀；
// 未登记的 name 返回 ""（元素不带 Role，行为与旧 IR 相同）。
func roleFor(name string) string {
	if role, ok := elementRoles[name]; ok {
		return role
	}
	if i := strings.Index(name, "_"); i > 0 {
		if role, ok := elementRoles[name[:i]]; ok {
			return role
		}
	}
	return ""
}

// fs 基准字号 × 主题 FontScale，保留一位小数。
func (r *renderer) fs(base float64) float64 {
	return math.Round(base*r.th.FontScale*10) / 10
}

// titleLines 自动缩行：按视觉宽度（runeWidth）贪心断行，已有显式 "\n" 的
// 段落先分段。断点规则（2026-12-05 视觉评审，交付审计 R-09）：
//   - 西文/数字的连续串是一个词，不在词中间断开——断点落在词内时整个词
//     挪到下一行（旧实现把 "Go" 断成 "G" / "o"）；
//   - 断点落在空格上时空格留在行尾，下一行不以缩进开头。
//
// 返回 nil 表示超出行数上限（caller 报错）；空串返回 nil。断行用 "\n"
// 拼接 —— 投影端 .el-text 是 white-space:pre-wrap，多行按既有语义逐行渲染
// （builder 仅透传 text，无对齐字段；左对齐即 IR 的默认行为，模板不发明 IR
// 之外的字段）。
func titleLines(s string, maxChars float64, maxLines int) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	var lines []string
	for _, seg := range strings.Split(s, "\n") {
		runes := []rune(seg)
		start := 0 // runes[start:i] is the line being filled
		w := 0.0   // its width in em
		for i, ru := range runes {
			rw := runeWidth(ru)
			// The 1e-9 is float slack: 0.85+0.65+1+1+1+1 is 5.5 em and must
			// fill a 5.5 em line, not wrap on a rounding bit.
			if w+rw <= maxChars+1e-9 || i == start {
				// It fits — or the line is empty and this rune is its start
				// (a single rune wider than the line still has to go somewhere).
				w += rw
				continue
			}
			if ru == ' ' {
				// The break lands on a space. It stays at the end of this line:
				// pre-wrap hangs a line-end space, so it takes no room and
				// never starts a line. Unless a closing mark follows it — that
				// mark must not open the next line either, so the space goes
				// down with it.
				end := i + 1
				if end < len(runes) && isForbiddenLead(runes[end]) {
					end = i
				}
				lines = append(lines, string(runes[start:end]))
				start, w = end, 0
				if end == i {
					w = rw // the space opens the next line: its width belongs to it
				}
				continue
			}
			cut := i
			// Two rules can each move the break EARLIER, and one can expose
			// the other, so settle them together:
			//   - a Latin/number word is never split: the whole word moves down
			//     (unless the word alone fills the line — it has to break);
			//   - 禁则（挤下）: the next line must not start with a closing mark —
			//     the mark and the character before it move down together, so no
			//     line overflows. (The old pull-back let the previous line
			//     overflow; the browser re-wrapped it and the mark came back.)
			for moved := true; moved && cut > start; {
				moved = false
				for cut > start+1 && isForbiddenLead(runes[cut]) {
					cut--
					moved = true
				}
				if cut > start && isWordRune(runes[cut]) && isWordRune(runes[cut-1]) {
					for cut > start && isWordRune(runes[cut-1]) {
						cut--
						moved = true
					}
				}
			}
			if cut == start {
				// Nothing can move down whole — a word longer than the line.
				// Break as late as still FITS (never an over-wide line: the
				// first version of this branch broke at the width limit, which
				// let "QQæmaW" out as a 5.3 em line for a 5 em box), then early
				// enough that the next line does not open with a closing mark.
				cut = i
				for cut > start+1 && widthOf(runes[start:cut]) > maxChars+1e-9 {
					cut--
				}
				for cut-1 > start && isForbiddenLead(runes[cut]) {
					cut--
				}
			}
			lines = append(lines, string(runes[start:cut]))
			start = cut
			w = 0
			for _, cur := range runes[start:i] {
				w += runeWidth(cur)
			}
			w += rw
		}
		if len(runes) > start {
			lines = append(lines, string(runes[start:]))
		}
	}
	if len(lines) > maxLines {
		return nil
	}
	// 禁则兜底：段落自身以收尾标点开头时（上一行是另一个段落），标点
	// 归到上一行行尾。断行处的禁则已在断行时处理（见上）。
	for i := 1; i < len(lines); i++ {
		for lines[i] != "" {
			r := []rune(lines[i])
			if !isForbiddenLead(r[0]) {
				break
			}
			lines[i-1] += string(r[0])
			lines[i] = string(r[1:])
		}
		if lines[i] == "" {
			lines = append(lines[:i], lines[i+1:]...)
			i--
		}
	}
	if len(lines) > maxLines {
		return nil
	}
	return lines
}

// evenUp 向上取整到偶数（整像素对齐；模板层保证，不依赖下游取整）。
func evenUp(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
		return 0
	}
	n := int64(math.Ceil(v))
	if n%2 != 0 {
		n++
	}
	return float64(n)
}

// insideSafe 断言元素（含全部四边）落在安全区内。溢出时报出具体越界量
// 与元素下标。
func insideSafe(i int, el *videoapp.Element, t Template) error {
	s := float64(t.SafeMargin)
	var over []string
	if el.X < s {
		over = append(over, fmt.Sprintf("x %.0f < %d", el.X, t.SafeMargin))
	}
	if el.Y < s {
		over = append(over, fmt.Sprintf("y %.0f < %d", el.Y, t.SafeMargin))
	}
	if el.X+el.W > float64(t.CanvasW)-s {
		over = append(over, fmt.Sprintf("x+w %.0f > %d", el.X+el.W, t.CanvasW-t.SafeMargin))
	}
	if el.Y+el.H > float64(t.CanvasH)-s {
		over = append(over, fmt.Sprintf("y+h %.0f > %d", el.Y+el.H, t.CanvasH-t.SafeMargin))
	}
	if len(over) > 0 {
		return fmt.Errorf("template: element[%d] %q overflows safe margin: %s", i, el.ID, strings.Join(over, "; "))
	}
	return nil
}

// text 构造一个 text 元素并入库（左上角锚点；居中/缩行由 titleLines 预换行，
// 渲染端 pre-wrap 逐行铺开）。
func (r *renderer) text(name, txt, color string, size float64, x, y, w, h float64, z int) {
	r.add(name, videoapp.Element{
		Type: videoapp.ElementText, Text: txt, Color: color,
		FontSize: size, X: x, Y: y, W: w, H: h, Z: z,
	})
}

// shape 构造一个 shape 元素并入库。IR 的 shape 语义 = 纯色块 + 投影端固定
// 8px 圆角（timeline-builder: node.style.background = color；.el-shape
// { border-radius: 8px }），无描边/独立圆角参数 —— 模板不发明 IR 之外的字段。
func (r *renderer) shape(name, color string, x, y, w, h float64, z int) {
	r.add(name, videoapp.Element{
		Type: videoapp.ElementShape, Color: color,
		X: x, Y: y, W: w, H: h, Z: z,
	})
}

// progressDots 底部细进度点：total 个 16×16 小方块（投影端 8px 圆角在
// 16px 尺寸下呈近圆 —— 契约「小圆点形状」在 IR 现有 shape 语义内的实现），
// 第 idx 枚 accent、其余 muted。总宽超可用区时压缩点距，横排不越出安全区。
func (r *renderer) progressDots(topY float64) {
	const (
		dotSize = 16.0
		dotGap  = 24.0
	)
	n := r.total
	avail := float64(r.t.CanvasW) - 2*float64(r.t.SafeMargin)
	gap := dotGap
	if total := dotSize + gap*float64(n-1); total > avail {
		gap = math.Max(dotSize, (avail-dotSize)/float64(n-1))
	}
	// 压缩后的点距可能是小数：向下取偶，起点也向下取偶，
	// 保证整排只向左收缩、右缘不越过安全区。
	gap = math.Floor(gap/2) * 2
	totalW := dotSize + gap*float64(n-1)
	x0 := math.Floor(((float64(r.t.CanvasW)-totalW)/2)/2) * 2
	for i := 1; i <= n; i++ {
		c := r.th.Muted
		if i == r.idx {
			c = r.th.Accent
		}
		x := x0 + float64(i-1)*gap
		r.shape(fmt.Sprintf("dot_%d", i), c, evenUp(x), topY, dotSize, dotSize, layerAccent)
	}
}

// cover 大字报封面：特大标题（<=110px 基准，自动缩行，最多 3 行超出报错）
// + accent 下划线条 + 副标题（Body）+ 底部进度点。
func (r *renderer) cover() error {
	if strings.TrimSpace(r.card.Title) == "" {
		return fmt.Errorf("template cover: title is required")
	}
	cw := float64(r.t.CanvasW)
	ch := float64(r.t.CanvasH)
	s := float64(r.t.SafeMargin)

	// 背景铺满画布（安全区唯一例外）。
	r.shape("bg", r.th.BG, 0, 0, cw, ch, layerBG)

	// 标题：字号随行数自适应（1 行 110 / 2 行 88 / 3 行 72，均 <=110 基准），
	// 3 行仍装不下报错。
	titleW := cw - 2*s
	var lines []string
	base := 0.0
	for _, cand := range []float64{110, 88, 72} {
		base = cand
		// Capacity in the size the title is RENDERED at (base × FontScale):
		// the old unscaled divisor wrapped at 110px and then drew at
		// 110×FontScale, so any scale but 1 overflowed its own lines
		// (delivery audit r3, T3-05: a type scale must RE-MEASURE).
		lines = titleLines(r.card.Title, titleW/r.fs(cand), maxCoverTitleLines)
		if lines != nil {
			break
		}
	}
	if lines == nil {
		return fmt.Errorf("template cover: title of %d runes exceeds %d lines even at %.0fpx",
			utf8.RuneCountInString(r.card.Title), maxCoverTitleLines, base)
	}

	size := r.fs(base)
	lh := size * 1.3
	blockH := lh * float64(len(lines))
	// 垂直偏上：标题块中心约在 30% 画布高处。
	titleY := evenUp(ch*0.30 - blockH/2)
	r.text("title", strings.Join(lines, "\n"), r.th.FG, size,
		s, titleY, titleW, evenUp(blockH), layerContent)

	// accent 下划线条：紧贴标题块下方。
	underlineY := evenUp(titleY + blockH + 24)
	r.shape("underline", r.th.Accent, s, underlineY, 280, 12, layerAccent)

	// 副标题（Body）在下划线之下；行数上限按可用垂直空间计算（标题块与
	// 底部进度点之间），超过上限显式报错而不是静默截断——静默截断会让剧本
	// 里已写好的副标题行从成片中消失。
	if strings.TrimSpace(r.card.Body) != "" {
		subSize := r.fs(baseCoverSub)
		// 竖版 760；横版给到内容宽、但不超过 1200（副标题不横贯全屏）。
		subW := 760.0
		if r.landscape() {
			subW = math.Min(1200, cw-2*s)
		}
		subTop := evenUp(underlineY + 12 + 56)
		subBottom := ch - s - 48 - 24
		maxLines := int(math.Floor((subBottom - subTop) / (subSize * 1.4)))
		if maxLines < 1 {
			maxLines = 1
		}
		sub := titleLines(r.card.Body, subW/subSize, maxLines)
		if sub == nil {
			return fmt.Errorf("template cover: subtitle too long (max %d lines at %.0fpx) — shorten the second paragraph or use another template",
				maxLines, subSize)
		}
		subH := subSize * 1.4 * float64(len(sub))
		r.text("subtitle", strings.Join(sub, "\n"), r.th.Muted, subSize,
			s, subTop, subW, evenUp(subH), layerContent)
	}

	// 底部进度点。
	r.progressDots(ch - s - 48)
	return nil
}

// listicle 清单卡：accent 大序号（第 idx 张）+ 标题 + 带 accent 短横的条目行。
func (r *renderer) listicle() error {
	if strings.TrimSpace(r.card.Title) == "" {
		return fmt.Errorf("template listicle: title is required")
	}
	if len(r.card.Items) == 0 {
		return fmt.Errorf("template listicle: items is required (at least one)")
	}
	if len(r.card.Items) > 8 {
		return fmt.Errorf("template listicle: %d items exceeds max 8", len(r.card.Items))
	}
	cw := float64(r.t.CanvasW)
	ch := float64(r.t.CanvasH)
	s := float64(r.t.SafeMargin)
	r.shape("bg", r.th.BG, 0, 0, cw, ch, layerBG)

	// 大序号：视觉主角，01/02… 零填充两位。
	numSize := r.fs(96)
	numY := r.vhAt(160)
	r.text("num", fmt.Sprintf("%02d", r.idx), r.th.Accent, numSize,
		s, numY, 240, evenUp(numSize*1.2), layerAccent)

	// 标题在序号右侧、同一基线区。字号随行数自适应
	// （64 → 52 → 44，均 <=64 基准——与 cover 同款降档思路；2 行仍装不下报错）。
	titleX := s + 250
	titleW := cw - titleX - s
	var lines []string
	base := 0.0
	for _, cand := range []float64{baseSectionTitle, 52, 44} {
		base = cand
		lines = titleLines(r.card.Title, titleW/r.fs(cand), 2)
		if lines != nil {
			break
		}
	}
	if lines == nil {
		return fmt.Errorf("template listicle: title too long (max 2 lines even at %.0fpx)", r.fs(base))
	}
	titleSize := r.fs(base)
	titleH := titleSize * 1.3 * float64(len(lines))
	titleY := evenUp(numY + (numSize*1.2-titleH)/2)
	r.text("title", strings.Join(lines, "\n"), r.th.FG, titleSize,
		titleX, titleY, titleW, evenUp(titleH), layerContent)

	// 分隔细线。横版的位置按画布高度缩放，但字号不缩——线要在标题块
	// 下方留 24px，取两者较大值（竖版 360 保持不变）。
	dividerY := math.Max(r.vh(360), titleY+titleH+24)
	r.shape("divider", r.th.Muted, s, dividerY, cw-2*s, 4, layerContent)

	// 说明句（Body）：listicle 段可能带标题+散文说明+bullet 混排，说明句
	// 画在分隔线下、条目上方（muted 小字，最多 4 行，超长显式报错）。
	itemStart := r.vh(430)
	if strings.TrimSpace(r.card.Body) != "" {
		const maxBodyLines = 4
		bodySize := r.fs(baseListTitle)
		bodyLines := titleLines(r.card.Body, (cw-2*s)/bodySize, maxBodyLines)
		if bodyLines == nil {
			return fmt.Errorf("template listicle: body too long (max %d lines at %.0fpx)", maxBodyLines, bodySize)
		}
		bodyY := r.vh(400)
		bodyH := bodySize * 1.4 * float64(len(bodyLines))
		r.text("body", strings.Join(bodyLines, "\n"), r.th.Muted, bodySize,
			s, bodyY, cw-2*s, evenUp(bodyH), layerContent)
		itemStart = math.Ceil(bodyY + bodyH + 24)
	}

	// 条目行：leading accent 短横 + 条目文字。行高按画布高度缩放
	// （竖版 150 = 1920 的 1/12.8）；条目多到放不下就拒，与竖版同一规则。
	// Row height also grows with the scaled font so a 2-line item never
	// overlaps the next one at FontScale up to 2.0 (default FontScale=1
	// keeps the original 150px rhythm).
	itemSize := r.fs(baseListTitle)
	rowH := math.Max(r.vh(150), evenUp(itemSize*1.4*2+20)*float64(r.t.CanvasH)/1920)
	y0 := itemStart
	dashDrop := math.Min(40, rowH*0.27)
	for i, it := range r.card.Items {
		y := y0 + rowH*float64(i)
		if evenUp(y+rowH) > ch-s {
			return fmt.Errorf("template listicle: %d items overflow the canvas", len(r.card.Items))
		}
		r.shape(fmt.Sprintf("dash_%d", i+1), r.th.Accent, s, evenUp(y+dashDrop), 56, 10, layerAccent)
		lines := titleLines(it, (cw-2*s-90)/itemSize, 2)
		if lines == nil {
			return fmt.Errorf("template listicle: item %d too long (max 2 lines at %.0fpx)", i+1, itemSize)
		}
		h := itemSize * 1.4 * float64(len(lines))
		r.text(fmt.Sprintf("item_%d", i+1), strings.Join(lines, "\n"), r.th.FG, itemSize,
			s+90, evenUp(y), cw-2*s-90, evenUp(h), layerContent)
	}
	return nil
}

// feature 图文卡：ImageKey 非空 → 上半区图 + 下半区标题正文；
// 无图 → 全文字垂直居中。
func (r *renderer) feature() error {
	if strings.TrimSpace(r.card.Title) == "" {
		return fmt.Errorf("template feature: title is required")
	}
	cw := float64(r.t.CanvasW)
	ch := float64(r.t.CanvasH)
	s := float64(r.t.SafeMargin)
	r.shape("bg", r.th.BG, 0, 0, cw, ch, layerBG)

	// 标题：字号随行数自适应（64 → 52 → 44，均 <=64 基准；2 行仍装不下报错）。
	titleW := cw - 2*s
	var tLines []string
	tBase := 0.0
	for _, cand := range []float64{baseSectionTitle, 52, 44} {
		tBase = cand
		tLines = titleLines(r.card.Title, titleW/r.fs(cand), 2)
		if tLines != nil {
			break
		}
	}
	if tLines == nil {
		return fmt.Errorf("template feature: title too long (max 2 lines even at %.0fpx)", r.fs(tBase))
	}
	titleSize := r.fs(tBase)
	titleH := titleSize * 1.3 * float64(len(tLines))

	// 正文（两个分支共用校验）。
	bodySize := r.fs(baseBody)
	var bLines []string
	var bodyH float64
	if strings.TrimSpace(r.card.Body) != "" {
		bLines = titleLines(r.card.Body, titleW/bodySize, 6)
		if bLines == nil {
			return fmt.Errorf("template feature: body too long (max 6 lines at %.0fpx)", bodySize)
		}
		bodyH = bodySize * 1.5 * float64(len(bLines))
	}

	if r.card.ImageKey != "" {
		if r.landscape() {
			// 横版：图占左侧、文字在右列垂直居中（竖版的“上图下文”在
			// 1080 高的画布上会把文字挤出安全区）。
			imgW := evenUp((cw - 3*s) * 0.52)
			imgH := evenUp(ch - 2*s)
			imgX := s
			imgY := s
			r.add("img", videoapp.Element{
				Type: videoapp.ElementImage, Src: r.card.ImageKey,
				X: imgX, Y: imgY, W: imgW, H: imgH, Z: layerContent,
			})
			colX := imgX + imgW + s
			colW := cw - s - colX
			// 右列更窄：标题与正文按列宽重排。
			colLines := titleLines(r.card.Title, colW/r.fs(tBase), 2)
			if colLines == nil {
				return fmt.Errorf("template feature: title too long for the landscape text column (max 2 lines at %.0fpx)", titleSize)
			}
			colTitleH := titleSize * 1.3 * float64(len(colLines))
			var colBLines []string
			colBodyH := 0.0
			if len(bLines) > 0 {
				colBLines = titleLines(r.card.Body, colW/bodySize, 6)
				if colBLines == nil {
					return fmt.Errorf("template feature: body too long for the landscape text column (max 6 lines at %.0fpx)", bodySize)
				}
				colBodyH = bodySize * 1.5 * float64(len(colBLines))
			}
			colH := colTitleH
			if colBodyH > 0 {
				colH += 48 + colBodyH
			}
			colY := evenUp((ch - colH) / 2)
			r.text("title", strings.Join(colLines, "\n"), r.th.FG, titleSize,
				colX, colY, colW, evenUp(colTitleH), layerContent)
			if len(colBLines) > 0 {
				r.text("body", strings.Join(colBLines, "\n"), r.th.Muted, bodySize,
					colX, evenUp(colY+colTitleH+48), colW, evenUp(colBodyH), layerContent)
			}
			return nil
		}
		// 图在上半区：安全区内 888×760。src 透传 Card.ImageKey
		//（video/<workspace>/ 前缀；IR 校验拒绝绝对 URL，模板不加工）。
		imgW, imgH := 888.0, 760.0
		imgX := evenUp((cw - imgW) / 2)
		imgY := evenUp(s + 40)
		r.add("img", videoapp.Element{
			Type: videoapp.ElementImage, Src: r.card.ImageKey,
			X: imgX, Y: imgY, W: imgW, H: imgH, Z: layerContent,
		})
		textY := evenUp(imgY + imgH + 64)
		r.text("title", strings.Join(tLines, "\n"), r.th.FG, titleSize,
			s, textY, titleW, evenUp(titleH), layerContent)
		if len(bLines) > 0 {
			r.text("body", strings.Join(bLines, "\n"), r.th.Muted, bodySize,
				s, evenUp(textY+titleH+28), titleW, evenUp(bodyH), layerContent)
		}
		return nil
	}

	// 无图：全文字垂直居中。
	blockH := titleH
	if bodyH > 0 {
		blockH += 48 + bodyH
	}
	y := evenUp((ch - blockH) / 2)
	r.text("title", strings.Join(tLines, "\n"), r.th.FG, titleSize,
		s, y, titleW, evenUp(titleH), layerContent)
	if len(bLines) > 0 {
		r.text("body", strings.Join(bLines, "\n"), r.th.Muted, bodySize,
			s, evenUp(y+titleH+48), titleW, evenUp(bodyH), layerContent)
	}
	return nil
}

// chart 数据卡：标题 + 3-6 根竖柱（高度 ∝ Values 归一化，柱色 accent，
// 柱顶数值 + 柱底类目标签），右上角「idx/total」序号。值全 0 / 超 6 根报错。
func (r *renderer) chart() error {
	if strings.TrimSpace(r.card.Title) == "" {
		return fmt.Errorf("template chart: title is required")
	}
	n := len(r.card.Items)
	if n < 3 || n > 6 {
		return fmt.Errorf("template chart: %d bars out of range [3, 6]", n)
	}
	values := r.card.Values
	if len(values) == 0 {
		// 契约可选路径：Body 存 "标签:值,标签:值"。
		var err error
		values, err = parseValues(r.card.Body, n)
		if err != nil {
			return err
		}
	}
	if len(values) != n {
		return fmt.Errorf("template chart: %d values for %d labels", len(values), n)
	}
	max := 0.0
	for _, v := range values {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return fmt.Errorf("template chart: value %v is not a finite number", v)
		}
		if v < 0 {
			return fmt.Errorf("template chart: negative value %v", v)
		}
		if v > max {
			max = v
		}
	}
	if max <= 0 {
		return fmt.Errorf("template chart: all values are zero (or empty)")
	}

	cw := float64(r.t.CanvasW)
	ch := float64(r.t.CanvasH)
	s := float64(r.t.SafeMargin)
	r.shape("bg", r.th.BG, 0, 0, cw, ch, layerBG)

	// 右上角序号 idx/total。
	idxSize := r.fs(30)
	r.text("idx", fmt.Sprintf("%d/%d", r.idx, r.total), r.th.Muted, idxSize,
		cw-s-160, s, 160, evenUp(idxSize*1.2), layerContent)

	// 标题（给右上角序号留出 180px）。字号自适应 64 → 52 → 44。
	titleW := cw - 2*s
	var tLines []string
	tBase := 0.0
	for _, cand := range []float64{baseSectionTitle, 52, 44} {
		tBase = cand
		tLines = titleLines(r.card.Title, (titleW-180)/r.fs(cand), 2)
		if tLines != nil {
			break
		}
	}
	if tLines == nil {
		return fmt.Errorf("template chart: title too long (max 2 lines even at %.0fpx)", r.fs(tBase))
	}
	titleSize := r.fs(tBase)
	titleH := titleSize * 1.3 * float64(len(tLines))
	r.text("title", strings.Join(tLines, "\n"), r.th.FG, titleSize,
		s, r.vhAt(150), titleW, evenUp(titleH), layerContent)

	// 柱区：竖版垂直 [460, 1560]，按画布高度等比缩放；柱高按归一化值绘制。
	// 整行居中（不从左缘累加）：
	// evenUp 的取整膨胀由居中吸收，末柱右缘不越过安全区。
	areaTop, areaBottom := r.vh(460), r.vh(1560)
	labelSize := r.fs(baseChartLabel)
	valueSize := r.fs(baseChartValue)
	const (
		gap = 40.0
		// lblBoxMin is the floor for the label box under each bar; it grows
		// with the bar (see lblBox below) so wide bars get room for their
		// labels. At 128 fixed, four 214px bars each carried a label box
		// narrower than half the bar and "不用找素材" truncated to "不用找…".
		lblBoxMin = 128.0
	)
	avail := cw - 2*s
	// 向下取偶（不是向上）：保证 rowW = barW*n + gap*(n-1) <= avail，
	// 末柱右缘不越过安全区；行内再居中吸收余量。
	barW := math.Floor((avail-gap*float64(n-1))/float64(n)/2) * 2
	rowW := barW*float64(n) + gap*float64(n-1)
	x0 := evenUp(s + (avail-rowW)/2)
	// Each label box is as wide as the bar plus half the gap on either side,
	// so a label may use the full bar width without touching its neighbour.
	// The first and last boxes would then stick out past the safe margin by
	// gap/2 (rowW is centred, often flush with the margin), so each box is
	// additionally capped at twice its centre's distance to the nearer
	// margin — still centred on the bar, never past the edge. evenUp keeps
	// every box even like the rest of this layout.
	lblWant := evenUp(math.Max(lblBoxMin, barW+gap))
	for i := 0; i < n; i++ {
		x := x0 + float64(i)*(barW+gap)
		cx := x + barW/2
		lblBox := lblWant
		if room := 2 * math.Min(cx-s, s+avail-cx); room < lblBox {
			lblBox = evenUp(math.Floor(room/2) * 2)
		}
		h := (values[i] / max) * (areaBottom - areaTop)
		if h < 8 {
			h = 8 // 非零最小可见高度
		}
		barY := evenUp(areaBottom - evenUp(h))
		r.shape(fmt.Sprintf("bar_%d", i+1), r.th.Accent, evenUp(x), barY, barW, evenUp(h), layerAccent)
		// 柱底类目标签（FG），单行超宽截断加省略号。
		lbl := r.card.Items[i]
		if visW(lbl, labelSize) > lblBox {
			lbl = truncateToWidth(lbl, labelSize, lblBox)
		}
		r.text(fmt.Sprintf("label_%d", i+1), lbl, r.th.FG, labelSize,
			evenUp(cx-lblBox/2), evenUp(areaBottom+24), lblBox, evenUp(labelSize*1.3), layerContent)
		// 柱顶数值（accent），柱顶上方留 valueSize*1.3+16 高度。 The value
		// box gets the SAME safe-margin room cap as lblBox; when that still
		// clips a long number it is truncated to width instead of pushing
		// the element past the safe margin (which failed the whole layout).
		val := fmt.Sprintf("%g", values[i])
		valBox := math.Max(lblBox, evenUp(visW(val, valueSize)+16))
		if room := 2 * math.Min(cx-s, s+avail-cx); room < valBox {
			valBox = evenUp(math.Floor(room/2) * 2)
		}
		if visW(val, valueSize) > valBox {
			val = truncateToWidth(val, valueSize, valBox)
		}
		r.text(fmt.Sprintf("value_%d", i+1), val, r.th.Accent, valueSize,
			evenUp(cx-valBox/2), evenUp(barY-valueSize*1.3-16), valBox, evenUp(valueSize*1.3), layerContent)
	}
	return nil
}

// parseValues 解析 "标签:值,标签:值"（Body 存数值时的契约形式）。
func parseValues(body string, want int) ([]float64, error) {
	if strings.TrimSpace(body) == "" {
		return nil, fmt.Errorf("template chart: provide Values or Body as \"label:value,...\"")
	}
	var out []float64
	for _, part := range strings.Split(body, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		kv := splitLabelValue(part)
		if len(kv) != 2 {
			return nil, fmt.Errorf("template chart: body segment %q is not \"label:value\"", part)
		}
		v, ok := parseChartValue(kv[1])
		if !ok {
			return nil, fmt.Errorf("template chart: value %q is not a number", strings.TrimSpace(kv[1]))
		}
		out = append(out, v)
	}
	if len(out) != want {
		return nil, fmt.Errorf("template chart: body carries %d values, want %d", len(out), want)
	}
	return out, nil
}

// quote 引言卡：大引号装饰 + 引言大字居中（Body）+ muted 署名（Title 当署名用）。
func (r *renderer) quote() error {
	if strings.TrimSpace(r.card.Body) == "" {
		return fmt.Errorf("template quote: body (quote text) is required")
	}
	cw := float64(r.t.CanvasW)
	ch := float64(r.t.CanvasH)
	s := float64(r.t.SafeMargin)
	r.shape("bg", r.th.BG, 0, 0, cw, ch, layerBG)

	quoteSize := r.fs(baseQuote)
	quoteW := cw - 2*s
	lines := titleLines(r.card.Body, quoteW/quoteSize, maxQuoteLines)
	if lines == nil {
		return fmt.Errorf("template quote: quote too long (max %d lines at %.0fpx)", maxQuoteLines, quoteSize)
	}
	quoteH := evenUp(quoteSize * 1.5 * float64(len(lines)))

	markSize := r.fs(baseQuoteMark)
	markH := evenUp(markSize * 0.7)
	sigSize := r.fs(baseSignature)
	var sigLines []string
	var sigH float64
	if strings.TrimSpace(r.card.Title) != "" {
		sigLines = titleLines(r.card.Title, quoteW/sigSize, 2)
		if sigLines == nil {
			return fmt.Errorf("template quote: signature too long (max 2 lines at %.0fpx)", sigSize)
		}
		sigH = evenUp(sigSize * 1.4 * float64(len(sigLines)))
	}

	// 垂直排布：装饰引号 → 引言 → 署名，整块画布垂直居中。
	blockH := markH + 24 + quoteH
	if sigH > 0 {
		blockH += 48 + sigH
	}
	y := evenUp((ch - blockH) / 2)

	r.text("mark", "\u201C", r.th.Accent, markSize,
		s, y, 200, markH, layerAccent)

	quoteY := evenUp(y + markH + 24)
	r.text("quote", strings.Join(lines, "\n"), r.th.FG, quoteSize,
		s, quoteY, quoteW, quoteH, layerContent)

	if sigH > 0 {
		r.text("signature", strings.Join(sigLines, "\n"), r.th.Muted, sigSize,
			s, evenUp(quoteY+quoteH+48), quoteW, sigH, layerContent)
	}
	return nil
}

// endcard 关注卡：标题 + accent 实心圆角框包 CTA 文案（Body）。
// CTA 文字与色块同为 layerAccent（20）：切片内文档序保证文字画在色块之上，
// 不引入 IR 之外的第四层；文字色取 BG，强调色块上必然可读。
// Title 与 Body 同文（单行尾段的标题回填路径，freefilm P1-4）时只画
// CTA——同一句话出现两遍（标题一遍、CTA 框一遍）不是版式，是复读。
func (r *renderer) endcard() error {
	if strings.TrimSpace(r.card.Title) == "" {
		return fmt.Errorf("template endcard: title is required")
	}
	if strings.TrimSpace(r.card.Body) == "" {
		return fmt.Errorf("template endcard: body (CTA text) is required")
	}
	dupTitle := strings.TrimSpace(r.card.Title) == strings.TrimSpace(r.card.Body)
	cw := float64(r.t.CanvasW)
	ch := float64(r.t.CanvasH)
	s := float64(r.t.SafeMargin)
	r.shape("bg", r.th.BG, 0, 0, cw, ch, layerBG)

	// 标题居中偏上。字号自适应 64 → 52 → 44。同文回填路径只画 CTA。
	titleW := cw - 2*s
	var lines []string
	tBase := 0.0
	if !dupTitle {
		for _, cand := range []float64{baseSectionTitle, 52, 44} {
			tBase = cand
			lines = titleLines(r.card.Title, titleW/r.fs(cand), 2)
			if lines != nil {
				break
			}
		}
		if lines == nil {
			return fmt.Errorf("template endcard: title too long (max 2 lines even at %.0fpx)", r.fs(tBase))
		}
		titleSize := r.fs(tBase)
		titleH := titleSize * 1.3 * float64(len(lines))
		titleY := evenUp(ch*0.36 - titleH/2)
		r.text("title", strings.Join(lines, "\n"), r.th.FG, titleSize,
			s, titleY, titleW, evenUp(titleH), layerContent)
	}

	// accent 实心圆角框（投影端固定 8px 圆角）包 CTA 文案。
	// CTA 文案在框内水平居中：IR 的 text 元素没有对齐字段（左对齐是默认），
	// 居中只能靠量宽定位（runeWidth——字体实测模型）并留内边距；放不下时
	// 逐级缩字号，仍放不下截断加省略号。（2026-12-05 视觉评审：文案曾贴着
	// 色块左缘起排，没有任何内边距。）作者显式给出行分隔时按最多两行预换行、
	// 色块随换行高度增长，避免长文溢出单行高度的框（HEAD 包裹修复与居中
	// 修复的合流：单行走缩字号/截断，多行走预换行 + 增高）。
	const ctaPad = 48.0
	const maxCTALines = 2
	const boxW = 600.0
	innerW := boxW - 2*ctaPad
	ctaSize := r.fs(baseCTA)
	var ctaLines []string
	var ctaText string
	if strings.Contains(r.card.Body, "\n") {
		for _, cand := range []float64{baseCTA, 40, 32} {
			ctaSize = r.fs(cand)
			ctaLines = titleLines(r.card.Body, innerW/ctaSize, maxCTALines)
			if ctaLines != nil {
				break
			}
		}
		if ctaLines == nil {
			ctaText = truncateToWidth(strings.Join(strings.Fields(r.card.Body), " "), ctaSize, innerW)
			ctaLines = []string{ctaText}
		} else {
			ctaText = strings.Join(ctaLines, "\n")
		}
	} else {
		ctaText = strings.TrimSpace(r.card.Body)
		for _, cand := range []float64{baseCTA, 40, 32} {
			ctaSize = r.fs(cand)
			if visW(ctaText, ctaSize) <= innerW {
				break
			}
		}
		if visW(ctaText, ctaSize) > innerW {
			ctaText = truncateToWidth(ctaText, ctaSize, innerW)
		}
		ctaLines = []string{ctaText}
	}
	ctaH := evenUp(ctaSize * 1.3 * float64(len(ctaLines)))
	boxH := evenUp(ctaH + 2*ctaPad)
	if boxH < 180 {
		boxH = 180
	}
	boxX := evenUp((cw - boxW) / 2)
	boxY := evenUp(ch * 0.60)
	if boxY+boxH > ch-s {
		boxY = evenUp(ch - s - boxH)
	}
	if boxY < s {
		return fmt.Errorf("template endcard: CTA box overflows the safe area")
	}
	r.shape("cta_box", r.th.Accent, boxX, boxY, boxW, boxH, layerAccent)
	// Center the emitted text block horizontally inside the box (single line:
	// measured glyph width; wrapped lines: the widest line).
	textW := math.Max(visW(ctaLines[0], ctaSize), 1)
	for _, ln := range ctaLines[1:] {
		if w := visW(ln, ctaSize); w > textW {
			textW = w
		}
	}
	if textW > innerW {
		textW = innerW
	}
	ctaW := evenUp(textW)
	ctaX := evenUp(boxX + (boxW-ctaW)/2)
	ctaY := evenUp(boxY + (boxH-ctaH)/2)
	r.text("cta_text", ctaText, r.th.BG, ctaSize, ctaX, ctaY, ctaW, ctaH, layerAccent)
	return nil
}

// splitLabelValue splits "label:value" accepting both ASCII ':' and the
// full-width Chinese colon '：'.
func splitLabelValue(s string) []string {
	for i, r := range s {
		if r == ':' || r == '：' {
			return []string{s[:i], s[i+len(string(r)):]}
		}
	}
	return []string{s}
}

// parseChartValue parses the WHOLE trimmed string as a finite number (Sscanf
// partially matched "12abc" as 12 and accepted NaN/+Inf).
func parseChartValue(raw string) (float64, bool) {
	v, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || math.Abs(v) > 1e15 {
		return 0, false
	}
	return v, true
}

// visW 估算一行文本的视觉宽度（runeWidth 逐字累加，单位：px）。
func visW(s string, fontSize float64) float64 {
	w := 0.0
	for _, ru := range s {
		w += runeWidth(ru)
	}
	return w * fontSize
}

// truncateToWidth 按视觉宽度截断并加省略号（… 记 1 字宽）。
func truncateToWidth(s string, fontSize, maxW float64) string {
	const ell = "…"
	runes := []rune(s)
	for n := len(runes); n > 0; n-- {
		cand := string(runes[:n]) + ell
		if visW(cand, fontSize) <= maxW {
			return cand
		}
	}
	return ell
}
