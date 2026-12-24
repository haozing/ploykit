//go:build capx

package l1

// Declarative component, end to end for real (2026-11-25).
//
// A component that did not exist until a JSON declaration was registered over
// the real MCP protocol, compiled through the real compiler, exported as a
// NodePackage, and now rendered in headless Chrome. Nothing in this file
// knows how the component is drawn: the expected geometry is read from
// expect.json, which the driver wrote from the declaration's own numbers.
//
// What this pins that "it compiles" does not:
//   - the declared frame (x/y/w/h) is where the pixels actually are;
//   - the declared fill token becomes the style's colour on screen;
//   - `$inputs.label` becomes real text with real glyphs (not an empty box);
//   - the `vh-40` / `vw-80` expressions resolve against the instance viewport.
//
// Driver: reports/e2e-declarative-component.mts (in the external tovideo workspace)

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/haozing/ploykit/platform/capx"
	"github.com/haozing/ploykit/platform/storagex"
	"github.com/stretchr/testify/require"

	videoapp "myproduct/internal/video/app"
)

const declarativeRoot = "declarative-e2e"

type declarativeExpect struct {
	DeclarationHash string `json:"declarationHash"`
	ArtifactHash    string `json:"artifactHash"`
	Viewport        struct {
		Width  int `json:"width"`
		Height int `json:"height"`
	} `json:"viewport"`
	FrameCount int    `json:"frameCount"`
	Label      string `json:"label"`
	Chip       struct {
		X, Y, Width, Height int
	} `json:"chip"`
	Rule struct {
		X, Y, Width, Height int
	} `json:"rule"`
}

// bbox of pixels satisfying pred inside box; count==0 means none found.
type predBBox struct {
	minX, maxX, minY, maxY, count int
}

func predicateBBox(img image.Image, x0, y0, x1, y1 int, pred func(r, g, b uint32) bool) predBBox {
	out := predBBox{minX: -1, maxX: -1, minY: -1, maxY: -1}
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			r, g, b, _ := img.At(x, y).RGBA()
			if pred(r>>8, g>>8, b>>8) {
				out.count++
				if out.minX < 0 || x < out.minX {
					out.minX = x
				}
				if x > out.maxX {
					out.maxX = x
				}
				if out.minY < 0 || y < out.minY {
					out.minY = y
				}
				if y > out.maxY {
					out.maxY = y
				}
			}
		}
	}
	return out
}

func (b predBBox) width() int {
	if b.count == 0 {
		return 0
	}
	return b.maxX - b.minX + 1
}

func (b predBBox) height() int {
	if b.count == 0 {
		return 0
	}
	return b.maxY - b.minY + 1
}

