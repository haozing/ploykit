//go:build capx

package l1

// The film: the five real freely-drawn scenes, frozen with a push-in over the
// real MCP protocol, rendered frame by frame in Chrome, encoded to one MP4.
//
// This is the deliverable of the free-scene path and the proof that the whole
// chain works the way an agent would use it: drawings in, a video out. Every
// package here is the freeze entry's own output, unaltered (reports/
// e2e-free-scene-film.mts); nothing in this file knows how a scene is drawn.
//
// It is also a test, not only a film. Each segment's motion is checked from
// the pixels: a push-in makes a frame grow, so the SAME scene must look
// different at its first and last frame, and a scene must be invisible
// outside its window.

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

const freeSceneFilmRoot = "free-scene-film"

type filmScene struct {
	Name       string `json:"name"`
	AssetHash  string `json:"assetHash"`
	StartFrame int    `json:"startFrame"`
	EndFrame   int    `json:"endFrame"`
	// The motion the scene was frozen with: "push-in" or "none".
	Motion string `json:"motion"`
}

type film struct {
	Width          int         `json:"width"`
	Height         int         `json:"height"`
	FPS            int         `json:"fps"`
	FramesPerScene int         `json:"framesPerScene"`
	TotalFrames    int         `json:"totalFrames"`
	Scenes         []filmScene `json:"scenes"`
}

