package capx

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
)

// Renderer is the single capture contract of the package (design §3.2): it
// turns a self-contained document plus a frame spec into a stream of PNG
// frames. The document is produced by the caller (the video domain's
// projection layer); capx owns only the browser mechanics.
//
// Implementations must be deterministic per the package contract: the frame
// at index i depends only on (doc.HTML, doc.TimelineID, i, spec) — same
// machine, same inputs, byte-identical PNGs.
type Renderer interface {
	// RenderFrames renders spec.DurationFrames frames of doc at
	// spec.Width x spec.Height, spec.FPS frames per second, calling onFrame
	// once per frame in index order (0 .. DurationFrames-1). An error from
	// onFrame aborts the render and is returned wrapped with the frame
	// number; a failed capture or seek likewise. A non-empty
	// window.__player.error (the projected player's fatal-error channel) is
	// checked after every seek and aborts the render before the broken frame
	// is captured. Canceling ctx aborts the loop between frames (in-flight
	// protocol calls return on their own).
	RenderFrames(ctx context.Context, doc Doc, spec FrameSpec, onFrame FrameFunc) error
}

// FrameSeeker is the direct-seek capture contract (freefilm P1-8): snapshots
// want frame N, not the film up to N. Walking 0..N cost ~250 ms per frame —
// a single late-frame snapshot ran half a minute, and a multi-frame preview
// could monopolize a pool instance for many minutes (freefilm P0-7 measured
// 749 s after the client had already gone away). The projected player is
// seek-deterministic by construction (the builder re-applies hidden word
// spans and endFrame hides on every seek; snapshot.go's old walk-0..N comment
// asserted capture-identity and the capx test suite pins it), so jumping
// straight to the target is byte-identical and O(1) per requested frame.
//
// RenderFrames stays the render pipeline's path (sequential walk); snapshots
// assert this optional interface and fall back to RenderFrames when absent
// (remote renderers, stubs).
type FrameSeeker interface {
	// SeekFrames captures exactly the listed frames (any order, duplicates
	// harmless; each seek is absolute), calling onFrame once per frame in the
	// order given. Same error contract as RenderFrames.
	SeekFrames(ctx context.Context, doc Doc, spec FrameSpec, frames []int, onFrame FrameFunc) error
}

// Doc is one self-contained projected document.
type Doc struct {
	// HTML is the complete document (inline gsap + player + IR JSON). It is
	// injected with Page.setDocumentContent — no HTTP serving involved: no
	// auth, no network jitter, determinism by construction.
	HTML string
	// TimelineID is the composition id the projected player registered under
	// window.__timelines. RenderFrames seeks exactly that timeline.
	TimelineID string
}

// FrameSpec fixes the output geometry and timing.
type FrameSpec struct {
	// Width and Height are the output resolution; they become the browser
	// viewport exactly (deviceScaleFactor 1, no scrollbars).
	Width, Height int
	// Scale is the output bitmap scale factor (freefilm P0-6). 0 and 1 both
	// mean 1:1 — the viewport stays Width×Height and the screenshot bitmap
	// is Width×Height. A Scale of 0.5 keeps the viewport at Width×Height CSS
	// pixels (the page lays out exactly as authored) and captures a
	// Width×0.5 bitmap: a REAL downscaled thumbnail of the whole canvas. The
	// previous behavior — putting the requested size straight into the
	// viewport — cropped the top-left corner instead (a 540-wide request of
	// a 1080 canvas returned the corner, magnified; calibrated with boxes at
	// known positions). Callers set Scale from the geometry decision:
	// snapshot picks its own factor, and the render pipeline passes the
	// videoapp.ResolveGeometry decision through (scale mode sets a
	// fractional factor, inherit stays 0). Validate accepts 0 or a finite
	// value up to maxFrameScale.
	Scale float64
	// FPS is the frames-per-second rate of the timeline seek grid.
	FPS int
	// DurationFrames is the total frame count (= ceil(duration * fps)).
	DurationFrames int
}

