//go:build capx

package l1

// A part that ENTERS on a beat, LOOPS while it is up, and LEAVES on a beat.
//
// The two earlier films each showed one mechanism: parts entering on their
// beats and holding, and parts looping for the whole film. This stage has both
// in the same parts:
//
//	backdrop   in on beat 0 (frame 0),   up to the end
//	char-z     in on beat 1 (frame 15),  loops (bounce-strong), out on beat 5 (frame 75)
//	char-c     in on beat 3 (frame 45),  loops (flash),        out on beat 7 (frame 105)
//
// WHEN a part leaves is fixed at freeze time, not by the host: a node's length
// must equal its package's length (node_package.go refuses anything else), so a
// part that stays four beats is frozen four beats long. reports/
// freeze-enter-exit.mts freezes them so.
//
// Checked from rendered pixels, for each character:
//
//	its box is the bare backdrop before its entry frame
//	it is there on its entry frame, at HOME (a loop starts its own frame 0)
//	it loops on the beat for as long as it is up (home on every beat)
//	its box is the bare backdrop again from its exit frame on, to the end
//	the backdrop it uncovered is exactly the backdrop (nothing is erased)
//	nothing outside its box ever changes

import (
	"context"
	"encoding/json"
	"image"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/haozing/ploykit/platform/storagex"

	"github.com/stretchr/testify/require"
	videoapp "myproduct/internal/video/app"
)

const enterExitRoot = "free-scene-parts-enter-exit"

type enterExitStage struct {
	Stage       struct{ Width, Height int } `json:"stage"`
	FPS         int                         `json:"fps"`
	BPM         float64                     `json:"bpm"`
	Beats       int                         `json:"beats"`
	TotalFrames int                         `json:"totalFrames"`
	Parts       []struct {
		Name       string                          `json:"name"`
		AssetHash  string                          `json:"assetHash"`
		Motion     string                          `json:"motion"`
		Viewport   struct{ Width, Height float64 } `json:"viewport"`
		X, Y       float64
		FrameCount int `json:"frameCount"`
		EnterBeat  int `json:"enterBeat"`
		ExitBeat   int `json:"exitBeat"`
	} `json:"parts"`
}

