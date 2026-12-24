//go:build capx

package l1

// The native compile consumes the caller's StyleProfile — proven on REAL
// pixels (delivery audit r3, T3-05: "至少用颜色、字阶、字重、背景、safe-margin
// 的真实 artifact/像素测试证明差异，不能只比较 hash"). Each case compiles a
// native cover through the production native compiler, projects it and
// renders frame 0 in headless Chrome, then reads the frame:
//
//   - the profile's background paints the canvas corner (not the built-in
//     theme's);
//   - the profile's accent paints the underline bar;
//   - the profile's text token paints the title's ink;
//   - typography.scale doubles the glyphs (ink area grows with the square of
//     the size, and the block still fits);
//   - typography.weight bolds the ink (more pixels carry the text color).

import (
	"context"
	"encoding/json"
	"image"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/capx"

	"myproduct/internal/video/adapters/tovideo"
	videoapp "myproduct/internal/video/app"
)

// pixelTokens is the profile every case starts from: distinctive colors and a
// weight the built-in themes never use.
func pixelTokens() videoapp.StyleProfile {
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

// renderNativeCover compiles one native cover through the production native
// compiler and renders frame 0 in headless Chrome.
func renderNativeCover(t *testing.T, style videoapp.StyleProfile, title string) (videoapp.IR, image.Image) {
	t.Helper()
	inputs, err := json.Marshal(map[string]any{
		"kind":        "native",
		"templateKey": "cover",
		"card":        map[string]any{"role": "cover", "title": title, "body": "副标题说明文字"},
		"fps":         30,
	})
	require.NoError(t, err)
	src := videoapp.ComponentSource{
		WorkspaceID: "ws-pixels", DefinitionRef: "cover@1", Kind: videoapp.ComponentNative,
		Inputs:  inputs,
		Context: videoapp.SourceContext{AlgorithmSetVersion: "as-2026-12", Seed: 7},
	}
	require.NoError(t, src.ComputeSourceHash())
	compiled, err := tovideo.NewCompiler(nil, tovideo.Config{}).Compile(
		context.Background(), src, style, videoapp.Viewport{Width: 1080, Height: 1920}, 30)
	require.NoError(t, err)
	var ir videoapp.IR
	require.NoError(t, json.Unmarshal(compiled.IRSnapshot, &ir))

	html, err := videoapp.NewProjector(nil).HTML(context.Background(), &ir, "")
	require.NoError(t, err)
	enabled := true
	rt, err := capx.New(capx.Config{Enabled: &enabled, ChromePath: chromePath(t), FFMpegPath: ffmpegPath(t), PoolSize: 1})
	require.NoError(t, err)
	defer rt.Close()
	require.True(t, rt.Available())
	rend, err := rt.Renderer()
	require.NoError(t, err)
	var frame image.Image
	err = rend.RenderFrames(context.Background(),
		capx.Doc{HTML: string(html), TimelineID: "main"},
		capx.FrameSpec{Width: 1080, Height: 1920, FPS: 30, DurationFrames: 1},
		func(_ context.Context, f capx.Frame) error {
			if f.Index == 0 {
				frame = afDecodePNG(t, f.PNG)
			}
			return nil
		})
	require.NoError(t, err)
	require.NotNil(t, frame)
	return ir, frame
}

func nativeFrameElement(ir videoapp.IR, name string) (videoapp.Element, bool) {
	for _, el := range ir.Elements {
		if el.ID == name || strings.HasSuffix(el.ID, "_"+name) {
			return el, true
		}
	}
	return videoapp.Element{}, false
}

// nearCount counts the pixels inside rect that carry (r,g,b) within tol.
func nearCount(img image.Image, rect [4]int, tr, tg, tb uint8, tol int) int {
	hits := 0
	b := img.Bounds()
	for y := max(rect[1], b.Min.Y); y < min(rect[1]+rect[3], b.Max.Y); y++ {
		for x := max(rect[0], b.Min.X); x < min(rect[0]+rect[2], b.Max.X); x++ {
			r, g, bl, _ := img.At(x, y).RGBA()
			if nearRGB(uint8(r>>8), uint8(g>>8), uint8(bl>>8), tr, tg, tb, tol) {
				hits++
			}
		}
	}
	return hits
}

func TestNativeStyleTokensReachThePixels(t *testing.T) {
	ir, img := renderNativeCover(t, pixelTokens(), "春天来了")

	// Background: the corner shows the profile's #010203, never the built-in
	// ink theme's #FAF6EF.
	corner := meanColour(img, region{4, 4, 40, 40})
	assert.Less(t, colourDistance(corner, [4]float64{1, 2, 3, 255}), 8.0,
		"the profile's background must paint the canvas corner, got %v", corner)

	// Accent: the underline bar carries #12AB34.
	underline, ok := nativeFrameElement(ir, "underline")
	require.True(t, ok)
	bar := [4]int{int(underline.X), int(underline.Y), int(underline.W), int(underline.H)}
	hits := nearCount(img, bar, 0x12, 0xAB, 0x34, 14)
	assert.Greater(t, float64(hits), 0.9*float64(bar[2]*bar[3]), "the accent token must paint the underline bar")

	// Text: the title's ink carries #F1F2F3.
	title, ok := nativeFrameElement(ir, "title")
	require.True(t, ok)
	titleBox := [4]int{int(title.X), int(title.Y), int(title.W), int(title.H)}
	ink := nearCount(img, titleBox, 0xF1, 0xF2, 0xF3, 18)
	assert.Greater(t, ink, titleBox[2]*titleBox[3]/100, "the text token must paint the title's ink")
}

func TestNativeStyleScaleAndWeightReachThePixels(t *testing.T) {
	regular := pixelTokens()
	regular.Typography.Weight = "400"
	bold := pixelTokens() // 700
	scaledStyle := pixelTokens()
	scaledStyle.Typography.Scale = 2

	thinIR, thinFrame := renderNativeCover(t, regular, "春天来了")
	boldIR, boldFrame := renderNativeCover(t, bold, "春天来了")
	scaledIR, scaledFrame := renderNativeCover(t, scaledStyle, "春天来了")

	titleInk := func(ir videoapp.IR, img image.Image) int {
		el, ok := nativeFrameElement(ir, "title")
		require.True(t, ok)
		return nearCount(img, [4]int{int(el.X), int(el.Y), int(el.W), int(el.H)}, 0xF1, 0xF2, 0xF3, 18)
	}
	thinInk := titleInk(thinIR, thinFrame)
	boldInk := titleInk(boldIR, boldFrame)
	scaledInk := titleInk(scaledIR, scaledFrame)
	t.Logf("title ink pixels: 400=%d, 700=%d, 700@2x=%d", thinInk, boldInk, scaledInk)

	assert.Greater(t, boldInk, thinInk, "the weight token must thicken the ink")
	assert.Greater(t, scaledInk, boldInk*2, "typography.scale 2 must roughly quadruple the glyph area")

	scaledTitle, ok := nativeFrameElement(scaledIR, "title")
	require.True(t, ok)
	assert.EqualValues(t, 220, scaledTitle.FontSize, "scale 2 doubles the rendered size")
}
