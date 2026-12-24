package capx_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"image"
	"image/png"
	"math"
	"testing"

	"github.com/haozing/ploykit/platform/capx"
)

// testDoc returns the minimal self-contained projected document used by the
// opt-in render tests. It implements the player contract by hand: a stub
// window.__player that signals ready immediately, and window.__timelines
// holding one fake timeline whose pause(t) just records the seek time into
// the DOM (so each frame's pixels provably differ when the seek differs).
//
// The color at frame i is derived from i, which makes the determinism check
// meaningful: byte-identical PNGs across two runs require the whole pipeline
// (seek, rAF flush, screenshot) to be stable.
func testDoc(timelineID string) string {
	return `<!DOCTYPE html>
<html>
<head>
<meta charset="utf-8">
<style>
  html, body { margin: 0; padding: 0; overflow: hidden; }
  #stage { width: 100vw; height: 100vh; }
  /* Contract: no CSS animations/transitions — all motion is timeline-driven. */
</style>
</head>
<body>
<div id="stage"><div id="seek-label"></div></div>
<script>
  (function () {
    var seeks = [];
    window.__player = { ready: true }; // stub player: ready immediately
    window.__timelines = {};
    window.__timelines[` + quoteJS(timelineID) + `] = {
      pause: function (t) {
        seeks.push(t);
        var i = Math.round(t * 10); // fps=10 in tests
        document.getElementById('stage').style.backgroundColor =
          'rgb(' + (i * 7 % 256) + ',' + (i * 13 % 256) + ',' + (i * 29 % 256) + ')';
        document.getElementById('seek-label').textContent = String(i);
      }
    };
  })();
</script>
</body>
</html>`
}

// quoteJS renders a Go string as a JS string literal for the test document.
func quoteJS(s string) string {
	return `"` + s + `"`
}

