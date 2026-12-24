//go:build capx

package l1

// Music-visual pilot: the host owns BPM/bars/placement; the node owns its loop.
//
// Scene: 1280x540 @ 30fps, 120 frames = 8 beats at 120 BPM (15 frames/beat).
// Every node is anchored with `atBeat` (not `atFrame`), so a BPM change moves
// the whole cast without touching a frame number. Inside each node, repetition
// lives in ONE multi-key track per limb -- no host effects, no per-beat
// instances.
//
// Acceptance:
//   - characters keep bouncing on every beat through frame 119 (the old pilot
//     hid after 60 frames);
//   - light beams invert phase between the on-beat and off-beat package;
//   - the title appears exactly on beat 3 (frame 30) and disappears when its
//     60-frame node window ends (frame 90).
//
// Fixtures under testdata/music-visual-8beat are produced by
// tovideo scripts/export-music-visual-capx.mts.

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

type musicVisualScene struct {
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

type mvBBox struct {
	minY  int
	maxY  int
	count int
}

// mvBlueBBox measures the blue character body (#4a90e2); dark limbs, yellow
// beams and white title text do not match.
func mvBlueBBox(img image.Image, x0, y0, x1, y1 int) mvBBox {
	out := mvBBox{minY: -1, maxY: -1}
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			r, g, b, _ := img.At(x, y).RGBA()
			if int(b>>8) > int(r>>8)+50 && int(b>>8) > int(g>>8)+10 {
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

// mvBrightWarm counts bright yellow beam pixels; a dimmed beam (alpha 0.35 over
// black) stays below the red/green floor, a bright one (alpha 0.9) clears it.
func mvBrightWarm(img image.Image, x0, y0, x1, y1 int) int {
	count := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			r, g, b, _ := img.At(x, y).RGBA()
			if int(r>>8) > 180 && int(g>>8) > 150 && int(b>>8) < 120 && int(r>>8) >= int(g>>8) {
				count++
			}
		}
	}
	return count
}

// mvWarmCount counts any warm beam pixel (dim or bright). Dim beam alpha 0.35
// over black lands near (88,80,48); blue characters and white text stay out.
func mvWarmCount(img image.Image, x0, y0, x1, y1 int) int {
	count := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			r, g, b, _ := img.At(x, y).RGBA()
			if int(r>>8) > 40 && int(g>>8) > 30 && int(b>>8) < 80 && int(r>>8) >= int(g>>8) {
				count++
			}
		}
	}
	return count
}

func mvWhiteCount(img image.Image, x0, y0, x1, y1 int) int {
	count := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			r, g, b, _ := img.At(x, y).RGBA()
			if int(r>>8) > 200 && int(g>>8) > 200 && int(b>>8) > 200 {
				count++
			}
		}
	}
	return count
}

