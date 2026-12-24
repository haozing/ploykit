//go:build capx

package l1

// Real-render FPS resampling verification (remediation plan Task 3 Step 3,
// audit F-01): fps is a SAMPLING rate, not a retimer. The SAME 90-frame 30fps
// (3s) node sampled at 24/30/60 must produce 72/90/180 frames of the SAME
// three seconds — the node's enter midpoint, its window-complete boundary and
// the loop unit's bounce peaks all land within one output frame of their
// source-clock times, and nothing accelerates, decelerates or truncates.
//
// Fixtures (all verified node packages already used by this lane):
//
//	task27-node  comparison-demo, bundle frameCount 90 @30fps = 3s, enter
//	             animation opacity 0→1 on bundle frames [0,12] (events.enter
//	             {0,12}) — the plan's "90 帧、30fps、3 秒节点" verbatim.
//	             Window [0,90) spans the whole main film, so "no window
//	             truncation" is observed as: still painted on the LAST output
//	             frame at every rate.
//	audit-node   char-probe, bundle frameCount 60 — window [0,60) ends at
//	             t=2.0s BEFORE the film ends, giving the in-film
//	             complete/hide boundary the 90-frame node cannot show (its
//	             window end coincides with the film end).
//	audit-node-loop
//	             loop-char, bundle frameCount 120 @30fps, one baked bounce
//	             cycle per 15 frames (translateY keys (0,0)(8,-24)(15,0)…),
//	             peaks at source frames 8+15k — the loop-peak milestone. Its
//	             window must fit the film (EndFrameExclusive ≤
//	             DurationFrames), so the loop lane runs its own 4s@30 film
//	             (window [0,120)); deviation from the plan's single-film
//	             wording, recorded in the closeout.
//
// Per rate (TestRenderFPS_24/30/60):
//
//	BuildSamplingPlan: SourceFPS=30, OutputFPS=rate, DurationSec=3s,
//	OutputFrames = ceil(3×rate) = 72/90/180 — asserted BEFORE rendering.
//	Full encode through the production frame stream (FrameWriter →
//	EncodePNGStream): rendered frames == OutputFrames, ffprobe nb_frames ==
//	OutputFrames, ffprobe duration ≈ 3s at every rate.
//	Seek probes: enter midpoint (comparison-node strip luminance crosses half
//	its steady value at t=6/30=0.2s), complete boundary (char-probe blue ink
//	vanishes at t=2.0s), loop peaks (argmax rise within ±1 output frame of
//	(8+15k)/30), no truncation (comparison painted on the last frame, char
//	gone after 2.0s at every rate).
//
// TestRenderFPS_SameClockSamePicture is the no-retime discriminator: at the
// wall-clock times all three rates sample exactly (t = a/6 s → output frames
// 4a/5a/10a), the pictures must match across rates. If fps ever retimed the
// composition, a 24fps film would show different content at the same
// wall-clock instant than the 30/60 films.
//
// Run:
//
//	cd example && CAPX_TEST_CHROME='<chrome.exe>' \
//	  go test -tags capx ./internal/video/testdata -run 'TestRenderFPS' -count=1

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/haozing/ploykit/platform/capx"
	"github.com/haozing/ploykit/platform/storagex"
	"github.com/stretchr/testify/require"

	videoapp "myproduct/internal/video/app"
)

const (
	fpsMainW, fpsMainH = 1280, 800
	fpsMainDurSec      = 3.0 // 90 source frames @30fps
	fpsLoopW, fpsLoopH = 960, 540
	fpsLoopDurSec      = 4.0 // 120 source frames @30fps

	// fpsOutputFrames pins the plan-mandated counts: the same 3 seconds
	// sampled at 24/30/60 (main film) and the same 4 seconds (loop film).
)

var (
	// The plan-mandated output frame counts: ceil(3s × rate) and ceil(4s × rate).
	fpsMainOutputFrames = map[int]int{24: 72, 30: 90, 60: 180}
	fpsLoopOutputFrames = map[int]int{24: 96, 30: 120, 60: 240}
)

const (
	// fpsCharInkMin separates "the char is painted" (its body is thousands
	// of blue px) from empty; fpsPeakRiseMin/Max bracket the loop's baked
	// ~24px bounce amplitude (audit measured 24±2).
	fpsCharInkMin  = 2000
	fpsPeakRiseMin = 16
	fpsPeakRiseMax = 32
)

