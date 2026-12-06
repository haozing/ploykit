//go:build capx

package videoapp

// The DOM element budget's model vs the REAL browser DOM (delivery audit r3,
// T3-08).
//
// dom_count.go is a hand-maintained mirror of the two scripts that build the
// document (timeline-builder.js + node-consumer.js). Fixture tests pin the
// model against hand counts, which is not the same as pinning it against the
// browser: a JS DOM change would leave both fixtures and model agreeing while
// the real document grew. This gate projects canonical documents, loads them
// in real headless Chrome and compares `document.querySelectorAll('*').length`
// with the model at first/middle/last frame, static cache on and off. Any JS
// DOM-shape change that the Go mirror does not follow fails HERE.

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/capx"
)

func parityInt(v int) *int { return &v }

// parityResolver inlines a real 1x1 PNG so the image element decodes in the
// browser (the preview resolver's /api/video/files URL needs the server the
// isolated document does not have).
type parityResolver struct{}

const parityPixelPNG = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="

func (parityResolver) URL(context.Context, string) (string, error) { return parityPixelPNG, nil }

// domParityNativeIR exercises every branch irElementsDOM models: word spans,
// char spans, a clip wrapper, an image, a counter host (shape target) and a
// target-less highlight overlay.
func domParityNativeIR() *IR {
	at := 0
	return &IR{
		Meta: Meta{FPS: 30, Width: 1080, Height: 1920, DurationSec: 4},
		Elements: []Element{
			{ID: "bg", Type: ElementShape, X: 0, Y: 0, W: 1080, H: 1920, Z: 0, Color: "#101010"},
			{ID: "title", Type: ElementText, Text: "春天 来了 hello", X: 96, Y: 96, W: 888, H: 200,
				FontSize: 96, Color: "#FFFFFF",
				TextReveal: &TextReveal{Style: "rise", AtFrame: parityInt(0)}},
			{ID: "chars", Type: ElementText, Text: "HIP HOP", X: 96, Y: 400, W: 888, H: 200,
				FontSize: 72, Color: "#FFFFFF",
				TextReveal: &TextReveal{Style: "pop", Split: "chars", AtFrame: parityInt(0)}},
			{ID: "clipped", Type: ElementText, Text: "裁切窗口", X: 96, Y: 700, W: 600, H: 200,
				FontSize: 64, Color: "#FFFFFF",
				Clip: &Clip{X: 0, Y: 0, W: 600, H: 200, Radius: 12}},
			{ID: "pic", Type: ElementImage, Src: "video/ws-dom/assets/pic.png", X: 96, Y: 1000, W: 400, H: 300},
			{ID: "host", Type: ElementShape, X: 600, Y: 1000, W: 300, H: 200, Color: "#334455"},
		},
		Effects: []Effect{
			// AtFrame-anchored: atFrame and anchor are mutually exclusive.
			{ID: "fx_counter", Type: EffectCounter, TargetElementID: "host", AtFrame: &at},
			{ID: "fx_overlay", Type: EffectHighlight, AtFrame: &at},
		},
		Words: []Word{
			{Index: 0, Text: "春天", Start: 0.2, End: 0.5, Source: WordSourceEstimated},
			{Index: 1, Text: "来了", Start: 0.6, End: 0.9, Source: WordSourceEstimated},
		},
	}
}

