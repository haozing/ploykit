package template

import (
	"math"
	"strings"
	"testing"
	"testing/quick"

	videoapp "myproduct/internal/video/app"
)

// The width model (delivery audit R-09, visual review 2026-12-05): a line
// the template emits must fit its box, or the browser wraps it again and
// orphans a character. These tests pin the model against glyph advances
// MEASURED on the render chain's own fonts with fontTools — Noto Sans SC VF
// and Microsoft YaHei, the two faces .el-text resolves to on the render
// hosts (a rune absent from a font reads 0 and is covered by the other).

var measuredAdvances = map[rune][2]float64{ // rune → {Noto Sans SC, Microsoft YaHei}
	// CJK ideograph and full-width punctuation
	'\u4E00': {1.0, 1.0},
	'\uFF0C': {1.0, 1.0},
	'\u3001': {1.0, 1.0},
	'\uFF08': {1.0, 1.0},
	'\uFF01': {1.0, 1.0},
	// General Punctuation
	'\u2014': {0.881, 1.08},
	'\u2015': {1.0, 0.448},
	'\u2018': {1.0, 1.0},
	'\u2019': {1.0, 1.0},
	'\u201C': {1.0, 1.0},
	'\u201D': {1.0, 1.0},
	'\u2026': {1.0, 0.813},
	'\u2025': {1.0, 0.481},
	'\u2022': {1.0, 0.439},
	'\u00B7': {1.0, 0.241},
	// Latin-1 symbols
	'\u00B1': {1.0, 0.742},
	'\u00D7': {1.0, 0.742},
	'\u00F7': {1.0, 0.742},
	'\u00A7': {1.0, 0.488},
	'\u00A9': {0.815, 0.959},
	'\u00AE': {0.433, 0.959},
	// arrows / math / shapes
	'\u2192': {1.0, 1.0},
	'\u2190': {1.0, 1.0},
	'\u221E': {1.0, 0.882},
	'\u2264': {1.0, 0.742},
	'\u221A': {1.0, 0.702},
	'\u2208': {1.0, 1.0},
	'\u2605': {1.0, 0.816},
	'\u25CF': {1.0, 0.652},
	'\u2713': {0.644, 0},
	// space and digits
	'\u0020': {0.22, 0.296},
	'0':      {0.521, 0.586},
	'7':      {0.521, 0.586},
	// uppercase
	'A':      {0.574, 0.704},
	'G':      {0.661, 0.744},
	'I':      {0.257, 0.294},
	'M':      {0.77, 0.977},
	'N':      {0.696, 0.813},
	'O':      {0.714, 0.815},
	'Q':      {0.714, 0.815},
	'W':      {0.842, 1.018},
	'\u00C6': {0.885, 0.938},
	// lowercase
	'a':      {0.536, 0.553},
	'e':      {0.527, 0.567},
	'i':      {0.245, 0.266},
	'm':      {0.889, 0.937},
	'o':      {0.586, 0.636},
	'w':      {0.742, 0.79},
	'\u00E6': {0.863, 0.898},
	// ASCII punctuation
	'%': {0.88, 0.89},
	'&': {0.621, 0.87},
	'@': {0.885, 1.031},
	'-': {0.324, 0.433},
	':': {0.231, 0.241},
	'.': {0.231, 0.241},
	',': {0.231, 0.241},
	// accented Latin letters
	'\u00E9': {0.527, 0.567},
	'\u00F1': {0.58, 0.616},
	'\u0301': {0, 0}, // COMBINING ACUTE ACCENT
}

// realWidthOf sums the measured advances of a string in one font.
func realWidthOf(s string, font int) float64 {
	w := 0.0
	for _, r := range s {
		w += measuredAdvances[r][font]
	}
	return w
}

// TestRuneWidth_NeverUnderEstimatesMeasuredFonts: for every measured glyph,
// the model's estimate is at least the real advance in BOTH fonts.
func TestRuneWidth_NeverUnderEstimatesMeasuredFonts(t *testing.T) {
	for r, adv := range measuredAdvances {
		if got := runeWidth(r); got+1e-9 < adv[0] || got+1e-9 < adv[1] {
			t.Errorf("U+%04X %q: model %.3f em under-estimates a real advance (noto %.3f, msyh %.3f)",
				r, r, got, adv[0], adv[1])
		}
	}
}

// TestRuneWidth_Table pins the classes the model sorts runes into.
func TestRuneWidth_Table(t *testing.T) {
	cases := []struct {
		r    rune
		want float64
		why  string
	}{
		{'\u2014', 1.1, "em dash is full-width in CJK fonts, 1.08 em in Microsoft YaHei (it was counted 0.5 — the orphan cause)"},
		{'\u2026', 1, "ellipsis is full-width"},
		{'\u201C', 1, "curly quotes are full-width"},
		{'\u2192', 1, "arrows are full-width in CJK fonts"},
		{'\u2460', 1, "enclosed alphanumerics are full-width"},
		{'\u00E9', 0.65, "an accented Latin letter stays proportional"},
		{'m', 0.95, "m is the widest lowercase letter"},
		{'G', 0.85, "uppercase letters round up to the measured maximum"},
		{'o', 0.65, "lowercase letters"},
		{'7', 0.6, "digits"},
		{' ', 0.3, "space"},
		{'\u0301', 0, "combining marks carry no advance"},
	}
	for _, c := range cases {
		if got := runeWidth(c.r); got != c.want {
			t.Errorf("U+%04X: got %.3f want %.3f (%s)", c.r, got, c.want, c.why)
		}
	}
}