// Disjoint probe regions: the comparison-node element box, the char box and
// the loop box — ink measurements never cross-contaminate.
var (
	fpsCmpRegion  = [4]int{0, 0, 960, 540}
	fpsCharRegion = [4]int{980, 20, 1220, 240}
	fpsLoopRegion = [4]int{0, 0, 240, 260}
)

// fpsEncodeAll renders the whole film through the production path
// (RenderFrames → FrameWriter → EncodePNGStream), returns the frame count and
// the ffprobe result of the encoded MP4.
func fpsEncodeAll(t *testing.T, rt *capx.Runtime, html []byte, spec capx.FrameSpec) (int, probeInfo) {
	t.Helper()
	rend, err := rt.Renderer()
	require.NoError(t, err)
	frames := 0
	path := filepath.Join(t.TempDir(), fmt.Sprintf("fps-%d.mp4", spec.FPS))
	out, err := os.Create(path)
	require.NoError(t, err)
	pr, pw := io.Pipe()
	fw := capx.NewFrameWriter(pw)
	encDone := make(chan error, 1)
	go func() {
		encDone <- rt.EncodePNGStream(t.Context(), out, spec, pr, capx.EncodeOptions{})
		_ = pr.Close()
	}()
	require.NoError(t, rend.RenderFrames(t.Context(),
		capx.Doc{HTML: string(html), TimelineID: "main"}, spec,
		func(_ context.Context, f capx.Frame) error {
			frames++
			return fw.WriteFrame(f.PNG)
		}))
	require.NoError(t, pw.Close())
	require.NoError(t, <-encDone)
	require.NoError(t, out.Close())

	res, err := probeMP4(t.Context(), ffmpegPath(t), ffprobePath(), path)
	require.NoError(t, err)
	return frames, res.info
}

// fpsSeekFrames captures exactly the listed frame indices via capx's direct
// seek (FrameSeeker) — O(1) per probe, the same capture path the snapshot
// bridge uses.
func fpsSeekFrames(t *testing.T, rt *capx.Runtime, html []byte, spec capx.FrameSpec, want []int) map[int]image.Image {
	t.Helper()
	rend, err := rt.Renderer()
	require.NoError(t, err)
	seeker, ok := rend.(capx.FrameSeeker)
	require.True(t, ok, "LocalChromeRenderer must implement FrameSeeker")
	got := map[int]image.Image{}
	require.NoError(t, seeker.SeekFrames(t.Context(),
		capx.Doc{HTML: string(html), TimelineID: "main"}, spec, want,
		func(_ context.Context, f capx.Frame) error {
			got[f.Index] = task27DecodePNG(t, f.PNG)
			return nil
		}))
	require.Len(t, got, len(want), "every probed frame must be captured")
	return got
}

// fpsMeanLum is the mean luminance (0..1) of a region, sampled on a stride —
// the comparison node fades in as ONE opacity group, so region luminance is a
// linear proxy for its enter progress over the black stage.
func fpsMeanLum(img image.Image, reg [4]int) float64 {
	var sum float64
	var n int
	for y := reg[1]; y < reg[3]; y += 3 {
		for x := reg[0]; x < reg[2]; x += 3 {
			r, g, b, _ := img.At(x, y).RGBA()
			sum += float64(r>>8) + float64(g>>8) + float64(b>>8)
			n++
		}
	}
	if n == 0 {
		return 0
	}
	return sum / (float64(n) * 3 * 255)
}

// fpsBlueCount counts "character blue" pixels (the audit fixtures' #4a90e2
// family) in a region — presence/absence of a node body.
func fpsBlueCount(img image.Image, reg [4]int) int {
	count := 0
	for y := reg[1]; y < reg[3]; y++ {
		for x := reg[0]; x < reg[2]; x++ {
			r, g, b, _ := img.At(x, y).RGBA()
			if int(b>>8) > int(r>>8)+50 && int(b>>8) > int(g>>8)+10 {
				count++
			}
		}
	}
	return count
}

