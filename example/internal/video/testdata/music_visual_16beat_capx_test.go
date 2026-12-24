//go:build capx

package l1

// Music-visual 16-beat scene: two four-bar halves with a hard swap on bar 2.
//
// Scene: 1280x540 @ 30fps, 240 frames = 16 beats at 120 BPM (15 frames/beat).
// The stage rig, beams and two strong characters hold the whole 16 beats; the
// second batch (stars, equalizer, live badge, two soft characters) opens on
// bar 2 / beat 0 = frame 120. Both titles are beat-placed windows of four
// beats: title-one [30,90), title-two [150,210).
//
// Every element is anchored with `atBeat`; the host resolves beat -> frame and
// the node owns its own loop. Z-order follows the scene element order, so the
// rig paints first and the badge paints over the left beam.
//
// Acceptance:
//   - the strong pair bounces 24px on every beat through frame 239;
//   - the soft pair is absent before frame 120 and lifts only 12px;
//   - stars/equalizer/badge are absent on frame 119 and paint from frame 120;
//   - equalizer bar-0 grows ~34px between frames 120 and 128;
//   - title-one shows at frame 45, is gone at 90; title-two is invisible on
//     its first local frame (150), full at 165, gone at 210;
//   - frame 239 still paints every live layer.
//
// Fixtures under testdata/music-visual-16beat are produced by
// tovideo scripts/export-music-visual-16beat.mts.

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