func TestDeclarativeComponent_RendersWhatItDeclares(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(declarativeRoot, "expect.json"))
	require.NoError(t, err, "run reports/e2e-declarative-component.mts first")
	var expect declarativeExpect
	require.NoError(t, json.Unmarshal(raw, &expect))
	require.Len(t, expect.DeclarationHash, 64)
	require.Len(t, expect.ArtifactHash, 64)

	// ---- load through the strict loader --------------------------------------
	manifestBytes, err := os.ReadFile(filepath.Join(declarativeRoot, "node.manifest.json"))
	require.NoError(t, err)
	bundleBytes, err := os.ReadFile(filepath.Join(declarativeRoot, "node.bundle.json"))
	require.NoError(t, err)
	var keys task27ManifestKeys
	require.NoError(t, json.Unmarshal(manifestBytes, &keys))

	store := newTask27Store()
	store.objects[keys.ManifestKey] = manifestBytes
	store.objects[keys.BundleKey] = bundleBytes
	loader := &videoapp.NodePackageLoader{Store: store, Workspace: "ws-demo"}
	ref, err := loader.DescriptorFromManifest(t.Context(), keys.ManifestKey)
	require.NoError(t, err)
	ref.AtFrame = afIntPtr(0)
	// The component has text, so its artifact names a font stack. The host is
	// fail-closed about that: every artifact font needs a binding to real font
	// bytes or the load is refused ("artifact font ... has no binding"). Bind
	// the host's own bundled Noto Sans SC file, the way a real embed does.
	require.NotEmpty(t, keys.FontFamilies, "a component with text must declare a font family")
	fontBytes, ferr := os.ReadFile(filepath.Join("..", "app", "assets", "fonts", "notosanssc-vf-subset.woff2"))
	require.NoError(t, ferr)
	fontKey := "video/ws-demo/fonts/notosanssc.woff2"
	fontSHA := task27SHA(fontBytes)
	store.objects[fontKey] = fontBytes
	for _, family := range keys.FontFamilies {
		ref.Fonts = append(ref.Fonts, videoapp.NodeFontBinding{
			ArtifactFamily: family, Key: fontKey, Family: "Noto Sans SC Sub", SHA256: fontSHA,
		})
	}
	loaded, err := loader.Load(t.Context(), ref)
	require.NoError(t, err, "a declared component must load through the strict loader")
	// Chain integrity, recomputed on the Go side: the semantic hash of the
	// bundle BYTES must equal the hash the compiler wrote into the manifest.
	// (The manifest hash is what the host trusts; this proves the bytes
	// really are that content and were not altered between the two repos.)
	semantic, serr := videoapp.SemanticBundleHash(bundleBytes)
	require.NoError(t, serr)
	var declared struct {
		BundleHash string `json:"bundleHash"`
	}
	require.NoError(t, json.Unmarshal(manifestBytes, &declared))
	require.Equal(t, declared.BundleHash, semantic,
		"Go-recomputed semantic hash must equal the manifest's bundleHash")
	require.Equal(t, declared.BundleHash, ref.BundleHash)
	// What the host actually reads out of the package must be what the
	// compiler said it produced.
	require.Equal(t, expect.FrameCount, loaded.Bundle.Artifact.Temporal.FrameCount, "frameCount read by the host")
	require.Equal(t, float64(expect.Viewport.Width), loaded.Manifest.Viewport.Width, "viewport width read by the host")
	require.Equal(t, float64(expect.Viewport.Height), loaded.Manifest.Viewport.Height, "viewport height read by the host")

	// The component is a small LAYER (640x160). The host canvas has a minimum
	// size (360..2160), so the node is placed on a landscape canvas at its
	// native size instead of being the whole canvas. Every pixel coordinate
	// below is a canvas coordinate = node-local + (canvasX, canvasY).
	const canvasW, canvasH = 1280, 540
	const canvasX, canvasY = 100, 60
	ir := &videoapp.IR{
		SchemaVersion: videoapp.IRSchemaVersion,
		Meta:          videoapp.Meta{FPS: 30, Width: canvasW, Height: canvasH, DurationSec: float64(expect.FrameCount) / 30},
		Script:        "declarative component e2e",
		Elements: []videoapp.Element{{
			ID: "row", Type: videoapp.ElementNode,
			X: canvasX, Y: canvasY, W: float64(expect.Viewport.Width), H: float64(expect.Viewport.Height),
			Node: ref,
		}},
	}
	require.NoError(t, videoapp.Validate(ir))

	resolver := videoapp.DataURIResolver{Loader: func(ctx context.Context, key string) (io.ReadCloser, storagex.Object, error) {
		return store.Open(ctx, key)
	}}
	html, err := videoapp.NewProjector(resolver).WithNodes(loader).HTML(t.Context(), ir, "")
	require.NoError(t, err)

	// ---- render every frame --------------------------------------------------
	enabled := true
	rt, err := capx.New(capx.Config{Enabled: &enabled, ChromePath: chromePath(t), FFMpegPath: ffmpegPath(t), PoolSize: 1})
	require.NoError(t, err)
	defer rt.Close()
	rend, err := rt.Renderer()
	require.NoError(t, err)

	frames := map[int][]byte{}
	err = rend.RenderFrames(t.Context(),
		capx.Doc{HTML: string(html), TimelineID: "main"},
		capx.FrameSpec{Width: canvasW, Height: canvasH, FPS: 30, DurationFrames: expect.FrameCount},
		func(_ context.Context, frame capx.Frame) error {
			frames[frame.Index] = frame.PNG
			return nil
		})
	require.NoError(t, err)
	require.Len(t, frames, expect.FrameCount)

	out := filepath.Join(declarativeRoot, "actual")
	require.NoError(t, os.MkdirAll(out, 0o755))
	for _, f := range []int{0, expect.FrameCount / 2, expect.FrameCount - 1} {
		require.NoError(t, os.WriteFile(filepath.Join(out, fmt.Sprintf("F%03d.png", f)), frames[f], 0o644))
	}
	last := task27DecodePNG(t, frames[expect.FrameCount-1])
	first := task27DecodePNG(t, frames[0])

	// ---- the chip: declared fill, declared frame ----------------------------
	// "accent" under the default style is the blue accent. Measure inside the
	// declared chip box (inset, to stay clear of anti-aliased corners).
	cx, cy, cw, ch := canvasX+expect.Chip.X, canvasY+expect.Chip.Y, expect.Chip.Width, expect.Chip.Height
	isBlue := func(r, g, b uint32) bool { return b > 200 && r < 130 && g > 90 && g < 180 }
	chip := predicateBBox(last, cx+6, cy+6, cx+cw-6, cy+ch-6, isBlue)
	require.Greaterf(t, chip.count, 5000, "the declared accent fill must paint inside the declared chip frame")
	// Sample the four declared edges: just inside is painted, just outside is not.
	r, g, b, _ := last.At(cx+10, cy+ch/2).RGBA()
	require.True(t, isBlue(r>>8, g>>8, b>>8), "inside the chip (x+10) must be accent")
	r, g, b, _ = last.At(cx+cw-10, cy+ch/2).RGBA()
	require.True(t, isBlue(r>>8, g>>8, b>>8), "inside the chip (right-10) must be accent")
	r, g, b, _ = last.At(cx-4, cy+ch/2).RGBA()
	require.False(t, isBlue(r>>8, g>>8, b>>8), "outside the chip (x-4) must not be accent")
	r, g, b, _ = last.At(cx+cw+4, cy+ch/2).RGBA()
	require.False(t, isBlue(r>>8, g>>8, b>>8), "outside the chip (right+4) must not be accent")

	// ---- the label: input text became real glyphs ---------------------------
	// Dark glyphs inside the chip's text band (the title is drawn over the
	// accent fill). Count distinct dark pixels: an empty string would be zero.
	isDark := func(r, g, b uint32) bool { return r < 70 && g < 70 && b < 110 }
	label := predicateBBox(last, cx, cy, cx+cw, cy+ch, isDark)
	require.Greaterf(t, label.count, 150, "$inputs.label must render as glyphs, not an empty string")
	t.Logf("label glyph bbox: %dx%d px at (%d,%d), %d dark px", label.width(), label.height(), label.minX, label.minY, label.count)

	// ---- the rule: vh-40 / vw-80 resolved against the viewport ---------------
	isGrey := func(r, g, b uint32) bool { return r > 90 && r < 190 && abs32(r, g) < 14 && abs32(g, b) < 20 }
	// Search a generous band around the expected y; the point is that the
	// declared expression lands within a pixel or two, not exactly on a guess.
	rule := predicateBBox(last, canvasX+expect.Rule.X, canvasY+expect.Rule.Y-6, canvasX+expect.Rule.X+expect.Rule.Width, canvasY+expect.Rule.Y+expect.Rule.Height+6, isGrey)
	require.Greaterf(t, rule.count, 200, "the bottom rule must paint")
	require.InDeltaf(t, canvasY+expect.Rule.Y, rule.minY, 2, "rule top (vh-40)")
	require.InDeltaf(t, expect.Rule.Height, rule.height(), 2, "rule height")
	require.InDeltaf(t, canvasX+expect.Rule.X, rule.minX, 2, "rule left x")
	require.InDeltaf(t, expect.Rule.Width, rule.width(), 4, "rule width (vw-80)")
	t.Logf("rule bbox: x=%d..%d (w=%d) y=%d..%d (h=%d)", rule.minX, rule.maxX, rule.width(), rule.minY, rule.maxY, rule.height())

	// ---- the entrance is a real GRADIENT with the declared slope ----------
	// fade-in keys opacity 0 -> 1 over the first 12 of 30 frames (linear). The
	// total colour strength therefore traces that line: 0 at frame 0, half at
	// frame 6, full from frame 12 on. Asserting the RATIOS pins the curve, not
	// just "something changed".
	sum0 := chromaSum(first)
	sum3 := chromaSum(task27DecodePNG(t, frames[3]))
	sum6 := chromaSum(task27DecodePNG(t, frames[6]))
	sum9 := chromaSum(task27DecodePNG(t, frames[9]))
	sum12 := chromaSum(task27DecodePNG(t, frames[12]))
	sumLast := chromaSum(last)
	t.Logf("chroma sum: F0=%d F3=%d F6=%d F9=%d F12=%d F%d=%d",
		sum0, sum3, sum6, sum9, sum12, expect.FrameCount-1, sumLast)

	require.Zerof(t, sum0, "fade-in starts fully transparent")
	require.Greaterf(t, sumLast, 100_000, "the settled frame carries the declared colour")
	require.Equalf(t, sumLast, sum12, "the fade is over by frame 12")
	// Each sample should sit at k/12 of the settled strength. 8-bit rounding
	// and anti-aliasing keep this from being exact, so allow a few percent of
	// the final value.
	for _, probe := range []struct {
		frame int
		sum   int
	}{{3, sum3}, {6, sum6}, {9, sum9}} {
		want := float64(sumLast) * float64(probe.frame) / 12.0
		require.InDeltaf(t, want, float64(probe.sum), float64(sumLast)*0.04,
			"frame %d must be %d/12 of the settled strength", probe.frame, probe.frame)
	}
	// And strictly increasing through the fade: a real ramp, not a step.
	require.Less(t, sum0, sum3)
	require.Less(t, sum3, sum6)
	require.Less(t, sum6, sum9)
	require.Less(t, sum9, sum12)
}

func abs32(a, b uint32) int {
	d := int(a) - int(b)
	if d < 0 {
		return -d
	}
	return d
}

// chromaSum is the TOTAL colour strength of a frame: the channel spread of
// every sampled pixel, summed. Black, white and grey contribute 0.
//
// It is deliberately continuous, not a thresholded count. Opacity scales a
// pixel's spread linearly (half-transparent blue over black has half the
// spread), so a fade-in halves the sum — which is exactly the claim to test.
// Two earlier versions were wrong in ways that hid the truth: counting
// non-white pixels scored an empty black frame and a finished frame equally,
// and thresholding the spread let half-faded anti-aliased edges cross the
// cut-off and score a half-faded frame ABOVE the settled one.
func chromaSum(img image.Image) int {
	sum := 0
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y += 2 {
		for x := b.Min.X; x < b.Max.X; x += 2 {
			r, g, bb, _ := img.At(x, y).RGBA()
			r, g, bb = r>>8, g>>8, bb>>8
			hi, lo := r, r
			if g > hi {
				hi = g
			}
			if bb > hi {
				hi = bb
			}
			if g < lo {
				lo = g
			}
			if bb < lo {
				lo = bb
			}
			sum += int(hi - lo)
		}
	}
	return sum
}
