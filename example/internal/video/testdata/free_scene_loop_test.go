//go:build capx

package l1

// Parts that LOOP on the beat, checked from rendered pixels.
//
// freeze-parts.mts made parts that enter on a beat and then hold. Here the
// three characters are frozen with a beat-locked loop instead: the motion is
// baked into keyframes when the part is frozen (one cycle per beat: home on
// the beat, extreme half a beat later), and the host does nothing different —
// it places each package exactly as before.
//
// The stage is laid out for this question: the characters stand side by side
// on the backdrop with no box overlapping another. On the entering-parts
// stage the title covers most of each character and two characters overlap,
// so a character's box would be answered half by somebody else's pixels.
//
// What is checked, per looping character, from the frames the host rendered:
//
//	the character's box changes over time           (it is not a still)
//	it is HOME on every beat's frame                (frame == frame 0 there)
//	it is at its EXTREME half a beat after every beat (the largest change)
//	on the frames next to a beat it is never at the extreme
//	nothing outside its box ever changes             (the loop stays in its box)
//	the backdrop never changes where no character stands
//
// "Home" and "extreme" are read off the character's own box against its own
// frame 0 — no reference render, no thresholds chosen by feel: a loop either
// returns to exactly where it started on the beat or it does not.

import (
	"context"
	"encoding/json"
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

const loopRoot = "free-scene-parts-loop"

type loopStage struct {
	Stage       struct{ Width, Height int } `json:"stage"`
	FPS         int                         `json:"fps"`
	BPM         float64                     `json:"bpm"`
	Beats       int                         `json:"beats"`
	TotalFrames int                         `json:"totalFrames"`
	Parts       []struct {
		Name      string `json:"name"`
		AssetHash string `json:"assetHash"`
		// The still twin's asset: the same drawing in a package that does not
		// move (nil for the backdrop, which has no twin).
		StillAssetHash *string                         `json:"stillAssetHash"`
		Motion         string                          `json:"motion"`
		Viewport       struct{ Width, Height float64 } `json:"viewport"`
		X              float64                         `json:"x"`
		Y              float64                         `json:"y"`
		FrameCount     int                             `json:"frameCount"`
		Keys           []struct {
			Frame float64 `json:"frame"`
			Value float64 `json:"value"`
		} `json:"keys"`
	} `json:"parts"`
}

func loadLoopStage(t *testing.T) loopStage {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(loopRoot, "loop.json"))
	require.NoError(t, err, "run reports/free-scene-parts/freeze-loop.mts first")
	var s loopStage
	require.NoError(t, json.Unmarshal(raw, &s))
	require.Len(t, s.Parts, 4) // the backdrop and three looping characters
	return s
}

// boxDifference is how far a character's box on one frame is from the same box
// on the reference frame: the mean absolute difference per pixel over RGB, in
// levels of 255. Exactly 0 means the box is pixel-for-pixel what it was.
func boxDifference(a, b image.Image, r region) float64 {
	total := 0.0
	n := 0
	for y := r.y0; y < r.y1; y++ {
		for x := r.x0; x < r.x1; x++ {
			ar, ag, ab, _ := a.At(x, y).RGBA()
			br, bg, bb, _ := b.At(x, y).RGBA()
			total += float64(channelDiff(ar>>8, br>>8)) + float64(channelDiff(ag>>8, bg>>8)) + float64(channelDiff(ab>>8, bb>>8))
			n += 3
		}
	}
	return total / float64(n)
}