func newChromeRuntime(t *testing.T) *capx.Runtime {
	t.Helper()
	r, err := capx.New(capx.Config{
		Enabled:    boolPtr(true),
		ChromePath: chromeTestPath(t),
		FFMpegPath: ffmpegTestPath(t),
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	return r
}

func TestRenderFrames_ThreeFrames(t *testing.T) {
	r := newChromeRuntime(t)
	rend, err := r.Renderer()
	if err != nil {
		t.Fatalf("Renderer: %v", err)
	}

	spec := capx.FrameSpec{Width: 320, Height: 180, FPS: 10, DurationFrames: 3}
	got := []capx.Frame{}
	err = rend.RenderFrames(t.Context(), capx.Doc{HTML: testDoc("main"), TimelineID: "main"}, spec,
		func(ctx context.Context, f capx.Frame) error {
			got = append(got, f)
			return nil
		})
	if err != nil {
		t.Fatalf("RenderFrames: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("got %d frames, want 3", len(got))
	}
	for i, f := range got {
		if f.Index != i {
			t.Errorf("frame %d: Index = %d", i, f.Index)
		}
		wantTime := float64(i) / float64(spec.FPS)
		if f.Time != wantTime {
			t.Errorf("frame %d: Time = %v, want %v", i, f.Time, wantTime)
		}
		if len(f.PNG) == 0 {
			t.Errorf("frame %d: empty PNG", i)
		}
		if !bytes.HasPrefix(f.PNG, []byte{0x89, 'P', 'N', 'G'}) {
			t.Errorf("frame %d: not a PNG payload", i)
		}
	}
}

func TestRenderFrames_Deterministic(t *testing.T) {
	r := newChromeRuntime(t)
	rend, err := r.Renderer()
	if err != nil {
		t.Fatalf("Renderer: %v", err)
	}
	spec := capx.FrameSpec{Width: 320, Height: 180, FPS: 10, DurationFrames: 3}
	doc := capx.Doc{HTML: testDoc("main"), TimelineID: "main"}

	digests := func() []string {
		out := []string{}
		err := rend.RenderFrames(t.Context(), doc, spec, func(ctx context.Context, f capx.Frame) error {
			sum := sha256.Sum256(f.PNG)
			out = append(out, hex.EncodeToString(sum[:]))
			return nil
		})
		if err != nil {
			t.Fatalf("RenderFrames: %v", err)
		}
		return out
	}

	first := digests()
	second := digests()
	for i := range first {
		if first[i] != second[i] {
			t.Errorf("frame %d not deterministic: %s vs %s", i, first[i], second[i])
		}
	}
}

func TestRenderFrames_OnFrameErrorAborts(t *testing.T) {
	r := newChromeRuntime(t)
	rend, err := r.Renderer()
	if err != nil {
		t.Fatalf("Renderer: %v", err)
	}
	spec := capx.FrameSpec{Width: 160, Height: 120, FPS: 10, DurationFrames: 5}
	called := 0
	err = rend.RenderFrames(t.Context(), capx.Doc{HTML: testDoc("main"), TimelineID: "main"}, spec,
		func(ctx context.Context, f capx.Frame) error {
			called++
			if f.Index == 2 {
				return fmt.Errorf("boom")
			}
			return nil
		})
	if err == nil {
		t.Fatal("expected abort error from onFrame")
	}
	if called != 3 {
		t.Errorf("onFrame called %d times, want 3 (frames 0,1,2)", called)
	}
	if !bytes.Contains([]byte(err.Error()), []byte("frame 2")) {
		t.Errorf("abort error must name the frame: %v", err)
	}
}

func TestRenderFrames_UnknownTimelineFails(t *testing.T) {
	r := newChromeRuntime(t)
	rend, err := r.Renderer()
	if err != nil {
		t.Fatalf("Renderer: %v", err)
	}
	spec := capx.FrameSpec{Width: 160, Height: 120, FPS: 10, DurationFrames: 1}
	err = rend.RenderFrames(t.Context(), capx.Doc{HTML: testDoc("main"), TimelineID: "nope"}, spec,
		func(ctx context.Context, f capx.Frame) error { return nil })
	if err == nil {
		t.Fatal("expected error for unregistered timeline")
	}
}

func TestRenderFrames_InvalidSpec(t *testing.T) {
	r := newChromeRuntime(t)
	rend, err := r.Renderer()
	if err != nil {
		t.Fatalf("Renderer: %v", err)
	}
	err = rend.RenderFrames(t.Context(), capx.Doc{HTML: testDoc("main"), TimelineID: "main"},
		capx.FrameSpec{Width: 0, Height: 0, FPS: 10, DurationFrames: 1},
		func(ctx context.Context, f capx.Frame) error { return nil })
	if err == nil {
		t.Fatal("expected validation error for zero-size spec")
	}
}

// TestFrameSpec_ValidateScale pins the Scale bounds checked by Validate:
// 0 and 1 both mean 1:1, fractional scales down to thumbnails are allowed,
// and NaN / ±Inf / negative / oversized factors are rejected before a CDP
// EmulateScale call or an OOM-sized rasterization.
func TestFrameSpec_ValidateScale(t *testing.T) {
	base := capx.FrameSpec{Width: 640, Height: 360, FPS: 30, DurationFrames: 10}
	for _, scale := range []float64{0, 0.5, 1, 2, 4} {
		s := base
		s.Scale = scale
		if err := s.Validate(); err != nil {
			t.Errorf("Scale %v: unexpected validation error: %v", scale, err)
		}
	}
	for _, scale := range []float64{-0.5, math.NaN(), math.Inf(1), math.Inf(-1), 4.1, 100} {
		s := base
		s.Scale = scale
		if err := s.Validate(); err == nil {
			t.Errorf("Scale %v: expected validation error", scale)
		}
	}
}

// TestSeekFrames_MatchesSequentialWalk pins the freefilm P1-8 contract: a
// direct seek to frame N produces the same PNG as walking 0..N. The snapshot
// bridge now captures via SeekFrames; if this identity ever breaks, snapshots
// would silently diverge from the rendered film.
func TestSeekFrames_MatchesSequentialWalk(t *testing.T) {
	r := newChromeRuntime(t)
	rend, err := r.Renderer()
	if err != nil {
		t.Fatalf("Renderer: %v", err)
	}
	spec := capx.FrameSpec{Width: 320, Height: 180, FPS: 10, DurationFrames: 12}
	doc := capx.Doc{HTML: testDoc("main"), TimelineID: "main"}

	walked := map[int][]byte{}
	err = rend.RenderFrames(t.Context(), doc, spec, func(_ context.Context, f capx.Frame) error {
		walked[f.Index] = f.PNG
		return nil
	})
	if err != nil {
		t.Fatalf("RenderFrames walk: %v", err)
	}

	seeker, ok := rend.(capx.FrameSeeker)
	if !ok {
		t.Fatal("LocalChromeRenderer must implement FrameSeeker")
	}
	// Deliberately out of order: each seek is absolute and independent.
	for _, target := range []int{11, 0, 4} {
		var got []byte
		if err := seeker.SeekFrames(t.Context(), doc, spec, []int{target}, func(_ context.Context, f capx.Frame) error {
			got = f.PNG
			return nil
		}); err != nil {
			t.Fatalf("SeekFrames(%d): %v", target, err)
		}
		if !bytes.Equal(got, walked[target]) {
			t.Errorf("frame %d: seek PNG != walk PNG (%d vs %d bytes)", target, len(got), len(walked[target]))
		}
	}
}

// TestSeekFrames_ScaleIsThumbnailNotCrop pins the freefilm P0-6 contract:
// Scale 0.5 keeps the viewport at the authored canvas and returns a scaled
// bitmap of the WHOLE frame. The regression it guards: the requested size
// used to go into the viewport, cropping the top-left corner instead.
func TestSeekFrames_ScaleIsThumbnailNotCrop(t *testing.T) {
	r := newChromeRuntime(t)
	rend, err := r.Renderer()
	if err != nil {
		t.Fatalf("Renderer: %v", err)
	}
	seeker, ok := rend.(capx.FrameSeeker)
	if !ok {
		t.Fatal("LocalChromeRenderer must implement FrameSeeker")
	}
	// Canvas 400x200: red box top-left (20,20..80,80), blue box bottom-right
	// (320,120..380,180). At scale 0.5 the bitmap is 200x100 and the box
	// CENTRES land on (25,25) and (175,75) — a corner-crop would put blue at
	// the right edge or off-frame entirely.
	doc := capx.Doc{HTML: `<!DOCTYPE html><html><head><meta charset="utf-8">
<style>html,body{margin:0;padding:0;overflow:hidden}#stage{width:400px;height:200px;position:relative;background:#111}
.b{position:absolute;width:60px;height:60px}</style></head><body><div id="stage">
<div class="b" style="left:20px;top:20px;background:#f00"></div>
<div class="b" style="left:320px;top:120px;background:#00f"></div>
</div><script>window.__player={ready:true};window.__timelines={main:{pause:function(){}}};</script>
</body></html>`, TimelineID: "main"}

	spec := capx.FrameSpec{Width: 400, Height: 200, Scale: 0.5, FPS: 10, DurationFrames: 4}
	var png []byte
	if err := seeker.SeekFrames(t.Context(), doc, spec, []int{2}, func(_ context.Context, f capx.Frame) error {
		png = f.PNG
		return nil
	}); err != nil {
		t.Fatalf("SeekFrames: %v", err)
	}
	img, derr := pngDecode(bytes.NewReader(png))
	if derr != nil {
		t.Fatalf("decode PNG: %v", derr)
	}
	if got := img.Bounds().Dx(); got != 200 {
		t.Errorf("bitmap width = %d, want 200 (a crop would stay 400 or smaller-with-corner)", got)
	}
	if got := img.Bounds().Dy(); got != 100 {
		t.Errorf("bitmap height = %d, want 100", got)
	}
	assertColorNear(t, img, 25, 25, [3]int{240, 0, 0})   // red box centre
	assertColorNear(t, img, 175, 75, [3]int{0, 0, 240})  // blue box centre
	assertColorNear(t, img, 100, 50, [3]int{17, 17, 17}) // stage background
}

// pngDecode and assertColorNear keep the scale test's pixel assertions small.
func pngDecode(r *bytes.Reader) (image.Image, error) { return png.Decode(r) }

// assertColorNear samples one pixel and allows ±45 per channel — browser
// resampling at 0.5× blends box edges, but box CENTRES stay solid.
func assertColorNear(t *testing.T, img image.Image, x, y int, want [3]int) {
	t.Helper()
	r0, g0, b0, _ := img.At(x, y).RGBA()
	got := [3]int{int(r0 >> 8), int(g0 >> 8), int(b0 >> 8)}
	for i := 0; i < 3; i++ {
		if d := got[i] - want[i]; d < -45 || d > 45 {
			t.Errorf("pixel (%d,%d) = %v, want near %v", x, y, got, want)
			return
		}
	}
}