// TestTitleLines_EveryLineFitsItsBox: for arbitrary text over the measured
// alphabet, every emitted line fits maxChars under the real advances of both
// fonts — so the browser never re-wraps a template line (the orphan
// mechanism). A single-rune line is exempt: one rune wider than the whole
// line has nowhere else to go.
func TestTitleLines_EveryLineFitsItsBox(t *testing.T) {
	alphabet := make([]rune, 0, len(measuredAdvances))
	for r := range measuredAdvances {
		if r != '\u0301' { // a lone combining mark is not text
			alphabet = append(alphabet, r)
		}
	}
	check := func(seed int64) bool {
		x := uint64(seed)*6364136223846793005 + 1442695040888963407
		next := func(n int) int {
			x = x*6364136223846793005 + 1442695040888963407
			return int(x>>33) % n
		}
		maxChars := 4 + float64(next(15))
		var b strings.Builder
		for i, n := 0, next(40)+1; i < n; i++ {
			b.WriteRune(alphabet[next(len(alphabet))])
		}
		lines := titleLines(b.String(), maxChars, 1<<20)
		if strings.TrimSpace(b.String()) == "" {
			return lines == nil // the contract: whitespace-only text has no lines
		}
		if strings.Join(lines, "") != b.String() {
			t.Logf("text lost or changed: %q -> %q", b.String(), lines)
			return false
		}
		for _, line := range lines {
			// What may exceed the box without being a defect: a line-end
			// space (pre-wrap hangs it) and closing marks that have nowhere
			// else to go (a lone rune followed by a run of marks — the
			// browser's own kinsoku then carries a character down with them).
			// Everything else on the line must fit.
			fit := strings.TrimSuffix(line, " ")
			for r := []rune(fit); len(r) > 0 && isForbiddenLead(r[len(r)-1]); r = r[:len(r)-1] {
				fit = string(r[:len(r)-1])
			}
			if len([]rune(fit)) <= 1 {
				continue
			}
			if w := realWidthOf(fit, 0); w > maxChars+1e-9 {
				t.Logf("noto: line %q is %.3f em for a %.0f em box (text %q)", line, w, maxChars, b.String())
				return false
			}
			if w := realWidthOf(fit, 1); w > maxChars+1e-9 {
				t.Logf("msyh: line %q is %.3f em for a %.0f em box (text %q)", line, w, maxChars, b.String())
				return false
			}
		}
		for i := 1; i < len(lines); i++ {
			prev := []rune(lines[i-1])
			cur := []rune(lines[i])
			if len(prev) == 0 || len(cur) == 0 {
				t.Logf("empty line in %q", lines)
				return false
			}
			if isWordRune(prev[len(prev)-1]) && isWordRune(cur[0]) {
				// Sanctioned only when the word cannot move down whole: the
				// word plus the closing marks that must follow it is wider
				// than the line — it has to break somewhere.
				text := []rune(b.String())
				pos := 0
				for j := 0; j < i; j++ {
					pos += len([]rune(lines[j]))
				}
				lo, hi := pos, pos
				for lo > 0 && isWordRune(text[lo-1]) {
					lo--
				}
				for hi < len(text) && isWordRune(text[hi]) {
					hi++
				}
				for hi < len(text) && isForbiddenLead(text[hi]) {
					hi++
				}
				var word float64
				for _, r := range text[lo:hi] {
					word += runeWidth(r)
				}
				if word <= maxChars+1e-9 {
					t.Logf("a Latin word is split: %q", lines)
					return false
				}
			}
			if isForbiddenLead(cur[0]) {
				// Only a SEGMENT that itself begins with a closing mark may
				// leave one at a line start — there are no segments here.
				t.Logf("a line starts with a closing mark: %q", lines)
				return false
			}
		}
		return true
	}
	if err := quick.Check(func(seed int64) bool { return check(seed) }, &quick.Config{MaxCount: 5000}); err != nil {
		t.Fatal(err)
	}
}

// TestTitleLines_NeverSplitsALatinWord: the break before "o" in "Go" moves
// the whole word down (the old wrapper emitted "…检验 G" / "o 模板…").
func TestTitleLines_NeverSplitsALatinWord(t *testing.T) {
	got := titleLines("用于检验 Go 模板车道的排版上限", 5.5, 10)
	want := []string{"用于检验 ", "Go 模板车", "道的排版上", "限"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("got %q want %q", got, want)
	}
}