// fpsBlueTop is the first blue row (top edge of the bouncing body).
func fpsBlueTop(img image.Image, reg [4]int) int {
	for y := reg[1]; y < reg[3]; y++ {
		for x := reg[0]; x < reg[2]; x++ {
			r, g, b, _ := img.At(x, y).RGBA()
			if int(b>>8) > int(r>>8)+50 && int(b>>8) > int(g>>8)+10 {
				return y
			}
		}
	}
	return -1
}

// fpsLoadComparison loads the task27 comparison-demo package (with its font
// binding) exactly the way the task27 reference lane wires it.
func fpsLoadComparison(t *testing.T, store *task27Store, loader *videoapp.NodePackageLoader) *videoapp.NodeRef {
	t.Helper()
	manifestBytes, err := os.ReadFile(filepath.Join("task27-node", "node.manifest.json"))
	require.NoError(t, err)
	var keys task27ManifestKeys
	require.NoError(t, json.Unmarshal(manifestBytes, &keys))
	bundleBytes, err := os.ReadFile(filepath.Join("task27-node", "node.bundle.json"))
	require.NoError(t, err)
	fontBytes, err := os.ReadFile(filepath.Join("..", "app", "assets", "fonts", "notosanssc-vf-subset.woff2"))
	require.NoError(t, err)
	fontKey := "video/ws-demo/fonts/noto.woff2"
	store.objects[keys.ManifestKey] = manifestBytes
	store.objects[keys.BundleKey] = bundleBytes
	store.objects[fontKey] = fontBytes
	ref, err := loader.DescriptorFromManifest(t.Context(), keys.ManifestKey)
	require.NoError(t, err)
	ref.AtFrame = afIntPtr(0) // window [0,90): the node IS the 3s film
	ref.Fonts = []videoapp.NodeFontBinding{{
		ArtifactFamily: keys.FontFamilies[0],
		Key:            fontKey,
		Family:         "Noto Sans SC Sub",
		SHA256:         task27SHA(fontBytes),
	}}
	_, err = loader.Load(t.Context(), ref)
	require.NoError(t, err)
	return ref
}

// fpsProject renders the IR through the same projector the pipeline uses.
func fpsProject(t *testing.T, store *task27Store, loader *videoapp.NodePackageLoader, ir *videoapp.IR) []byte {
	t.Helper()
	resolver := videoapp.DataURIResolver{
		Loader: func(ctx context.Context, key string) (io.ReadCloser, storagex.Object, error) {
			return store.Open(ctx, key)
		},
	}
	html, err := videoapp.NewProjector(resolver).WithNodes(loader).HTML(t.Context(), ir, "")
	require.NoError(t, err)
	return html
}

// fpsMainFixture builds the 3s@30 main film: the comparison-demo node (90
// frames, the plan's node) plus char-probe (60 frames) for the in-film
// complete boundary.
func fpsMainFixture(t *testing.T) (*videoapp.IR, []byte) {
	t.Helper()
	store := newTask27Store()
	loader := &videoapp.NodePackageLoader{Store: store, Workspace: "ws-demo"}
	cmpRef := fpsLoadComparison(t, store, loader)
	charRef := auditLoadChar(t, store, loader, 0) // manifest frameCount 60
	ir := &videoapp.IR{
		SchemaVersion: videoapp.IRSchemaVersion,
		Meta:          videoapp.Meta{FPS: 30, Width: fpsMainW, Height: fpsMainH, DurationSec: fpsMainDurSec},
		Script:        "FPS 采样夹具：90 帧 30fps 3 秒节点 + 60 帧完成边界。",
		Elements: []videoapp.Element{
			{ID: "cmp-90", Type: videoapp.ElementNode, X: 0, Y: 0, W: 960, H: 540, Z: 1, Node: cmpRef},
			{ID: "char-60", Type: videoapp.ElementNode, X: 980, Y: 20, W: 240, H: 220, Z: 2, Node: charRef},
		},
	}
	require.NoError(t, videoapp.Validate(ir))
	return ir, fpsProject(t, store, loader, ir)
}

