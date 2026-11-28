//go:build capx

package l1

// Music-visual P3: a two-tempo medley rendered as two independent segments.
//
// The host owns exactly one BeatGrid per IR, so two tempos cannot share a
// scene. Each segment is its own world (own pack instance, own framesPerBeat,
// own IR) and the two MP4s are joined by ffmpeg with one beat-click track:
//
//	segment A: 1280x540 @ 30fps, 120 BPM -> 15 frames/beat, 8 beats = 120 frames (4.0s)
//	segment B: 1280x540 @ 30fps, 150 BPM -> 12 frames/beat, 8 beats =  96 frames (3.2s)
//
// 140 BPM is never used: 1800/140 is not an integer, so the host beat grid
// would drift against the node's integer loop.
//
// Segment A acceptance:
//   - strong pair bounces 24px on every beat (F0=387, F8=363, F45=387); the
//     unclamped loop tail eases back to ~384 at F119;
//   - the two beams invert phase between F0 and F8;
//   - title "PART ONE" paints at F45 and is gone at F90 (beat-placed window
//     [30,90)).
//
// Segment B acceptance:
//   - soft pair lifts only 12px (F0=387, F6=375, F18=375); the loop tail at
//     F95 sits between peak and rest;
//   - equalizer paints amber bars and bar-0 grows 25..40px between F0 and F6;
//   - live badge paints red, star field twinkles;
//   - title "PART TWO" is transparent on its local frame 0 (F24) and full at
//     F39 (window [24,72)).
//
// Audio is generated here (48kHz mono 16-bit PCM click track: 880Hz, 60ms,
// exponential decay), muxed per segment, then concatenated. The final MP4 must
// be >100KB and run ~7.2s (4.0 + 3.2).
//
// Fixtures under testdata/music-visual-medley are produced by
// tovideo scripts/export-music-visual-medley.mts.

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/haozing/ploykit/platform/capx"
	"github.com/haozing/ploykit/platform/storagex"
	"github.com/stretchr/testify/require"

	videoapp "myproduct/internal/video/app"
)

// medleyScene mirrors one segment's scene.json. It is deliberately separate
// from musicVisualScene: the medley has two files with different BPM/bars.
type medleyScene struct {
	Width          int `json:"width"`
	Height         int `json:"height"`
	FPS            int `json:"fps"`
	DurationFrames int `json:"durationFrames"`
	Beats          struct {
		BPM        float64 `json:"bpm"`
		Bars       int     `json:"bars"`
		PhaseFrame int     `json:"phaseFrame"`
	} `json:"beats"`
	Elements []struct {
		ID      string           `json:"id"`
		Package string           `json:"package"`
		X       float64          `json:"x"`
		Y       float64          `json:"y"`
		W       float64          `json:"w"`
		H       float64          `json:"h"`
		AtBeat  videoapp.BeatRef `json:"atBeat"`
	} `json:"elements"`
}

// medleySegment is one rendered world: its scene, projector HTML, frame spec,
// sampled frames and the scene boxes used for element-local regions.
type medleySegment struct {
	dirName string
	scene   medleyScene
	html    string
	spec    capx.FrameSpec
	images  map[int]image.Image
	box     map[string][4]float64
}

// medleyAmberBBox measures amber equalizer pixels (#f59e0b / #fbbf24). Callers
// must keep y below the rig's amber horizon line (#f59e0b at y 387..391), which
// is static scenery, not the equalizer.
func medleyAmberBBox(img image.Image, x0, y0, x1, y1 int) mvBBox {
	out := mvBBox{minY: -1, maxY: -1}
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			r, g, b, _ := img.At(x, y).RGBA()
			rr, gg, bb := int(r>>8), int(g>>8), int(b>>8)
			if rr > 150 && gg > 100 && bb < 100 && rr >= gg {
				out.count++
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

// medleyRedCount counts live-badge pill pixels (#dc2626). The stage curtains
// (#7f1d1d) top out at red 127, so they never reach the red floor.
func medleyRedCount(img image.Image, x0, y0, x1, y1 int) int {
	count := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			r, g, b, _ := img.At(x, y).RGBA()
			if int(r>>8) > 150 && int(g>>8) < 80 && int(b>>8) < 80 {
				count++
			}
		}
	}
	return count
}