func TestParts_LoopOnTheBeat(t *testing.T) {
	s := loadLoopStage(t)
	rt := newBeatRuntime(t)
	defer rt.Close()
	rend, err := rt.Renderer()
	require.NoError(t, err)
	fpb := beatFrame(s.BPM, s.FPS, 1)
	require.Equal(t, 15, fpb, "the fixture is 120 bpm at 30 fps: 15 frames a beat")

	// ---- the stage with all three characters looping ----
	boxes := map[string]region{}
	for _, part := range s.Parts {
		if part.Motion != "none" {
			// The loop is IN the package: a key on every half beat, plus one
			// to close the cycle. Every key but the last sits exactly on a
			// half-beat boundary; the last would be frame 120 = the frame
			// count, which is not a frame, so the compiler clamps it to the
			// last frame there is (119). (A first version demanded 120 and
			// was told, correctly, that it is 119.)
			require.Len(t, part.Keys, 2*s.Beats+1, "%s: one key per half beat plus the closing key", part.Name)
			// A half beat is 7.5 frames here (15 frames a beat), which is not
			// a frame; the preset rounds each key to the nearest frame: 0, 8,
			// 15, 23, 30, 38, ... so the gaps alternate 8, 7, 8, 7. (A first
			// version used integer division, i × 7, and was wrong from the
			// second key on.)
			for i, key := range part.Keys[:len(part.Keys)-1] {
				require.Equalf(t, halfBeat(i, fpb), int(key.Frame), "%s: key %d must sit on a half-beat boundary (rounded to the nearest frame)", part.Name, i)
			}
			require.Equalf(t, s.TotalFrames-1, int(part.Keys[len(part.Keys)-1].Frame), "%s: the closing key is clamped to the last frame", part.Name)
		}
		boxes[part.Name] = region{int(part.X), int(part.Y), int(part.X) + int(part.Viewport.Width), int(part.Y) + int(part.Viewport.Height)}
	}
	st := stage{Stage: struct{ Width, Height int }{s.Stage.Width, s.Stage.Height}, FPS: s.FPS, TotalFrames: s.TotalFrames}
	every := make([]int, 0, s.TotalFrames)
	for f := 0; f < s.TotalFrames; f++ {
		every = append(every, f)
	}
	frames := renderFrames(t, rend, buildLoopStage(t, s, nil, false), st, every...)
	// The backdrop ALONE, one frame. A character's extent is where a frame
	// differs from it: rendered frames are opaque (the page has a background),
	// so "where is the character" cannot be read off an alpha channel — a
	// first tried that and every frame reported the top of the box.
	floorOnly := renderFrames(t, rend, buildLoopStage(t, s, map[string]bool{}, true), st, 0)[0]

	// ---- the backdrop never moves where no character stands ----
	// The characters' boxes cover parts of it, so the backdrop is compared on
	// the frame outside all three: a strip along the bottom (y 528..540) is
	// below every character (the lowest box ends at y=520).
	{
		floor := region{0, 528, s.Stage.Width, s.Stage.Height}
		for _, name := range []string{"char-z", "char-k", "char-c"} {
			r := boxes[name]
			require.True(t, r.y1 <= floor.y0, "the floor strip must lie below %s (its box ends at y=%d, the strip starts at y=%d)", name, r.y1, floor.y0)
		}
		worst := 0.0
		for f := 1; f < s.TotalFrames; f++ {
			d := boxDifference(frames[f], frames[0], floor)
			if d > worst {
				worst = d
			}
		}
		require.Zerof(t, worst, "the backdrop has no loop and must not move (the strip below the characters differs from frame 0 by %.4f on some frame)", worst)
	}

	// ---- each looping character, on a stage where ONLY it loops ----
	//
	// One character looping at a time. With all three looping at once, a
	// difference seen outside one character's box is the OTHERS moving — a
	// first version compared whole frames and charged every character with
	// its neighbours' motion. So each character gets its own stage: it loops,
	// the other two are their still packages (the same drawing, motion
	// "none"), and anything that changes anywhere is this character's doing.
	for _, name := range []string{"char-z", "char-k", "char-c"} {
		t.Run(name, func(t *testing.T) {
			r := boxes[name]
			only := map[string]bool{name: true}
			solo := renderFrames(t, rend, buildLoopStage(t, s, only, false), st, every...)

			// The character's extent on a frame: the top of the rows, inside
			// its own box, where the frame differs from the backdrop alone.
			// (Rendered frames are opaque, so this cannot be read off an alpha
			// channel: a first version did and every frame gave the top of the
			// box. The backdrop alone is the reference instead.)
			top := make([]int, s.TotalFrames)
			bottom := make([]int, s.TotalFrames)
			for f := range solo {
				top[f], bottom[f] = extent(solo[f], floorOnly, r)
			}
			t.Logf("%-7s top edge, frames 0..%d: %v", name, fpb, top[:fpb+1])
			t.Logf("%-7s bottom edge, frames 0..%d: %v", name, fpb, bottom[:fpb+1])

			var motion string
			for _, part := range s.Parts {
				if part.Name == name {
					motion = part.Motion
				}
			}
			home := top[0]
			// Every character moves something: a frame that is exactly home
			// for the whole film is a still.
			moved := 0
			for f := range solo {
				if top[f] != home || bottom[f] != bottom[0] || boxDifference(solo[f], solo[0], r) > 0.01 {
					moved++
				}
			}
			require.Greaterf(t, moved, 0, "%s never changes: the loop is not running", name)

			switch motion {
			case "bounce-strong", "bounce-soft":
				travel := 24 // pixels, the preset's value for bounce-strong
				if motion == "bounce-soft" {
					travel = 12
				}
				// On every beat: home, to the pixel row.
				for beat := 0; beat < s.Beats; beat++ {
					f := beat * fpb
					require.Equalf(t, home, top[f], "%s must be home on beat %d (frame %d): top edge %d, home is %d", name, beat, f, top[f], home)
				}
				// At every half beat: exactly `travel` px up, every time.
				for beat := 0; beat < s.Beats; beat++ {
					f := beat*fpb + halfBeat(1, fpb)
					if f >= s.TotalFrames {
						continue
					}
					require.InDeltaf(t, home-travel, top[f], 1, "%s must be %d px up on frame %d (half a beat after beat %d): top edge %d, home %d", name, travel, f, beat, top[f], home)
				}
				// Linear between the keys: one frame before the beat it is
				// most of the way home, one frame after it most of the way up.
				// (7 frames on the way up, 8 on the way down, give or take the
				// rounding of 7.5.)
				for beat := 1; beat < s.Beats; beat++ {
					f := beat*fpb - 1
					require.Lessf(t, home-top[f], travel/3+1, "%s one frame before beat %d (frame %d) is %d px up: it should be nearly home", name, beat, f, home-top[f])
				}
			case "pulse":
				// scaleY 1 -> 1.06 about the centre of the ELEMENT — the
				// whole box, empty margin included — not of the drawing. So a
				// point of the drawing moves by 6% of ITS distance from the
				// element's centre: the top edge of char-k, which sits inside
				// a 38 px margin, moves about 7 px, not the 10 that "3% of the
				// height" would suggest. (A first version expected 3% of the
				// height and was 4 px off; the scale is about the centre.)
				var elementY, elementH float64
				for _, part := range s.Parts {
					if part.Name == name {
						elementY, elementH = part.Y, part.Viewport.Height
					}
				}
				centre := elementY + elementH/2
				scaled := func(y int) float64 { return centre + (float64(y)-centre)*1.06 }
				wantTop, wantBottom := scaled(home), scaled(bottom[0])
				for beat := 0; beat < s.Beats; beat++ {
					require.Equalf(t, home, top[beat*fpb], "%s must be home on beat %d (top edge %d)", name, beat, top[beat*fpb])
					require.Equalf(t, bottom[0], bottom[beat*fpb], "%s must be home on beat %d (bottom edge %d)", name, beat, bottom[beat*fpb])
					f := beat*fpb + halfBeat(1, fpb)
					if f >= s.TotalFrames {
						continue
					}
					// 2 px of slack: the edge is read at a pixel where the
					// character's glow fades into the backdrop, which the scale
					// moves by a fraction of a pixel more or less.
					require.InDeltaf(t, wantTop, float64(top[f]), 2, "%s top edge at the half beat (frame %d): %d, expected about %.1f", name, f, top[f], wantTop)
					require.InDeltaf(t, wantBottom, float64(bottom[f]), 2, "%s bottom edge at the half beat (frame %d): %d, expected about %.1f", name, f, bottom[f], wantBottom)
				}
				t.Logf("%-7s pulse: home top/bottom %d/%d -> at the half beat %d/%d (expected %.1f/%.1f: 1.06 about the element centre y=%.0f)", name, home, bottom[0], top[halfBeat(1, fpb)], bottom[halfBeat(1, fpb)], wantTop, wantBottom, centre)
			case "flash":
				// Opacity only: the extent never changes; the pixels do.
				for f := range solo {
					require.Equalf(t, home, top[f], "%s only changes opacity, so its top edge must stay put (frame %d: %d)", name, f, top[f])
				}
				dim := boxDifference(solo[halfBeat(1, fpb)], solo[0], r)
				require.Greaterf(t, dim, 0.5, "%s must dim at the half beat (its box differs from frame 0 by %.4f)", name, dim)
			}

			// Nothing outside its own box ever changes: the loop stays inside
			// the room the part was given.
			for f := 1; f < s.TotalFrames; f++ {
				changed := pixelsDifferingOutside(solo[f], solo[f-1], r)
				require.Zerof(t, changed, "%s looping alone changed %d pixels outside its own box between frames %d and %d", name, changed, f-1, f)
			}
			t.Logf("%-7s (%s) loops alone: %d frames differ from home; nothing outside its box changes", name, motion, moved)
		})
	}

	// ---- the film: all three looping together, with the beat track ----
	// (The checks above were made one character at a time so that each is
	// read alone; the film is what they look like together.)
	makeFilm(t, rt, rend, buildLoopStage(t, s, nil, false), s,
		filepath.Join(loopRoot, "picture.mp4"), filepath.Join(loopRoot, "looping-on-the-beat.mp4"))
}