// EncodedDimensions returns the bitmap size the ENCODER must produce for
// this spec (remediation plan Task 2, F-02 wiring): Scale 0 and 1 both mean
// 1:1, any other scale shrinks/grows the capture to even dimensions —
// libx264/yuv420p fails on odd sizes, so an odd product rounds UP (the last
// row/column is kept, never truncated away). The capture viewport itself
// stays Width×Height CSS pixels regardless; only the encoded bitmap scales.
func (s FrameSpec) EncodedDimensions() (int, int) {
	scale := s.Scale
	if scale == 0 {
		scale = 1
	}
	return even(int(float64(s.Width) * scale)), even(int(float64(s.Height) * scale))
}

// even rounds v up to the nearest even number.
func even(v int) int {
	if v%2 != 0 {
		return v + 1
	}
	return v
}

// Frame is one rendered frame handed to the FrameFunc callback.
type Frame struct {
	// Index is the 0-based frame number.
	Index int
	// Time is Index/FPS in seconds — the exact seek position used.
	Time float64
	// PNG is the captured screenshot bytes.
	PNG []byte
}

// FrameFunc consumes one frame. Returning an error aborts the render and the
// error is surfaced (wrapped with the frame number) by RenderFrames.
type FrameFunc func(ctx context.Context, f Frame) error

// maxFrameScale caps FrameSpec.Scale: the viewport stays Width×Height CSS
// pixels and the screenshot bitmap is Width×Scale by Height×Scale, so an
// unbounded factor would ask the renderer to rasterize an enormous image.
const maxFrameScale = 4

// Validate sanity-checks a spec for rendering. Odd dimensions are rejected:
// libx264 yuv420p requires even width/height and the encode would fail on the
// first frame (audit section 4 P10). Callers that accept arbitrary dimensions
// should round to even before constructing the spec; EncodePNGStream validates
// only FPS and carries a trunc-to-even scale filter for raw encode callers.
func (s FrameSpec) Validate() error {
	switch {
	case s.Width <= 0 || s.Height <= 0:
		return errors.New("capx: FrameSpec.Width/Height must be positive")
	case s.Width%2 != 0 || s.Height%2 != 0:
		return fmt.Errorf("capx: FrameSpec dimensions must be even for libx264/yuv420p (got %dx%d)", s.Width, s.Height)
	case math.IsNaN(s.Scale) || math.IsInf(s.Scale, 0) || s.Scale < 0 || s.Scale > maxFrameScale:
		return fmt.Errorf("capx: FrameSpec.Scale must be finite and in [0, %d] (got %v)", maxFrameScale, s.Scale)
	case s.FPS <= 0:
		return errors.New("capx: FrameSpec.FPS must be positive")
	case s.DurationFrames <= 0:
		return errors.New("capx: FrameSpec.DurationFrames must be positive")
	}
	return nil
}

// Renderer returns the Renderer view of the runtime (LocalChrome). On an
// inert runtime it returns ErrNotConfigured.
func (r *Runtime) Renderer() (Renderer, error) {
	if !r.Available() {
		return nil, ErrNotConfigured
	}
	return &LocalChromeRenderer{Runtime: r}, nil
}

// LocalChromeRenderer is the local headless-Chrome Renderer implementation
// over warm browser instances owned by its Runtime. Construct it via
// Runtime.Renderer (which enforces the gating contract); the exported type
// exists so the Renderer slot is a concrete, swappable value (the future
// RemoteHTTP implements the same interface).
type LocalChromeRenderer struct {
	Runtime *Runtime
}

// readyTimeout bounds the window.__player.ready wait. Generous by default:
// font/image decode of large projected documents can be slow on CI-class
// machines, and a false timeout is worse than a slow render.
const readyTimeout = 60 * time.Second

// RenderFrames implements the per-frame capture flow of design §3.3:
// fresh tab -> setDocumentContent -> wait player ready -> for each frame:
// pause(t, false) -> double rAF flush -> Page.captureScreenshot -> onFrame.
func (l *LocalChromeRenderer) RenderFrames(ctx context.Context, doc Doc, spec FrameSpec, onFrame FrameFunc) error {
	if err := l.precheck(doc, spec); err != nil {
		return err
	}
	inst, release, err := l.Runtime.acquire(ctx)
	if err != nil {
		return err
	}
	defer release()
	sess, err := inst.beginSession(ctx, doc, spec)
	if err != nil {
		return err
	}
	defer sess.close()
	for i := 0; i < spec.DurationFrames; i++ {
		if err := sess.captureFrame(ctx, i, spec, onFrame); err != nil {
			return err
		}
	}
	return nil
}