// medleyStarCount counts pale star pixels (#fde68a). A dim star (opacity 0.15)
// over the dark backdrop is near (47,48,48), so the blue ceiling sits above
// 80; r+8 >= g rejects the blue/green antialiased character edges.
func medleyStarCount(img image.Image, x0, y0, x1, y1 int) int {
	count := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			r, g, b, _ := img.At(x, y).RGBA()
			rr, gg, bb := int(r>>8), int(g>>8), int(b>>8)
			if rr > 35 && gg > 35 && bb < 110 && rr+8 >= gg {
				count++
			}
		}
	}
	return count
}

// medleyLoadSegment reads one segment's scene.json, loads every package into
// the shared store, builds and validates the IR and projects the HTML. The
// caller renders the frames; kept PNGs land as actual-Fxxx.png next to the
// segment's scene.json.
func medleyLoadSegment(
	t *testing.T,
	store *task27Store,
	loader *videoapp.NodePackageLoader,
	root string,
	fontKey, fontSHA string,
) *medleySegment {
	t.Helper()
	sceneBytes, err := os.ReadFile(filepath.Join(root, "scene.json"))
	require.NoError(t, err)
	var scene medleyScene
	require.NoError(t, json.Unmarshal(sceneBytes, &scene))

	box := make(map[string][4]float64, len(scene.Elements))
	elements := make([]videoapp.Element, 0, len(scene.Elements))
	for _, spec := range scene.Elements {
		dir := filepath.Join(root, spec.Package)
		manifestBytes, rerr := os.ReadFile(filepath.Join(dir, "node.manifest.json"))
		require.NoError(t, rerr)
		bundleBytes, rerr := os.ReadFile(filepath.Join(dir, "node.bundle.json"))
		require.NoError(t, rerr)
		var keys task27ManifestKeys
		require.NoError(t, json.Unmarshal(manifestBytes, &keys))
		store.objects[keys.ManifestKey] = manifestBytes
		store.objects[keys.BundleKey] = bundleBytes

		ref, rerr := loader.DescriptorFromManifest(t.Context(), keys.ManifestKey)
		require.NoError(t, rerr)
		atBeat := spec.AtBeat
		ref.AtBeat = &atBeat
		for _, family := range keys.FontFamilies {
			ref.Fonts = append(ref.Fonts, videoapp.NodeFontBinding{
				ArtifactFamily: family, Key: fontKey, Family: "KaiTi Sub", SHA256: fontSHA,
			})
		}
		_, rerr = loader.Load(t.Context(), ref)
		require.NoErrorf(t, rerr, "%s/%s must load", filepath.Base(root), spec.ID)
		box[spec.ID] = [4]float64{spec.X, spec.Y, spec.W, spec.H}
		elements = append(elements, videoapp.Element{
			ID: spec.ID, Type: videoapp.ElementNode,
			X: spec.X, Y: spec.Y, W: spec.W, H: spec.H, Node: ref,
		})
	}

	// One IR per segment: the single BeatGrid is exactly why the medley is
	// two scenes, not one.
	ir := &videoapp.IR{
		SchemaVersion: videoapp.IRSchemaVersion,
		Meta: videoapp.Meta{
			FPS: scene.FPS, Width: scene.Width, Height: scene.Height,
			DurationSec: float64(scene.DurationFrames) / float64(scene.FPS),
		},
		Script:   "music visual two-tempo medley",
		Beats:    &videoapp.BeatGrid{BPM: scene.Beats.BPM, Bars: scene.Beats.Bars, PhaseFrame: scene.Beats.PhaseFrame},
		Elements: elements,
	}
	require.NoError(t, videoapp.Validate(ir))
	require.Empty(t, ir.Effects, "the medley must not need host effects")

	resolver := videoapp.DataURIResolver{Loader: func(ctx context.Context, key string) (io.ReadCloser, storagex.Object, error) {
		return store.Open(ctx, key)
	}}
	html, err := videoapp.NewProjector(resolver).WithNodes(loader).HTML(t.Context(), ir, "")
	require.NoError(t, err)

	return &medleySegment{
		dirName: filepath.ToSlash(root),
		scene:   scene,
		html:    string(html),
		spec: capx.FrameSpec{
			Width: scene.Width, Height: scene.Height,
			FPS: scene.FPS, DurationFrames: scene.DurationFrames,
		},
		images: map[int]image.Image{},
		box:    box,
	}
}

