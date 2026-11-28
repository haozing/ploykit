//go:build capx

package l1

// Stage 4 end-to-end: a multi-BPM arrangement rendered for real.
//
// `arrangement` compiles a multi-segment spec into one NodePackage set + IR
// draft per segment. Its own unit tests only check data shape. This is the
// real acceptance: every segment's IR DRAFT is decoded straight into the host's
// IR type, goes through the host's Validate, is rendered in headless Chrome
// frame by frame, and the beat is RE-DERIVED FROM PIXELS.
//
// Why derive the beat from pixels instead of trusting arrangement.json: the
// only claim that matters is "the node's internal loop and the host's beat
// grid agree". If the arrangement computed framesPerBeat wrongly, if the pack
// baked the wrong loop, or if the host resolved atBeat to the wrong frame, the
// declared metadata would still look right. The pixels would not.
//
// Method: a character's body rests on one line and lifts by a fixed amplitude
// at each beat peak. Scanning every frame's body-bottom edge yields a square
// wave whose period IS the beat length in frames.
//
//   a-100: 100 BPM -> 18 frames/beat, soft (12px), 144 frames, 4.8s
//   b-120: 120 BPM -> 15 frames/beat, strong (24px), 120 frames, 4.0s
//   c-150: 150 BPM -> 12 frames/beat, strong (24px),  96 frames, 3.2s
//
// Fixtures are produced by:
//
//	cd D:/code/tovideo && node node-compiler/node_modules/.bin/tsx \
//	  scripts/render-arrangement.mts arrangement/examples/three-tempo.json \
//	  --out D:/code/ploykit/example/internal/video/testdata/arrangement-three-tempo

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/haozing/ploykit/platform/capx"
	"github.com/haozing/ploykit/platform/storagex"
	"github.com/stretchr/testify/require"

	videoapp "myproduct/internal/video/app"
)

const arrangementRoot = "arrangement-three-tempo"

type arrangementPackage struct {
	ID     string `json:"id"`
	Dir    string `json:"dir"`
	Frames int    `json:"frameCount"`
}

type arrangementSegmentSpec struct {
	ID            string               `json:"id"`
	BPM           float64              `json:"bpm"`
	Beats         int                  `json:"beats"`
	FramesPerBeat int                  `json:"framesPerBeat"`
	FrameCount    int                  `json:"frameCount"`
	Dir           string               `json:"dir"`
	IR            string               `json:"ir"`
	Packages      []arrangementPackage `json:"packages"`
}