// buildEnterExitStage loads the stage through the strict loader with each part
// on its beat and returns the projected HTML. looping names the characters
// that are placed at all; a character not named is left out (so the backdrop
// alone can be rendered).
func buildEnterExitStage(t *testing.T, s enterExitStage, placed map[string]bool) []byte {
	t.Helper()
	store := newTask27Store()
	loader := &videoapp.NodePackageLoader{Store: store, Workspace: "ws-demo"}
	ir := &videoapp.IR{
		SchemaVersion: videoapp.IRSchemaVersion,
		Meta:          videoapp.Meta{FPS: s.FPS, Width: s.Stage.Width, Height: s.Stage.Height, DurationSec: float64(s.TotalFrames) / float64(s.FPS)},
		Script:        "parts that enter, loop and leave on the beat",
		Beats:         &videoapp.BeatGrid{BPM: s.BPM, Bars: s.Beats / 4},
	}
	for _, part := range s.Parts {
		if placed != nil && !placed[part.Name] {
			continue
		}
		dir := filepath.Join(enterExitRoot, part.Name)
		manifestBytes, err := os.ReadFile(filepath.Join(dir, "node.manifest.json"))
		require.NoError(t, err)
		bundleBytes, err := os.ReadFile(filepath.Join(dir, "node.bundle.json"))
		require.NoError(t, err)
		sceneBytes, err := os.ReadFile(filepath.Join(dir, "scene.svg"))
		require.NoError(t, err)
		require.Equal(t, part.AssetHash, task27SHA(sceneBytes), "%s: the frozen bytes must hash to the identity", part.Name)

		var manifest struct {
			Assets     []struct{ AssetID, Hash string } `json:"assets"`
			FrameCount int                              `json:"frameCount"`
		}
		require.NoError(t, json.Unmarshal(manifestBytes, &manifest))
		require.Len(t, manifest.Assets, 1)
		require.Equal(t, "sha256:"+part.AssetHash, manifest.Assets[0].Hash, part.Name)
		// How long the part stays IS how long its package is.
		require.Equal(t, (part.ExitBeat-part.EnterBeat)*beatFrame(s.BPM, s.FPS, 1), manifest.FrameCount, "%s: the package must be exactly as long as the part stays", part.Name)

		var keys task27ManifestKeys
		require.NoError(t, json.Unmarshal(manifestBytes, &keys))
		store.objects[keys.ManifestKey] = manifestBytes
		store.objects[keys.BundleKey] = bundleBytes
		assetKey := "video/ws-demo/assets/" + part.AssetHash + ".svg"
		store.objects[assetKey] = sceneBytes
		ref, err := loader.DescriptorFromManifest(t.Context(), keys.ManifestKey)
		require.NoError(t, err)
		// WHEN it comes in is the author's one word: the beat. The host works
		// out the frame, and the part leaves when its own frames run out.
		bar, beatInBar := 0, part.EnterBeat
		for beatInBar >= 4 {
			bar++
			beatInBar -= 4
		}
		beat := float64(beatInBar)
		ref.AtBeat = &videoapp.BeatRef{Bar: &bar, Beat: &beat}
		ref.FrameCount = manifest.FrameCount
		ref.FPS = s.FPS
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
	html := projectWithNodes(t, store, loader, ir)
	return html
}

func TestParts_EnterLoopAndExitOnTheBeat(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(enterExitRoot, "enter-exit.json"))
	require.NoError(t, err, "run reports/freeze-enter-exit.mts first")
	var s enterExitStage
	require.NoError(t, json.Unmarshal(raw, &s))
	require.Len(t, s.Parts, 3)
	fpb := beatFrame(s.BPM, s.FPS, 1)
	require.Equal(t, 15, fpb)

	rt := newBeatRuntime(t)
	defer rt.Close()
	rend, err := rt.Renderer()
	require.NoError(t, err)
	st := stage{Stage: struct{ Width, Height int }{s.Stage.Width, s.Stage.Height}, FPS: s.FPS, TotalFrames: s.TotalFrames}
	every := make([]int, 0, s.TotalFrames)
	for f := 0; f < s.TotalFrames; f++ {
		every = append(every, f)
	}
	frames := renderFrames(t, rend, buildEnterExitStage(t, s, nil), st, every...)
	// The backdrop alone, on the first and the last frame. It is the
	// reference for "the part is not there": a part's box equals it before the
	// part comes in and after it is gone. It is rendered twice so that the
	// reference can be trusted to be one thing — the backdrop does not move.
	floor := renderFrames(t, rend, buildEnterExitStage(t, s, map[string]bool{"backdrop": true}), st, 0, s.TotalFrames-1)
	require.Zerof(t, pixelsOutsideBoth(floor[0], floor[s.TotalFrames-1], region{-1, -1, -1, -1}, region{0, 0, 0, 0}),
		"the backdrop alone must be the same on the first and the last frame")
	floorOnly := floor[0]

	for _, idx := range []int{1, 2} { // char-c and char-z in parts.json order; the backdrop is [0]
		part := s.Parts[idx]
		name := part.Name
		t.Run(name, func(t *testing.T) {
			r := region{int(part.X), int(part.Y), int(part.X) + int(part.Viewport.Width), int(part.Y) + int(part.Viewport.Height)}
			enter, exit := part.EnterBeat*fpb, part.ExitBeat*fpb

			// How far the box is from the bare backdrop, frame by frame:
			// the part is not there when this is 0, and there otherwise.
			away := make([]float64, s.TotalFrames)
			for f := range frames {
				away[f] = boxDifference(frames[f], floorOnly, r)
			}
			t.Logf("%s (%s): in on beat %d = frame %d, out on beat %d = frame %d. Away from the bare backdrop, frames %d..%d: %s",
				name, part.Motion, part.EnterBeat, enter, part.ExitBeat, exit, enter-1, enter+fpb, floats(away[enter-1:enter+fpb+1]))

			// 1. Not there before its beat — on every frame of it.
			for f := 0; f < enter; f++ {
				require.Lessf(t, away[f], absent, "%s must not be there on frame %d (before its beat %d): its box differs from the bare backdrop by %.3f", name, f, part.EnterBeat, away[f])
			}
			// 2. There from its entry frame up to its exit frame — on every
			//    frame of it. Half-open: the exit frame itself is already gone.
			for f := enter; f < exit; f++ {
				require.Greaterf(t, away[f], absent, "%s must be there on frame %d (its beats are %d..%d): its box differs from the bare backdrop by only %.3f", name, f, part.EnterBeat, part.ExitBeat, away[f])
			}
			// 3. Gone from its exit frame to the end — on every frame of it.
			//    This is also "it erased nothing": its box is again exactly
			//    the backdrop, to within the comparison's tolerance.
			for f := exit; f < s.TotalFrames; f++ {
				require.Lessf(t, away[f], absent, "%s must be gone on frame %d (its exit is beat %d = frame %d): its box still differs from the bare backdrop by %.3f", name, f, part.ExitBeat, exit, away[f])
			}

			// 4. It comes in AT HOME — the entry frame is the part's own frame
			//    0 — and loops on the beat while it is up.
			//
			//    "Home" is read as POSITION, not as "as far from the backdrop
			//    as on the entry frame": equal distances do not mean the same
			//    place (up 3 px and down 3 px can be equally far). So for a
			//    part that MOVES, the top edge of what it draws must be on the
			//    same row on every beat of its stay as on its entry frame, and
			//    on another row half a beat after each.
			homeTop, homeBottom := extent(frames[enter], floorOnly, r)
			t.Logf("   on its entry frame %d the drawing spans rows %d..%d", enter, homeTop, homeBottom)
			if part.Motion == "flash" {
				// Opacity only: the extent never moves. What it does on the
				// beat is dim — its box is less far from the backdrop half a
				// beat after each beat than on the beat.
				for beat := part.EnterBeat; beat < part.ExitBeat; beat++ {
					f := beat * fpb
					if half := f + halfBeat(1, fpb); half < exit {
						require.Greaterf(t, away[f]-away[half], absent, "%s must dim by frame %d (half a beat after beat %d): %.3f on the beat against %.3f half a beat later", name, half, beat, away[f], away[half])
					}
				}
			} else {
				lifted := 0
				for beat := part.EnterBeat; beat < part.ExitBeat; beat++ {
					f := beat * fpb
					top, bottom := extent(frames[f], floorOnly, r)
					require.Equalf(t, homeTop, top, "%s must be home on beat %d (frame %d): its top edge is on row %d, home is %d", name, beat, f, top, homeTop)
					require.Equalf(t, homeBottom, bottom, "%s must be home on beat %d (frame %d): its bottom edge is on row %d, home is %d", name, beat, f, bottom, homeBottom)
					if half := f + halfBeat(1, fpb); half < exit {
						halfTop, _ := extent(frames[half], floorOnly, r)
						require.Lessf(t, halfTop, top, "%s must be higher half a beat after beat %d (frame %d): top edge %d against %d", name, beat, half, halfTop, top)
						require.Equalf(t, homeTop-24, halfTop, "%s must be 24 px up on frame %d (bounce-strong): top edge %d, expected %d", name, half, halfTop, homeTop-24)
						lifted++
					}
				}
				require.Positive(t, lifted, "%s never lifted: the loop is not running", name)
			}

			// 5. Nothing outside its own box changes, ever. The other
			//    character's box is left out of the comparison: it is doing
			//    the same thing in its own room. What remains is the backdrop.
			var other region
			for _, p := range s.Parts {
				if p.Name != name && p.Motion != "none" {
					other = region{int(p.X), int(p.Y), int(p.X) + int(p.Viewport.Width), int(p.Y) + int(p.Viewport.Height)}
				}
			}
			for f := 1; f < s.TotalFrames; f++ {
				changed := pixelsOutsideBoth(frames[f], frames[f-1], r, other)
				require.Zerof(t, changed, "%s changed %d pixels outside its own box between frames %d and %d", name, changed, f-1, f)
			}
		})
	}

	// ---- the film: the same stage with the beat track ----
	// Every entry and every exit in the picture has a drum hit under it: the
	// track is the same 120 bpm the parts are placed on.
	var ls loopStage
	ls.Stage.Width, ls.Stage.Height = s.Stage.Width, s.Stage.Height
	ls.FPS, ls.BPM, ls.Beats, ls.TotalFrames = s.FPS, s.BPM, s.Beats, s.TotalFrames
	makeFilm(t, rt, rend, buildEnterExitStage(t, s, nil), ls,
		filepath.Join(enterExitRoot, "picture.mp4"), filepath.Join(enterExitRoot, "enter-loop-exit.mp4"))
}