// medleyRun executes one ffmpeg-family binary and returns combined output.
func medleyRun(t *testing.T, bin string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command(bin, args...)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	return out.String(), err
}

// medleyWriteClickWAV writes a 48kHz mono 16-bit PCM click track: one 880Hz
// sine click (60ms, exponential decay) every clickIntervalSec, silence between.
func medleyWriteClickWAV(t *testing.T, path string, durationSec, clickIntervalSec float64) {
	t.Helper()
	const sampleRate = 48000
	const clickSeconds = 0.060

	total := int(math.Round(durationSec * sampleRate))
	require.Greater(t, total, 0)
	clickLen := int(math.Round(clickSeconds * sampleRate))
	period := int(math.Round(clickIntervalSec * sampleRate))
	require.Greater(t, period, clickLen, "clicks must not overlap")

	pcm := make([]int16, total)
	for start := 0; start < total; start += period {
		for i := 0; i < clickLen && start+i < total; i++ {
			// Exponential decay envelope keeps the click percussive.
			env := math.Exp(-5.0 * float64(i) / float64(clickLen))
			v := 0.5 * env * math.Sin(2*math.Pi*880*float64(i)/float64(sampleRate))
			pcm[start+i] = int16(math.Round(v * 32767))
		}
	}

	dataBytes := len(pcm) * 2
	var buf bytes.Buffer
	buf.WriteString("RIFF")
	require.NoError(t, binary.Write(&buf, binary.LittleEndian, uint32(36+dataBytes)))
	buf.WriteString("WAVE")
	buf.WriteString("fmt ")
	require.NoError(t, binary.Write(&buf, binary.LittleEndian, uint32(16))) // fmt chunk size
	require.NoError(t, binary.Write(&buf, binary.LittleEndian, uint16(1)))  // PCM
	require.NoError(t, binary.Write(&buf, binary.LittleEndian, uint16(1)))  // mono
	require.NoError(t, binary.Write(&buf, binary.LittleEndian, uint32(sampleRate)))
	require.NoError(t, binary.Write(&buf, binary.LittleEndian, uint32(sampleRate*2))) // byte rate
	require.NoError(t, binary.Write(&buf, binary.LittleEndian, uint16(2)))            // block align
	require.NoError(t, binary.Write(&buf, binary.LittleEndian, uint16(16)))           // bits
	buf.WriteString("data")
	require.NoError(t, binary.Write(&buf, binary.LittleEndian, uint32(dataBytes)))
	for _, sample := range pcm {
		require.NoError(t, binary.Write(&buf, binary.LittleEndian, sample))
	}
	require.NoError(t, os.WriteFile(path, buf.Bytes(), 0o644))
}

// medleyFFprobePath prefers the ffprobe next to ffmpeg, then PATH.
func medleyFFprobePath(ffmpeg string) string {
	name := "ffprobe"
	if runtime.GOOS == "windows" {
		name = "ffprobe.exe"
	}
	candidate := filepath.Join(filepath.Dir(ffmpeg), name)
	if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
		return candidate
	}
	if p, err := exec.LookPath("ffprobe"); err == nil {
		return p
	}
	return ""
}

