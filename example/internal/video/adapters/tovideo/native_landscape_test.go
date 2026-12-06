package tovideo

// Native templates render on BOTH canvases of their shape (delivery audit r3,
// T3-06). The compile resolves the canvas: portrait is the template's authored
// 1080x1920; landscape is the same template canvas-swapped (1920x1080), which
// the layout layer reflows (fractions of 1920, canvas-derived widths, feature
// image-left/text-right). Any other viewport is refused — a native template
// has exactly two canvases.

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	videoapp "myproduct/internal/video/app"
)

// nativeLandscapeInputs builds a valid card per template (listicle needs
// items, chart needs labels+values).
func nativeLandscapeInputs(templateKey string) json.RawMessage {
	card := map[string]any{"role": templateKey, "title": "横版画布上的标题", "body": "正文说明文字在横版上也留在安全区内。"}
	switch templateKey {
	case "listicle":
		card["items"] = []string{"第一件事", "第二件事", "第三件事", "第四件事", "第五件事", "第六件事", "第七件事", "第八件事"}
	case "chart":
		card["items"] = []string{"Q1", "Q2", "Q3", "Q4"}
		card["values"] = []float64{20, 45, 60, 90}
	case "feature":
		card["imageKey"] = "video/ws/shots/landscape.png"
	case "quote":
		card["body"] = "简单是可靠的最高境界。"
		card["title"] = "—— 阿兰·凯"
	}
	raw, err := json.Marshal(map[string]any{
		"kind":        "native",
		"templateKey": templateKey,
		"card":        card,
		"fps":         30,
	})
	if err != nil {
		panic(err)
	}
	return raw
}

func compileNativeAt(t *testing.T, src videoapp.ComponentSource, style videoapp.StyleProfile, vp videoapp.Viewport) (videoapp.IR, error) {
	t.Helper()
	src.SourceHash = ""
	require.NoError(t, src.ComputeSourceHash())
	compiled, err := NewCompiler(nil, Config{}).Compile(context.Background(), src, style, vp, 30)
	if err != nil {
		return videoapp.IR{}, err
	}
	var ir videoapp.IR
	require.NoError(t, json.Unmarshal(compiled.IRSnapshot, &ir))
	return ir, nil
}

func TestNativeCompileRendersBothCanvases(t *testing.T) {
	for _, key := range []string{"cover", "listicle", "feature", "chart", "quote", "endcard"} {
		t.Run(key, func(t *testing.T) {
			src := nativeSource(key)
			src.Inputs = nativeLandscapeInputs(key)
			portrait, err := compileNativeAt(t, src, nativeStyle(), videoapp.Viewport{Width: 1080, Height: 1920})
			require.NoError(t, err)
			landscape, err := compileNativeAt(t, src, nativeStyle(), videoapp.Viewport{Width: 1920, Height: 1080})
			require.NoError(t, err, "the swapped canvas is the template's second canvas")

			assert.Equal(t, 1080, portrait.Meta.Width)
			assert.Equal(t, 1920, portrait.Meta.Height)
			assert.Equal(t, 1920, landscape.Meta.Width, "the snapshot speaks for the resolved canvas")
			assert.Equal(t, 1080, landscape.Meta.Height)

			// The reflow is real: the element set moved, not just the meta.
			assert.NotEqual(t, portrait.Elements, landscape.Elements,
				"landscape must reflow the layout, not carry the portrait boxes")
			for _, el := range landscape.Elements {
				if el.Z == 0 {
					assert.EqualValues(t, 1920*1080, int(el.W)*int(el.H), "the background covers the landscape canvas")
					continue
				}
				s := 96.0
				assert.GreaterOrEqual(t, el.X, s, "%s: x inside the safe band", el.ID)
				assert.GreaterOrEqual(t, el.Y, s, "%s: y inside the safe band", el.ID)
				assert.LessOrEqual(t, el.X+el.W, 1920-s, "%s: right edge inside the safe band", el.ID)
				assert.LessOrEqual(t, el.Y+el.H, 1080-s, "%s: bottom edge inside the safe band", el.ID)
			}
		})
	}
}

func TestNativeCompileRefusesOtherViewports(t *testing.T) {
	src := nativeSource("cover")
	for _, vp := range []videoapp.Viewport{
		{Width: 1080, Height: 1080},
		{Width: 720, Height: 1280},
		{Width: 1920, Height: 1920},
	} {
		_, err := compileNativeAt(t, src, nativeStyle(), vp)
		require.Error(t, err, "%dx%d is neither the template canvas nor its swap", vp.Width, vp.Height)
		assert.Contains(t, err.Error(), "neither the template")
	}
}

// TestNativeCompileLandscapeHashDiffers: the variant identity discriminates on
// the viewport, and the artifact differs accordingly — a landscape variant can
// never be served the portrait snapshot.
func TestNativeCompileLandscapeHashDiffers(t *testing.T) {
	src := nativeSource("cover")
	src.SourceHash = ""
	require.NoError(t, src.ComputeSourceHash())
	c := NewCompiler(nil, Config{})
	p, err := c.Compile(context.Background(), src, nativeStyle(), videoapp.Viewport{Width: 1080, Height: 1920}, 30)
	require.NoError(t, err)
	l, err := c.Compile(context.Background(), src, nativeStyle(), videoapp.Viewport{Width: 1920, Height: 1080}, 30)
	require.NoError(t, err)
	assert.NotEqual(t, p.BundleHash, l.BundleHash)
	assert.True(t, strings.Contains(string(l.IRSnapshot), `"width":1920`))
}
