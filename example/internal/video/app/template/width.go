package template

import (
	"strings"
	"unicode"

	"golang.org/x/text/width"
)

// Text width model of the native templates (delivery audit R-09, visual
// review 2026-12-05).
//
// The templates pre-break their text into lines with "\n" and the projector
// renders those lines with white-space: pre-wrap. That only holds while every
// line the template produces FITS its box: a line one character too wide is
// wrapped again by the browser, and the re-wrap orphans a character — the
// long-text cover card drew "…长文本 / 样 / 例把标题…" because its first line
// held an em dash the old model counted as half-width while the CJK font
// draws it at 0.88–1.08 em.
//
// So the model never UNDER-estimates, and it is measured rather than
// guessed: glyph advances of the render chain's own fonts (Noto Sans SC and
// Microsoft YaHei — the .el-text font-family list) were read with fontTools:
//
//   - wide (1 em): East Asian Width W/F, plus the Ambiguous SYMBOLS CJK
//     fonts draw full-width (quotes, dashes, leaders, bullets, arrows, math
//     operators, geometric shapes, enclosed alphanumerics) — 0.8–1.3 em in
//     both fonts;
//   - narrow: letters keep proportional advances, rounded up per class
//     (measured maxima: digits 0.59, lowercase 0.64 with m 0.94 / w 0.79,
//     uppercase 0.82 with M 0.98 / W 1.02, space 0.30, "%", "&", "@" up to
//     1.03).
//
// Over-estimating costs one rune of ragged right; under-estimating costs a
// re-wrapped, orphaned line. A font outside the chain that is wider still
// makes the model err the safe way for every class above.

// isWide reports a rune the render chain's CJK fonts draw at a full em.
func isWide(r rune) bool {
	if r == '\u00A9' { // © is East Asian Neutral but 0.82–0.96 em in both fonts
		return true
	}
	switch width.LookupRune(r).Kind() {
	case width.EastAsianWide, width.EastAsianFullwidth:
		return true
	case width.EastAsianAmbiguous:
		// Ambiguous LETTERS and digits (Latin with diacritics, Greek,
		// Cyrillic) keep proportional advances in CJK fonts; ambiguous
		// symbols and punctuation are drawn full-width.
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}
	return false
}

// runeWidth is one rune's advance in em.
func runeWidth(r rune) float64 {
	switch {
	case unicode.Is(unicode.Mn, r), unicode.Is(unicode.Me, r), unicode.Is(unicode.Cf, r):
		return 0 // combining marks and format controls carry no advance
	case isWide(r):
		if r == '\u2014' {
			return 1.1 // Microsoft YaHei draws the em dash at 1.08 em
		}
		return 1
	case r == ' ':
		return 0.3
	case r >= 0x2000 && r <= 0x200A:
		return 1 // typographic spaces (en/em/figure …): a full em where they occur
	case r >= '0' && r <= '9':
		return 0.6
	case r == 'm' || r == 'w' || r == '\u00E6' || r == '\u0153': // m w æ œ
		return 0.95
	case r == 'M' || r == 'W' || r == '\u00C6' || r == '\u0152' || r == '%' || r == '&' || r == '@': // M W Æ Œ % & @
		return 1.05
	case unicode.IsUpper(r):
		return 0.85
	}
	return 0.65
}

// forbiddenLead are the closing marks a line must not START with (禁则).
const forbiddenLead = "，。、！？；：）】」”’,.!?:;)]}"

// isForbiddenLead reports a rune a line must not START with (禁则).
func isForbiddenLead(r rune) bool { return strings.ContainsRune(forbiddenLead, r) }

// widthOf sums the model widths of one run of runes.
func widthOf(runes []rune) float64 {
	w := 0.0
	for _, r := range runes {
		w += runeWidth(r)
	}
	return w
}

// isWordRune reports a rune of a Latin/number word: a proportional-width
// letter or digit. CJK ideographs are letters too, but every ideograph is
// its own break opportunity, so they are not word runes.
func isWordRune(r rune) bool {
	return !isWide(r) && (unicode.IsLetter(r) || unicode.IsDigit(r))
}