type arrangementManifest struct {
	Format   string `json:"format"`
	Identity string `json:"identity"`
	FPS      int    `json:"fps"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
	Concat   struct {
		Order       []string `json:"order"`
		TotalFrames int      `json:"totalFrames"`
		StartFrame  []int    `json:"startFrame"`
		Boundary    string   `json:"boundary"`
	} `json:"concat"`
	Segments []arrangementSegmentSpec `json:"segments"`
}

// What each segment must show, derived independently of the arrangement's
// own metadata. charID is the character whose bounce measures the beat.
type segmentExpectation struct {
	charID     string
	amplitude  int // bounce lift in pixels (12 soft, 24 strong)
	liftFrames int // half the beat: the lift starts at the beat and lasts half of it
}

var segmentExpectations = map[string]segmentExpectation{
	"a-100": {charID: "char-soft-on", amplitude: 12},
	"b-120": {charID: "char-strong-on", amplitude: 24},
	"c-150": {charID: "char-strong-on", amplitude: 24},
}

// ---------------------------------------------------------------------------

func loadArrangementManifest(t *testing.T) arrangementManifest {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(arrangementRoot, "arrangement.json"))
	require.NoError(t, err)
	var m arrangementManifest
	require.NoError(t, json.Unmarshal(raw, &m))
	return m
}

// loadSegment decodes the IR DRAFT into the host IR type and loads every node
// package through the strict loader. The draft is the product under test: it
// is not rebuilt here. Only the NodeRef is completed the way video_embed_node
// does it (loader-verified hash/size + font bindings), because the draft
// carries the manifest key and atBeat but not the loader's verified fields.
func loadArrangementSegment(t *testing.T, store *task27Store, loader *videoapp.NodePackageLoader, fontKey, fontSHA string, spec arrangementSegmentSpec) *videoapp.IR {
	t.Helper()

	rawIR, err := os.ReadFile(filepath.Join(arrangementRoot, spec.IR))
	require.NoErrorf(t, err, "%s: read IR draft", spec.ID)
	var ir videoapp.IR
	require.NoErrorf(t, json.Unmarshal(rawIR, &ir), "%s: IR draft must decode into the host IR type", spec.ID)

	require.Equalf(t, videoapp.IRSchemaVersion, ir.SchemaVersion, "%s: schemaVersion", spec.ID)
	require.NotNilf(t, ir.Beats, "%s: the draft must carry a BeatGrid", spec.ID)

	for i := range ir.Elements {
		el := &ir.Elements[i]
		if el.Type != videoapp.ElementNode || el.Node == nil {
			continue
		}
		manifestKey := el.Node.ManifestKey
		manifestBytes, ok := store.objects[manifestKey]
		require.Truef(t, ok, "%s/%s: manifest %s was not staged", spec.ID, el.ID, manifestKey)
		var keys task27ManifestKeys
		require.NoError(t, json.Unmarshal(manifestBytes, &keys))

		ref, rerr := loader.DescriptorFromManifest(t.Context(), manifestKey)
		require.NoErrorf(t, rerr, "%s/%s: descriptor", spec.ID, el.ID)
		// The authored anchor is the arrangement's decision; keep it.
		ref.AtBeat = el.Node.AtBeat
		ref.AtFrame = nil
		for _, family := range keys.FontFamilies {
			ref.Fonts = append(ref.Fonts, videoapp.NodeFontBinding{
				ArtifactFamily: family, Key: fontKey, Family: "KaiTi Sub", SHA256: fontSHA,
			})
		}
		_, rerr = loader.Load(t.Context(), ref)
		require.NoErrorf(t, rerr, "%s/%s must load through the strict loader", spec.ID, el.ID)
		el.Node = ref
	}

	require.NoErrorf(t, videoapp.Validate(&ir), "%s: IR draft must pass the host Validate", spec.ID)
	require.Emptyf(t, ir.Effects, "%s: an arrangement must not need host effects", spec.ID)
	return &ir
}

func stageArrangementPackages(t *testing.T, store *task27Store, spec arrangementSegmentSpec) {
	t.Helper()
	for _, pkg := range spec.Packages {
		dir := filepath.Join(arrangementRoot, pkg.Dir)
		manifestBytes, err := os.ReadFile(filepath.Join(dir, "node.manifest.json"))
		require.NoErrorf(t, err, "%s/%s manifest", spec.ID, pkg.ID)
		bundleBytes, err := os.ReadFile(filepath.Join(dir, "node.bundle.json"))
		require.NoErrorf(t, err, "%s/%s bundle", spec.ID, pkg.ID)
		var keys task27ManifestKeys
		require.NoError(t, json.Unmarshal(manifestBytes, &keys))
		store.objects[keys.ManifestKey] = manifestBytes
		store.objects[keys.BundleKey] = bundleBytes
	}
}

// bodyBottom is the lowest painted row of the blue character body in box.
func bodyBottom(img image.Image, box [4]int) int {
	bb := mvBlueBBox(img, box[0], box[1], box[2], box[3])
	if bb.count == 0 {
		return -1
	}
	return bb.maxY
}

// beatFromPixels derives the beat from the body-bottom edge of every frame.
//
// The bounce is a TRIANGLE wave, not a square one: the body-bottom edge falls
// linearly from its rest value to a peak and rises back, one cycle per beat:
//
//	387 386 385 383 382 381 379 378 377 375 377 378 379 ... (18 frames/beat)
//	 rest ----------------------> peak ------> rest
//
// So the robust anchors are the LOCAL MINIMA (the body's highest point): one
// per beat, `framesPerBeat` apart, each exactly `amplitude` above the rest
// line. An earlier version took the rest line as the most frequent edge value
// — wrong for a triangle, where every intermediate value occurs about as
// often as the rest value, and the "mode" was an arbitrary mid-rise frame
// (it reported a 12px bounce as 6px).
//
// Returns the mean distance between consecutive minima (the period), the
// rest-to-peak amplitude, and the frames of the minima.
func beatFromPixels(edges []int) (period float64, amplitude int, peaks []int) {
	painted := make([]int, 0, len(edges))
	for _, e := range edges {
		if e >= 0 {
			painted = append(painted, e)
		}
	}
	if len(painted) == 0 {
		return 0, 0, nil
	}
	rest, top := painted[0], painted[0]
	for _, e := range painted {
		if e > rest {
			rest = e
		}
		if e < top {
			top = e
		}
	}
	amplitude = rest - top
	if amplitude <= 0 {
		return 0, 0, nil
	}

	// A frame is a local minimum when it is not higher than either neighbour.
	// A plateau of equal minima yields its first frame only, so one beat gives
	// one peak.
	for i := 1; i+1 < len(edges); i++ {
		e := edges[i]
		if e < 0 {
			continue
		}
		if edges[i-1] >= 0 && edges[i-1] < e {
			continue
		}
		if edges[i+1] >= 0 && edges[i+1] < e {
			continue
		}
		if len(peaks) > 0 && peaks[len(peaks)-1] == i-1 {
			peaks[len(peaks)-1] = i
			continue
		}
		// Only count minima that actually reach near the top: small wobbles on
		// the flat rest line are not beats.
		if rest-e >= amplitude*4/5 {
			peaks = append(peaks, i)
		}
	}
	if len(peaks) < 2 {
		return 0, amplitude, peaks
	}
	sum := 0
	for i := 1; i < len(peaks); i++ {
		sum += peaks[i] - peaks[i-1]
	}
	return float64(sum) / float64(len(peaks)-1), amplitude, peaks
}

// ---------------------------------------------------------------------------

func TestArrangement_ThreeTempoEndToEnd(t *testing.T) {
	m := loadArrangementManifest(t)

	// ---- 1. metadata self-consistency (cheap, but it frames the rest) ----
	require.Equal(t, "arrangement@1", m.Format)
	require.Equal(t, 30, m.FPS)
	require.Equal(t, 1280, m.Width)
	require.Equal(t, 540, m.Height)
	require.Equal(t, []string{"a-100", "b-120", "c-150"}, m.Concat.Order)
	require.Equal(t, []int{0, 144, 264}, m.Concat.StartFrame)
	require.Equal(t, 360, m.Concat.TotalFrames)
	require.Equal(t, "restart", m.Concat.Boundary,
		"a node loop restarts at a segment boundary; the arrangement must say so")
	require.Len(t, m.Identity, 64)
	for _, spec := range m.Segments {
		require.Zerof(t, (60*m.FPS)%int(spec.BPM), "%s: 60*fps/bpm must be an integer", spec.ID)
		require.Equalf(t, (60*m.FPS)/int(spec.BPM), spec.FramesPerBeat, "%s: framesPerBeat", spec.ID)
		require.Equalf(t, spec.Beats*spec.FramesPerBeat, spec.FrameCount, "%s: frames = beats * framesPerBeat", spec.ID)
	}

	// ---- 2. render every segment ----
	fontBytes, err := os.ReadFile(filepath.Join("composite-node", "kai-subset.woff2"))
	require.NoError(t, err)
	fontKey := "video/ws-demo/fonts/kai.woff2"
	fontSHA := task27SHA(fontBytes)

	enabled := true
	rt, err := capx.New(capx.Config{Enabled: &enabled, ChromePath: chromePath(t), FFMpegPath: ffmpegPath(t), PoolSize: 1})
	require.NoError(t, err)
	defer rt.Close()
	rend, err := rt.Renderer()
	require.NoError(t, err)

	type rendered struct {
		ir      *videoapp.IR
		frames  map[int]image.Image
		box     map[string][4]int
		mp4Path string
	}
	renderedSegments := map[string]*rendered{}

	for _, spec := range m.Segments {
		spec := spec
		t.Run(spec.ID+" renders and keeps its beat", func(t *testing.T) {
			store := newTask27Store()
			store.objects[fontKey] = fontBytes
			loader := &videoapp.NodePackageLoader{Store: store, Workspace: "ws-demo"}
			stageArrangementPackages(t, store, spec)
			ir := loadArrangementSegment(t, store, loader, fontKey, fontSHA, spec)

			// The host must agree with the arrangement on the frame count.
			// This is the float-noise fix exercised for real: 144 frames is
			// 4.8s, and a bare ceil(4.8*30) can make that 145.
			require.Equalf(t, spec.FrameCount, videoapp.DurationFrames(ir, m.FPS),
				"%s: host frame count must equal the arrangement's", spec.ID)
			require.Equalf(t, spec.BPM, ir.Beats.BPM, "%s: BeatGrid BPM", spec.ID)

			box := map[string][4]int{}
			for _, el := range ir.Elements {
				box[el.ID] = [4]int{int(el.X), int(el.Y), int(el.X + el.W), int(el.Y + el.H)}
			}

			resolver := videoapp.DataURIResolver{Loader: func(ctx context.Context, key string) (io.ReadCloser, storagex.Object, error) {
				return store.Open(ctx, key)
			}}
			html, herr := videoapp.NewProjector(resolver).WithNodes(loader).HTML(t.Context(), ir, "")
			require.NoError(t, herr)

			frames := map[int][]byte{}
			rerr := rend.RenderFrames(t.Context(),
				capx.Doc{HTML: string(html), TimelineID: "main"},
				capx.FrameSpec{Width: m.Width, Height: m.Height, FPS: m.FPS, DurationFrames: spec.FrameCount},
				func(_ context.Context, frame capx.Frame) error {
					frames[frame.Index] = frame.PNG
					return nil
				})
			require.NoErrorf(t, rerr, "%s: render", spec.ID)
			require.Lenf(t, frames, spec.FrameCount, "%s must render exactly its declared frames", spec.ID)

			out := filepath.Join(arrangementRoot, "actual", spec.ID)
			require.NoError(t, os.MkdirAll(out, 0o755))
			images := map[int]image.Image{}
			for i := 0; i < spec.FrameCount; i++ {
				png := frames[i]
				require.NotNilf(t, png, "%s: frame %d missing", spec.ID, i)
				if i%spec.FramesPerBeat == 0 || i == spec.FrameCount-1 {
					require.NoError(t, os.WriteFile(filepath.Join(out, fmt.Sprintf("F%03d.png", i)), png, 0o644))
				}
				images[i] = task27DecodePNG(t, png)
			}

			// Encode the segment so the concat step has something to join.
			mp4 := filepath.Join(arrangementRoot, fmt.Sprintf("%s.mp4", spec.ID))
			require.NoError(t, task27RenderMP4(t, t.Context(), rt, string(html),
				capx.FrameSpec{Width: m.Width, Height: m.Height, FPS: m.FPS, DurationFrames: spec.FrameCount}, mp4))

			renderedSegments[spec.ID] = &rendered{ir: ir, frames: images, box: box, mp4Path: mp4}
		})
	}

	// ---- 3. the beat, derived from pixels ----
	// Each subtest above stored its frames; the parent then asserts. Subtests
	// run sequentially, so the map is complete here.
	require.Len(t, renderedSegments, 3)
	for _, spec := range m.Segments {
		expect := segmentExpectations[spec.ID]
		require.NotEmptyf(t, expect.charID, "no expectation for segment %s", spec.ID)
		seg := renderedSegments[spec.ID]
		require.NotNil(t, seg)

		charBox, ok := seg.box[expect.charID]
		require.Truef(t, ok, "%s: character %s not placed", spec.ID, expect.charID)
		// Measure the body in the character's LOCAL coordinates. The body
		// occupies local y 100..200 and the legs hang below it to y 250; the
		// window runs to 310 so the body's bottom edge (and the whole bounce)
		// is inside it while beams, stars and the equalizer stay out. It is
		// wider than the character box on purpose: it is a canvas region.
		bodyBox := [4]int{charBox[0] + 40, charBox[1] + 60, charBox[0] + 220, charBox[1] + 310}

		edges := make([]int, spec.FrameCount)
		for i := 0; i < spec.FrameCount; i++ {
			edges[i] = bodyBottom(seg.frames[i], bodyBox)
		}
		period, amplitude, peaks := beatFromPixels(edges)
		t.Logf("%s: bpm=%v framesPerBeat=%d measured period=%.3f amplitude=%dpx",
			spec.ID, spec.BPM, spec.FramesPerBeat, period, amplitude)
		t.Logf("%s: peaks=%v", spec.ID, peaks)
		// The first two beats frame by frame: the raw evidence behind the
		// period and amplitude numbers above.
		t.Logf("%s: body bottom, first %d frames = %v", spec.ID, spec.FramesPerBeat*2, edges[:spec.FramesPerBeat*2])

		require.NotEmptyf(t, peaks, "%s: no beat could be derived from pixels", spec.ID)
		// THE claim: the beat period measured from pixels equals the period
		// the arrangement declared for this segment.
		require.InDeltaf(t, float64(spec.FramesPerBeat), period, 0.01,
			"%s: beat period derived from pixels must equal framesPerBeat", spec.ID)
		// Rest-to-peak lift is the pack's declared bounce (12 soft / 24 strong).
		require.Equalf(t, expect.amplitude, amplitude,
			"%s: bounce amplitude rest->peak", spec.ID)
		// Eight beats were asked for; eight peaks must be seen.
		require.Lenf(t, peaks, spec.Beats, "%s: one peak per beat", spec.ID)
		// The k-th peak sits half a beat after the k-th beat anchor. With an
		// odd framesPerBeat the half beat is not a whole frame, so the pack
		// rounds the key to a neighbouring frame: allow one frame either way.
		for k, peak := range peaks {
			want := spec.FramesPerBeat/2 + k*spec.FramesPerBeat
			require.InDeltaf(t, want, peak, 1,
				"%s: peak %d must sit at the half beat (frame %d)", spec.ID, k, want)
		}
		// And the body is at rest exactly ON each beat (the anchor frames).
		for k := 0; k < spec.Beats; k++ {
			at := k * spec.FramesPerBeat
			require.InDeltaf(t, edges[at], edges[0], 1,
				"%s: body must rest on the beat at frame %d", spec.ID, at)
		}

		// The stage rig owns the page: a full-canvas node with background
		// "page" must paint its backdrop, not leave the canvas black/white.
		{
			corner := seg.frames[0]
			r, g, b, _ := corner.At(4, m.Height-4).RGBA()
			t.Logf("%s: backdrop corner rgb=(%d,%d,%d)", spec.ID, r>>8, g>>8, b>>8)
			require.Falsef(t, (r>>8) > 240 && (g>>8) > 240 && (b>>8) > 240,
				"%s: page background must not be left as the page default white", spec.ID)
			require.Falsef(t, (r>>8) < 8 && (g>>8) < 8 && (b>>8) < 8,
				"%s: page background must not be left unpainted black", spec.ID)
		}
	}

	// ---- 4. segment-specific content ----
	t.Run("a-100 content", func(t *testing.T) {
		seg := renderedSegments["a-100"]
		// Star field is on from frame 0; title lands on beat 2 (frame 36).
		require.Greater(t, medleyStarCount(seg.frames[0], 170, 110, 1110, 390), 20, "star field paints")
		require.Zero(t, mvWhiteCount(seg.frames[35], 380, 40, 900, 140), "title is absent before beat 2")
		require.Greater(t, mvWhiteCount(seg.frames[60], 380, 40, 900, 140), 300, "title paints after beat 2")
	})
	t.Run("b-120 content", func(t *testing.T) {
		seg := renderedSegments["b-120"]
		// The two beams are in ANTI-PHASE. Which one starts bright is the
		// arrangement's choice (here the left one starts dim), so assert the
		// relationship, not a side: on any frame exactly one is bright, and
		// they swap at the half beat.
		leftBox, rightBox := [4]int{45, 60, 235, 170}, [4]int{1045, 60, 1235, 170}
		at := func(f int) (int, int) {
			return mvBrightWarm(seg.frames[f], leftBox[0], leftBox[1], leftBox[2], leftBox[3]),
				mvBrightWarm(seg.frames[f], rightBox[0], rightBox[1], rightBox[2], rightBox[3])
		}
		const bright = 500
		l0, r0 := at(0)
		require.Truef(t, (l0 > bright && r0 < 100) || (r0 > bright && l0 < 100),
			"on the beat exactly one beam is bright: left=%d right=%d", l0, r0)
		// Half a beat later (15 frames/beat -> frame 8) they have swapped.
		l8, r8 := at(8)
		require.Truef(t, (l8 > bright && r8 < 100) || (r8 > bright && l8 < 100),
			"at the half beat exactly one beam is bright: left=%d right=%d", l8, r8)
		require.NotEqual(t, l0 > bright, l8 > bright, "the bright beam must swap between beat and half beat")
		// And back again on the next beat (frame 15).
		l15, r15 := at(15)
		require.Equal(t, l0 > bright, l15 > bright, "the phase returns on the next beat")
		t.Logf("beams bright px: F0 left=%d right=%d | F8 left=%d right=%d | F15 left=%d right=%d", l0, r0, l8, r8, l15, r15)
	})
	t.Run("c-150 content", func(t *testing.T) {
		seg := renderedSegments["c-150"]
		require.Greater(t, medleyAmberBBox(seg.frames[0], 480, 420, 800, 540).count, 1000, "equalizer paints")
		require.Greater(t, medleyRedCount(seg.frames[0], 40, 40, 220, 100), 500, "live badge paints")
	})

	// ---- 5. one film from three tempos ----
	listPath := filepath.Join(arrangementRoot, "concat.txt")
	var list strings.Builder
	for _, id := range m.Concat.Order {
		abs, aerr := filepath.Abs(renderedSegments[id].mp4Path)
		require.NoError(t, aerr)
		fmt.Fprintf(&list, "file '%s'\n", filepath.ToSlash(abs))
	}
	require.NoError(t, os.WriteFile(listPath, []byte(list.String()), 0o644))

	final := filepath.Join(arrangementRoot, "arrangement-three-tempo.mp4")
	_, cerr := medleyRun(t, ffmpegPath(t), "-y", "-f", "concat", "-safe", "0", "-i", listPath, "-c", "copy", final)
	require.NoError(t, cerr)
	info, serr := os.Stat(final)
	require.NoError(t, serr)
	require.Greaterf(t, info.Size(), int64(100_000), "final film size")

	probe := medleyFFprobePath(ffmpegPath(t))
	out, perr := medleyRun(t, probe, "-v", "error", "-select_streams", "v:0", "-count_packets",
		"-show_entries", "stream=nb_read_packets,r_frame_rate", "-of", "json", final)
	require.NoError(t, perr, "ffprobe: %s", out)
	t.Logf("final film: %s (%d bytes)\n%s", final, info.Size(), out)
	require.Contains(t, out, `"nb_read_packets": "360"`, "the film must be exactly 360 frames")
	require.Contains(t, out, "30/1")
}
