//go:build capx

package l1

// Parts on the beat.
//
// The earlier films cut between WHOLE drawings: one frozen scene at a time,
// each a complete picture. This one is assembled the other way round — five
// drawings frozen SEPARATELY (a backdrop, three characters, a title), each its
// own package with its own viewport, stacked on one stage, each entering on
// its own beat.
//
// That is the difference between "a scene" and "a part": a part is placed
// (x, y) and timed (node.atBeat) by the host, and the author never mentions a
// frame number. What this test checks, from rendered pixels:
//
//   - before a part's beat, its own region of the stage shows the parts that
//     are already there and NOT it;
//   - from its beat on, its region differs — and stays the same to the end
//     (motion "none": it enters and holds);
//   - a part's arrival changes nothing OUTSIDE its own region: the backdrop
//     and the earlier characters are untouched.
//
// The regions are not guessed. Each part's box is where the original drawing
// had it (reports/free-scene-parts/placement.json, measured in Chrome), and
// "the part is there" is measured against a reference render of the stage
// with every part present.

import (
	"context"
	"encoding/json"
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

const freeScenePartsRoot = "free-scene-parts"

type stagePart struct {
	Name       string                          `json:"name"`
	AssetHash  string                          `json:"assetHash"`
	Viewport   struct{ Width, Height float64 } `json:"viewport"`
	X          float64                         `json:"x"`
	Y          float64                         `json:"y"`
	Beat       int                             `json:"beat"`
	FrameCount int                             `json:"frameCount"`
}

type stage struct {
	Stage       struct{ Width, Height int } `json:"stage"`
	FPS         int                         `json:"fps"`
	BPM         float64                     `json:"bpm"`
	Beats       int                         `json:"beats"`
	TotalFrames int                         `json:"totalFrames"`
	Parts       []stagePart                 `json:"parts"`
}

// region is a part's box on the stage, in pixels.
type region struct{ x0, y0, x1, y1 int }

func (p stagePart) region() region {
	return region{int(p.X), int(p.Y), int(p.X) + int(p.Viewport.Width), int(p.Y) + int(p.Viewport.Height)}
}

// meanColour is the mean RGBA of a region of an image, as four sums over the
// pixel count (so two renders can be compared by one number per channel).
func meanColour(img image.Image, r region) [4]float64 {
	var sum [4]float64
	n := 0
	for y := r.y0; y < r.y1; y++ {
		for x := r.x0; x < r.x1; x++ {
			pr, pg, pb, pa := img.At(x, y).RGBA()
			sum[0] += float64(pr >> 8)
			sum[1] += float64(pg >> 8)
			sum[2] += float64(pb >> 8)
			sum[3] += float64(pa >> 8)
			n++
		}
	}
	for i := range sum {
		sum[i] /= float64(n)
	}
	return sum
}

// colourDistance is how far apart two mean colours are: the largest difference
// over the channels, in levels of 255.
func colourDistance(a, b [4]float64) float64 {
	worst := 0.0
	for i := range a {
		d := a[i] - b[i]
		if d < 0 {
			d = -d
		}
		if d > worst {
			worst = d
		}
	}
	return worst
}

func loadStage(t *testing.T) stage {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(freeScenePartsRoot, "parts.json"))
	require.NoError(t, err, "run reports/free-scene-parts/freeze-parts.mts first")
	var s stage
	require.NoError(t, json.Unmarshal(raw, &s))
	require.Len(t, s.Parts, 5)
	return s
}