// mv16AmberBBox measures amber equalizer pixels (#f59e0b / #fbbf24). The dark
// backdrop (#0b1020) and floor (#1f2937) sit far below the red/green floors, so
// only bar pixels match. Callers must keep y below the rig's amber horizon line
// (#f59e0b at y 387..391), which is static scenery, not the equalizer.
func mv16AmberBBox(img image.Image, x0, y0, x1, y1 int) mvBBox {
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

// mv16RedCount counts live-badge pill pixels (#dc2626). The stage curtains
// (#7f1d1d) top out at red 127 and dimmed beams stay green-heavy, so neither
// reaches the red floor.
func mv16RedCount(img image.Image, x0, y0, x1, y1 int) int {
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

// mv16StarCount counts pale star pixels (#fde68a). Star opacity runs 0.15..0.9
// over the dark backdrop, so a dim star is near (47,48,48): the blue ceiling
// must sit above 80 to see it. r+8 >= g rejects the blue/dark antialiased edges
// of the characters (green-blue, g-r ~= 16-25) while keeping the warm stars.
func mv16StarCount(img image.Image, x0, y0, x1, y1 int) int {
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

func TestMusicVisual_16BeatCapx(t *testing.T) {
	root := "music-visual-16beat"
	sceneBytes, err := os.ReadFile(filepath.Join(root, "scene.json"))
	require.NoError(t, err)
	var scene musicVisualScene
	require.NoError(t, json.Unmarshal(sceneBytes, &scene))
	require.Equal(t, 1280, scene.Width)
	require.Equal(t, 540, scene.Height)
	require.Equal(t, 30, scene.FPS)
	require.Equal(t, 240, scene.DurationFrames, "16 beats at 15 frames/beat")
	require.Equal(t, 120.0, scene.Beats.BPM)
	require.Equal(t, 4, scene.Beats.Bars)
	require.Len(t, scene.Elements, 12)

	store := newTask27Store()
	loader := &videoapp.NodePackageLoader{Store: store, Workspace: "ws-demo"}

	// Both titles compile with the bundled Kai style; the host binds the same
	// font file the composite pilot uses.
	fontBytes, err := os.ReadFile(filepath.Join("composite-node", "kai-subset.woff2"))
	require.NoError(t, err)
	fontKey := "video/ws-demo/fonts/kai.woff2"
	fontSHA := task27SHA(fontBytes)
	store.objects[fontKey] = fontBytes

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
		require.NoErrorf(t, rerr, "%s must load", spec.ID)
		box[spec.ID] = [4]float64{spec.X, spec.Y, spec.W, spec.H}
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
		Script:   "music visual 16 beat",
		Beats:    &videoapp.BeatGrid{BPM: scene.Beats.BPM, Bars: scene.Beats.Bars, PhaseFrame: scene.Beats.PhaseFrame},
		Elements: elements,
	}
	require.NoError(t, videoapp.Validate(ir))
	require.Empty(t, ir.Effects, "the scene must not need host effects")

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

	kept := map[int]bool{
		0: true, 8: true, 45: true, 90: true, 119: true, 120: true,
		126: true, 128: true, 135: true, 150: true, 165: true, 210: true, 239: true,
	}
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

	// Region helpers: insets are element-local pixels, derived from the scene
	// box so a placement change moves the measurement with the element.
	region := func(id string, dx0, dy0, dx1, dy1 int) (int, int, int, int) {
		b, ok := box[id]
		require.Truef(t, ok, "scene must contain %s", id)
		return int(b[0]) + dx0, int(b[1]) + dy0, int(b[0]) + dx1, int(b[1]) + dy1
	}
	// Character body: local x 60..180 (fill 120px wide), y 100..200. The inset
	// 40..220 / 60..310 keeps beams, stars and equalizer out of the count.
	charRegion := func(id string) (int, int, int, int) { return region(id, 40, 60, 220, 310) }

	// 1. Strong pair: one 24px bounce per beat, all the way to frame 239.
	for _, id := range []string{"char-1", "char-2"} {
		x0, y0, x1, y1 := charRegion(id)
		rest := mvBlueBBox(images[0], x0, y0, x1, y1)
		require.Greaterf(t, rest.count, 5000, "%s must paint at F0", id)
		require.InDeltaf(t, 387, rest.maxY, 2, "%s body bottom rests at 387 on the beat", id)
		t.Logf("%s F000 body bottom=%d blue=%d", id, rest.maxY, rest.count)
		for _, frame := range []int{8, 45, 119, 120, 239} {
			bb := mvBlueBBox(images[frame], x0, y0, x1, y1)
			require.Greaterf(t, bb.count, 5000, "%s must paint at F%d", id, frame)
			t.Logf("%s F%03d body bottom=%d blue=%d", id, frame, bb.maxY, bb.count)
			switch frame {
			case 8:
				require.InDeltaf(t, 363, bb.maxY, 2, "%s hits the 24px peak at F8", id)
				require.InDeltaf(t, 24, rest.maxY-bb.maxY, 2, "%s lifts 24px at the half beat", id)
			case 119:
				// F119 is one frame before the beat-8 downbeat: the 1-beat loop
				// interpolates 113(-24) -> 120(0), leaving the body ~3px above
				// rest. Rest keys at F0/F45/F120/F239 are exact.
				require.InDeltaf(t, 387, bb.maxY, 4, "%s eases into the downbeat at F119", id)
			default:
				require.InDeltaf(t, 387, bb.maxY, 2, "%s returns to the beat rest at F%d", id, frame)
			}
		}
	}

	// 2. Soft pair: nothing before bar 2; 12px lift at frame 128.
	for _, id := range []string{"char-3", "char-4"} {
		x0, y0, x1, y1 := charRegion(id)
		quiet := mvBlueBBox(images[119], x0, y0, x1, y1)
		require.Zero(t, quiet.count, "%s window [120,240) must be empty at F119", id)
		start := mvBlueBBox(images[120], x0, y0, x1, y1)
		require.Greaterf(t, start.count, 5000, "%s must paint from F120", id)
		require.InDeltaf(t, 387, start.maxY, 2, "%s rests at 387 on its first beat", id)
		peak := mvBlueBBox(images[128], x0, y0, x1, y1)
		require.Greaterf(t, peak.count, 5000, "%s must paint at F128", id)
		require.InDeltaf(t, 375, peak.maxY, 2, "%s lifts only 12px at F128", id)
		require.InDeltaf(t, 12, start.maxY-peak.maxY, 2, "%s soft amplitude is 12px", id)
		t.Logf("%s F119 blue=%d | F120 bottom=%d blue=%d | F128 bottom=%d blue=%d",
			id, quiet.count, start.maxY, start.count, peak.maxY, peak.count)
	}

	// 3. Equalizer: absent on F119, painting on F120; bar-0 grows on the beat.
	// The y floor starts at 420 so the rig's static amber horizon (y 387..391)
	// never counts as equalizer bars.
	eqX0, eqY0, eqX1, eqY1 := region("equalizer", 0, 40, 320, 160)
	eqQuiet := mv16AmberBBox(images[119], eqX0, eqY0, eqX1, eqY1)
	require.Zero(t, eqQuiet.count, "equalizer area must hold no bars before F120")
	eqStart := mv16AmberBBox(images[120], eqX0, eqY0, eqX1, eqY1)
	require.Greater(t, eqStart.count, 500, "equalizer must paint from F120")
	require.InDelta(t, 530, eqStart.maxY, 2, "the full-scale bar bottoms out on y=530")

	barX0, barY0, barX1, barY1 := region("equalizer", 20, 40, 56, 160)
	top120 := mv16AmberBBox(images[120], barX0, barY0, barX1, barY1)
	top128 := mv16AmberBBox(images[128], barX0, barY0, barX1, barY1)
	require.Greater(t, top120.count, 100, "bar-0 must paint at F120")
	require.Greater(t, top128.count, 100, "bar-0 must paint at F128")
	require.InDeltaf(t, 474, top120.minY, 3, "bar-0 keeps its 0.25 scale top at F120")
	require.InDeltaf(t, 440, top128.minY, 3, "bar-0 reaches full scale at F128")
	delta := top120.minY - top128.minY
	require.GreaterOrEqual(t, delta, 25, "bar-0 must grow at least 25px")
	require.LessOrEqual(t, delta, 40, "bar-0 must not overshoot 40px")
	t.Logf("equalizer F119 amber=%d | F120 amber=%d bottom=%d | bar-0 top F120=%d F128=%d delta=%d",
		eqQuiet.count, eqStart.count, eqStart.maxY, top120.minY, top128.minY, delta)

	// 4. Live badge: red pill absent on F119, fully painted on F120.
	badgeX0, badgeY0, badgeX1, badgeY1 := region("live-badge", 0, 0, 180, 60)
	badgeQuiet := mv16RedCount(images[119], badgeX0, badgeY0, badgeX1, badgeY1)
	require.Zero(t, badgeQuiet, "badge window [120,240) must be empty at F119")
	badgeStart := mv16RedCount(images[120], badgeX0, badgeY0, badgeX1, badgeY1)
	require.Greater(t, badgeStart, 500, "badge must paint from F120")
	t.Logf("live-badge F119 red=%d F120 red=%d", badgeQuiet, badgeStart)

	// 5. Stars: field absent on F119, twinkling from F120.
	starX0, starY0, starX1, starY1 := region("star-field", 80, 20, 840, 270)
	starQuiet := mv16StarCount(images[119], starX0, starY0, starX1, starY1)
	require.Zero(t, starQuiet, "star field window [120,240) must be empty at F119")
	starStart := mv16StarCount(images[120], starX0, starY0, starX1, starY1)
	require.Greater(t, starStart, 50, "stars must twinkle from F120")
	t.Logf("star-field F119 light=%d F120 light=%d", starQuiet, starStart)

	// 6. Titles: four-beat windows on beat 2 of bar 0 / bar 2.
	titleX0, titleY0, titleX1, titleY1 := region("title-one", 0, 0, 520, 110)
	titlePx := map[int]int{}
	for _, frame := range []int{45, 90, 150, 165, 210, 239} {
		titlePx[frame] = mvWhiteCount(images[frame], titleX0, titleY0, titleX1, titleY1)
		t.Logf("F%03d title white px=%d", frame, titlePx[frame])
	}
	require.Greater(t, titlePx[45], 300, "title-one must be visible at F45")
	require.Zero(t, titlePx[90], "title-one window [30,90) must have ended")
	require.Zero(t, titlePx[150], "title-two is still transparent on its local frame 0")
	require.Greater(t, titlePx[165], 300, "title-two must be visible at F165")
	require.Zero(t, titlePx[210], "title-two window [150,210) must have ended")
	require.Zero(t, titlePx[239], "no title may paint after both windows closed")

	// 7. Frame 239 is the last renderable frame: every live layer still paints.
	for _, id := range []string{"char-1", "char-2", "char-3", "char-4"} {
		x0, y0, x1, y1 := charRegion(id)
		bb := mvBlueBBox(images[239], x0, y0, x1, y1)
		require.Greaterf(t, bb.count, 1000, "%s must still paint at F239", id)
	}
	lastEq := mv16AmberBBox(images[239], eqX0, eqY0, eqX1, eqY1)
	require.Greater(t, lastEq.count, 500, "equalizer must still paint at F239")
	lastBadge := mv16RedCount(images[239], badgeX0, badgeY0, badgeX1, badgeY1)
	require.Greater(t, lastBadge, 500, "badge must still paint at F239")
	lastStars := mv16StarCount(images[239], starX0, starY0, starX1, starY1)
	require.Greater(t, lastStars, 50, "stars must still twinkle at F239")
	t.Logf("F239 equalizer amber=%d badge red=%d stars light=%d", lastEq.count, lastBadge, lastStars)

	// Full-length deliverable: all 240 frames encoded to MP4.
	mp4Path := filepath.Join(root, "music-visual-16beat.mp4")
	require.NoError(t, task27RenderMP4(t, t.Context(), rt, string(html),
		capx.FrameSpec{Width: scene.Width, Height: scene.Height, FPS: scene.FPS, DurationFrames: scene.DurationFrames},
		mp4Path))
	info, statErr := os.Stat(mp4Path)
	require.NoError(t, statErr)
	require.Greater(t, info.Size(), int64(10_000))
	t.Logf("music visual 16-beat MP4: %s (%d bytes, %d frames)", mp4Path, info.Size(), scene.DurationFrames)
}