// fpsLoopFixture builds the 4s@30 loop film: loop-char's baked 15-frame
// bounce cycle, peaks at source frames 8+15k.
func fpsLoopFixture(t *testing.T) (*videoapp.IR, []byte) {
	t.Helper()
	store := newTask27Store()
	loader := &videoapp.NodePackageLoader{Store: store, Workspace: "ws-demo"}
	loopRef := auditLoadNode(t, store, loader, "audit-node-loop", 0) // manifest frameCount 120
	ir := &videoapp.IR{
		SchemaVersion: videoapp.IRSchemaVersion,
		Meta:          videoapp.Meta{FPS: 30, Width: fpsLoopW, Height: fpsLoopH, DurationSec: fpsLoopDurSec},
		Script:        "FPS 采样夹具：15 帧循环峰值。",
		Elements: []videoapp.Element{
			{ID: "loop", Type: videoapp.ElementNode, X: 0, Y: 0, W: 240, H: 260, Z: 1, Node: loopRef},
		},
	}
	require.NoError(t, videoapp.Validate(ir))
	return ir, fpsProject(t, store, loader, ir)
}

// fpsAssertPlan pins the SamplingPlan contract for one rate BEFORE any
// rendering: the source clock is untouched, the duration is the source
// duration, and the output frame count is exactly ceil(duration × rate).
func fpsAssertPlan(t *testing.T, ir *videoapp.IR, rate int, wantDur float64, wantFrames int) videoapp.SamplingPlan {
	t.Helper()
	plan := videoapp.BuildSamplingPlan(ir, rate)
	require.Equal(t, 30, plan.SourceFPS, "source fps must stay the composition clock")
	require.Equal(t, rate, plan.OutputFPS, "output fps is the sampling rate")
	require.Equal(t, wantDur, plan.DurationSec, "sampling never changes the duration")
	require.Equal(t, wantFrames, plan.OutputFrames, "output frames = ceil(duration × rate)")
	return plan
}

// fpsInRange appends lo..hi clamped to [0, n) into acc.
func fpsInRange(acc []int, lo, hi, n int) []int {
	for k := lo; k <= hi; k++ {
		if k >= 0 && k < n {
			acc = append(acc, k)
		}
	}
	return acc
}