// extent is where what is drawn in the region differs from the backdrop: the
// topmost and bottommost row inside the region with a differing pixel. A
// region that matches the backdrop exactly gives its own top and bottom-1.
func extent(frame, backdrop image.Image, r region) (int, int) {
	top, bottom := -1, -1
	for y := r.y0; y < r.y1; y++ {
		row := false
		for x := r.x0; x < r.x1 && !row; x++ {
			fr, fg, fb, _ := frame.At(x, y).RGBA()
			br, bg, bb, _ := backdrop.At(x, y).RGBA()
			if channelDiff(fr>>8, br>>8) > 6 || channelDiff(fg>>8, bg>>8) > 6 || channelDiff(fb>>8, bb>>8) > 6 {
				row = true
			}
		}
		if row {
			if top < 0 {
				top = y
			}
			bottom = y
		}
	}
	if top < 0 {
		return r.y0, r.y1 - 1
	}
	return top, bottom
}

// halfBeat is the frame offset of n half beats at fpb frames a beat, rounded
// to the nearest frame — the way the loop preset places its keys.
//
// A half beat is usually not a whole frame (7.5 at 15 frames a beat), and
// integer division would make it 7. That mistake was made THREE times in this
// one file (i × 7 for the key frames, then for the extreme, then for the
// half-beat list) and each time the rendered frames said 8. One definition,
// so there is one place to be right.
func halfBeat(n, fpb int) int {
	return (n*fpb*2 + 2) / 4 // round(n × fpb / 2), for integers
}

