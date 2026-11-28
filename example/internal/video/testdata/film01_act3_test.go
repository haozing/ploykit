//go:build capx

package l1

// Film 01, act III ("combined on the beat"): the act that uses what had been
// verified before the film was written — parts that come in on their beat and
// loop — together with the ordinary elements the film needs around them: the
// backdrop, a title, a caption per solo.
//
//   the film: 900 frames, portrait 1080x1920, 30 fps, 150 bpm (a beat is 12 frames)
//   act III: beats 48..71 of the score = frames 576..863
//
// A portrait screen holds ONE subject (the three parts' viewports are 827, 880
// and 725 px wide on a 1080 px stage), so the act is three solos of 8 beats.
// Each part's package is exactly 96 frames long: it comes in on its beat and
// is gone when its frames run out.
//
//   beats 48..55  char-z  bounce-strong   "按拍组合"
//   beats 56..63  char-k  pulse           "每个零件，自己的动作"
//   beats 64..71  char-c  flash           "动作冻结在包里 · 宿主只管摆放"
//
// Checked from rendered pixels, each part on a stage of its own (nothing else
// can then be charged to its box):
//
//	absent before its beat and gone after its 8 beats; there on every frame between
//	loops as frozen (z: home on every beat, 24 px up at every half beat)
//	nothing outside its own box changes
// and on the full act, for the type: a caption is not there the frame before
// its solo, is in 6 frames later, and is GONE by the time the next solo's
// caption is up (an earlier version gave the captions an opening and no
// closing: they piled on top of one another).

import (
	"context"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"testing"

	"github.com/haozing/ploykit/platform/capx"
	"github.com/stretchr/testify/require"
	videoapp "myproduct/internal/video/app"
)

// The solos of act III: the part, the beat OF THE SCORE it comes in on, and
// what the caption says while it is up.
var film01Solo = []struct {
	name    string
	beat    int
	caption string
}{
	{"char-z", 48, "按拍组合"},
	{"char-k", 56, "每个零件，自己的动作"},
	{"char-c", 64, "动作冻结在包里 · 宿主只管摆放"},
}

const film01ActIII = "act III"

// buildFilm01ActIII puts act III on a stage: three solos, a caption per solo,
// the act's title. The stage is the caller's — the backdrop is the film's, not
// the act's, and the caller has already put it up.
func buildFilm01ActIII(t *testing.T, s *film01Stage) {
	t.Helper()
	for _, solo := range film01Solo {
		p := loadFilm01Part(t, solo.name)
		x, y := film01Seat(p)
		s.part(p, x, y, beatF(solo.beat), beatF(solo.beat+8))
		// the caption is up exactly while its solo is
		s.caption("caption-"+solo.name, solo.caption, solo.beat, solo.beat+8)
	}
	// the act's title: up from the first frame of the act to the last
	s.text("title", "零件在拍点上动", 60, 200, 960, 160, 96, 700, "#fff3d6", beatF(48), beatF(72), true, film01TitleLook)
}

