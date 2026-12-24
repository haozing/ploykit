//go:build capx

package l1

// Scenes on the beat grid.
//
// The host has a musical time model: a BeatGrid (BPM, bars) and anchors
// written as (bar, beat) or as named moments. A node element may enter at an
// anchor (node.atBeat); the host resolves it to a frame when it projects the
// scene — frame = round((bar*4 + beat) * 60/BPM * fps) — so an author says
// "the title enters on beat 2", never a frame number.
//
// These tests ask whether that is true for a FROZEN scene, the simplest
// thing that can be cut to a beat:
//
//   cuts     the cut from one scene to the next lands on the frame the grid
//            says, at three tempos
//   moments  the same nodes, anchored by NAME, play at every tempo with the
//            node list unchanged
//   sound    with a real beat track muxed in, the beats recovered from the
//            film's own audio are where the grid says
//
// Fixtures: the film's scenes frozen at two beats per scene for each tempo
// (reports/e2e-free-scene-beat.mts); the beat tracks are real audio files
// (reports/make-beat-audio.mts). The host does not synthesise sound: an
// audio track is a storage key, so the sound is a file like any other asset.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/haozing/ploykit/platform/capx"
	"github.com/haozing/ploykit/platform/storagex"
	"github.com/stretchr/testify/require"
	videoapp "myproduct/internal/video/app"
)

const freeSceneBeatRoot = "free-scene-beat"

// beatAudioIndexPath returns the generated beat-track index
// (reports/make-beat-audio.mts). The tracks are local generated artifacts, not
// checked into the repository; the sound test skips when it is not configured.
func beatAudioIndexPath(t *testing.T) string {
	t.Helper()
	p := os.Getenv("PLOYKIT_BEAT_AUDIO_INDEX")
	if p == "" {
		t.Skip("PLOYKIT_BEAT_AUDIO_INDEX not set (run reports/make-beat-audio.mts)")
	}
	if _, err := os.Stat(p); err != nil {
		t.Skipf("beat audio index not available (%s): %v", p, err)
	}
	return p
}

type beatScene struct {
	Name       string  `json:"name"`
	AssetHash  string  `json:"assetHash"`
	Beat       float64 `json:"beat"`
	Bar        int     `json:"bar"`
	BeatInBar  float64 `json:"beatInBar"`
	FrameCount int     `json:"frameCount"`
}

type beatTempo struct {
	BPM           float64     `json:"bpm"`
	Beats         int         `json:"beats"`
	FramesPerBeat float64     `json:"framesPerBeat"`
	TotalFrames   int         `json:"totalFrames"`
	Scenes        []beatScene `json:"scenes"`
}

type beatFilm struct {
	Width  float64     `json:"width"`
	Height float64     `json:"height"`
	FPS    int         `json:"fps"`
	Tempos []beatTempo `json:"tempos"`
}

func loadBeatFilm(t *testing.T) beatFilm {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(freeSceneBeatRoot, "beat.json"))
	require.NoError(t, err, "run reports/e2e-free-scene-beat.mts first")
	var f beatFilm
	require.NoError(t, json.Unmarshal(raw, &f))
	require.GreaterOrEqual(t, len(f.Tempos), 3)
	return f
}

// beatLoaded is one tempo's scenes, loaded and anchored.
type beatLoaded struct {
	store  *task27Store
	loader *videoapp.NodePackageLoader
	refs   []videoapp.NodeRef
	tempo  beatTempo
	film   beatFilm
}

