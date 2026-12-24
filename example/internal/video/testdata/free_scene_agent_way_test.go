//go:build capx

package l1

// Parts made THE AGENT'S WAY, placed on a stage and rendered.
//
// Every other fixture in this directory was cropped from numbers measured by a
// script of the author's (measure-bbox.mjs, a pad chosen by hand). These three
// were not: reports/free-scene-parts/agent-way.mts called three tools and kept
// no number of its own —
//
//	measure_scene  -> ink, suggestedViewBox (the ink + 6 px), reliable
//	freeze_scene   -> the package
//
// — and the only thing it added is the loop's travel, which the tool's
// description states. So this test is the end-to-end check of measure_scene:
// what the tool said was enough to make parts that the host can place.
//
// The seats are derived from the packages' OWN viewports (side by side, bottoms
// aligned). What is checked, from rendered pixels:
//
//	each part is on the stage, painting inside the box it was seated in
//	a still part never changes; a looping one does what its loop says
//	nothing outside a part's box ever changes
//
// Each part is read on a stage of its OWN. With all three up, "outside this
// part's box" contains the other two, and their motion gets charged to it (a
// first version did exactly that: 66514 px "outside" a STILL part).

import (
	"context"
	"encoding/json"
	"image"
	"io"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/haozing/ploykit/platform/storagex"
	"github.com/stretchr/testify/require"
	videoapp "myproduct/internal/video/app"
)

const agentWayRoot = "free-scene-parts-agent"

type agentWay struct {
	FPS         int     `json:"fps"`
	BPM         float64 `json:"bpm"`
	Beats       int     `json:"beats"`
	TotalFrames int     `json:"totalFrames"`
	Parts       []struct {
		Name      string `json:"name"`
		AssetHash string `json:"assetHash"`
		Motion    string `json:"motion"`
		Viewport  struct {
			Width  float64 `json:"width"`
			Height float64 `json:"height"`
		} `json:"viewport"`
		Ink      struct{ X, Y, Width, Height float64 } `json:"ink"`
		Pad      float64                               `json:"pad"`
		Reliable bool                                  `json:"reliable"`
	} `json:"parts"`
}

func loadAgentWay(t *testing.T) agentWay {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(agentWayRoot, "agent-way.json"))
	require.NoError(t, err, "run reports/free-scene-parts/agent-way.mts first")
	var a agentWay
	require.NoError(t, json.Unmarshal(raw, &a))
	require.Len(t, a.Parts, 3)
	return a
}

// seatAgentWay places the parts side by side, bottoms aligned, centred: the
// seats are a function of the packages' viewports alone.
func seatAgentWay(t *testing.T, a agentWay, stageW, stageH float64) map[string]region {
	t.Helper()
	const gap, floor = 16.0, 24.0
	type size struct{ w, h float64 }
	names := make([]string, 0, len(a.Parts))
	byName := map[string]size{}
	rowWidth := -gap
	for _, p := range a.Parts {
		names = append(names, p.Name)
		byName[p.Name] = size{p.Viewport.Width, p.Viewport.Height}
		rowWidth += p.Viewport.Width + gap
	}
	require.LessOrEqual(t, rowWidth, stageW, "the three parts must fit side by side on the stage")
	sort.Strings(names)
	out := map[string]region{}
	x := (stageW - rowWidth) / 2
	for _, name := range names {
		s := byName[name]
		out[name] = region{int(x), int(stageH - floor - s.h), int(x + s.w), int(stageH - floor)}
		x += s.w + gap
	}
	return out
}

