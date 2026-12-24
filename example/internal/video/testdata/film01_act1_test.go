//go:build capx

package l1

// Film 01, act I ("drawn"): the part that shows a drawing being drawn, and
// the test that holds it to pixels.
//
//	the film: 900 frames, portrait 1080x1920, 30 fps, 150 bpm (a beat is 12 frames)
//	act I:   beats 0..15 = frames 0..191
//
//	beat  0  frame   0  the title; the first stroke of char-z — its legs
//	beat  1  frame  12  the second stroke — the outline of its body
//	beat  3  frame  36  the third stroke — its arms and its face
//	beat  4  frame  48  the coloured drawing fades in over the lines (6
//	                    frames); the lines fade out after it (6 frames)
//	beat  8  frame  96  char-k and char-c pop in on either side; caption 1b
//	beat 16  frame 192  all of act I goes
//
// A STROKE is a line drawing of some of a character's shapes, cut exactly
// as the character's frozen part is (reports/film-01/make-strokes.mjs), so
// that it lies on the character pixel for pixel. The strokes and the coloured
// drawing are put up as images the host places (film01Stage.image and
// svgImage), not as packages: these must be brought in on a frame and taken
// away on another by the film, stroke by stroke, and a package's length is
// its own.
//
// A stroke appears all at once (no fade): a stroke is a mark, and a mark is
// there. That is also what makes the part visible ON its beat — a part
// frozen with an entrance is transparent on the frame it comes in (measured,
// in the round before last: 0 px changed on frames 96..97) — and the two
// others come in with a pop (scaleIn from film01PopFrom, which is visible on
// its first frame).
//
// The test builds the act with the film's own function on a window on the
// act; the controls are the same stage with ONE element left out, never a
// copy of its calls. What is asked of each element, on the frames where it
// matters, is what it ADDS to the picture: the act against the act without
// it. That is 0 where the element is not up and not 0 where it is — and
// that is all the test needs, because each fault it guards against shows as
// exactly that:
//
//	a stroke not there on its beat, or there before it
//	the lines still there after the drawing is coloured
//	a sidekick transparent on the beat it comes in
//	the title gone in the middle of the act (it was, on the window: an
//	    element that ends exactly where the window ends got no end frame
//	    and its fade-out ran from frame 0 — film01Stage.window)

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
	videoapp "myproduct/internal/video/app"
)

// The strokes of char-z, each on its beat. The coloured drawing is the
// part's own scene.svg (char-z-act2), so the strokes were cut to that part.
var film01ZStrokes = []struct {
	file  string // under parts/svg, without .svg
	beats int    // from this beat until the drawing is coloured
}{
	{"char-z-stroke-1", 0},
	{"char-z-stroke-2", 1},
	{"char-z-stroke-3", 3},
}

const (
	// When the coloured drawing comes in (beat) and how long the cross to it
	// takes: the colour fades in over film01ColourFrames, then the lines go
	// over the next film01ColourFrames.
	film01ColourBeat   = 4
	film01ColourFrames = 6

	// char-z in this act is smaller than in act II (the two others must stand
	// beside it): its box in act II is 779x880; here it is that times this.
	film01ZScale = 0.78

	// How char-k and char-c come in on beat 8: from this scale to their own,
	// in film01PopFrames frames, with a bounce.
	film01PopBeat, film01PopFrames = 8, 8
	film01PopFrom                  = 0.6
)

// The two that stand beside char-z: the part whose scene.svg is put up, and
// where its box goes. The boxes are the parts' own viewports.
var film01Sidekicks = []struct {
	part string
	x, y float64
}{
	{"char-k-enter", -40, 1032}, // front, left (it hangs off the edge)
	{"char-c-enter", 790, 1000}, // front, right
}

// film01ZBox is where char-z's box goes in act I: its height is its part's
// viewport's height times film01ZScale, its width follows the part's shape,
// and it stands centred, its feet where they were.
func film01ZBox(part film01Part) (x, y, w, h float64) {
	h = part.Viewport.Height * film01ZScale
	w = part.Viewport.Width * film01ZScale
	return (film01W - w) / 2, 1400 - h, w, h
}