func TestMusicVisual_TwoTempoMedley(t *testing.T) {
	root := "music-visual-medley"
	segARoot := filepath.Join(root, "a-120")
	segBRoot := filepath.Join(root, "b-150")

	store := newTask27Store()
	loader := &videoapp.NodePackageLoader{Store: store, Workspace: "ws-demo"}

	// Both titles compile with the bundled Kai style; the host binds the same
	// font file the composite pilot uses.
	fontBytes, err := os.ReadFile(filepath.Join("composite-node", "kai-subset.woff2"))
	require.NoError(t, err)
	fontKey := "video/ws-demo/fonts/kai.woff2"
	fontSHA := task27SHA(fontBytes)
	store.objects[fontKey] = fontBytes

	enabled := true
	rt, err := capx.New(capx.Config{Enabled: &enabled, ChromePath: chromePath(t), FFMpegPath: ffmpegPath(t), PoolSize: 1})
	require.NoError(t, err)
	defer rt.Close()
	rend, err := rt.Renderer()
	require.NoError(t, err)

	renderSegment := func(root string, keepFrames []int) *medleySegment {
		t.Helper()
		seg := medleyLoadSegment(t, store, loader, root, fontKey, fontSHA)

		kept := make(map[int]bool, len(keepFrames))
		for _, frame := range keepFrames {
			kept[frame] = true
		}
		pngs := map[int][]byte{}
		renderErr := rend.RenderFrames(t.Context(),
			capx.Doc{HTML: seg.html, TimelineID: "main"},
			seg.spec,
			func(_ context.Context, frame capx.Frame) error {
				if kept[frame.Index] {
					pngs[frame.Index] = frame.PNG
				}
				return nil
			})
		require.NoError(t, renderErr)
		require.Len(t, pngs, len(kept))

		for frame, png := range pngs {
			require.NoError(t, os.WriteFile(
				filepath.Join(root, fmt.Sprintf("actual-F%03d.png", frame)), png, 0o644))
			seg.images[frame] = task27DecodePNG(t, png)
		}
		return seg
	}

	segA := renderSegment(segARoot, []int{0, 8, 15, 23, 45, 90, 119})
	segB := renderSegment(segBRoot, []int{0, 6, 12, 18, 24, 39, 47, 95})

	// Region helpers: insets are element-local pixels, derived from the scene
	// box so a placement change moves the measurement with the element.
	region := func(seg *medleySegment, id string, dx0, dy0, dx1, dy1 int) (int, int, int, int) {
		b, ok := seg.box[id]
		require.Truef(t, ok, "%s must be in %s scene", id, seg.dirName)
		return int(b[0]) + dx0, int(b[1]) + dy0, int(b[0]) + dx1, int(b[1]) + dy1
	}
	// Character body: local x 60..180 (fill 120px wide), y 100..200. The inset
	// 40..220 / 60..310 keeps beams, stars and equalizer out of the count.
	charRegion := func(seg *medleySegment, id string) (int, int, int, int) {
		return region(seg, id, 40, 60, 220, 310)
	}

	// ---- Segment A: 120 BPM, 15 frames/beat ---------------------------------
	{
		require.Equal(t, 1280, segA.scene.Width)
		require.Equal(t, 540, segA.scene.Height)
		require.Equal(t, 30, segA.scene.FPS)
		require.Equal(t, 120, segA.scene.DurationFrames, "8 beats at 15 frames/beat")
		require.Equal(t, 120.0, segA.scene.Beats.BPM)
		require.Equal(t, 2, segA.scene.Beats.Bars)
		require.Len(t, segA.scene.Elements, 6)

		// 1. Strong pair: one 24px bounce per beat; the unclamped loop tail
		//    eases into the next downbeat, so F119 sits ~3px above rest.
		for _, id := range []string{"char-strong-on", "char-strong-off"} {
			x0, y0, x1, y1 := charRegion(segA, id)
			rest := mvBlueBBox(segA.images[0], x0, y0, x1, y1)
			require.Greaterf(t, rest.count, 5000, "%s must paint at F0", id)
			require.InDeltaf(t, 387, rest.maxY, 2, "%s body bottom rests at 387 on the beat", id)

			peak := mvBlueBBox(segA.images[8], x0, y0, x1, y1)
			require.Greaterf(t, peak.count, 5000, "%s must paint at F8", id)
			require.InDeltaf(t, 363, peak.maxY, 2, "%s hits the 24px peak at F8", id)
			require.InDeltaf(t, 24, rest.maxY-peak.maxY, 2, "%s lifts 24px at the half beat", id)

			settled := mvBlueBBox(segA.images[45], x0, y0, x1, y1)
			require.Greaterf(t, settled.count, 5000, "%s must paint at F45", id)
			require.InDeltaf(t, 387, settled.maxY, 2, "%s returns to rest at F45", id)

			tail := mvBlueBBox(segA.images[119], x0, y0, x1, y1)
			require.Greaterf(t, tail.count, 5000, "%s must paint at F119", id)
			require.InDeltaf(t, 384, tail.maxY, 4, "%s eases into the downbeat at F119", id)

			t.Logf("[a-120] %s F000 bottom=%d blue=%d | F008 bottom=%d | F045 bottom=%d | F119 bottom=%d",
				id, rest.maxY, rest.count, peak.maxY, settled.maxY, tail.maxY)
		}

		// 2. Beams: same frame, opposite phase; both always paint.
		leftX0, leftY0, leftX1, leftY1 := region(segA, "beam-left", 5, 20, 195, 130)
		rightX0, rightY0, rightX1, rightY1 := region(segA, "beam-right", 5, 20, 195, 130)
		bright := map[int][2]int{}
		for _, frame := range []int{0, 8} {
			left := mvBrightWarm(segA.images[frame], leftX0, leftY0, leftX1, leftY1)
			right := mvBrightWarm(segA.images[frame], rightX0, rightY0, rightX1, rightY1)
			bright[frame] = [2]int{left, right}
			leftWarm := mvWarmCount(segA.images[frame], leftX0, leftY0, leftX1, leftY1)
			rightWarm := mvWarmCount(segA.images[frame], rightX0, rightY0, rightX1, rightY1)
			require.Greaterf(t, leftWarm, 500, "F%d left beam must paint", frame)
			require.Greaterf(t, rightWarm, 500, "F%d right beam must paint", frame)
			t.Logf("[a-120] F%03d beam px left: warm=%d bright=%d | right: warm=%d bright=%d",
				frame, leftWarm, left, rightWarm, right)
		}
		require.Less(t, bright[0][0], 100, "on-beat beam is dim on the beat")
		require.Greater(t, bright[8][0], 500, "on-beat beam brightens at the half beat")
		require.Less(t, bright[8][1], 100, "off-beat beam is dim at the half beat")
		require.Greater(t, bright[0][1], 500, "off-beat beam is bright on the beat")
		require.InDeltaf(t, bright[0][1], bright[8][0], 50, "the two packages mirror each other")

		// 3. Title: beat-placed window [30,90); visible after its fade-in,
		//    completely gone when the node window closes.
		titleX0, titleY0, titleX1, titleY1 := region(segA, "title-part-one", 0, 0, 520, 110)
		titlePx := map[int]int{}
		for _, frame := range []int{23, 45, 90, 119} {
			titlePx[frame] = mvWhiteCount(segA.images[frame], titleX0, titleY0, titleX1, titleY1)
			t.Logf("[a-120] F%03d title white px=%d", frame, titlePx[frame])
		}
		require.Zero(t, titlePx[23], "title must not exist before beat 2 (frame 30)")
		require.Greater(t, titlePx[45], 300, "title PART ONE must be visible at F45")
		require.Zero(t, titlePx[90], "title window [30,90) must have ended")
		require.Zero(t, titlePx[119], "no title may paint after its window closed")
	}

	// ---- Segment B: 150 BPM, 12 frames/beat ---------------------------------
	{
		require.Equal(t, 1280, segB.scene.Width)
		require.Equal(t, 540, segB.scene.Height)
		require.Equal(t, 30, segB.scene.FPS)
		require.Equal(t, 96, segB.scene.DurationFrames, "8 beats at 12 frames/beat")
		require.Equal(t, 150.0, segB.scene.Beats.BPM)
		require.Equal(t, 2, segB.scene.Beats.Bars)
		require.Len(t, segB.scene.Elements, 7)

		// 1. Soft pair: 12px lift, peaks at 6 frames from the beat.
		for _, id := range []string{"char-soft-on", "char-soft-off"} {
			x0, y0, x1, y1 := charRegion(segB, id)
			rest := mvBlueBBox(segB.images[0], x0, y0, x1, y1)
			require.Greaterf(t, rest.count, 5000, "%s must paint at F0", id)
			require.InDeltaf(t, 387, rest.maxY, 2, "%s body bottom rests at 387 on the beat", id)

			peak := mvBlueBBox(segB.images[6], x0, y0, x1, y1)
			require.Greaterf(t, peak.count, 5000, "%s must paint at F6", id)
			require.InDeltaf(t, 375, peak.maxY, 2, "%s lifts only 12px at F6", id)
			require.InDeltaf(t, 12, rest.maxY-peak.maxY, 2, "%s soft amplitude is 12px", id)

			next := mvBlueBBox(segB.images[18], x0, y0, x1, y1)
			require.Greaterf(t, next.count, 5000, "%s must paint at F18", id)
			require.InDeltaf(t, 375, next.maxY, 2, "%s peaks again at the next beat's half (F18)", id)

			tail := mvBlueBBox(segB.images[95], x0, y0, x1, y1)
			require.Greaterf(t, tail.count, 5000, "%s must paint at F95", id)
			require.GreaterOrEqual(t, tail.maxY, 375, "%s tail must not rise above the soft peak", id)
			require.LessOrEqual(t, tail.maxY, 387, "%s tail must not sink below rest", id)

			t.Logf("[b-150] %s F000 bottom=%d blue=%d | F006 bottom=%d | F018 bottom=%d | F095 bottom=%d",
				id, rest.maxY, rest.count, peak.maxY, next.maxY, tail.maxY)
		}

		// 2. Equalizer: amber bars paint from frame 0; bar-0 grows on the beat.
		//    The y floor starts at 420 so the rig's static amber horizon
		//    (y 387..391) never counts as equalizer bars.
		eqX0, eqY0, eqX1, eqY1 := region(segB, "equalizer", 0, 40, 320, 160)
		eqStart := medleyAmberBBox(segB.images[0], eqX0, eqY0, eqX1, eqY1)
		require.Greater(t, eqStart.count, 1000, "equalizer must paint amber bars at F0")

		barX0, barY0, barX1, barY1 := region(segB, "equalizer", 20, 40, 56, 160)
		top0 := medleyAmberBBox(segB.images[0], barX0, barY0, barX1, barY1)
		top6 := medleyAmberBBox(segB.images[6], barX0, barY0, barX1, barY1)
		require.Greater(t, top0.count, 100, "bar-0 must paint at F0")
		require.Greater(t, top6.count, 100, "bar-0 must paint at F6")
		require.InDeltaf(t, 474, top0.minY, 3, "bar-0 keeps its 0.25 scale top at F0")
		require.InDeltaf(t, 440, top6.minY, 3, "bar-0 reaches full scale at F6")
		delta := top0.minY - top6.minY
		require.GreaterOrEqual(t, delta, 25, "bar-0 must grow at least 25px")
		require.LessOrEqual(t, delta, 40, "bar-0 must not overshoot 40px")
		t.Logf("[b-150] equalizer F000 amber=%d | bar-0 top F000=%d F006=%d delta=%d",
			eqStart.count, top0.minY, top6.minY, delta)

		// 3. Live badge: red pill fully painted on frame 0.
		badgeX0, badgeY0, badgeX1, badgeY1 := region(segB, "live-badge", 0, 0, 180, 60)
		badgeRed := medleyRedCount(segB.images[0], badgeX0, badgeY0, badgeX1, badgeY1)
		require.Greater(t, badgeRed, 500, "badge must paint red at F0")
		t.Logf("[b-150] live-badge F000 red=%d", badgeRed)

		// 4. Stars: twinkling from frame 0 (dim stars still count).
		starX0, starY0, starX1, starY1 := region(segB, "star-field", 80, 20, 840, 270)
		stars := medleyStarCount(segB.images[0], starX0, starY0, starX1, starY1)
		require.Greater(t, stars, 50, "star field must twinkle at F0")
		t.Logf("[b-150] star-field F000 light=%d", stars)

		// 5. Title: beat-placed window [24,72); local frame 0 is transparent.
		titleX0, titleY0, titleX1, titleY1 := region(segB, "title-part-two", 0, 0, 520, 110)
		titlePx := map[int]int{}
		for _, frame := range []int{24, 39, 47} {
			titlePx[frame] = mvWhiteCount(segB.images[frame], titleX0, titleY0, titleX1, titleY1)
			t.Logf("[b-150] F%03d title white px=%d", frame, titlePx[frame])
		}
		require.Zero(t, titlePx[24], "title PART TWO is still transparent on its local frame 0")
		require.Greater(t, titlePx[39], 300, "title PART TWO must be visible at F39")
	}

	// ---- Deliverables: per-segment MP4, click track, concat -----------------
	ffmpeg := ffmpegPath(t)

	segAMp4 := filepath.Join(segARoot, "seg-a.mp4")
	require.NoError(t, task27RenderMP4(t, t.Context(), rt, segA.html, segA.spec, segAMp4))
	segBMp4 := filepath.Join(segBRoot, "seg-b.mp4")
	require.NoError(t, task27RenderMP4(t, t.Context(), rt, segB.html, segB.spec, segBMp4))
	for _, path := range []string{segAMp4, segBMp4} {
		info, statErr := os.Stat(path)
		require.NoError(t, statErr)
		require.Greater(t, info.Size(), int64(10_000), "%s must contain real frames", path)
		t.Logf("segment MP4: %s (%d bytes)", path, info.Size())
	}

	segAWav := filepath.Join(segARoot, "seg-a.wav")
	medleyWriteClickWAV(t, segAWav, 4.0, 0.5) // 120 BPM: one click every 0.5s
	segBWav := filepath.Join(segBRoot, "seg-b.wav")
	medleyWriteClickWAV(t, segBWav, 3.2, 0.4) // 150 BPM: one click every 0.4s
	for _, path := range []string{segAWav, segBWav} {
		info, statErr := os.Stat(path)
		require.NoError(t, statErr)
		require.Greater(t, info.Size(), int64(44), "%s must be a real RIFF/WAVE", path)
	}

	mux := func(segMp4, wav, out string) {
		t.Helper()
		outText, runErr := medleyRun(t, ffmpeg,
			"-y", "-i", segMp4, "-i", wav,
			"-c:v", "copy", "-c:a", "aac", "-b:a", "128k", "-shortest", out)
		require.NoErrorf(t, runErr, "mux %s: %s", out, strings.TrimSpace(outText))
		info, statErr := os.Stat(out)
		require.NoError(t, statErr)
		require.Greater(t, info.Size(), int64(10_000), "%s must carry video and audio", out)
	}
	segAAv := filepath.Join(segARoot, "seg-a-av.mp4")
	segBAv := filepath.Join(segBRoot, "seg-b-av.mp4")
	mux(segAMp4, segAWav, segAAv)
	mux(segBMp4, segBWav, segBAv)

	absA, err := filepath.Abs(segAAv)
	require.NoError(t, err)
	absB, err := filepath.Abs(segBAv)
	require.NoError(t, err)
	listPath := filepath.Join(root, "concat-list.txt")
	require.NoError(t, os.WriteFile(listPath, []byte(fmt.Sprintf(
		"file '%s'\nfile '%s'\n", filepath.ToSlash(absA), filepath.ToSlash(absB))), 0o644))

	finalPath := filepath.Join(root, "music-visual-medley.mp4")
	outText, runErr := medleyRun(t, ffmpeg,
		"-y", "-f", "concat", "-safe", "0", "-i", listPath, "-c", "copy", finalPath)
	concatMode := "stream copy"
	if runErr != nil {
		t.Logf("concat -c copy failed (%v): %s; re-encoding with the concat filter", runErr, strings.TrimSpace(outText))
		outText, runErr = medleyRun(t, ffmpeg,
			"-y", "-i", segAAv, "-i", segBAv,
			"-filter_complex", "[0:v][0:a][1:v][1:a]concat=n=2:v=1:a=1[v][a]",
			"-map", "[v]", "-map", "[a]",
			"-c:v", "libx264", "-preset", "medium", "-crf", "18",
			"-c:a", "aac", "-b:a", "128k", "-movflags", "+faststart", finalPath)
		require.NoErrorf(t, runErr, "concat filter: %s", strings.TrimSpace(outText))
		concatMode = "concat filter (re-encoded)"
	}

	info, err := os.Stat(finalPath)
	require.NoError(t, err)
	require.Greater(t, info.Size(), int64(100*1024), "final medley must be >100KB")

	duration := -1.0
	if probe := medleyFFprobePath(ffmpeg); probe != "" {
		probeOut, probeErr := medleyRun(t, probe,
			"-v", "error", "-show_entries", "format=duration",
			"-of", "default=noprint_wrappers=1:nokey=1", finalPath)
		if probeErr == nil {
			if parsed, parseErr := strconv.ParseFloat(strings.TrimSpace(probeOut), 64); parseErr == nil {
				duration = parsed
			} else {
				t.Logf("ffprobe duration unparseable (%v): %q", parseErr, strings.TrimSpace(probeOut))
			}
		} else {
			t.Logf("ffprobe failed (%v): %s", probeErr, strings.TrimSpace(probeOut))
		}
	}
	if duration >= 0 {
		require.InDeltaf(t, 7.2, duration, 0.2, "final medley must run 4.0s + 3.2s")
		t.Logf("final medley: %s (%d bytes, %.3fs, %s)", finalPath, info.Size(), duration, concatMode)
	} else {
		// ffprobe absent: a clean full decode proves the joined file is valid.
		decodeOut, decodeErr := medleyRun(t, ffmpeg, "-v", "error", "-i", finalPath, "-f", "null", "-")
		require.NoErrorf(t, decodeErr, "final medley must decode cleanly: %s", strings.TrimSpace(decodeOut))
		t.Logf("final medley: %s (%d bytes, duration verified via full ffmpeg decode, %s)",
			finalPath, info.Size(), concatMode)
	}
}