// buildAgentWayStage loads the agent's-way packages through the strict loader
// and returns the HTML of a stage carrying `only` (nil: every part).
func buildAgentWayStage(t *testing.T, a agentWay, seats map[string]region, only map[string]bool) []byte {
	t.Helper()
	store := newTask27Store()
	loader := &videoapp.NodePackageLoader{Store: store, Workspace: "ws-demo"}
	ir := &videoapp.IR{
		SchemaVersion: videoapp.IRSchemaVersion,
		Meta:          videoapp.Meta{FPS: a.FPS, Width: 1280, Height: 540, DurationSec: float64(a.TotalFrames) / float64(a.FPS)},
		Script:        "parts made the agent's way",
		Beats:         &videoapp.BeatGrid{BPM: a.BPM, Bars: a.Beats / 4},
	}
	for _, p := range a.Parts {
		if only != nil && !only[p.Name] {
			continue
		}
		dir := filepath.Join(agentWayRoot, p.Name)
		manifestBytes, err := os.ReadFile(filepath.Join(dir, "node.manifest.json"))
		require.NoError(t, err)
		bundleBytes, err := os.ReadFile(filepath.Join(dir, "node.bundle.json"))
		require.NoError(t, err)
		sceneBytes, err := os.ReadFile(filepath.Join(dir, "scene.svg"))
		require.NoError(t, err)
		require.Equal(t, p.AssetHash, task27SHA(sceneBytes), "%s: the frozen bytes must hash to the identity", p.Name)
		var manifest struct {
			Assets     []struct{ AssetID, Hash string } `json:"assets"`
			FrameCount int                              `json:"frameCount"`
			Viewport   struct{ Width, Height float64 }  `json:"viewport"`
		}
		require.NoError(t, json.Unmarshal(manifestBytes, &manifest))
		require.Len(t, manifest.Assets, 1)
		// The package's viewport is what the tool's suggestion came to.
		require.Equal(t, p.Viewport.Width, manifest.Viewport.Width, "%s: package width", p.Name)
		require.Equal(t, p.Viewport.Height, manifest.Viewport.Height, "%s: package height", p.Name)
		require.Equal(t, a.TotalFrames, manifest.FrameCount, p.Name)
		var keys task27ManifestKeys
		require.NoError(t, json.Unmarshal(manifestBytes, &keys))
		store.objects[keys.ManifestKey] = manifestBytes
		store.objects[keys.BundleKey] = bundleBytes
		assetKey := "video/ws-demo/assets/" + p.AssetHash + ".svg"
		store.objects[assetKey] = sceneBytes
		ref, err := loader.DescriptorFromManifest(t.Context(), keys.ManifestKey)
		require.NoError(t, err)
		ref.AtFrame = afIntPtr(0)
		ref.FrameCount = manifest.FrameCount
		ref.FPS = a.FPS
		ref.Assets = []videoapp.NodeAssetBinding{{AssetID: manifest.Assets[0].AssetID, Key: assetKey, SHA256: task27SHA(sceneBytes)}}
		if _, err := loader.Load(t.Context(), ref); err != nil {
			t.Fatalf("%s does not load: %v", p.Name, err)
		}
		seat := seats[p.Name]
		ir.Elements = append(ir.Elements, videoapp.Element{
			ID: p.Name, Type: videoapp.ElementNode,
			X: float64(seat.x0), Y: float64(seat.y0), W: manifest.Viewport.Width, H: manifest.Viewport.Height, Z: len(ir.Elements),
			Node: ref,
		})
	}
	require.NoError(t, videoapp.Validate(ir))
	resolver := videoapp.DataURIResolver{Loader: func(ctx context.Context, key string) (io.ReadCloser, storagex.Object, error) {
		return store.Open(ctx, key)
	}}
	html, err := videoapp.NewProjector(resolver).WithNodes(loader).HTML(t.Context(), ir, "")
	require.NoError(t, err)
	return html
}