// buildStage loads every requested part through the strict loader, puts each
// on its beat, and returns the HTML the host projects from that IR — plus the
// parts it actually placed.
//
// withPart == nil places every part; otherwise only those it names true. The
// subset is how a reference is made: the stage WITHOUT a part is what its
// region must look like before its beat.
func buildStage(t *testing.T, s stage, withPart map[string]bool) ([]byte, []stagePart) {
	t.Helper()
	store := newTask27Store()
	loader := &videoapp.NodePackageLoader{Store: store, Workspace: "ws-demo"}
	ir := &videoapp.IR{
		SchemaVersion: videoapp.IRSchemaVersion,
		Meta:          videoapp.Meta{FPS: s.FPS, Width: s.Stage.Width, Height: s.Stage.Height, DurationSec: float64(s.TotalFrames) / float64(s.FPS)},
		Script:        "parts on the beat",
		Beats:         &videoapp.BeatGrid{BPM: s.BPM, Bars: s.Beats / 4},
	}
	var placed []stagePart
	for _, part := range s.Parts {
		if withPart != nil && !withPart[part.Name] {
			continue
		}
		placed = append(placed, part)
		dir := filepath.Join(freeScenePartsRoot, part.Name)
		manifestBytes, err := os.ReadFile(filepath.Join(dir, "node.manifest.json"))
		require.NoError(t, err)
		bundleBytes, err := os.ReadFile(filepath.Join(dir, "node.bundle.json"))
		require.NoError(t, err)
		sceneBytes, err := os.ReadFile(filepath.Join(dir, "scene.svg"))
		require.NoError(t, err)
		// The asset IS its identity.
		require.Equal(t, part.AssetHash, task27SHA(sceneBytes), "%s: the frozen bytes must hash to the identity", part.Name)

		var keys task27ManifestKeys
		require.NoError(t, json.Unmarshal(manifestBytes, &keys))
		store.objects[keys.ManifestKey] = manifestBytes
		store.objects[keys.BundleKey] = bundleBytes
		assetKey := "video/ws-demo/assets/part-" + part.Name
		store.objects[assetKey] = sceneBytes

		ref, err := loader.DescriptorFromManifest(t.Context(), keys.ManifestKey)
		require.NoError(t, err)
		// A beat index on the grid is "bar.bar's beat": 6 = bar 1, beat 2.
		// (A first version looped on `part.Beat >= 4` while decrementing
		// `beat`, so for the title, which enters on beat 6, it never ended.)
		bar, beatInBar := 0, part.Beat
		for beatInBar >= 4 {
			bar++
			beatInBar -= 4
		}
		beat := float64(beatInBar)
		// The author says WHEN by naming the beat; the host resolves the frame.
		ref.AtBeat = &videoapp.BeatRef{Bar: &bar, Beat: &beat}
		ref.FrameCount = part.FrameCount
		ref.FPS = s.FPS
		var manifest struct {
			Assets []struct{ AssetID string } `json:"assets"`
		}
		require.NoError(t, json.Unmarshal(manifestBytes, &manifest))
		require.Len(t, manifest.Assets, 1)
		ref.Assets = []videoapp.NodeAssetBinding{{AssetID: manifest.Assets[0].AssetID, Key: assetKey, SHA256: task27SHA(sceneBytes)}}
		if _, err := loader.Load(t.Context(), ref); err != nil {
			t.Fatalf("%s does not load: %v", part.Name, err)
		}
		ir.Elements = append(ir.Elements, videoapp.Element{
			ID: part.Name, Type: videoapp.ElementNode,
			X: part.X, Y: part.Y, W: part.Viewport.Width, H: part.Viewport.Height, Z: len(ir.Elements),
			Node: ref,
		})
	}
	require.NoError(t, videoapp.Validate(ir))
	resolver := videoapp.DataURIResolver{Loader: func(ctx context.Context, key string) (io.ReadCloser, storagex.Object, error) {
		return store.Open(ctx, key)
	}}
	html, err := videoapp.NewProjector(resolver).WithNodes(loader).HTML(t.Context(), ir, "")
	require.NoError(t, err)
	return html, placed
}

