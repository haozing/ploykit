package tovideo

// The native compile consumes the caller's StyleProfile, not only its name
// (delivery audit r3, T3-05 — reproduced by the audit: a text-color token
// changed the variant hash and nothing in the artifact). The precedence is:
// the built-in theme for style.name supplies defaults; the profile's visual
// and typography tokens override them; the template's own element fields (the
// most specific layer) are never rewritten. Font size re-derives through the
// theme's scale — and the line-breaking capacity follows the RENDERED size,
// so a type scale re-measures instead of overflowing its own lines.

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	videoapp "myproduct/internal/video/app"
)

// tokenStyle is nativeStyle (theme key in Style.Name) with the profile's
// visual and typography tokens filled in.
func tokenStyle() videoapp.StyleProfile {
	return videoapp.StyleProfile{
		Name: "ink", Version: "1",
		Visual: videoapp.VisualTokens{
			Background: "#010203", Text: "#F1F2F3", Accent: "#12AB34",
			Muted: "#8899AA", Surface: "#FFFFFF", Stroke: "#D6D3CD",
		},
		Typography: videoapp.TypographyTokens{Family: "Noto Sans SC Sub", Weight: "700", Scale: 1, LineHeight: 1.35},
		Layout:     videoapp.LayoutTokens{SafeMargin: 96, Gap: 24},
	}
}

// nativeInputsWithTitle rebuilds the native wire document with another title.
func nativeInputsWithTitle(templateKey, title string) json.RawMessage {
	raw, err := json.Marshal(map[string]any{
		"kind":        "native",
		"templateKey": templateKey,
		"card": map[string]any{
			"role":  templateKey,
			"title": title,
			"body":  "副标题说明文字",
		},
		"fps": 30,
	})
	if err != nil {
		panic(err)
	}
	return raw
}

func compileNativeIR(t *testing.T, src videoapp.ComponentSource, style videoapp.StyleProfile) (videoapp.IR, error) {
	t.Helper()
	src.SourceHash = ""
	require.NoError(t, src.ComputeSourceHash())
	compiled, err := NewCompiler(nil, Config{}).Compile(context.Background(), src, style, videoapp.Viewport{Width: 1080, Height: 1920}, 30)
	if err != nil {
		return videoapp.IR{}, err
	}
	var ir videoapp.IR
	require.NoError(t, json.Unmarshal(compiled.IRSnapshot, &ir))
	return ir, nil
}

// nativeElementOf finds an element by its template-local name: the native
// lowering prefixes ids with the template instance (tpl_cover_01_bg).
func nativeElementOf(t *testing.T, ir videoapp.IR, name string) videoapp.Element {
	t.Helper()
	for _, el := range ir.Elements {
		if el.ID == name || strings.HasSuffix(el.ID, "_"+name) {
			return el
		}
	}
	ids := make([]string, 0, len(ir.Elements))
	for _, el := range ir.Elements {
		ids = append(ids, el.ID)
	}
	t.Fatalf("element %q not found in %d elements: %v", name, len(ir.Elements), ids)
	return videoapp.Element{}
}

func TestNativeCompileConsumesStyleProfileTokens(t *testing.T) {
	ir, err := compileNativeIR(t, nativeSource("cover"), tokenStyle())
	require.NoError(t, err)

	bg := nativeElementOf(t, ir, "bg")
	assert.Equal(t, "#010203", bg.Color, "the profile's background paints the canvas, not the built-in theme's")
	assert.NotEqual(t, "#FAF6EF", bg.Color)

	title := nativeElementOf(t, ir, "title")
	assert.Equal(t, "#F1F2F3", title.Color, "the profile's text token reaches the title")
	assert.EqualValues(t, 700, title.FontWeight, "the weight token reaches the element")
	assert.EqualValues(t, 1.35, title.LineHeight, "the line-height token reaches the element")
	assert.Empty(t, title.FontFamily, "the family token is NOT written: the width model is calibrated on the theme font chain")
	assert.EqualValues(t, 110, title.FontSize, "scale 1 keeps the template's base size")

	underline := nativeElementOf(t, ir, "underline")
	assert.Equal(t, "#12AB34", underline.Color, "the accent token reaches the underline")

	subtitle := nativeElementOf(t, ir, "subtitle")
	assert.Equal(t, "#8899AA", subtitle.Color, "the muted token reaches the subtitle")
	assert.EqualValues(t, 700, subtitle.FontWeight)

	// Every text element carries the weight/line-height tokens.
	for _, el := range ir.Elements {
		if el.Type != videoapp.ElementText {
			continue
		}
		assert.EqualValues(t, 700, el.FontWeight, "%s must carry the weight token", el.ID)
		assert.EqualValues(t, 1.35, el.LineHeight, "%s must carry the line-height token", el.ID)
	}
}