// TestTitleLines_AWordLongerThanTheLineStillBreaks: one unbreakable token
// wider than the box cannot stall the wrapper.
func TestTitleLines_AWordLongerThanTheLineStillBreaks(t *testing.T) {
	got := titleLines("abcdefghijklmno", 4, 10)
	if len(got) < 3 || strings.Join(got, "") != "abcdefghijklmno" {
		t.Fatalf("a token wider than the line must still be cut and lose nothing: %q", got)
	}
}

// TestTitleLines_KinsokuPushesTheMarkDown: a line must not start with a
// closing mark — the character before it moves down WITH it, and the line it
// left does not overflow (the old pull-back let the previous line overflow,
// which the browser then re-wrapped).
func TestTitleLines_KinsokuPushesTheMarkDown(t *testing.T) {
	// 6 em of text for a 6 em box: "一二三四五，" is exactly full, so "六"
	// would start the next line and "，" follow it — "六，" go down together
	// and the rest fits behind them.
	got := titleLines("一二三四五六，七八九十", 6, 10)
	want := []string{"一二三四五", "六，七八九十"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("got %q want %q", got, want)
	}
	for i := 1; i < len(got); i++ {
		if isForbiddenLead([]rune(got[i])[0]) {
			t.Fatalf("line %d starts with a closing mark: %q", i, got)
		}
	}
}

// TestTitleLines_CoverLongTextIsTheRegression: the shipped long-text cover
// subtitle at the cover's real 760px / 40px box. Before the fix its first
// line was 25 real em in a 19 em box and drew "…长文本 / 样 / 例把标题…".
func TestTitleLines_CoverLongTextIsTheRegression(t *testing.T) {
	const sub = "副标题承载完整说明——本原生卡的长文本样例把标题与说明文字同时放大，用于检验 Go 模板车道的排版上限与降级表现。"
	const box = 19.0
	lines := titleLines(sub, box, 4)
	if lines == nil {
		t.Fatal("the long-text subtitle must fit four lines")
	}
	for font, name := range []string{"Noto Sans SC", "Microsoft YaHei"} {
		for _, line := range lines {
			// A line-end space hangs under pre-wrap: it takes no room.
			line = strings.TrimSuffix(line, " ")
			// Unmeasured CJK ideographs are 1 em in both fonts (verified on '一').
			real := 0.0
			for _, r := range line {
				if adv, ok := measuredAdvances[r]; ok && (adv[0] != 0 || adv[1] != 0) {
					real += adv[font]
				} else {
					real += 1
				}
			}
			if real > box {
				t.Fatalf("%s: line %q is %.2f real em for a %.0f em box — the browser would wrap it again", name, line, real, box)
			}
		}
	}
	for i := 1; i < len(lines); i++ {
		prev := []rune(lines[i-1])
		if isWordRune(prev[len(prev)-1]) && isWordRune([]rune(lines[i])[0]) {
			t.Fatalf("a Latin word is split: %q", lines)
		}
	}
}

// TestEndcard_CTATextIsCenteredInsideItsBox (2026-12-05 visual review): the
// CTA used to start flush at the accent box's left edge — no padding, no
// centering. It now sits centered with padding, shrinks for a long text and
// never leaves the box.
func TestEndcard_CTATextIsCenteredInsideItsBox(t *testing.T) {
	tpl, _ := Get("endcard")
	ink, _ := GetTheme("ink")
	for _, body := range []string{
		"关注频道",
		"Subscribe Now", // Latin: the estimate runs wide, the center must not drift far
		"一个长到必须缩字号才能放进色块的行动号召文案",                  // shrinks, then stays inside
		"放不下的超长行动号召文案放不下的超长行动号召文案放不下的超长行动号召文案放不下", // truncates
	} {
		elems, err := Apply(tpl, ink, Card{Role: "endcard", Title: "谢谢观看", Body: body}, 1, 1, [2]int{0, 90})
		if err != nil {
			t.Fatalf("body %q: %v", body, err)
		}
		var box, text *videoapp.Element
		for i := range elems {
			switch {
			case strings.HasSuffix(elems[i].ID, "_cta_box"):
				box = &elems[i]
			case strings.HasSuffix(elems[i].ID, "_cta_text"):
				text = &elems[i]
			}
		}
		if box == nil || text == nil {
			t.Fatalf("body %q: cta box/text missing", body)
		}
		if text.X < box.X+8 || text.X+text.W > box.X+box.W-8 {
			t.Fatalf("body %q: CTA text [%v,%v] leaves the box [%v,%v] without padding", body, text.X, text.X+text.W, box.X, box.X+box.W)
		}
		center := text.X + text.W/2
		want := box.X + box.W/2
		if math.Abs(center-want) > 24 { // the estimate over-shoots Latin; CJK is exact
			t.Fatalf("body %q: CTA text center %.1f is not the box center %.1f", body, center, want)
		}
		if !strings.HasSuffix(text.Text, "…") && visW(text.Text, text.FontSize) > box.W-16 {
			t.Fatalf("body %q: CTA text %q is wider than its box", body, text.Text)
		}
	}
}