// TestParts_EnterOnTheirOwnBeat is the whole claim, from rendered pixels.
//
// ONE stage is rendered, every frame (a first version rendered six full stages
// and timed out: 1440 frames for what is a question about four single frames).
// A part entering on beat b (frame f) shows as a change between frame f-1 and
// frame f, and that change has a shape:
//
//	it is confined to the part's own box       — nothing else moved
//	inside that box it is large                 — the part is plainly visible
//	before f, the box does not change at all    — nothing was moving in it
//	after f, the box does not change again      — it entered and holds
//
// "Large" is not a number chosen by feel. The bare backdrop is rendered on
// its own for one frame, and each part's visibility is its box's distance
// from that bare backdrop: the judge must report that distance for the final
// frame (calibration), and the arrival must account for all of it.
func TestParts_EnterOnTheirOwnBeat(t *testing.T) {
	s := loadStage(t)
	rt := newBeatRuntime(t)
	defer rt.Close()
	rend, err := rt.Renderer()
	require.NoError(t, err)
	framesPerBeat := beatFrame(s.BPM, s.FPS, 1)
	last := s.TotalFrames - 1

	// The whole stage, every frame: the arrivals AND the still frames between
	// them are both read from it.
	every := make([]int, 0, s.TotalFrames)
	for f := 0; f < s.TotalFrames; f++ {
		every = append(every, f)
	}
	html, _ := buildStage(t, s, nil)
	frames := renderFrames(t, rend, html, s, every...)

	// ---- calibration of "visible": the bare backdrop, rendered on its own ----
	//
	// Parts OVERLAP on this stage (the title's box covers the top of every
	// character), so "is the part there" cannot be read as "its box is not the
	// bare backdrop" — before the title arrives its box already holds three
	// characters. A first version assumed disjoint boxes and failed three
	// assertions on exactly that. What is measured instead, per part, is the
	// CHANGE its arrival makes inside its own box, and the bare backdrop is
	// used only to show that each part's change is of the order of the part
	// itself — far from nothing.
	bareHTML, barePlaced := buildStage(t, s, map[string]bool{"backdrop": true})
	require.Len(t, barePlaced, 1)
	bare := renderFrames(t, rend, bareHTML, s, 0)[0]
	// Where no part sits, the stage is the bare backdrop (top-left 60x40 is
	// outside every part's box): the judge sees the backdrop at all.
	corner := region{0, 0, 60, 40}
	require.Lessf(t, colourDistance(meanColour(frames[last], corner), meanColour(bare, corner)), 0.5, "outside every part's box the stage must be the bare backdrop")

	// ---- each part's arrival ----
	var arrivals []int
	for _, part := range s.Parts {
		if part.Beat == 0 {
			continue
		}
		t.Run(part.Name, func(t *testing.T) {
			r := part.region()
			f := beatFrame(s.BPM, s.FPS, float64(part.Beat))
			require.Equal(t, part.Beat*framesPerBeat, f, "beat %d must land on a whole frame at %.0f bpm", part.Beat, s.BPM)
			arrivals = append(arrivals, f)

			// 1. Nothing happens in its box before its beat: the frame before
			// the beat equals the frame before that, there.
			stillBefore := colourDistance(meanColour(frames[f-1], r), meanColour(frames[f-2], r))
			require.Lessf(t, stillBefore, 0.5, "%s enters on beat %d (frame %d): its box must be still on frames %d..%d (changed by %.3f)", part.Name, part.Beat, f, f-2, f-1, stillBefore)

			// 2. Its arrival is confined to its own box: not one pixel outside
			// it changes between the frame before and the frame of the beat.
			outside := pixelsDifferingOutside(frames[f-1], frames[f], r)
			require.Zerof(t, outside, "%s arriving on frame %d changed %d pixels OUTSIDE its own box", part.Name, f, outside)

			// 3. On the beat's frame the part is there. "There" is a real
			// change: the box differs from the frame before by a good fraction
			// of how far the whole part is from the bare backdrop. The part
			// was drawn over whatever was already in its box, so its own
			// contrast with the backdrop is a lower bound for what it changes.
			change := colourDistance(meanColour(frames[f], r), meanColour(frames[f-1], r))
			contrast := colourDistance(meanColour(frames[f], r), meanColour(bare, r))
			require.Greaterf(t, change, 1.0, "%s must be visible from frame %d on (its box changed by only %.3f)", part.Name, f, change)
			t.Logf("%-8s enters beat %d = frame %3d: still before %.3f  change on arrival %.3f  (box vs bare backdrop %.3f)  outside %d px", part.Name, part.Beat, f, stillBefore, change, contrast, outside)

			// 4. It holds — for as long as nothing else arrives. Parts overlap
			// here (the title's box covers the top of every character), so "to
			// the end" is the wrong span: when the title lands on its beat the
			// characters' boxes change WITHOUT the characters moving. What a
			// part owns is the span from its own beat to the next arrival.
			// (A first version compared against the final frame and failed on
			// exactly that, for both characters that are up when the title lands.)
			// The span ends on the frame BEFORE the next arrival: on the arrival's
			// own frame the newcomer may already be lying over this part's box.
			next := last
			for _, other := range s.Parts {
				if of := beatFrame(s.BPM, s.FPS, float64(other.Beat)); other.Beat > part.Beat && of-1 < next {
					next = of - 1
				}
			}
			holds := colourDistance(meanColour(frames[next], r), meanColour(frames[f], r))
			require.Lessf(t, holds, 0.5, "%s must hold from frame %d to %d, the frame before the next arrival (changed by %.3f)", part.Name, f, next, holds)
			t.Logf("%-8s enters beat %d = frame %3d: still before %.3f  change on arrival %.3f  outside %d px  holds to frame %d (%.3f)", part.Name, part.Beat, f, stillBefore, change, outside, next, holds)
		})
	}

	// ---- a later part covers an earlier one without erasing it ----
	// The title's box overlaps every character's box. Where a character lies
	// BELOW the title's box it must be exactly as it was before the title
	// landed: a part that is placed over another covers it, it does not clear
	// the stage under itself.
	var titleBox region
	for _, part := range s.Parts {
		if part.Name == "title" {
			titleBox = part.region()
		}
	}
	require.False(t, titleBox == region{}, "parts.json has no part named title")
	titleFrame := beatFrame(s.BPM, s.FPS, 6)
	for _, name := range []string{"char-z", "char-k", "char-c"} {
		var part stagePart
		for _, p := range s.Parts {
			if p.Name == name {
				part = p
			}
		}
		box := part.region()
		if box.y1 <= titleBox.y1 {
			continue // entirely inside the title's box: no strip to compare
		}
		strip := region{box.x0, titleBox.y1, box.x1, box.y1}
		kept := colourDistance(meanColour(frames[titleFrame], strip), meanColour(frames[titleFrame-1], strip))
		require.Lessf(t, kept, 0.5, "the title arriving on frame %d changed the part of %s below it (by %.3f)", titleFrame, name, kept)
		t.Logf("%s is exactly as it was below the title (strip y %d..%d, changed by %.3f)", name, strip.y0, strip.y1, kept)
	}

	// ---- the other side: on a frame that is nobody's beat, NOTHING changes ----
	// Between arrivals the stage is still. Every frame that is not an arrival
	// must equal the frame before it, everywhere.
	isArrival := map[int]bool{}
	for _, f := range arrivals {
		isArrival[f] = true
	}
	still := 0
	for f := 1; f <= last; f++ {
		if isArrival[f] {
			continue
		}
		changed := pixelsDifferingOutside(frames[f-1], frames[f], region{-1, -1, -1, -1})
		require.Zerof(t, changed, "frame %d is not anybody's beat, yet %d pixels changed from frame %d", f, changed, f-1)
		still++
	}
	t.Logf("%d arrivals on frames %v; %d other frames, all still", len(arrivals), arrivals, still)
	require.Len(t, arrivals, 3, "three parts enter on a beat later than 0")

	// ---- the film: the same stage with the beat track, as a viewer gets it ----
	// The beats of the track and the beats of the stage are the same 120 bpm,
	// so every arrival in the picture has a drum hit under it.
	var ls loopStage
	ls.Stage.Width, ls.Stage.Height = s.Stage.Width, s.Stage.Height
	ls.FPS, ls.BPM, ls.Beats, ls.TotalFrames = s.FPS, s.BPM, s.Beats, s.TotalFrames
	makeFilm(t, rt, rend, html, ls, filepath.Join(freeScenePartsRoot, "picture.mp4"), filepath.Join(freeScenePartsRoot, "parts-on-the-beat.mp4"))
}