// "not there" is anything under this (how far the box is from the bare
// backdrop); "there" is anything over it. The backdrop's own pixels under a
// gone part are the same on every frame, so the distance there is 0.
const absent = 0.5

// floats renders a few distances with one decimal, for the log.
func floats(v []float64) string {
	out := make([]string, 0, len(v))
	for _, f := range v {
		out = append(out, strconv.FormatFloat(f, 'f', 1, 64))
	}
	return strings.Join(out, " ")
}

// projectWithNodes runs the host's projector over the IR.
func projectWithNodes(t *testing.T, store *task27Store, loader *videoapp.NodePackageLoader, ir *videoapp.IR) []byte {
	t.Helper()
	resolver := videoapp.DataURIResolver{Loader: func(ctx context.Context, key string) (io.ReadCloser, storagex.Object, error) {
		return store.Open(ctx, key)
	}}
	html, err := videoapp.NewProjector(resolver).WithNodes(loader).HTML(t.Context(), ir, "")
	require.NoError(t, err)
	return html
}

// pixelsOutsideBoth counts the pixels that differ between two frames and lie
// outside both regions.
func pixelsOutsideBoth(a, b image.Image, r, other region) int {
	count := 0
	bounds := a.Bounds()
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			if inside(r, x, y) || inside(other, x, y) {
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

func inside(r region, x, y int) bool { return x >= r.x0 && x < r.x1 && y >= r.y0 && y < r.y1 }