// SeekFrames implements FrameSeeker: the same session setup as RenderFrames,
// then one absolute seek per requested frame. Byte-identical frames to the
// walk (pinned by TestSeekFrames_MatchesSequentialWalk), at O(1) seeks.
func (l *LocalChromeRenderer) SeekFrames(ctx context.Context, doc Doc, spec FrameSpec, frames []int, onFrame FrameFunc) error {
	if err := l.precheck(doc, spec); err != nil {
		return err
	}
	if len(frames) == 0 {
		return errors.New("capx: SeekFrames needs at least one frame index")
	}
	for _, f := range frames {
		if f < 0 || f >= spec.DurationFrames {
			return fmt.Errorf("capx: SeekFrames frame %d out of range [0, %d)", f, spec.DurationFrames)
		}
	}
	inst, release, err := l.Runtime.acquire(ctx)
	if err != nil {
		return err
	}
	defer release()
	sess, err := inst.beginSession(ctx, doc, spec)
	if err != nil {
		return err
	}
	defer sess.close()
	for _, f := range frames {
		if err := sess.captureFrame(ctx, f, spec, onFrame); err != nil {
			return err
		}
	}
	return nil
}

// precheck holds the checks shared by RenderFrames and SeekFrames.
func (l *LocalChromeRenderer) precheck(doc Doc, spec FrameSpec) error {
	if !l.Runtime.Available() {
		return ErrNotConfigured
	}
	if err := spec.Validate(); err != nil {
		return err
	}
	if doc.HTML == "" {
		return errors.New("capx: Doc.HTML is empty")
	}
	if doc.TimelineID == "" {
		return errors.New("capx: Doc.TimelineID is empty")
	}
	return nil
}

// session is one configured tab ready to capture (viewport + network lock +
// document + player ready). Every capture job — render or snapshot — runs on
// one; the only difference is which frames it walks.
type session struct {
	inst       *browserInstance
	timelineID string
	tabCtx     context.Context
	stop       func() bool // detaches the caller-cancel hook (context.AfterFunc's stop)
	cancel     context.CancelFunc
	cdpCtx     *chromedp.Context
}