// browserDOMCount loads the projected document and returns the live element
// count at the given second (after the seek's double-rAF flush).
func browserDOMCount(t *testing.T, html []byte, width, height int, sec float64) int {
	t.Helper()
	chromePath, err := capx.ProbeChrome("")
	require.NoError(t, err)
	allocCtx, allocCancel := chromedp.NewExecAllocator(context.Background(),
		append(chromedp.DefaultExecAllocatorOptions[:],
			chromedp.ExecPath(chromePath),
			chromedp.Flag("force-color-profile", "srgb"),
			chromedp.Flag("disable-gpu", true),
		)...)
	defer allocCancel()
	ctx, ctxCancel := chromedp.NewContext(allocCtx)
	defer ctxCancel()
	_, err = chromedp.Run(ctx, chromedp.EmulateViewport(int64(width), int64(height)))
	require.NoError(t, err)
	_, err = chromedp.Run(ctx, chromedp.Func(func(ctx context.Context, tgt *chromedp.Target) error {
		// setDocumentContent (what capx itself does) — a data: URL aborts on
		// the large inline node bundle.
		tree, ferr := cdp.Call(ctx, tgt, page.GetFrameTree, cdp.Empty{})
		if ferr != nil {
			return ferr
		}
		_, ferr = cdp.Call(ctx, tgt, page.SetDocumentContent, page.SetDocumentContentParams{
			FrameID: tree.FrameTree.Frame.ID,
			HTML:    string(html),
		})
		return ferr
	}))
	require.NoError(t, err)
	deadline := time.Now().Add(30 * time.Second)
	for {
		ready, rerr := chromedp.Run(ctx, chromedp.Evaluate[bool]("window.__player && window.__player.ready === true"))
		if rerr == nil && ready {
			break
		}
		if time.Now().After(deadline) {
			state, _ := chromedp.Run(ctx, chromedp.Evaluate[string](
				`String((window.__player && window.__player.error) || '') + ' | readyState=' + document.readyState + ' | player=' + (typeof window.__player)`))
			t.Fatalf("player not ready within 30s: %s", state)
		}
		time.Sleep(50 * time.Millisecond)
	}
	js := `(function(){
  var tl = window.__timelines && window.__timelines["main"];
  if (!tl) { throw new Error("timeline main not registered"); }
  tl.pause(` + strconv.FormatFloat(sec, 'f', -1, 64) + `, false);
  return new Promise(function(resolve){
    requestAnimationFrame(function(){
      requestAnimationFrame(function(){ resolve(document.querySelectorAll('*').length); });
    });
  });
})()`
	count, err := chromedp.Run(ctx, chromedp.Evaluate[int](js, chromedp.EvalAwaitPromise))
	require.NoError(t, err)
	return count
}

func TestProjectedDOMCountMatchesRealBrowser(t *testing.T) {
	ir := domParityNativeIR()
	require.NoError(t, Validate(ir))
	ResolveAll(ir, nil)

	want := documentChromeDOM + irElementsDOM(ir)
	for _, cache := range []bool{true, false} {
		p := NewProjector(parityResolver{}).WithStaticCache(cache)
		html, err := p.HTML(context.Background(), ir, "")
		require.NoError(t, err)
		duration := float64(DurationFrames(ir, ir.Meta.FPS)) / float64(ir.Meta.FPS)
		for _, sec := range []float64{0, duration / 2, duration - 1.0/30.0} {
			got := browserDOMCount(t, html, ir.Meta.Width, ir.Meta.Height, sec)
			assert.Equal(t, want, got,
				"staticCache=%v t=%.2fs: the browser built %d elements, the budget model says %d", cache, sec, got, want)
		}
	}
}

// TestProjectedNodeDOMCountMatchesRealBrowser: a node element's package
// interior (scene elements, relations, instances, composed children) joins the
// real DOM too. Children appear once their frameOffset is reached, so the
// model — which counts the document's worst frame — is compared at the LAST
// frame, with a monotonic sanity check across the film.
func TestProjectedNodeDOMCountMatchesRealBrowser(t *testing.T) {
	ir := validIRWithNode(1080, 1920, 30)
	pkg := loadNodeFixturePackage(t)
	require.NoError(t, Validate(ir))

	interior, err := nodeBundleDOM(&pkg.Bundle, map[string]bool{}, true, pkg.Manifest.Background)
	require.NoError(t, err)
	want := documentChromeDOM + irElementsDOM(ir) + interior

	p := NewProjector(parityResolver{}).WithNodes(staticNodeProvider{pkg: pkg})
	html, err := p.HTML(context.Background(), ir, "")
	require.NoError(t, err)
	duration := float64(DurationFrames(ir, ir.Meta.FPS)) / float64(ir.Meta.FPS)
	counts := []int{
		browserDOMCount(t, html, ir.Meta.Width, ir.Meta.Height, 0),
		browserDOMCount(t, html, ir.Meta.Width, ir.Meta.Height, duration/2),
		browserDOMCount(t, html, ir.Meta.Width, ir.Meta.Height, duration-1.0/30.0),
	}
	peak := 0
	for i, c := range counts {
		assert.LessOrEqual(t, c, want,
			"frame %d: the browser DOM (%d) exceeds the budget model (%d) — the mirror misses JS-built elements", i, c, want)
		if c > peak {
			peak = c
		}
	}
	// The model describes the document's WORST frame; children leave the DOM
	// when their clock passes, so mid/last may be lower. What must hold is
	// that the modelled worst frame is real: some sampled frame reaches it
	// exactly. An upward drift of the model (a JS deletion the mirror never
	// followed) fails here instead of hiding behind a ≤ check.
	assert.Equal(t, want, peak, "the modelled worst-frame count must be attained by the real document")
}