func TestParts_MadeTheAgentsWay(t *testing.T) {
	a := loadAgentWay(t)
	const stageW, stageH = 1280, 540
	seats := seatAgentWay(t, a, stageW, stageH)
	fpb := beatFrame(a.BPM, a.FPS, 1)
	require.Equal(t, 15, fpb)

	rt := newBeatRuntime(t)
	defer rt.Close()
	rend, err := rt.Renderer()
	require.NoError(t, err)
	st := stage{Stage: struct{ Width, Height int }{stageW, stageH}, FPS: a.FPS, TotalFrames: a.TotalFrames}
	every := make([]int, 0, a.TotalFrames)
	for f := 0; f < a.TotalFrames; f++ {
		every = append(every, f)
	}
	// The bare stage — no element at all — is what a part's box shows without it.
	bare := renderFrames(t, rend, buildAgentWayStage(t, a, seats, map[string]bool{}), st, 0)[0]

	// ---- all three together: what the tools said was enough to place them ----
	together := renderFrames(t, rend, buildAgentWayStage(t, a, seats, nil), st, every...)
	for _, p := range a.Parts {
		r := seats[p.Name]
		for f := range together {
			require.Greaterf(t, boxDifference(together[f], bare, r), 1.0, "%s must be on the stage on frame %d", p.Name, f)
		}
	}

	// ---- one part at a time: what it does, and that it stays in its box ----
	for _, p := range a.Parts {
		t.Run(p.Name, func(t *testing.T) {
			r := seats[p.Name]
			solo := renderFrames(t, rend, buildAgentWayStage(t, a, seats, map[string]bool{p.Name: true}), st, every...)
			t.Logf("%s (%s): package %vx%v from ink (%v,%v %vx%v) + pad %v, reliable=%v; seated at x %d..%d y %d..%d",
				p.Name, p.Motion, int(p.Viewport.Width), int(p.Viewport.Height), int(p.Ink.X), int(p.Ink.Y), int(p.Ink.Width), int(p.Ink.Height), int(p.Pad), p.Reliable, r.x0, r.x1-1, r.y0, r.y1-1)

			// 1. There on every frame.
			for f := 0; f < a.TotalFrames; f++ {
				away := boxDifference(solo[f], bare, r)
				require.Greaterf(t, away, 1.0, "%s must be visible on frame %d: its box differs from the bare stage by only %.3f", p.Name, f, away)
			}

			switch p.Motion {
			case "none":
				// Still: its box is on every frame what it is on frame 0.
				for f := 1; f < a.TotalFrames; f++ {
					changed := pixelsDifferingInside(solo[f], solo[0], r)
					require.Zerof(t, changed, "%s is still: %d pixels of its box differ between frame 0 and frame %d", p.Name, changed, f)
				}
			case "bounce-strong":
				// Home (its own frame 0) on every beat; 24 px up half a beat after each.
				homeTop, _ := extent(solo[0], bare, r)
				require.Positive(t, homeTop, "%s: its top edge must be found against the bare stage", p.Name)
				for beat := 0; beat < a.Beats; beat++ {
					f := beat * fpb
					top, _ := extent(solo[f], bare, r)
					require.Equalf(t, homeTop, top, "%s must be home on beat %d (frame %d): top edge %d, home %d", p.Name, beat, f, top, homeTop)
					if half := f + halfBeat(1, fpb); half < a.TotalFrames {
						halfTop, _ := extent(solo[half], bare, r)
						require.Equalf(t, homeTop-24, halfTop, "%s must be 24 px up on frame %d (half a beat after beat %d): top edge %d", p.Name, half, beat, halfTop)
					}
				}
			case "flash":
				// Opacity only: the DRAWING does not move, which is read on its
				// solid core (the innermost 60% of the box), away from the glow
				// whose faintest halo drops under any threshold as it dims and
				// would read as the part moving. The core's top and bottom rows
				// must be the same on the brightest and the dimmest frame.
				homeTop, homeBottom := extent(solo[0], bare, r)
				require.Positive(t, homeTop, "%s: its top edge must be found against the bare stage", p.Name)
				core := region{r.x0 + (r.x1-r.x0)/5, homeTop, r.x1 - (r.x1-r.x0)/5, homeBottom + 1}
				for beat := 0; beat < a.Beats; beat++ {
					f := beat*fpb + halfBeat(1, fpb)
					if f >= a.TotalFrames {
						continue
					}
					// dimmer than on the beat: the box is less far from the bare stage
					require.Lessf(t, boxDifference(solo[f], bare, r), boxDifference(solo[beat*fpb], bare, r), "%s must be dimmer half a beat after beat %d (frame %d)", p.Name, beat, f)
					// and unmoved: its solid core differs from the home frame's core by brightness only —
					// the pixels that differ are the same ones, i.e. the core's own top/bottom rows hold.
					top, bottom := extent(solo[f], bare, core)
					homeCoreTop, homeCoreBottom := extent(solo[0], bare, core)
					require.InDeltaf(t, homeCoreTop, top, 2, "%s must not move: the top of its core on frame %d is row %d, home is %d", p.Name, f, top, homeCoreTop)
					require.InDeltaf(t, homeCoreBottom, bottom, 2, "%s must not move: the bottom of its core on frame %d is row %d, home is %d", p.Name, f, bottom, homeCoreBottom)
				}
			}

			// 3. Whatever it does stays in its box: nothing outside it changes, ever.
			for f := 1; f < a.TotalFrames; f++ {
				changed := pixelsDifferingOutside(solo[f], solo[f-1], r)
				require.Zerof(t, changed, "%s changed %d pixels outside its own box between frames %d and %d", p.Name, changed, f-1, f)
			}
			t.Logf("%s: on the stage on every frame, %s, nothing outside its box changes", p.Name, map[string]string{"none": "still", "bounce-strong": "home on every beat and 24 px up at every half beat", "flash": "dims half a beat after each beat without moving"}[p.Motion])
		})
	}
}

// pixelsDifferingInside is pixelsDifferingOutside's complement: the pixels
// that differ between two frames and lie INSIDE the region.
func pixelsDifferingInside(a, b image.Image, r region) int {
	count := 0
	for y := r.y0; y < r.y1; y++ {
		for x := r.x0; x < r.x1; x++ {
			ar, ag, ab, _ := a.At(x, y).RGBA()
			br, bg, bb, _ := b.At(x, y).RGBA()
			if channelDiff(ar>>8, br>>8) > 2 || channelDiff(ag>>8, bg>>8) > 2 || channelDiff(ab>>8, bb>>8) > 2 {
				count++
			}
		}
	}
	return count
}