func TestFreeSceneFilm_RenderedAndEncoded(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(freeSceneFilmRoot, "film.json"))
	require.NoError(t, err, "run reports/e2e-free-scene-film.mts first")
	var f film
	require.NoError(t, json.Unmarshal(raw, &f))
	require.Len(t, f.Scenes, 5)
	require.Equal(t, f.FramesPerScene*len(f.Scenes), f.TotalFrames)

	// ---- load every package through the strict loader -------------------------
	type segment struct {
		ref    videoapp.NodeRef
		start  int
		end    int
		name   string
		motion string
	}
	store := newTask27Store()
	// One loader for the whole film: the projector asks it for every segment.
	loader := &videoapp.NodePackageLoader{Store: store, Workspace: "ws-demo"}
	var segments []segment
	for _, scene := range f.Scenes {
		dir := filepath.Join(freeSceneFilmRoot, scene.Name)
		manifestBytes, err := os.ReadFile(filepath.Join(dir, "node.manifest.json"))
		require.NoError(t, err)
		bundleBytes, err := os.ReadFile(filepath.Join(dir, "node.bundle.json"))
		require.NoError(t, err)
		sceneBytes, err := os.ReadFile(filepath.Join(dir, "scene.svg"))
		require.NoError(t, err)
		// The asset IS its identity, recomputed here.
		require.Equal(t, scene.AssetHash, task27SHA(sceneBytes), "%s: the frozen bytes must hash to the identity", scene.Name)

		var keys task27ManifestKeys
		require.NoError(t, json.Unmarshal(manifestBytes, &keys))
		store.objects[keys.ManifestKey] = manifestBytes
		store.objects[keys.BundleKey] = bundleBytes
		assetKey := "video/ws-demo/assets/" + scene.Name
		store.objects[assetKey] = sceneBytes

		// Every frozen package names its one asset "scene-svg" (the freeze
		// entry's fixed logical id). The binding is per ref, and each ref is
		// bound to its own scene's bytes under its own key, so the shared name
		// does not make the segments alias one another.
		ref, err := loader.DescriptorFromManifest(t.Context(), keys.ManifestKey)
		require.NoError(t, err)
		// A node's window is DERIVED from atFrame: it enters there and plays
		// its own frames from its 0th. The ordinary startFrame/endFrame is
		// refused for a node element (ir.go).
		ref.AtFrame = afIntPtr(scene.StartFrame)
		var manifest struct {
			Assets []struct {
				AssetID string `json:"assetId"`
				Hash    string `json:"hash"`
			} `json:"assets"`
		}
		require.NoError(t, json.Unmarshal(manifestBytes, &manifest))
		require.Len(t, manifest.Assets, 1)
		require.Equal(t, "sha256:"+scene.AssetHash, manifest.Assets[0].Hash)
		ref.Assets = []videoapp.NodeAssetBinding{{AssetID: manifest.Assets[0].AssetID, Key: assetKey, SHA256: task27SHA(sceneBytes)}}
		if _, err := loader.Load(t.Context(), ref); err != nil {
			t.Fatalf("%s does not load: %v", scene.Name, err)
		}
		segments = append(segments, segment{ref: *ref, start: scene.StartFrame, end: scene.EndFrame, name: scene.Name, motion: scene.Motion})
	}

	// ---- one scene, five segments, in order ------------------------------------
	// Each scene is a full-canvas layer that enters at its atFrame (set on the
	// ref above) and plays its own 150 frames; the next one enters as it ends.
	canvas := videoapp.Meta{FPS: f.FPS, Width: int(f.Width), Height: int(f.Height), DurationSec: float64(f.TotalFrames) / float64(f.FPS)}
	ir := &videoapp.IR{SchemaVersion: videoapp.IRSchemaVersion, Meta: canvas, Script: "free scenes: drawn freely, frozen, rendered"}
	for i := range segments {
		seg := &segments[i]
		ir.Elements = append(ir.Elements, videoapp.Element{
			ID: seg.name, Type: videoapp.ElementNode, X: 0, Y: 0, W: float64(f.Width), H: float64(f.Height),
			Node: &seg.ref,
		})
	}
	require.NoError(t, videoapp.Validate(ir))
	require.Equal(t, f.TotalFrames, videoapp.DurationFrames(ir, f.FPS))

	resolver := videoapp.DataURIResolver{Loader: func(ctx context.Context, key string) (io.ReadCloser, storagex.Object, error) {
		return store.Open(ctx, key)
	}}
	html, err := videoapp.NewProjector(resolver).WithNodes(loader).HTML(t.Context(), ir, "")
	require.NoError(t, err)

	// ---- render every frame, keep three per scene, encode the film ------------
	enabled := true
	rt, err := capx.New(capx.Config{Enabled: &enabled, ChromePath: chromePath(t), FFMpegPath: ffmpegPath(t), PoolSize: 1})
	require.NoError(t, err)
	defer rt.Close()
	rend, err := rt.Renderer()
	require.NoError(t, err)

	// ---- render every frame once: sample some, stream all to the encoder ----
	// The push-in ("zoom-to", "a short focus zoom followed by settling") runs
	// over the first 12 frames of a scene and then holds. So the frames that
	// say something about it are: the frame before the scene enters (blank),
	// the first frame after it enters, the frame the zoom ends on, the one
	// after that, and the last frame of the scene.
	const zoomFrames = 12
	type probes struct{ enter, first, zoomEnd, afterZoom, last int }
	kept := map[string]map[int][]byte{}
	sampled := map[string]probes{}
	for _, seg := range segments {
		kept[seg.name] = map[int][]byte{}
		sampled[seg.name] = probes{seg.start, seg.start + 1, seg.start + zoomFrames, seg.start + zoomFrames + 1, seg.end}
	}
	isProbe := func(name string, index int) bool {
		p := sampled[name]
		return index == p.enter || index == p.first || index == p.zoomEnd || index == p.afterZoom || index == p.last
	}

	mp4Path := filepath.Join(freeSceneFilmRoot, "free-scenes.mp4")
	videoOut, err := os.Create(mp4Path)
	require.NoError(t, err)
	defer videoOut.Close()
	pr, pw, err := os.Pipe()
	require.NoError(t, err)
	fw := capx.NewFrameWriter(pw)
	encodeDone := make(chan error, 1)
	go func() {
		encodeErr := rt.EncodePNGStream(t.Context(), videoOut,
			capx.FrameSpec{Width: int(f.Width), Height: int(f.Height), FPS: f.FPS, DurationFrames: f.TotalFrames},
			pr, capx.EncodeOptions{CRF: 18, Preset: "medium"})
		pr.Close()
		encodeDone <- encodeErr
	}()
	spec := capx.FrameSpec{Width: int(f.Width), Height: int(f.Height), FPS: f.FPS, DurationFrames: f.TotalFrames}
	allFrames := 0
	err = rend.RenderFrames(t.Context(), capx.Doc{HTML: string(html), TimelineID: "main"}, spec,
		func(_ context.Context, frame capx.Frame) error {
			allFrames++
			for _, seg := range segments {
				if isProbe(seg.name, frame.Index) {
					kept[seg.name][frame.Index] = frame.PNG
				}
			}
			return fw.WriteFrame(frame.PNG)
		})
	if closeErr := pw.Close(); closeErr != nil && err == nil {
		err = closeErr
	}
	if encodeErr := <-encodeDone; encodeErr != nil && err == nil {
		err = encodeErr
	}
	require.NoError(t, err)
	require.Equal(t, f.TotalFrames, allFrames)

	out := filepath.Join(freeSceneFilmRoot, "actual")
	require.NoError(t, os.MkdirAll(out, 0o755))
	for _, seg := range segments {
		for probe, png := range kept[seg.name] {
			require.NoError(t, os.WriteFile(filepath.Join(out, fmt.Sprintf("%s-F%04d.png", seg.name, probe)), png, 0o644))
		}
	}

	// ---- what the pixels say about every segment --------------------------------
	// Measured facts behind these checks (both from this Chrome, on these
	// packages):
	//
	//   Two STILL scenes abutting on the timeline ([0,150) and [150,300)):
	//   frame 149 shows the first, frame 150 shows the second. No empty frame,
	//   no fade: the host's node window is exact. So a cut between still scenes
	//   is a hard cut on exactly one frame.
	//
	//   The same two scenes with the second frozen as "push-in": frames
	//   150..152 are dark and 153 on brighten. The push-in ("zoom-to", "a
	//   short focus zoom followed by settling") is an ENTRANCE: its opacity is
	// 0 on the scene's own frame 0 and 1 on frame 12, its scale 1 -> 1.12 over
	// the same frames, then it holds. It is right for an opening from black
	// and wrong after a full-screen scene (the picture vanishes, then fades
	// in) — which is why the film uses it for the opening only.
	//
	// Two earlier versions of this block measured something else and were
	// corrected by their own data: a gold circle in the middle of the glow
	// scene (there is none), and "the entering frame is blank" (a still
	// scene's is not: it is the previous scene, to the pixel).
	var previousLast image.Image
	for _, seg := range segments {
		p := sampled[seg.name]
		frame := func(index int) image.Image { return task27DecodePNG(t, kept[seg.name][index]) }
		require.Len(t, kept[seg.name], 5, "%s: every probe frame must have been rendered", seg.name)
		enter, first, zoomEnd, afterZoom, last := frame(p.enter), frame(p.first), frame(p.zoomEnd), frame(p.afterZoom), frame(p.last)

		if seg.motion == "none" {
			// A hard cut: on the frame the scene enters, the screen IS this scene
			// and is no longer the previous one (or the empty stage, if first).
			cutMAE := freeSceneDiff(enter, first)
			holdMAE := freeSceneDiff(enter, last)
			if previousLast != nil {
				changed, _, _ := freeSceneDiffShape(enter, previousLast)
				require.Greaterf(t, changed, int(100_000), "%s: on the frame it enters on, the screen must no longer be the previous scene", seg.name)
			}
			changed, _, _ := freeSceneDiffShape(enter, first)
			require.Zerof(t, changed, "%s: a still scene must not change between its first two frames", seg.name)
			require.Zerof(t, holdMAE, "%s: a still scene must hold to the end of its segment", seg.name)
			t.Logf("%-18s still: cut(enter->first) %.4f  hold(enter->last) %.4f", seg.name, cutMAE, holdMAE)
			previousLast = last
			continue
		}

		// The opening: transparent, then a fade-in with a zoom, then still.
		openChanged, _, _ := freeSceneDiffShape(enter, first)
		zoomChanged, _, _ := freeSceneDiffShape(first, zoomEnd)
		settledMAE := freeSceneDiff(afterZoom, last)
		t.Logf("%-18s push-in: opening frame differs from the next in %d channel values; zoom(first->end) %.3f; settled(after->last) %.4f",
			seg.name, openChanged, freeSceneDiff(first, zoomEnd), settledMAE)
		// Frame 0 is transparent: the opening frame is the empty stage. It is
		// not compared with "blank" (there is nothing before it); it is
		// compared with what the scene looks like once the zoom is over.
		emptyChanged, _, _ := freeSceneDiffShape(enter, zoomEnd)
		require.Greaterf(t, emptyChanged, int(100_000), "%s: the opening frame must be the empty stage, not the scene", seg.name)
		require.Greaterf(t, zoomChanged, int(10_000), "%s: the push-in must change the picture between its first frame and the end of the zoom", seg.name)
		require.Zerof(t, settledMAE, "%s: after the zoom the picture must hold still to the end of the scene", seg.name)
		_ = openChanged
		previousLast = last
	}

	info, err := os.Stat(mp4Path)
	require.NoError(t, err)
	require.Greater(t, info.Size(), int64(100_000), "the film must contain real frames")
	t.Logf("film: %s — %d bytes, %d frames, %dx%d @ %dfps = %.1fs", mp4Path, info.Size(), f.TotalFrames, int(f.Width), int(f.Height), f.FPS, float64(f.TotalFrames)/float64(f.FPS))
}