// differs: do two colours differ by more than compositing rounding on some
// channel — the same test pixelsDifferingOutside counts a pixel by, for one
// pixel.
func differs(a, b color.Color) bool {
	ar, ag, ab, _ := a.RGBA()
	br, bg, bb, _ := b.RGBA()
	return channelDiff(ar>>8, br>>8) > 2 || channelDiff(ag>>8, bg>>8) > 2 || channelDiff(ab>>8, bb>>8) > 2
}

// buildFilm01ActI puts act I on the stage. The stage is the caller's — the
// backdrop is the film's, and the caller has already put it up.
func buildFilm01ActI(t *testing.T, s *film01Stage) {
	t.Helper()
	s.text("title-1", "AI 自由画", 60, 200, 960, 160, 96, 700, "#fff3d6", beatF(0), beatF(16), true, film01TitleLook)

	// ---- char-z is drawn ----
	// Each stroke comes ALL AT ONCE on its beat, like a line laid down, and
	// goes with a fade once the colour is over it. (They were put up with
	// fades=true, which is a fade IN as well: read from the finished film, a
	// stroke went on changing the picture for three frames after its beat —
	// 379, 335, 158 px — "soaked in" rather than drawn. The test of this act
	// did not see it: it asked only whether the stroke was there on its beat,
	// and it was.)
	z := loadFilm01Part(t, "char-z-act2")
	zx, zy, zw, zh := film01ZBox(z)
	linesGone := beatF(film01ColourBeat) + 2*film01ColourFrames
	for _, st := range film01ZStrokes {
		stroke := s.svgImage(st.file, st.file, zx, zy, zw, zh, beatF(st.beats), linesGone, false)
		s.fadeOutBefore(stroke.ID, linesGone)
	}
	// the coloured drawing fades in where the film says (its fadeIn has no
	// anchor: on an element with a window it starts where the window opens)
	s.image("char-z", "char-z-act2", zx, zy, zw, zh, beatF(film01ColourBeat), beatF(16), true)

	// ---- the two others pop in ----
	// They fade OUT at the end of the act, with everything else: until they
	// did, the cut into act II was hard — they were there on frame 191 and
	// gone on 192, while the title and the coloured char-z had faded. They
	// do not fade IN: a fade-in would make them transparent on the beat they
	// come in, which is the fault the pop was put there to cure.
	for _, k := range film01Sidekicks {
		p := loadFilm01Part(t, k.part)
		el := s.image(k.part, k.part, k.x, k.y, p.Viewport.Width, p.Viewport.Height, beatF(film01PopBeat), beatF(16), false, func(e *videoapp.Element) {
			e.Animations = append(e.Animations, videoapp.ElementAnimation{
				ID: k.part + "-pop", Type: "scaleIn", FromValue: afF64Ptr(film01PopFrom), ToValue: afF64Ptr(1),
				AtFrame: afIntPtr(s.at(beatF(film01PopBeat))), DurationFrames: film01PopFrames, Easing: "back.out",
			})
		})
		s.fadeOutBefore(el.ID, beatF(16))
	}

	s.caption("caption-1a", "想画什么，画什么", 2, 8)
	s.caption("caption-1b", "每个角色，都是一张画", 8, 16)
}