// loadBeatTempo loads every scene of one tempo through the strict loader and
// anchors each at its beat: as a (bar, beat) pair, or at a named moment.
func loadBeatTempo(t *testing.T, f beatFilm, tempo beatTempo, byMoment bool) beatLoaded {
	t.Helper()
	store := newTask27Store()
	loader := &videoapp.NodePackageLoader{Store: store, Workspace: "ws-demo"}
	var refs []videoapp.NodeRef
	for _, scene := range tempo.Scenes {
		dir := filepath.Join(freeSceneBeatRoot, fmt.Sprintf("bpm-%.0f", tempo.BPM), scene.Name)
		manifestBytes, err := os.ReadFile(filepath.Join(dir, "node.manifest.json"))
		require.NoError(t, err)
		bundleBytes, err := os.ReadFile(filepath.Join(dir, "node.bundle.json"))
		require.NoError(t, err)
		sceneBytes, err := os.ReadFile(filepath.Join(dir, "scene.svg"))
		require.NoError(t, err)
		require.Equal(t, scene.AssetHash, task27SHA(sceneBytes), "%s: the frozen bytes are the identity", scene.Name)

		var keys task27ManifestKeys
		require.NoError(t, json.Unmarshal(manifestBytes, &keys))
		store.objects[keys.ManifestKey] = manifestBytes
		store.objects[keys.BundleKey] = bundleBytes
		assetKey := fmt.Sprintf("video/ws-demo/assets/beat-%.0f-%s", tempo.BPM, scene.Name)
		store.objects[assetKey] = sceneBytes

		ref, err := loader.DescriptorFromManifest(t.Context(), keys.ManifestKey)
		require.NoError(t, err)
		if byMoment {
			ref.AtBeat = &videoapp.BeatRef{Moment: scene.Name}
		} else {
			bar, beat := scene.Bar, scene.BeatInBar
			ref.AtBeat = &videoapp.BeatRef{Bar: &bar, Beat: &beat}
		}
		ref.Assets = []videoapp.NodeAssetBinding{{AssetID: "scene-svg", Key: assetKey, SHA256: task27SHA(sceneBytes)}}
		if _, err := loader.Load(t.Context(), ref); err != nil {
			t.Fatalf("%s @ %.0f bpm does not load: %v", scene.Name, tempo.BPM, err)
		}
		refs = append(refs, *ref)
	}
	return beatLoaded{store: store, loader: loader, refs: refs, tempo: tempo, film: f}
}

// beatIR is the composition: a beat grid, and each frozen scene a full-canvas
// layer entering at its anchor. With byMoment the grid names a moment per
// scene; nothing else in it depends on the tempo.
func (b beatLoaded) beatIR(byMoment bool) *videoapp.IR {
	grid := &videoapp.BeatGrid{BPM: b.tempo.BPM, Bars: b.tempo.Beats / 4}
	if byMoment {
		for _, scene := range b.tempo.Scenes {
			grid.Moments = append(grid.Moments, videoapp.BeatMoment{ID: scene.Name, Bar: scene.Bar, Beat: scene.BeatInBar})
		}
	}
	ir := &videoapp.IR{
		SchemaVersion: videoapp.IRSchemaVersion,
		Meta: videoapp.Meta{
			FPS: b.film.FPS, Width: int(b.film.Width), Height: int(b.film.Height),
			DurationSec: float64(b.tempo.TotalFrames) / float64(b.film.FPS),
		},
		Script: "free scenes on the beat grid",
		Beats:  grid,
	}
	for i := range b.refs {
		ir.Elements = append(ir.Elements, videoapp.Element{
			ID: b.tempo.Scenes[i].Name, Type: videoapp.ElementNode,
			X: 0, Y: 0, W: b.film.Width, H: b.film.Height, Node: &b.refs[i],
		})
	}
	return ir
}

func (b beatLoaded) html(t *testing.T, byMoment bool) []byte {
	t.Helper()
	ir := b.beatIR(byMoment)
	require.NoError(t, videoapp.Validate(ir))
	resolver := videoapp.DataURIResolver{Loader: func(ctx context.Context, key string) (io.ReadCloser, storagex.Object, error) {
		return b.store.Open(ctx, key)
	}}
	html, err := videoapp.NewProjector(resolver).WithNodes(b.loader).HTML(t.Context(), ir, "")
	require.NoError(t, err)
	return html
}

// sceneClassifier names the scene on screen by NEAREST REFERENCE: the frame
// is whichever scene's own still picture it differs from least.
//
// Not by colour thresholds. A first version sorted frames by mean colour
// with thresholds written from memory, and it called four of the five
// pictures "stage-full" (their means are (60,55,74), (75,78,69), (85,68,82)
// and (138,126,133) — all far from what the thresholds assumed). So the
// cuts "disappeared": every frame looked like the same scene. The pictures
// were right; the classifier was a guess.
type sceneClassifier struct {
	names  []string
	stills []image.Image
}

// newSceneClassifier loads each scene's settled picture: a frame from the
// middle of its segment in the film the earlier test rendered
// (free-scene-film/actual, motion "none").
func newSceneClassifier(t *testing.T) *sceneClassifier {
	t.Helper()
	// scene -> a settled frame of it in that film
	stills := map[string]string{
		"stage-characters": "stage-characters-F0224.png",
		"stage-typography": "stage-typography-F0374.png",
		"stage-full":       "stage-full-F0524.png",
		"stage-coverage":   "stage-coverage-F0674.png",
	}
	c := &sceneClassifier{}
	for _, name := range sceneOrder {
		raw, err := os.ReadFile(filepath.Join(freeSceneFilmRoot, "actual", stills[name]))
		require.NoError(t, err, "%s: no rendered still of this scene; run TestFreeSceneFilm_RenderedAndEncoded first", name)
		c.names = append(c.names, name)
		c.stills = append(c.stills, task27DecodePNG(t, raw))
	}
	return c
}