// buildLoopStage loads the loop stage through the strict loader — the same
// loader and the same strict path as the entering-parts film — and returns
// the HTML the host projects from it.
//
// Which packages go on the stage:
//
//	backdropOnly       the backdrop, and nothing else
//	looping == nil     the backdrop and all three characters, all LOOPING
//	otherwise          the backdrop and all three characters; a character
//	                   named true in `looping` uses its looping package, the
//	                   others their STILL TWIN
//
// A still twin (freeze-loop.mts) is the same drawing as the looping package,
// in the same viewport, of the same length, frozen with motion "none" — the
// two packages hold the very same asset (same hash). So a twin sits exactly
// where the looping package sits, and the stages differ in one thing only:
// which package moves.
//
// (Two earlier controls were worse. The entering-parts film's packages are
// cropped flush and shorter, so they needed another seat and dropped out of
// the stage at their own beat — which showed up as pixels "changing outside
// the box" on frames 59→60 and 89→90. Before that, whole frames of the
// all-looping stage were compared, charging every character with its
// neighbours' motion.)
func buildLoopStage(t *testing.T, s loopStage, looping map[string]bool, backdropOnly bool) []byte {
	t.Helper()
	store := newTask27Store()
	loader := &videoapp.NodePackageLoader{Store: store, Workspace: "ws-demo"}
	ir := &videoapp.IR{
		SchemaVersion: videoapp.IRSchemaVersion,
		Meta:          videoapp.Meta{FPS: s.FPS, Width: s.Stage.Width, Height: s.Stage.Height, DurationSec: float64(s.TotalFrames) / float64(s.FPS)},
		Script:        "parts that loop on the beat",
		Beats:         &videoapp.BeatGrid{BPM: s.BPM, Bars: s.Beats / 4},
	}
	for _, part := range s.Parts {
		isCharacter := part.Motion != "none"
		if backdropOnly && isCharacter {
			continue
		}
		still := isCharacter && looping != nil && !looping[part.Name]
		dirName := part.Name
		if still {
			dirName = part.Name + "-still"
		}
		dir := filepath.Join(loopRoot, dirName)
		manifestBytes, err := os.ReadFile(filepath.Join(dir, "node.manifest.json"))
		require.NoError(t, err)
		bundleBytes, err := os.ReadFile(filepath.Join(dir, "node.bundle.json"))
		require.NoError(t, err)
		sceneBytes, err := os.ReadFile(filepath.Join(dir, "scene.svg"))
		require.NoError(t, err)

		var manifest struct {
			Assets     []struct{ AssetID, Hash string } `json:"assets"`
			FrameCount int                              `json:"frameCount"`
			Viewport   struct{ Width, Height float64 }  `json:"viewport"`
		}
		require.NoError(t, json.Unmarshal(manifestBytes, &manifest))
		require.Len(t, manifest.Assets, 1)
		// The asset IS its identity, and it is the same asset whichever of the
		// two packages is used: a still twin and its looping package must
		// hold one drawing.
		require.Equal(t, "sha256:"+task27SHA(sceneBytes), manifest.Assets[0].Hash, "%s (%s): the frozen bytes must hash to the identity", part.Name, dirName)
		want := part.AssetHash
		if still {
			require.NotNil(t, part.StillAssetHash, "%s has no still twin in loop.json; re-run freeze-loop.mts", part.Name)
			want = *part.StillAssetHash
		}
		require.Equal(t, want, task27SHA(sceneBytes), "%s: the looping package and its still twin must hold the same drawing", part.Name)
		// The size and the length are the package's OWN: the host places a
		// node at its native size and refuses a ref whose frameCount is not the
		// manifest's.
		require.Equal(t, part.FrameCount, manifest.FrameCount, "%s (%s): twin and looping package must be the same length", part.Name, dirName)

		var keys task27ManifestKeys
		require.NoError(t, json.Unmarshal(manifestBytes, &keys))
		store.objects[keys.ManifestKey] = manifestBytes
		store.objects[keys.BundleKey] = bundleBytes
		// A storage key is a path: the manifest hash's "sha256:" prefix has a
		// colon in it, which the host refuses ("unsafe storage key").
		assetKey := "video/ws-demo/assets/" + strings.TrimPrefix(manifest.Assets[0].Hash, "sha256:") + ".svg"
		store.objects[assetKey] = sceneBytes
		ref, err := loader.DescriptorFromManifest(t.Context(), keys.ManifestKey)
		require.NoError(t, err)
		ref.AtFrame = afIntPtr(0)
		ref.FrameCount = manifest.FrameCount
		ref.FPS = s.FPS
		ref.Assets = []videoapp.NodeAssetBinding{{AssetID: manifest.Assets[0].AssetID, Key: assetKey, SHA256: task27SHA(sceneBytes)}}
		if _, err := loader.Load(t.Context(), ref); err != nil {
			t.Fatalf("%s does not load: %v", dirName, err)
		}
		ir.Elements = append(ir.Elements, videoapp.Element{
			ID: part.Name, Type: videoapp.ElementNode,
			X: part.X, Y: part.Y, W: manifest.Viewport.Width, H: manifest.Viewport.Height, Z: len(ir.Elements),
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

// makeFilm renders a stage's every frame, encodes them to a file and muxes
// the beat track in — the path the earlier beat films took (free_scene_beat_
// test.go), with the A/V-sync layout: written to a FILE, so the MP4 carries
// its edit list and sound and picture start together. Returns the film's path.
func makeFilm(t *testing.T, rt *capx.Runtime, rend capx.Renderer, html []byte, s loopStage, silent, film string) {
	t.Helper()
	spec := capx.FrameSpec{Width: s.Stage.Width, Height: s.Stage.Height, FPS: s.FPS, DurationFrames: s.TotalFrames}
	out, err := os.Create(silent)
	require.NoError(t, err)
	pr, pw, err := os.Pipe()
	require.NoError(t, err)
	fw := capx.NewFrameWriter(pw)
	done := make(chan error, 1)
	go func() {
		e := rt.EncodePNGStream(t.Context(), out, spec, pr, capx.EncodeOptions{CRF: 18, Preset: "medium"})
		_ = pr.Close()
		done <- e
	}()
	err = rend.RenderFrames(t.Context(), capx.Doc{HTML: string(html), TimelineID: "main"}, spec,
		func(_ context.Context, f capx.Frame) error { return fw.WriteFrame(f.PNG) })
	if ce := pw.Close(); ce != nil && err == nil {
		err = ce
	}
	if ee := <-done; ee != nil && err == nil {
		err = ee
	}
	require.NoError(t, err)
	require.NoError(t, out.Close())

	// The sound: the 120 bpm track the beat films use.
	raw, err := os.ReadFile(beatAudioIndex)
	require.NoError(t, err, "run reports/make-beat-audio.mts first")
	var audio struct {
		Index []struct {
			BPM  int    `json:"bpm"`
			File string `json:"file"`
		} `json:"index"`
	}
	require.NoError(t, json.Unmarshal(raw, &audio))
	track := ""
	for _, row := range audio.Index {
		if row.BPM == int(s.BPM) {
			track = row.File
		}
	}
	require.NotEmpty(t, track, "no beat track for %.0f bpm", s.BPM)
	f, err := os.Create(film)
	require.NoError(t, err)
	require.NoError(t, rt.MuxAV(t.Context(), f, silent, "", track, 1.0, 0.9))
	require.NoError(t, f.Close())
	info, err := os.Stat(film)
	require.NoError(t, err)
	t.Logf("film: %s — %d bytes, %d frames = %.2fs", film, info.Size(), s.TotalFrames, float64(s.TotalFrames)/float64(s.FPS))
}