// TestNativeCompileTypeScaleReMeasures: the type scale re-derives the sizes
// AND the line-breaking capacity — the same title that fits at scale 1 is
// refused at scale 2 instead of being drawn at twice the size of the line
// breaks computed for it.
func TestNativeCompileTypeScaleReMeasures(t *testing.T) {
	longTitle := strings.Repeat("春", 19) // 24 chars fit 3 lines at 110px; 12 at 220px
	src := nativeSource("cover")
	src.Inputs = nativeInputsWithTitle("cover", longTitle)

	base, err := compileNativeIR(t, src, tokenStyle())
	require.NoError(t, err, "19 CJK glyphs fit the cover's three lines at scale 1")
	title := nativeElementOf(t, base, "title")
	assert.EqualValues(t, 110, title.FontSize)
	lines := strings.Count(title.Text, "\n") + 1
	assert.LessOrEqual(t, lines, 3)

	scaled := tokenStyle()
	scaled.Typography.Scale = 2
	_, err = compileNativeIR(t, src, scaled)
	require.Error(t, err, "at twice the size the same title cannot fit three lines")
	assert.Contains(t, err.Error(), "exceeds 3 lines")

	// A short title at scale 2 renders at twice the base size.
	short := nativeSource("cover")
	short.Inputs = nativeInputsWithTitle("cover", "春天来了")
	ir, err := compileNativeIR(t, short, scaled)
	require.NoError(t, err)
	assert.EqualValues(t, 220, nativeElementOf(t, ir, "title").FontSize, "base 110 x scale 2")
	assert.EqualValues(t, 80, nativeElementOf(t, ir, "subtitle").FontSize, "base 40 x scale 2")
}

// TestNativeCompileRefusesUnrenderableTokenComposition: a profile composition
// the projector could not render fails the compile — never a silent fallback
// to the built-in theme.
func TestNativeCompileRefusesUnrenderableTokenComposition(t *testing.T) {
	cases := map[string]struct {
		mutate func(*videoapp.StyleProfile)
		want   string
	}{
		"text equals background": {
			mutate: func(p *videoapp.StyleProfile) { p.Visual.Text = p.Visual.Background },
			want:   "contrast",
		},
		"scale outside the theme range": {
			mutate: func(p *videoapp.StyleProfile) { p.Typography.Scale = 3 },
			want:   "FontScale",
		},
		"safe margin stricter than the template bakes": {
			mutate: func(p *videoapp.StyleProfile) { p.Layout.SafeMargin = 200 },
			want:   "safe margin",
		},
		"weight that is not a CSS weight": {
			mutate: func(p *videoapp.StyleProfile) { p.Typography.Weight = "heavy" },
			want:   "100",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			style := tokenStyle()
			tc.mutate(&style)
			_, err := compileNativeIR(t, nativeSource("cover"), style)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.want)
		})
	}
}

// TestNativeCompileTokenlessProfileIsByteIdentical: a profile that names its
// theme and carries no tokens (the shape every pre-existing call uses)
// changes nothing — the overlay and the element pass are no-ops, so stored
// artifacts stay valid.
func TestNativeCompileTokenlessProfileIsByteIdentical(t *testing.T) {
	withName, err := compileNativeIR(t, nativeSource("cover"), nativeStyle())
	require.NoError(t, err)
	zero, err := compileNativeIR(t, nativeSource("cover"), videoapp.StyleProfile{Name: "midnight", Version: "1"})
	require.NoError(t, err)
	assert.Equal(t, withName, zero)

	// And the theme defaults are what they always were on this path.
	for _, el := range withName.Elements {
		if el.Type == videoapp.ElementText {
			assert.Zero(t, el.FontWeight, "no tokens: the projector's default weight")
			assert.Zero(t, el.LineHeight, "no tokens: the renderer's default line height")
		}
	}
	bg := nativeElementOf(t, withName, "bg")
	assert.Equal(t, "#0E1A2B", bg.Color, "the built-in midnight theme paints the canvas")
}