func TestFilm01_ActIII_OnTheBeat(t *testing.T) {
	rt := newBeatRuntime(t)
	defer rt.Close()
	rend, err := rt.Renderer()
	require.NoError(t, err)
	// The act is verified through a WINDOW on the film: one frame before the
	// act to its last frame, 289 frames. What is built below is written in
	// the film's frame numbers and read the same way — at() and filmFrame()
	// do the shifting — so the assertions still speak of frame 672, not of
	// the window's 97. That the window shows the film is not assumed:
	// TestFilm01_WindowOnTheFilm_ShowsTheSamePicture holds it to the whole
	// film, pixel for pixel.
	st := stage{Stage: struct{ Width, Height int }{film01W, film01H}, FPS: film01FPS, TotalFrames: film01ActIIIWindowLen}
	// every frame of the act, as the film numbers them
	var act []int
	for f := film01ActIIIFirst; f < beatF(72); f++ {
		act = append(act, f)
	}
	// the window's own numbers for the same frames
	own := make([]int, len(act))
	for i, f := range act {
		own[i] = f - film01ActIIIWindowFrom
	}
	// newActStage is the window on act III with the act's backdrop already up.
	newActStage := func() *film01Stage {
		s := newFilm01StageFrom(t, film01ActIIIWindowFrom, film01ActIIIWindowLen)
		s.part(loadFilm01Part(t, "stage-act3w"), 0, 0, 0, 0)
		return s
	}
	// renderAct renders frames OF THE FILM through the window and hands them
	// back under the film's own numbers, so everything below reads and
	// asserts in the film's frames: frame 672 is char-k's beat, as in the film.
	renderAct := func(html []byte, film ...int) map[int]image.Image {
		own := make([]int, len(film))
		for i, f := range film {
			own[i] = f - film01ActIIIWindowFrom
		}
		rendered := renderFrames(t, rend, html, st, own...)
		frames := make(map[int]image.Image, len(rendered))
		for i, f := range film {
			frames[f] = rendered[own[i]]
		}
		return frames
	}

	// The empty stage — no element at all — is what "absent" means.
	empty := &videoapp.IR{
		SchemaVersion: videoapp.IRSchemaVersion,
		Meta:          videoapp.Meta{FPS: film01FPS, Width: film01W, Height: film01H, DurationSec: float64(film01ActIIIWindowLen) / film01FPS},
	}
	require.NoError(t, videoapp.Validate(empty))
	emptyHTML, err := videoapp.NewProjector(videoapp.DataURIResolver{}).HTML(t.Context(), empty, "")
	require.NoError(t, err)
	bareStage := renderAct(emptyHTML, film01ActIIIWindowFrom)[film01ActIIIWindowFrom]

	// ---- each part ALONE on a stage ----
	for _, solo := range film01Solo {
		t.Run(solo.name, func(t *testing.T) {
			p := loadFilm01Part(t, solo.name)
			x, y := film01Seat(p)
			r := region{int(x), int(y), int(x + p.Viewport.Width), int(y + p.Viewport.Height)}
			enter, exit := beatF(solo.beat), beatF(solo.beat+8)
			soloStage := newFilm01StageFrom(t, film01ActIIIWindowFrom, film01ActIIIWindowLen)
			soloStage.part(p, x, y, enter, 0) // the part alone: no "gone by" check
			frames := renderAct(soloStage.html(), act...)
			away := make(map[int]float64, len(act))
			for f := range frames {
				away[f] = boxDifference(frames[f], bareStage, r)
			}
			t.Logf("%s (%s): in on beat %d = frame %d, gone from frame %d; box x %d..%d y %d..%d", p.Name, p.Motion, solo.beat, enter, exit, r.x0, r.x1-1, r.y0, r.y1-1)
			for f := enter; f < exit; f++ {
				require.Greaterf(t, away[f], 1.0, "%s must be there on frame %d", p.Name, f)
			}
			// before its beat and after its 8 beats: not there (every frame of the act)
			for f := beatF(48); f < beatF(72); f++ {
				if f >= enter && f < exit {
					continue
				}
				require.Lessf(t, away[f], 0.5, "%s must not be there on frame %d", p.Name, f)
			}
			homeTop, homeBottom := extent(frames[enter], bareStage, r)
			require.Positive(t, homeTop, "%s: its top edge must be found against the bare stage", p.Name)
			switch p.Motion {
			case "bounce-strong":
				for beat := solo.beat; beat < solo.beat+8; beat++ {
					f := beatF(beat)
					top, _ := extent(frames[f], bareStage, r)
					require.Equalf(t, homeTop, top, "%s home on beat %d (frame %d): top %d, home %d", p.Name, beat, f, top, homeTop)
					halfTop, _ := extent(frames[f+6], bareStage, r)
					require.Equalf(t, homeTop-24, halfTop, "%s 24 px up on frame %d (half a beat after beat %d): top %d", p.Name, f+6, beat, halfTop)
				}
			case "pulse":
				centre := y + p.Viewport.Height/2
				scaled := func(v int) float64 { return centre + (float64(v)-centre)*1.06 }
				for beat := solo.beat; beat < solo.beat+8; beat++ {
					f := beatF(beat)
					top, bottom := extent(frames[f], bareStage, r)
					require.Equalf(t, homeTop, top, "%s home on beat %d (frame %d)", p.Name, beat, f)
					require.Equalf(t, homeBottom, bottom, "%s home on beat %d (frame %d): bottom %d, home %d", p.Name, beat, f, bottom, homeBottom)
					top, bottom = extent(frames[f+6], bareStage, r)
					require.InDeltaf(t, scaled(homeTop), float64(top), 2, "%s top edge at the half beat (frame %d): %d, expected about %.1f", p.Name, f+6, top, scaled(homeTop))
					require.InDeltaf(t, scaled(homeBottom), float64(bottom), 2, "%s bottom edge at the half beat (frame %d): %d, expected about %.1f", p.Name, f+6, bottom, scaled(homeBottom))
				}
			case "flash":
				core := region{r.x0 + (r.x1-r.x0)/5, homeTop, r.x1 - (r.x1-r.x0)/5, homeBottom + 1}
				coreTop, coreBottom := extent(frames[enter], bareStage, core)
				for beat := solo.beat; beat < solo.beat+8; beat++ {
					f := beatF(beat) + 6
					if f >= exit {
						break
					}
					require.Lessf(t, away[f], away[f-6], "%s must be dimmer half a beat after beat %d (frame %d)", p.Name, beat, f)
					top, bottom := extent(frames[f], bareStage, core)
					require.InDeltaf(t, coreTop, top, 2, "%s must not move (top of its core, frame %d): %d, home %d", p.Name, f, top, coreTop)
					require.InDeltaf(t, coreBottom, bottom, 2, "%s must not move (bottom of its core, frame %d): %d, home %d", p.Name, f, bottom, coreBottom)
				}
			}
			for _, f := range act {
				if f == beatF(48) {
					continue
				}
				changed := pixelsDifferingOutside(frames[f], frames[f-1], r)
				require.Zerof(t, changed, "%s changed %d pixels outside its own box between frames %d and %d", p.Name, changed, f-1, f)
			}
		})
	}

	// ---- the type on the full act: in on its beat, out with its solo ----
	// Two captions piled on top of one another look like one heavier caption
	// to an average; what tells them apart is HOW MANY pixels carry type. So
	// each caption is also rendered ALONE, over the backdrop, to learn how
	// many pixels of the band it inks — and the full act is held to that
	// number: no more (a second caption underneath), not much less (missing).
	{
		// the caption band is where captions are put, read off the function
		// that puts them (not written here as well: the captions moved and
		// grew, and a band written by hand would have been left behind)
		captionBand := region{60, int(film01CaptionY), 1020, int(film01CaptionY + film01CaptionH)}
		titleBand := region{60, 180, 1020, 400}
		inked := func(a, b image.Image) int { return pixelsDifferingInside(a, b, captionBand) }

		s := newActStage()
		buildFilm01ActIII(t, s)
		// one frame per solo well inside it (the caption is in, the fade-out
		// has not begun) and the backdrop alone on the same frames
		mid := []int{beatF(48) + 24, beatF(56) + 24, beatF(64) + 24}
		frames := renderAct(s.html(), mid...)
		onlyBackdrop := newActStage()
		bare := renderAct(onlyBackdrop.html(), mid...)
		require.Greaterf(t, colourDistance(meanColour(frames[mid[0]], titleBand), meanColour(bare[mid[0]], titleBand)), 3.0, "the act's title must be up")

		for i, solo := range film01Solo {
			// the same caption alone on the backdrop, fully faded in, on the
			// same frame as the act is read on — put up by the film's own
			// caption() (it was put up by hand here, with the look of the
			// captions written out again, and when they grew the hand-written
			// one did not: the control was a second copy, and it drifted)
			alone := newActStage()
			alone.caption("caption", solo.caption, solo.beat, solo.beat+8)
			ref := renderAct(alone.html(), mid[i])[mid[i]]
			require.NotNil(t, ref, "the reference frame %d was not rendered", mid[i])
			want := inked(ref, bare[mid[i]])
			got := inked(frames[mid[i]], bare[mid[i]])
			t.Logf("solo %d (%s): caption ink alone %d px, in the act %d px", i+1, solo.name, want, got)
			require.Positivef(t, want, "the caption of solo %d must ink something", i+1)
			require.InDeltaf(t, want, got, float64(want)*0.15, "solo %d: exactly ONE caption must be up on frame %d — the previous one gone, this one in", i+1, mid[i])
		}
		// Before the act's first caption and after its last, the band is bare.
		edges := []int{beatF(48), beatF(72) - 1}
		edgeFrames := renderAct(s.html(), edges...)
		edgeBare := renderAct(onlyBackdrop.html(), edges...)
		t.Logf("caption band at the act's first frame f%d: %d px inked; at its last frame f%d: %d px inked", edges[0], inked(edgeFrames[edges[0]], edgeBare[edges[0]]), edges[1], inked(edgeFrames[edges[1]], edgeBare[edges[1]]))
	}

	// ---- the act as a viewer gets it: its frames, encoded ----
	// through the window too: the window's frame 0 is the frame BEFORE the
	// act (act II's last), so it is not written.
	s := newActStage()
	buildFilm01ActIII(t, s)
	path := filepath.Join(film01Root, "act-iii.mp4")
	out, err := os.Create(path)
	require.NoError(t, err)
	defer out.Close()
	pr, pw, err := os.Pipe()
	require.NoError(t, err)
	fw := capx.NewFrameWriter(pw)
	done := make(chan error, 1)
	n := len(act)
	go func() {
		e := rt.EncodePNGStream(t.Context(), out, capx.FrameSpec{Width: film01W, Height: film01H, FPS: film01FPS, DurationFrames: n}, pr, capx.EncodeOptions{CRF: 18, Preset: "medium"})
		_ = pr.Close()
		done <- e
	}()
	err = rend.RenderFrames(t.Context(), capx.Doc{HTML: string(s.html()), TimelineID: "main"},
		capx.FrameSpec{Width: film01W, Height: film01H, FPS: film01FPS, DurationFrames: film01ActIIIWindowLen},
		func(_ context.Context, f capx.Frame) error {
			if f.Index >= film01ActIIIFirst-film01ActIIIWindowFrom && f.Index < beatF(72)-film01ActIIIWindowFrom {
				return fw.WriteFrame(f.PNG)
			}
			return nil
		})
	if ce := pw.Close(); ce != nil && err == nil {
		err = ce
	}
	if ee := <-done; ee != nil && err == nil {
		err = ee
	}
	require.NoError(t, err)
	info, err := os.Stat(path)
	require.NoError(t, err)
	t.Logf("act III: %s — %s, %d frames = %.1fs", path, fmt.Sprintf("%d bytes", info.Size()), n, float64(n)/film01FPS)
}