// sceneOrder is the order the scenes play in, at every tempo.
var sceneOrder = []string{"stage-characters", "stage-typography", "stage-full", "stage-coverage"}

// classify returns the name of the scene whose still is closest to img, and
// how close (mean absolute RGB error, 0..255).
func (c *sceneClassifier) classify(img image.Image) (string, float64) {
	best, bestDiff := "", 1e9
	for i, still := range c.stills {
		d := freeSceneDiff(still, img)
		if d < bestDiff {
			best, bestDiff = c.names[i], d
		}
	}
	return best, bestDiff
}

// framesOfCut renders the composition and returns the frame of each cut: the
// frames on which the scene on screen changes.
func framesOfCut(t *testing.T, rend capx.Renderer, html []byte, total int) []int {
	t.Helper()
	classifier := newSceneClassifier(t)
	seen := make([]string, total)
	require.NoError(t, rend.RenderFrames(t.Context(),
		capx.Doc{HTML: string(html), TimelineID: "main"},
		capx.FrameSpec{Width: 1280, Height: 540, FPS: 30, DurationFrames: total},
		func(_ context.Context, f capx.Frame) error {
			name, _ := classifier.classify(task27DecodePNG(t, f.PNG))
			seen[f.Index] = name
			return nil
		}))
	var cuts []int
	for i := 0; i < total; i++ {
		if i == 0 || seen[i] != seen[i-1] {
			cuts = append(cuts, i)
		}
	}
	return cuts
}

// beatFrame is the frame the grid says a beat lands on: the host's formula.
func beatFrame(bpm float64, fps int, beat float64) int {
	return int(math.Round(beat * 60.0 / bpm * float64(fps)))
}

func newBeatRuntime(t *testing.T) *capx.Runtime {
	t.Helper()
	enabled := true
	rt, err := capx.New(capx.Config{Enabled: &enabled, ChromePath: chromePath(t), FFMpegPath: ffmpegPath(t), PoolSize: 1})
	require.NoError(t, err)
	t.Cleanup(func() { _ = rt.Close() })
	return rt
}

// The cut from one scene to the next lands on the frame the grid says.
func TestFreeSceneBeat_CutsLandOnTheBeat(t *testing.T) {
	f := loadBeatFilm(t)
	rt := newBeatRuntime(t)
	rend, err := rt.Renderer()
	require.NoError(t, err)

	for _, tempo := range f.Tempos {
		t.Run(fmt.Sprintf("%.0fbpm", tempo.BPM), func(t *testing.T) {
			b := loadBeatTempo(t, f, tempo, false)
			cuts := framesOfCut(t, rend, b.html(t, false), tempo.TotalFrames)
			require.Len(t, cuts, len(tempo.Scenes), "one cut per scene: %v", cuts)
			for i, scene := range tempo.Scenes {
				require.Equalf(t, beatFrame(tempo.BPM, f.FPS, scene.Beat), cuts[i],
					"%s enters on beat %.0f: the cut must land on the grid's frame", scene.Name, scene.Beat)
			}
			t.Logf("%.0f bpm: %.0f frames per beat, cuts at frames %v", tempo.BPM, tempo.FramesPerBeat, cuts)
		})
	}
}

// The point of named moments: the author says "the title enters when the
// title moment comes", and the tempo can change without the node list
// changing. The same four scenes, each anchored at the moment named after
// it, at every tempo: the cuts move with the tempo and nothing else does.
func TestFreeSceneBeat_NamedMomentsFollowTheTempo(t *testing.T) {
	f := loadBeatFilm(t)
	rt := newBeatRuntime(t)
	rend, err := rt.Renderer()
	require.NoError(t, err)

	listShown := ""
	cutOfTitle := map[float64]int{}
	for _, tempo := range f.Tempos {
		b := loadBeatTempo(t, f, tempo, true)
		// What the author wrote: which moment each node hangs on, and where
		// each moment is on the grid. None of it mentions the tempo.
		type anchor struct {
			moment    string
			bar, beat int
		}
		var list []anchor
		ir := b.beatIR(true)
		for _, el := range ir.Elements {
			for _, m := range ir.Beats.Moments {
				if m.ID == el.Node.AtBeat.Moment {
					list = append(list, anchor{m.ID, m.Bar, int(m.Beat)})
				}
			}
		}
		shown := fmt.Sprint(list)
		if listShown == "" {
			listShown = shown
		}
		require.Equal(t, listShown, shown, "what the author wrote must not change with the tempo")
		cuts := framesOfCut(t, rend, b.html(t, true), tempo.TotalFrames)
		for i, scene := range tempo.Scenes {
			if scene.Name == "stage-typography" {
				cutOfTitle[tempo.BPM] = cuts[i]
			}
		}
	}
	for bpm, cut := range cutOfTitle {
		require.Equal(t, beatFrame(bpm, f.FPS, 2), cut)
	}
	require.Len(t, cutOfTitle, len(f.Tempos))
	t.Logf("the title moment (beat 2), unchanged in the author's list, is at frame %v", cutOfTitle)
}