func TestFilm01_ActI_DrawnStrokeByStroke(t *testing.T) {
	rt := newBeatRuntime(t)
	defer rt.Close()
	rend, err := rt.Renderer()
	require.NoError(t, err)

	// the window on act I: it opens on the film's frame 0, so nothing shifts
	from, to := 0, beatF(16)
	st := stage{Stage: struct{ Width, Height int }{film01W, film01H}, FPS: film01FPS, TotalFrames: to - from}

	// The frames that are read, each NAMED, and each asserted on by its name.
	// The list is made from the names, so no assertion can ask for a frame
	// that was not rendered (one did, before this: "fully there 6 frames
	// after beat 4" read frame 54, which was not in a list written by hand,
	// and a map gives 0 for a frame it has no entry for — so the assertion
	// FAILED for the colour, and its twin, "no colour before beat 4", would
	// have PASSED on the same empty read).
	colourIn, colourFull, linesGone := beatF(film01ColourBeat), beatF(film01ColourBeat)+film01ColourFrames, beatF(film01ColourBeat)+2*film01ColourFrames
	popIn, popDone := beatF(film01PopBeat), beatF(film01PopBeat)+film01PopFrames
	lastFrame := beatF(16) - 1
	moment := map[string]int{
		"stroke 1's beat":        beatF(film01ZStrokes[0].beats), // frame 0: the film's first frame too
		"stroke 2's beat":        beatF(film01ZStrokes[1].beats),
		"stroke 3's beat":        beatF(film01ZStrokes[2].beats),
		"just before the colour": colourIn - 1,
		"the colour begins":      colourIn,
		"the colour is complete": colourFull,
		"the lines are gone":     linesGone,
		"just before the pop":    popIn - 1,
		"the pop begins":         popIn,
		"the pop is done":        popDone,
		"beat 12":                beatF(12),
		// An element that FADES OUT has nothing left on the last frame of its
		// window: the fade ends where the window closes (measured: the title
		// and the coloured char-z add 0 px on frame 191, the two that do not
		// fade add their full count). So "still there at the end" is asked
		// of a fading element on the frame its fade begins, and of the
		// others on the last frame.
		"the fades begin":      lastFrame - 6,
		"the act's last frame": lastFrame,
	}
	// and the frame before each stroke's beat (a stroke must not be there
	// yet) — but the first stroke's beat is frame 0, and there is no frame
	// before the film (asked for once: "every requested frame must have been
	// rendered")
	for i, st := range film01ZStrokes {
		if i > 0 {
			moment["before stroke "+strconv.Itoa(i+1)] = beatF(st.beats) - 1
		}
		// three frames after its beat: a stroke laid down does not change
		// after the frame it is laid (they used to fade in over six frames,
		// which only the film's verification saw — see buildFilm01ActI)
		moment["stroke "+strconv.Itoa(i+1)+" laid"] = beatF(st.beats) + 3
	}
	var frames []int
	for _, f := range moment {
		frames = append(frames, f)
	}
	sort.Ints(frames)
	at := func(name string) int {
		f, ok := moment[name]
		require.Truef(t, ok, "no moment named %q", name)
		return f
	}

	render := func(keep func(el videoapp.Element) bool) map[int]image.Image {
		s := newFilm01StageFrom(t, from, to)
		s.part(loadFilm01Part(t, "stage-act1w"), 0, 0, 0, 0)
		buildFilm01ActI(t, s)
		if keep != nil {
			kept := s.ir.Elements[:0:0]
			for _, el := range s.ir.Elements {
				if keep(el) {
					kept = append(kept, el)
				}
			}
			s.ir.Elements = kept
		}
		return renderFrames(t, rend, s.html(), st, frames...)
	}
	act := render(nil)
	// keepsEvery: an element is kept unless its id is exactly one of those
	// given. EXACTLY: the coloured char-z's id is "char-z", and the strokes'
	// are "char-z-stroke-1" and so on — matched by prefix, dropping the one
	// dropped the others too, and "what the coloured drawing adds" came out
	// as the strokes as well (45070 px on the frame before the colour comes:
	// the strokes' own count to the pixel).
	keepsEvery := func(ids ...string) func(el videoapp.Element) bool {
		return func(el videoapp.Element) bool {
			for _, id := range ids {
				if el.ID == id {
					return false
				}
			}
			return true
		}
	}
	// char-z's box in this act, to ask about the strokes inside it only (the
	// title is fading in over the same frames, outside it)
	zpart := loadFilm01Part(t, "char-z-act2")
	zx, zy, zw, zh := film01ZBox(zpart)
	// "laid all at once", asked of the COLOURS and not of the pixel count:
	// for each stroke, on the pixels it paints three frames after its beat,
	// how many are a different colour from its beat. (The count was tried
	// first — "as many pixels three frames later as on its beat" — and a
	// stroke fading in over six frames failed it by 10 pixels out of 5654: a
	// pixel counts as the stroke's at a tenth of its opacity too, so the
	// count barely moves while the ink does.)
	laidInk, laidChanged := map[string]int{}, map[string]int{}
	// what each group of elements adds to the picture, by moment
	adds := map[string]map[string]int{}
	groups := []struct {
		name string
		ids  []string
	}{
		{"title", []string{"title-1"}},
		{"stroke 1", []string{"char-z-stroke-1"}},
		{"stroke 2", []string{"char-z-stroke-2"}},
		{"stroke 3", []string{"char-z-stroke-3"}},
		{"the lines (all three strokes)", []string{"char-z-stroke-1", "char-z-stroke-2", "char-z-stroke-3"}},
		{"the coloured char-z", []string{"char-z"}},
		{"char-k", []string{"char-k-enter"}},
		{"char-c", []string{"char-c-enter"}},
	}
	for _, group := range groups {
		without := render(keepsEvery(group.ids...))
		adds[group.name] = map[string]int{}
		for name, f := range moment {
			adds[group.name][name] = pixelsDifferingOutside(act[f], without[f], region{-1, -1, -1, -1})
		}
		if group.name != "stroke 1" && group.name != "stroke 2" && group.name != "stroke 3" {
			continue
		}
		beat, laid := moment[group.name+"'s beat"], moment[group.name+" laid"]
		for y := int(zy); y < int(zy+zh); y++ {
			for x := int(zx); x < int(zx+zw); x++ {
				// the stroke's pixel on the later frame: the act and the stage
				// without the stroke differ there
				if !differs(act[laid].At(x, y), without[laid].At(x, y)) {
					continue
				}
				laidInk[group.name]++
				if differs(act[laid].At(x, y), act[beat].At(x, y)) {
					laidChanged[group.name]++
				}
			}
		}
	}
	add := func(group, name string) int {
		v, ok := adds[group][name]
		require.Truef(t, ok, "%s has no reading for %q", group, name)
		return v
	}
	// the table, read out, frame by frame
	for _, group := range groups {
		line := ""
		for _, f := range frames {
			name := ""
			for n, v := range moment {
				if v == f {
					name = n
					break
				}
			}
			line += strconv.Itoa(f) + " (" + name + "):" + strconv.Itoa(adds[group.name][name]) + "  "
		}
		t.Logf("%s\n    %s", group.name, line)
	}

	// ---- the strokes: each on its beat, not before, ALL AT ONCE, still there till the colour ----
	for i := range film01ZStrokes {
		n := strconv.Itoa(i + 1)
		group, beat, before, laid := "stroke "+n, "stroke "+n+"'s beat", "before stroke "+n, "stroke "+n+" laid"
		require.Greaterf(t, add(group, beat), 300, "%s is there on its beat (frame %d)", group, at(beat))
		if i > 0 {
			require.Zerof(t, add(group, before), "%s is not there the frame before its beat (frame %d)", group, at(before))
		}
		// it is whole on the frame it is laid: of the pixels it paints three
		// frames after its beat, not one is a different colour from its beat.
		// The count of those that ARE different is read as 0 when it has no
		// entry — that is what a stroke laid at once does: it changes no
		// pixel, so nothing ever counts one. (It was read with "must have an
		// entry", like laidInk: that is right for the ink — a stroke that
		// paints nothing must be refused — and wrong for the change. The
		// calibration, a stroke fading in, failed it as it should, with 5528
		// changed; and the film's own stroke failed it too, with no entry.)
		ink, ok := laidInk[group]
		require.Truef(t, ok, "%s has no reading for the frame it is laid", group)
		changed := laidChanged[group] // 0 when it was never counted
		require.Greaterf(t, ink, 300, "%s paints inside char-z's box three frames after its beat (frame %d)", group, at(laid))
		require.Zerof(t, changed, "%s is laid all at once: %d of the %d px it paints three frames after its beat are a different colour from its beat (frames %d and %d)", group, changed, ink, at(beat), at(laid))
		require.Greaterf(t, add(group, "just before the colour"), 300, "%s is still there just before the colour comes (frame %d)", group, at("just before the colour"))
	}

	// ---- the colour comes in on its beat, and the lines go after it ----
	require.Zerof(t, add("the coloured char-z", "just before the colour"), "no colour before beat %d", film01ColourBeat)
	require.Greaterf(t, add("the coloured char-z", "the colour is complete"), 3000, "the coloured char-z is fully there %d frames after beat %d", film01ColourFrames, film01ColourBeat)
	require.Greaterf(t, add("the lines (all three strokes)", "the colour is complete"), 100, "the lines are still under the colour when it is complete")
	require.Zerof(t, add("the lines (all three strokes)", "the lines are gone"), "the lines are gone once the colour has been complete for %d frames", film01ColourFrames)
	for _, name := range []string{"the pop begins", "beat 12", "the fades begin"} {
		require.Zerof(t, add("the lines (all three strokes)", name), "the lines stay gone (%s, frame %d)", name, at(name))
		require.Greaterf(t, add("the coloured char-z", name), 3000, "the coloured char-z stays (%s, frame %d)", name, at(name))
	}

	// ---- the two others are VISIBLE on the beat they come in ----
	// (a part frozen with an entrance is transparent on the frame it comes
	// in; these are brought in with a pop, and the pop starts at 0.6x)
	for _, name := range []string{"char-k", "char-c"} {
		require.Zerof(t, add(name, "just before the pop"), "%s is not there the frame before beat %d", name, film01PopBeat)
		require.Greaterf(t, add(name, "the pop begins"), 500, "%s is already visible ON beat %d (frame %d)", name, film01PopBeat, at("the pop begins"))
		require.Greaterf(t, add(name, "the pop is done"), 3000, "%s is fully there %d frames later", name, film01PopFrames)
	}

	// ---- the title is up for the whole act ----
	// (on the window it was not: an element that ends exactly where the
	// window ends got no end frame, and its fade-out ran from frame 0 — the
	// title was gone by frame 12. film01Stage.window.)
	require.Greaterf(t, add("title", "stroke 1's beat"), 0, "the title is coming in on frame 0")
	for _, name := range []string{"stroke 2's beat", "stroke 3's beat", "the colour is complete", "the pop begins", "beat 12", "the fades begin"} {
		require.Greaterf(t, add("title", name), 2000, "the title is up (%s, frame %d)", name, at(name))
	}
	// ---- everything of the act has faded out by its last frame ----
	// An element with a fade-out has nothing left on the last frame of its
	// window: the fade ends where the window closes. So the last frame at
	// which anything of act I is read is the one before the fades begin.
	// The first version of this test asked the coloured char-z to be there
	// on the last frame, and it was not — because it must not be. And the
	// two that pop in did NOT fade at first: they were cut off on the last
	// frame while everything else faded, which made the cut into act II
	// hard. They fade out now too (film01Stage.fadeOutBefore) — out only,
	// never in.
	for _, name := range []string{"title", "the coloured char-z", "char-k", "char-c"} {
		require.Greaterf(t, add(name, "the fades begin"), 2000, "%s is still up the frame the fades begin (frame %d)", name, at("the fades begin"))
		require.Zerof(t, add(name, "the act's last frame"), "%s has faded out by the act's last frame (frame %d)", name, at("the act's last frame"))
	}

	// ---- the act as a viewer gets it: frames written out to be LOOKED at ----
	if os.Getenv("FILM01_LOOK") != "" {
		dir := filepath.Join(film01Root, "look")
		require.NoError(t, os.MkdirAll(dir, 0o755))
		for _, f := range frames {
			file, ferr := os.Create(filepath.Join(dir, "act1-F"+strconv.Itoa(f)+".png"))
			require.NoError(t, ferr)
			require.NoError(t, png.Encode(file, act[f]))
			require.NoError(t, file.Close())
		}
		t.Logf("frames written to %s", dir)
	}
}