// beginSession runs one job's setup on the instance: it allocates a fresh tab
// (so no state leaks between documents), configures viewport + network lock,
// injects the document and waits for the player. The instance lock is held
// for the session's whole life — close() releases everything in order.
func (inst *browserInstance) beginSession(ctx context.Context, doc Doc, spec FrameSpec) (*session, error) {
	inst.mu.Lock()
	tabCtx, cancel := chromedp.NewContext(inst.ctx)
	// Propagate the CALLER's cancellation into the tab context. Deriving from
	// inst.ctx alone meant a job timeout / drain never interrupted the CDP
	// calls: the loop kept capturing long after the caller gave up, and a hung
	// protocol call held the only pool slot indefinitely — the interface
	// contract promises "canceling ctx aborts the loop".
	stop := context.AfterFunc(ctx, cancel)
	s := &session{inst: inst, timelineID: doc.TimelineID, tabCtx: tabCtx, stop: stop, cancel: cancel}

	// Eagerly create the target so configuration failures surface here
	// rather than mid-loop, and configure viewport + network lock in the
	// same protocol session. Scale 0/1 keeps the exact v1 protocol calls
	// (deviceScaleFactor 1); other scales ride the same override with a
	// fractional factor — viewport stays the authored canvas, the captured
	// bitmap scales (freefilm P0-6: the old code put the requested size in
	// the viewport and cropped the corner instead).
	scale := spec.Scale
	if scale == 0 {
		scale = 1
	}
	var err error
	if scale == 1 {
		_, err = chromedp.Run(tabCtx, chromedp.EmulateViewport(int64(spec.Width), int64(spec.Height)))
	} else {
		_, err = chromedp.Run(tabCtx, chromedp.EmulateViewport(int64(spec.Width), int64(spec.Height), chromedp.EmulateScale(scale)))
	}
	if err != nil {
		s.close()
		return nil, fmt.Errorf("capx: viewport: %w", err)
	}
	// Network lock: block every scheme/host/port/path so any accidental
	// remote reference in a projected document is a hard failure instead of a
	// nondeterministic fetch (design §4.4.5). Patterns use the URLPattern
	// constructor syntax, which requires an explicit scheme.
	cdpCtx := chromedp.FromContext(tabCtx)
	s.cdpCtx = cdpCtx
	if _, err := cdp.Call(tabCtx, cdpCtx.Target, network.SetBlockedURLs, network.SetBlockedURLsParams{
		URLPatterns: []*network.BlockPattern{{
			URLPattern: "*://*:*/*",
			Block:      true,
		}},
	}); err != nil {
		s.close()
		return nil, fmt.Errorf("capx: network lock: %w", err)
	}

	// setDocumentContent: the projected document enters the page without
	// any network round trip.
	tree, err := cdp.Call(tabCtx, cdpCtx.Target, page.GetFrameTree, cdp.Empty{})
	if err != nil {
		s.close()
		return nil, fmt.Errorf("capx: frame tree: %w", err)
	}
	if _, err := cdp.Call(tabCtx, cdpCtx.Target, page.SetDocumentContent, page.SetDocumentContentParams{
		FrameID: tree.FrameTree.Frame.ID,
		HTML:    doc.HTML,
	}); err != nil {
		s.close()
		return nil, fmt.Errorf("capx: set document: %w", err)
	}

	// Wait for the player's readiness signal (document.fonts.ready +
	// img.decode() all settled, per the projection contract).
	if err := awaitReady(tabCtx, readyTimeout); err != nil {
		s.close()
		return nil, err
	}
	return s, nil
}

// close tears the session down in reverse order and releases the instance
// lock. Safe to call on a partially-built session (nil fields are skipped).
func (s *session) close() {
	if s.stop != nil {
		s.stop()
	}
	if s.cancel != nil {
		s.cancel()
	}
	s.inst.mu.Unlock()
}

// captureFrame seeks the timeline to frame i and captures it: absolute pause
// + double rAF + player-error probe + screenshot, then onFrame.
func (s *session) captureFrame(ctx context.Context, i int, spec FrameSpec, onFrame FrameFunc) error {
	// Cancellation breaks the loop between frames.
	if err := s.tabCtx.Err(); err != nil {
		return fmt.Errorf("capx: render canceled at frame %d: %w", i, err)
	}
	tSec := float64(i) / float64(spec.FPS)
	if err := seekTimeline(s.tabCtx, s.timelineID, tSec); err != nil {
		return fmt.Errorf("capx: frame %d: %w", i, err)
	}
	// Fail-closed player error channel (delivery audit: the node consumer
	// used to paint NODE_CONSUMER_ERROR text into the frame while the
	// render job still succeeded). The projected player records the FIRST
	// fatal failure on __player.error; check it after every seek so an
	// error raised by a frame callback (node consumer render, effect
	// onUpdate hook) aborts the render instead of capturing a broken frame.
	if msg, perr := playerError(s.tabCtx); perr != nil {
		return fmt.Errorf("capx: frame %d: player error probe: %w", i, perr)
	} else if msg != "" {
		return fmt.Errorf("capx: frame %d: player error: %s", i, msg)
	}
	res, err := cdp.Call(s.tabCtx, s.cdpCtx.Target, page.CaptureScreenshot, page.CaptureScreenshotParams{
		Format:      page.CaptureScreenshotFormatPng,
		FromSurface: boolPtr(true),
		// Pin the capture geometry (v2.0 §9.2: defaults are not a
		// contract — a Chrome update changing any of them would silently
		// alter pixel output). Clip stays in CSS pixels; the bitmap comes
		// back scaled by the device scale factor.
		Clip: &page.Viewport{
			X: 0, Y: 0,
			Width:  float64(spec.Width),
			Height: float64(spec.Height),
			Scale:  1,
		},
		CaptureBeyondViewport: boolPtr(false),
	})
	if err != nil {
		return fmt.Errorf("capx: frame %d: capture: %w", i, err)
	}
	if len(res.Data) == 0 {
		return fmt.Errorf("capx: frame %d: capture returned empty PNG", i)
	}
	if err := onFrame(ctx, Frame{Index: i, Time: tSec, PNG: res.Data}); err != nil {
		return fmt.Errorf("capx: frame %d: onFrame: %w", i, err)
	}
	return nil
}