// fpsSortedUnique sorts and dedupes probe indices.
func fpsSortedUnique(idx []int) []int {
	seen := map[int]bool{}
	out := idx[:0]
	for _, k := range idx {
		if !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	sort.Ints(out)
	return out
}

// fpsOneFrameTolerance is "误差不超过一个输出帧": the milestone time may drift
// by at most one output-grid step.
func fpsOneFrameTolerance(rate int) float64 { return 1/float64(rate) + 1e-9 }

// fpsRunMainLane verifies the plan's main film at one output rate: plan
// contract, full encode (frame count + duration), enter midpoint, complete
// boundary, and no window truncation.
func fpsRunMainLane(t *testing.T, rate int) {
	t.Helper()
	ir, html := fpsMainFixture(t)
	wantFrames := fpsMainOutputFrames[rate]
	plan := fpsAssertPlan(t, ir, rate, fpsMainDurSec, wantFrames)

	rt := geomRuntime(t)
	spec := capx.FrameSpec{
		Width: fpsMainW, Height: fpsMainH, Scale: 0,
		FPS: plan.OutputFPS, DurationFrames: plan.OutputFrames,
	}

	// Full encode: the film is 72/90/180 frames of ~3 seconds.
	frames, info := fpsEncodeAll(t, rt, html, spec)
	require.Equal(t, wantFrames, frames, "captured frame count")
	if info.NBFrames > 0 {
		require.Equal(t, wantFrames, info.NBFrames, "encoded nb_frames")
	}
	if info.Duration > 0 {
		require.InDelta(t, fpsMainDurSec, info.Duration, 0.15,
			"the film is ~3 seconds at every sampling rate")
	}

	// Probe frames around the two milestones, a sanity frame before the
	// complete boundary, a steady-state frame, and the last frame.
	kHalf := int(math.Round(0.2 * float64(rate))) // enter midpoint t=6/30
	kTwo := int(math.Round(2.0 * float64(rate)))  // char window end t=60/30
	kSanity := int(math.Round(1.5 * float64(rate)))
	kSteady := int(math.Round(1.0 * float64(rate)))
	idx := fpsSortedUnique(fpsInRange(nil, kHalf-3, kHalf+3, wantFrames))
	idx = fpsSortedUnique(fpsInRange(idx, kTwo-3, kTwo+3, wantFrames))
	idx = fpsSortedUnique(fpsInRange(idx, kSanity-1, kSanity+1, wantFrames))
	idx = fpsSortedUnique(fpsInRange(idx, kSteady, kSteady, wantFrames))
	idx = fpsSortedUnique(fpsInRange(idx, wantFrames-1, wantFrames-1, wantFrames))
	idx = fpsSortedUnique(fpsInRange(idx, 0, 0, wantFrames)) // frame 0: enter baseline
	probed := fpsSeekFrames(t, rt, html, spec, idx)

	// Enter midpoint: the comparison package declares background "page", so
	// the white page is there from frame 0 and the enter fade paints the
	// (darker) content ON TOP — region luminance falls affinely from its
	// frame-0 baseline to steady while opacity runs 0→1 over bundle frames
	// [0,12]. The midpoint of that fall (=(baseline+steady)/2) is crossed
	// within one output frame of the enter midpoint t=6/30=0.2s at every rate.
	lum := map[int]float64{}
	for k, img := range probed {
		lum[k] = fpsMeanLum(img, fpsCmpRegion)
	}
	steady := lum[kSteady]
	baseline := lum[0]
	require.Greater(t, steady, 0.02, "comparison node must paint at steady state")
	require.Greater(t, baseline, steady, "enter fade must start from the bare page")
	midThreshold := (baseline + steady) / 2
	firstHalf := -1
	for _, k := range idx {
		if k >= 1 && k <= kHalf+3 && lum[k] <= midThreshold {
			firstHalf = k
			break
		}
	}
	require.GreaterOrEqual(t, firstHalf, 0, "enter midpoint must be sampled")
	t.Logf("fps=%d: enter midpoint crossed at frame %d (t=%.4fs, want ~0.2s), lum %.4f→%.4f",
		rate, firstHalf, float64(firstHalf)/float64(rate), baseline, steady)
	require.LessOrEqualf(t, math.Abs(float64(firstHalf)/float64(rate)-0.2),
		fpsOneFrameTolerance(rate), "enter midpoint drift >1 output frame (crossed at %d)", firstHalf)

	// Complete boundary: the char paints before its 60-frame window ends and
	// vanishes within one output frame of t=2.0s — at every rate.
	require.Greaterf(t, fpsBlueCount(probed[kSanity], fpsCharRegion), fpsCharInkMin,
		"char must paint before its window ends (frame %d)", kSanity)
	lastInk := -1
	for _, k := range idx {
		if k >= kTwo-3 && k <= kTwo+3 && fpsBlueCount(probed[k], fpsCharRegion) > fpsCharInkMin {
			lastInk = k
		}
	}
	require.GreaterOrEqual(t, lastInk, 0, "char must paint up to its window end")
	require.LessOrEqualf(t, math.Abs(float64(lastInk)/float64(rate)-2.0),
		fpsOneFrameTolerance(rate), "complete boundary drift >1 output frame (last ink at %d)", lastInk)
	require.Zerof(t, fpsBlueCount(probed[wantFrames-1], fpsCharRegion),
		"char must stay hidden after its window at every sampling rate")

	// No window truncation: the 90-frame node spans the whole film — painted
	// on the LAST output frame at every rate, at its steady-state level.
	require.Greaterf(t, lum[wantFrames-1], steady*0.9,
		"comparison node truncated before the film end (last-frame luminance)")
}

// fpsRunLoopLane verifies the loop-peak milestone at one output rate: the
// argmax-rise output frame of every bounce period lands within one output
// frame of the source-clock peak time (8+15k)/30, and the peaks keep their
// ~24px amplitude — sampling neither accelerates nor flattens the loop.
func fpsRunLoopLane(t *testing.T, rate int) {
	t.Helper()
	ir, html := fpsLoopFixture(t)
	wantFrames := fpsLoopOutputFrames[rate]
	plan := fpsAssertPlan(t, ir, rate, fpsLoopDurSec, wantFrames)

	rt := geomRuntime(t)
	spec := capx.FrameSpec{
		Width: fpsLoopW, Height: fpsLoopH, Scale: 0,
		FPS: plan.OutputFPS, DurationFrames: plan.OutputFrames,
	}

	// Probe ±2 output frames around each source-clock peak and the rest
	// baseline at t=0.5s (source frame 15 — a rest key at every rate).
	idx := fpsSortedUnique(fpsInRange(nil, int(math.Round(0.5*float64(rate)))-1,
		int(math.Round(0.5*float64(rate)))+1, wantFrames))
	peakCenters := map[int]int{} // probe-center → period
	for m := 0; m <= 6; m++ {
		center := int(math.Round(float64(8+15*m) / 30 * float64(rate)))
		idx = fpsSortedUnique(fpsInRange(idx, center-2, center+2, wantFrames))
		peakCenters[m] = center
	}
	probed := fpsSeekFrames(t, rt, html, spec, idx)

	restK := int(math.Round(0.5 * float64(rate)))
	restY := fpsBlueTop(probed[restK], fpsLoopRegion)
	require.GreaterOrEqual(t, restY, 0, "loop body must paint at rest")

	for m := 0; m <= 6; m++ {
		peakT := float64(8+15*m) / 30
		bestK, bestRise := -1, -1
		for k := peakCenters[m] - 2; k <= peakCenters[m]+2; k++ {
			if k < 0 || k >= wantFrames {
				continue
			}
			top := fpsBlueTop(probed[k], fpsLoopRegion)
			if top < 0 {
				continue
			}
			if rise := restY - top; rise > bestRise {
				bestK, bestRise = k, rise
			}
		}
		require.GreaterOrEqualf(t, bestK, 0, "period %d: peak must paint", m)
		require.LessOrEqualf(t, bestRise, fpsPeakRiseMax, "period %d: rise beyond baked amplitude", m)
		require.GreaterOrEqualf(t, bestRise, fpsPeakRiseMin,
			"period %d: peak flattened (rise=%d) — sampling must not damp the loop", m, bestRise)
		require.LessOrEqualf(t, math.Abs(float64(bestK)/float64(rate)-peakT),
			fpsOneFrameTolerance(rate),
			"period %d: loop peak drift >1 output frame (argmax at %d, want ~%.3fs)", m, bestK, peakT)
	}
}

// TestRenderFPS_24 / _30 / _60 are the plan-mandated lanes (plan Task 3
// Step 3): the same 90-frame 30fps 3-second node at each output rate.
func TestRenderFPS_24(t *testing.T) {
	fpsRunMainLane(t, 24)
	fpsRunLoopLane(t, 24)
}

func TestRenderFPS_30(t *testing.T) {
	fpsRunMainLane(t, 30)
	fpsRunLoopLane(t, 30)
}

func TestRenderFPS_60(t *testing.T) {
	fpsRunMainLane(t, 60)
	fpsRunLoopLane(t, 60)
}

// TestRenderFPS_SameClockSamePicture is the no-retime discriminator: at the
// wall-clock instants all three rates sample exactly (t = a/6 s → output
// frames 4a@24 / 5a@30 / 10a@60), the pictures must be the same. If fps
// retimed anything, the 24fps film would diverge from the 30/60 films at the
// same wall-clock instant.
func TestRenderFPS_SameClockSamePicture(t *testing.T) {
	_, html := fpsMainFixture(t)
	rt := geomRuntime(t)

	byRate := map[int]map[int]image.Image{}
	for rate, wantFrames := range fpsMainOutputFrames {
		spec := capx.FrameSpec{Width: fpsMainW, Height: fpsMainH, FPS: rate, DurationFrames: wantFrames}
		idx := make([]int, 0, 18)
		for a := 0; a <= 17; a++ {
			idx = append(idx, a*fpsMainOutputFrames[rate]/18) // t = a/6 s, exact
		}
		byRate[rate] = fpsSeekFrames(t, rt, html, spec, idx)
	}

	for a := 1; a <= 17; a++ {
		for _, rate := range []int{24, 60} {
			ref := byRate[30][a*5] // 30fps frame at t=a/6
			got := byRate[rate][a*fpsMainOutputFrames[rate]/18]
			mae, refInk, gotInk := task27MAE(ref, got)
			require.Lessf(t, mae, 2.0,
				"t=%.4fs: %dfps frame diverges from the 30fps frame (MAE=%.3f) — fps must not retime", float64(a)/6, rate, mae)
			if refInk > 100 {
				ratio := float64(gotInk) / float64(refInk)
				require.Greaterf(t, ratio, 0.9, "t=%.4fs: %dfps ink coverage diverges", float64(a)/6, rate)
				require.Lessf(t, ratio, 1.1, "t=%.4fs: %dfps ink coverage diverges", float64(a)/6, rate)
			}
		}
	}
}