// With the real beat track muxed in, the beats recovered from the film's OWN
// audio are where the grid says, and the cuts land on them.
func TestFreeSceneBeat_FilmHasSoundOnTheBeat(t *testing.T) {
	f := loadBeatFilm(t)
	raw, err := os.ReadFile(beatAudioIndexPath(t))
	require.NoError(t, err)
	var audio struct {
		Index []struct {
			BPM  int    `json:"bpm"`
			File string `json:"file"`
		} `json:"index"`
	}
	require.NoError(t, json.Unmarshal(raw, &audio))
	tracks := map[int]string{}
	for _, row := range audio.Index {
		tracks[row.BPM] = row.File
	}

	rt := newBeatRuntime(t)
	rend, err := rt.Renderer()
	require.NoError(t, err)

	for _, tempo := range f.Tempos {
		t.Run(fmt.Sprintf("%.0fbpm", tempo.BPM), func(t *testing.T) {
			b := loadBeatTempo(t, f, tempo, false)
			dir := t.TempDir()
			spec := capx.FrameSpec{Width: 1280, Height: 540, FPS: 30, DurationFrames: tempo.TotalFrames}

			// The picture: every frame, to the encoder.
			silent := filepath.Join(dir, "picture.mp4")
			videoOut, err := os.Create(silent)
			require.NoError(t, err)
			pr, pw, err := os.Pipe()
			require.NoError(t, err)
			fw := capx.NewFrameWriter(pw)
			done := make(chan error, 1)
			go func() {
				e := rt.EncodePNGStream(t.Context(), videoOut, spec, pr, capx.EncodeOptions{CRF: 18, Preset: "medium"})
				_ = pr.Close()
				done <- e
			}()
			err = rend.RenderFrames(t.Context(), capx.Doc{HTML: string(b.html(t, false)), TimelineID: "main"}, spec,
				func(_ context.Context, fr capx.Frame) error { return fw.WriteFrame(fr.PNG) })
			if ce := pw.Close(); ce != nil && err == nil {
				err = ce
			}
			if ee := <-done; ee != nil && err == nil {
				err = ee
			}
			require.NoError(t, err)
			require.NoError(t, videoOut.Close())

			// The sound: the real beat track, muxed by the host's own mixer.
			track, ok := tracks[int(tempo.BPM)]
			require.True(t, ok, "no beat track for %.0f bpm", tempo.BPM)
			film := filepath.Join(dir, "on-the-beat.mp4")
			out, err := os.Create(film)
			require.NoError(t, err)
			require.NoError(t, rt.MuxAV(t.Context(), out, silent, "", track, 1.0, 0.9))
			require.NoError(t, out.Close())

			// Beats recovered from the film's own audio, at sample precision.
			onsets, err := audioOnsets(t, film)
			require.NoError(t, err)
			period := 60.0 / tempo.BPM
			require.GreaterOrEqualf(t, len(onsets), tempo.Beats-1, "the film's audio must carry the beat: onsets %v", onsets)
			// Half a frame is the finest difference a viewer can see between a
			// cut and a sound, and it leaves room for the judge's own resolution
			// (one 2 ms window).
			halfFrame := 0.5 / float64(f.FPS)
			for i, at := range onsets[:tempo.Beats-1] {
				require.InDeltaf(t, float64(i)*period, at, halfFrame, "beat %d must sound at %.3fs", i, float64(i)*period)
			}
			// ...and the cuts land on the same beats — read from the DELIVERED
			// FILE, not from the frames that went in: this is the A/V sync of
			// what a viewer gets. Each cut frame turned into seconds must be the
			// instant its beat sounds.
			cuts := cutsOfFilm(t, film, tempo.TotalFrames)
			require.Len(t, cuts, len(tempo.Scenes), "the film must cut once per scene")
			for i, scene := range tempo.Scenes {
				want := beatFrame(tempo.BPM, f.FPS, scene.Beat)
				require.Equal(t, want, cuts[i], "scene %s must cut on beat %.1f", scene.Name, scene.Beat)
				cutAt := float64(cuts[i]) / float64(f.FPS)
				beatAt := float64(scene.Beat) * period
				require.InDeltaf(t, beatAt, cutAt, halfFrame, "the cut to %s and its beat must be the same instant", scene.Name)
			}
			t.Logf("%.0f bpm: %d beats at %v s; the film cuts at frames %v; film %s", tempo.BPM, len(onsets), onsets, cuts, film)
		})
	}
}