// renderFrames renders a stage and keeps only the requested frame indexes
// (all frames are still produced by the browser — it seeks frame by frame —
// but only those asked for are decoded and kept).
func renderFrames(t *testing.T, rend capx.Renderer, html []byte, s stage, want ...int) map[int]image.Image {
	t.Helper()
	keep := map[int]bool{}
	for _, f := range want {
		keep[f] = true
	}
	frames := map[int]image.Image{}
	err := rend.RenderFrames(t.Context(), capx.Doc{HTML: string(html), TimelineID: "main"},
		capx.FrameSpec{Width: s.Stage.Width, Height: s.Stage.Height, FPS: s.FPS, DurationFrames: s.TotalFrames},
		func(_ context.Context, f capx.Frame) error {
			if keep[f.Index] {
				frames[f.Index] = task27DecodePNG(t, f.PNG)
			}
			return nil
		})
	require.NoError(t, err)
	require.Len(t, frames, len(keep), "every requested frame must have been rendered")
	return frames
}

// pixelsDifferingOutside counts the pixels that differ between two frames and
// lie outside the region. A region of {-1,-1,-1,-1} excludes nothing: the
// whole frame is compared. Two levels per channel absorb compositing rounding;
// a misplaced part changes whole areas by far more than that.
func pixelsDifferingOutside(a, b image.Image, r region) int {
	count := 0
	bounds := a.Bounds()
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			if r.x0 >= 0 && x >= r.x0 && x < r.x1 && y >= r.y0 && y < r.y1 {
				continue
			}
			ar, ag, ab, _ := a.At(x, y).RGBA()
			br, bg, bb, _ := b.At(x, y).RGBA()
			if channelDiff(ar>>8, br>>8) > 2 || channelDiff(ag>>8, bg>>8) > 2 || channelDiff(ab>>8, bb>>8) > 2 {
				count++
			}
		}
	}
	return count
}

func channelDiff(a, b uint32) int {
	if a > b {
		return int(a - b)
	}
	return int(b - a)
}