// playerError reads the projected player's fatal-error channel. The builder
// sets it on the FIRST fatal failure (resource gate at ready time, node
// consumer runtime error) and never clears it; "" means healthy.
func playerError(ctx context.Context) (string, error) {
	return chromedp.Run(ctx,
		chromedp.Evaluate[string]("String((window.__player && window.__player.error) || '')"))
}

// awaitReady polls window.__player.ready === true until it flips or the
// timeout expires. The projected player sets it after document.fonts.ready
// and every img.decode() resolved (determinism checklist §3.3).
func awaitReady(ctx context.Context, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		// Fail-closed resource gate (audit Q3 / Remotion delayRender
		// semantics): the player records the FIRST fatal resource failure on
		// __player.error and keeps ready=false — surface the root cause
		// instead of an opaque 60s timeout. Probe errors are non-fatal: the
		// ready-timeout reports those instead.
		playerErr, perr := playerError(ctx)
		_ = perr
		if playerErr != "" {
			return fmt.Errorf("capx: player resource failure: %s", playerErr)
		}
		ready, err := chromedp.Run(ctx,
			chromedp.Evaluate[bool]("window.__player && window.__player.ready === true"))
		if err == nil && ready {
			return nil
		}
		if time.Now().After(deadline) {
			if err != nil {
				return fmt.Errorf("capx: player ready probe failed: %w", err)
			}
			return fmt.Errorf("capx: player did not become ready within %s (broken or missing player script?)", timeout)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("capx: render canceled while waiting for player ready: %w", ctx.Err())
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// seekTimeline pauses the registered timeline at tSec seconds and flushes
// exactly two requestAnimationFrame ticks, as one awaited promise. The double
// rAF guarantees the compositor has presented the seeked state before the
// screenshot (design §3.3).
//
// pause is called with suppressEvents=false (2nd argument): GSAP defaults it
// to true, which would skip callbacks (onUpdate/onStart) during the seek
// render — effects that write DOM state in onUpdate (e.g. counter digits)
// would silently produce empty frames. Server-side rendering must show the
// same state a live playback would: every frame fires its callbacks (D-01).
func seekTimeline(ctx context.Context, timelineID string, tSec float64) error {
	expr := `(function(){
  var tl = window.__timelines && window.__timelines["` + jsEscape(timelineID) + `"];
  if (!tl) { throw new Error("timeline not registered under window.__timelines"); }
  tl.pause(` + strconv.FormatFloat(tSec, 'f', -1, 64) + `, false);
  return new Promise(function(resolve){
    requestAnimationFrame(function(){
      requestAnimationFrame(function(){ resolve(true); });
    });
  });
})()`
	if _, err := chromedp.Run(ctx,
		chromedp.Evaluate[bool](expr, chromedp.EvalAwaitPromise)); err != nil {
		return fmt.Errorf("capx: seek %q@%.4fs: %w", timelineID, tSec, err)
	}
	return nil
}

// jsEscape makes a Go string safe inside a double-quoted JS string literal.
// The projected TimelineID is caller-supplied; this keeps the generated
// expression well-formed for any id.
func jsEscape(s string) string {
	buf := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		case '"':
			buf = append(buf, '\\', '"')
		case '\\':
			buf = append(buf, '\\', '\\')
		case '\n':
			buf = append(buf, '\\', 'n')
		case '\r':
			buf = append(buf, '\\', 'r')
		case '\t':
			buf = append(buf, '\\', 't')
		default:
			buf = append(buf, c)
		}
	}
	return string(buf)
}

func boolPtr(b bool) *bool { return &b }