// audioOnsets decodes the film's own audio and returns the times at which a
// beat starts.
//
// capx encodes and muxes but has no audio extraction, so the film's audio is
// decoded here with ffmpeg — the host's own encoder binary — to raw 16-bit
// mono PCM at 48 kHz, and the beats are found in the samples.
//
// A beat's onset is the first window that turns loud, not the loudest one: a
// thump's peak comes some milliseconds after it starts, and "where the sound
// begins" is what must line up with a cut. (A first version took the peak and
// so reported every beat late by the attack of its own sound.) The window is
// 2 ms, which is the judge's resolution.
func audioOnsets(t *testing.T, film string) ([]float64, error) {
	t.Helper()
	const rate = 48000
	pcm := decodeAudioPCM(t, film, rate)
	samples := len(pcm) / 2
	if samples < rate/10 {
		return nil, fmt.Errorf("the film has no audio: %d samples", samples)
	}

	// Loudness: the peak absolute sample in each 2 ms window.
	const window = rate / 500
	windows := samples / window
	loud := make([]float64, windows)
	for w := 0; w < windows; w++ {
		peak := 0
		for i := w * window; i < (w+1)*window; i++ {
			lo, hi := int(pcm[2*i]), int(pcm[2*i+1])
			v := int(int16(uint16(lo) | uint16(hi)<<8))
			if v < 0 {
				v = -v
			}
			if v > peak {
				peak = v
			}
		}
		loud[w] = float64(peak) / 32768
	}
	lowest, highest := 1.0, 0.0
	for _, v := range loud {
		lowest = math.Min(lowest, v)
		highest = math.Max(highest, v)
	}
	threshold := lowest + (highest-lowest)*0.35

	// A beat starts at a window that turns loud AFTER QUIET: the sound must
	// first have died away. A decaying thump dips under the threshold and
	// climbs back over it several times while it rings (measured: one beat's
	// envelope reads "############.####...####...##"), and a first version
	// that called every climb a new beat found 20 beats where the film has 8.
	// So a beat is a rise that follows at least quietWindows of quiet — and
	// the quiet run must be real, not the tail of the film's last beat
	// running into its end.
	const quietWindows = 40 // 80 ms
	var onsets []float64
	quiet := quietWindows + 1 // the film starts quiet enough to allow beat 0
	for w := 0; w < windows; w++ {
		if loud[w] >= threshold {
			if quiet >= quietWindows {
				onsets = append(onsets, float64(w)*float64(window)/float64(rate))
			}
			quiet = 0
			continue
		}
		quiet++
	}
	return onsets, nil
}

// decodeAudioPCM returns the film's audio as raw 16-bit mono PCM at rate.
func decodeAudioPCM(t *testing.T, film string, rate int) []byte {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), ffmpegPath(t), "-v", "error", "-i", film, "-vn", "-ac", "1", "-ar", strconv.Itoa(rate), "-f", "s16le", "-")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("decode audio of %s: %v: %s", film, err, stderr.String())
	}
	return stdout.Bytes()
}

// cutsOfFilm decodes the DELIVERED film and returns the frame indexes on
// which the picture changes from one scene to another.
//
// The film's four scenes differ in mean brightness, so each frame is scaled
// to a single pixel and a cut is a frame whose value differs from the one
// before by more than noise (codec jitter on a still frame is under 4
// levels; the scene-to-scene steps here are 19, 25 and 34 levels). Frame 0 is
// the first scene and is not a cut in itself, but it is returned as the first
// entry so that entry i is where scene i begins.
func cutsOfFilm(t *testing.T, film string, totalFrames int) []int {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), ffmpegPath(t), "-v", "error", "-i", film, "-vf", "scale=1:1", "-pix_fmt", "gray", "-f", "rawvideo", "-")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("decode video of %s: %v: %s", film, err, stderr.String())
	}
	frames := stdout.Bytes()
	if len(frames) != totalFrames {
		t.Fatalf("%s decodes to %d frames, the film has %d", film, len(frames), totalFrames)
	}
	cuts := []int{0}
	for i := 1; i < len(frames); i++ {
		d := int(frames[i]) - int(frames[i-1])
		if d > 8 || d < -8 {
			cuts = append(cuts, i)
		}
	}
	return cuts
}