func TestMusicVisual_8BeatCapx(t *testing.T) {
	root := "music-visual-8beat"
	sceneBytes, err := os.ReadFile(filepath.Join(root, "scene.json"))
	require.NoError(t, err)
	var scene musicVisualScene
	require.NoError(t, json.Unmarshal(sceneBytes, &scene))
	require.Equal(t, 120, scene.DurationFrames)
	require.Equal(t, 120.0, scene.Beats.BPM)
	require.Len(t, scene.Elements, 6)

	store := newTask27Store()
	loader := &videoapp.NodePackageLoader{Store: store, Workspace: "ws-demo"}

	// The title compiles with the bundled Kai style; the host binds the same
	// font file the composite pilot uses.
	fontBytes, err := os.ReadFile(filepath.Join("composite-node", "kai-subset.woff2"))
	require.NoError(t, err)
	fontKey := "video/ws-demo/fonts/kai.woff2"
	fontSHA := task27SHA(fontBytes)
	store.objects[fontKey] = fontBytes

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
		require.NoErrorf(t, rerr, "%s must load", spec.ID)
		elements = append(elements, videoapp.Element{
			ID: spec.ID, Type: videoapp.ElementNode,
			X: spec.X, Y: spec.Y, W: spec.W, H: spec.H, Node: ref,
		})
	}

	ir := &videoapp.IR{
		SchemaVersion: videoapp.IRSchemaVersion,
		Meta: videoapp.Meta{
			FPS: scene.FPS, Width: scene.Width, Height: scene.Height,
			DurationSec: float64(scene.DurationFrames) / float64(scene.FPS),
		},
		Script:   "music visual 8 beat pilot",
		Beats:    &videoapp.BeatGrid{BPM: scene.Beats.BPM, Bars: scene.Beats.Bars, PhaseFrame: scene.Beats.PhaseFrame},
		Elements: elements,
	}
	require.NoError(t, videoapp.Validate(ir))
	require.Empty(t, ir.Effects, "the pilot must not need host effects")

	resolver := videoapp.DataURIResolver{Loader: func(ctx context.Context, key string) (io.ReadCloser, storagex.Object, error) {
		return store.Open(ctx, key)
	}}
	html, err := videoapp.NewProjector(resolver).WithNodes(loader).HTML(t.Context(), ir, "")
	require.NoError(t, err)

	enabled := true
	rt, err := capx.New(capx.Config{Enabled: &enabled, ChromePath: chromePath(t), FFMpegPath: ffmpegPath(t), PoolSize: 1})
	require.NoError(t, err)
	defer rt.Close()
	rend, err := rt.Renderer()
	require.NoError(t, err)

	kept := map[int]bool{0: true, 8: true, 15: true, 23: true, 30: true, 45: true, 105: true, 113: true, 119: true}
	actual := map[int][]byte{}
	err = rend.RenderFrames(t.Context(),
		capx.Doc{HTML: string(html), TimelineID: "main"},
		capx.FrameSpec{Width: scene.Width, Height: scene.Height, FPS: scene.FPS, DurationFrames: scene.DurationFrames},
		func(_ context.Context, frame capx.Frame) error {
			if kept[frame.Index] {
				actual[frame.Index] = frame.PNG
			}
			return nil
		})
	require.NoError(t, err)
	require.Len(t, actual, len(kept))

	for frame, png := range actual {
		require.NoError(t, os.WriteFile(
			filepath.Join(root, fmt.Sprintf("actual-F%03d.png", frame)), png, 0o644))
	}

	images := map[int]image.Image{}
	for frame, png := range actual {
		images[frame] = task27DecodePNG(t, png)
	}

	// 1. Characters: one bounce per beat, all the way to the last frame.
	bottoms := map[string]map[int]int{}
	for _, spec := range scene.Elements {
		if spec.Package != "stage-character-strong-on" && spec.Package != "stage-character-strong-off" {
			continue
		}
		bottoms[spec.ID] = map[int]int{}
		region := [4]int{int(spec.X) + 40, 250, int(spec.X) + 220, 500}
		for _, frame := range []int{0, 8, 15, 23, 30, 45, 105, 113, 119} {
			bb := mvBlueBBox(images[frame], region[0], region[1], region[2], region[3])
			require.Greaterf(t, bb.count, 5000, "%s must paint at F%d", spec.ID, frame)
			bottoms[spec.ID][frame] = bb.maxY
			t.Logf("%s F%03d body bottom=%d blue=%d", spec.ID, frame, bb.maxY, bb.count)
		}
	}
	for id, bottom := range bottoms {
		rest := bottom[0]
		require.InDeltaf(t, rest, bottom[15], 1, "%s rests at the same height on beats 0 and 1", id)
		require.InDeltaf(t, rest, bottom[30], 1, "%s rests on beat 2", id)
		require.InDeltaf(t, rest, bottom[105], 1, "%s rests on beat 7", id)
		require.InDeltaf(t, rest, bottom[119], 1, "%s rests on the last renderable frame", id)
		for _, peak := range []int{8, 23, 113} {
			require.InDeltaf(t, rest-bottom[peak], 24, 2, "%s rises 24px at F%d", id, peak)
		}
	}

	// 2. Beams: on-beat package dims at beat 0 and brightens at the half beat;
	//    the off-beat package starts bright. Same frame, opposite phase.
	left := [4]int{45, 60, 235, 170}
	right := [4]int{1045, 60, 1235, 170}
	bright := map[int][2]int{}
	warm := map[int][2]int{}
	for _, frame := range []int{0, 8, 15, 23} {
		bright[frame] = [2]int{
			mvBrightWarm(images[frame], left[0], left[1], left[2], left[3]),
			mvBrightWarm(images[frame], right[0], right[1], right[2], right[3]),
		}
		warm[frame] = [2]int{
			mvWarmCount(images[frame], left[0], left[1], left[2], left[3]),
			mvWarmCount(images[frame], right[0], right[1], right[2], right[3]),
		}
		t.Logf("F%03d beam px left: warm=%d bright=%d | right: warm=%d bright=%d",
			frame, warm[frame][0], bright[frame][0], warm[frame][1], bright[frame][1])
	}
	// Both beams paint at every sampled frame; only their brightness inverts.
	for frame, counts := range warm {
		require.Greaterf(t, counts[0], 500, "F%d left beam must paint", frame)
		require.Greaterf(t, counts[1], 500, "F%d right beam must paint", frame)
	}
	require.Less(t, bright[0][0], 100, "on-beat beam is dim on the beat")
	require.Greater(t, bright[8][0], 500, "on-beat beam brightens at the half beat")
	require.Less(t, bright[8][1], 100, "off-beat beam is dim at the half beat")
	require.Greater(t, bright[0][1], 500, "off-beat beam is bright on the beat")
	require.InDeltaf(t, bright[0][1], bright[8][0], 50, "the two packages mirror each other")

	// 3. Title: anchor on beat 3 (frame 30), gone when its 60-frame window ends.
	title := [4]int{380, 50, 900, 150}
	titlePx := map[int]int{}
	for _, frame := range []int{23, 30, 45, 105} {
		titlePx[frame] = mvWhiteCount(images[frame], title[0], title[1], title[2], title[3])
		t.Logf("F%03d title white px=%d", frame, titlePx[frame])
	}
	require.Zero(t, titlePx[23], "title must not exist before beat 3")
	require.Greater(t, titlePx[45], 300, "title must be visible after its fade-in")
	require.Zero(t, titlePx[105], "title node window [30,90) must have ended")

	// Full-length deliverable: all 120 frames encoded to MP4.
	mp4Path := filepath.Join(root, "music-visual-8beat.mp4")
	require.NoError(t, task27RenderMP4(t, t.Context(), rt, string(html),
		capx.FrameSpec{Width: scene.Width, Height: scene.Height, FPS: scene.FPS, DurationFrames: scene.DurationFrames},
		mp4Path))
	info, statErr := os.Stat(mp4Path)
	require.NoError(t, statErr)
	require.Greater(t, info.Size(), int64(10_000))
	t.Logf("music visual MP4: %s (%d bytes, %d frames)", mp4Path, info.Size(), scene.DurationFrames)
}
