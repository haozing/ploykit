//go:build capx

package l1

// Film 01, act II ("measured, frozen"): the part of the film where the HOST
// moves ordinary elements — the viewfinder closing in on a part, the stamp
// coming down on it.
//
//	the film: 900 frames, portrait 1080x1920, 30 fps, 150 bpm (a beat is 12 frames)
//	act II:   beats 16..47 of the score = frames 192..575
//
//	beat 16  frame 192  four corner marks appear at the corners of the canvas
//	beat 18  frame 216  they close in...
//	beat 20  frame 240  ...on the part's own box, and hold there
//	beat 28  frame 336  the stamp comes down on the part's lower right corner:
//	                    1.6x its size, at rest twelve frames later, with a bounce
//
// The viewfinder is four drawings, not one: a frame that closes in has
// corners that travel while keeping their size, and one drawing scaled down
// would thin its own lines. Where the corners end is not a number written
// here — it is the box of the part on the stage, which is the measurement
// the part was frozen with (a still part's viewport IS its ink plus the 6 px
// margin measure_scene says to leave).
//
// Checked from rendered pixels in TestFilm01_ActII_TheHostMoves (on a window
// on the act, each thing against a control that lacks only that thing): a
// corner's L is at the canvas corner before it moves and at the part's corner
// after it arrives; the stamp is absent before its beat, 1.6x on it, and its
// own size twelve frames later, about its own centre, on the part's corner.

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	videoapp "myproduct/internal/video/app"
)

// A corner mark's drawing is 112x112 and the corner of its L is 16 px in
// from the two edges the corner points at.
const film01CornerSize, film01CornerInset = 112.0, 16.0

// film01CornerAt: where the corner of the L sits inside its own drawing.
var film01CornerAt = map[string][2]float64{
	"tl": {film01CornerInset, film01CornerInset},
	"tr": {film01CornerSize - film01CornerInset, film01CornerInset},
	"br": {film01CornerSize - film01CornerInset, film01CornerSize - film01CornerInset},
	"bl": {film01CornerInset, film01CornerSize - film01CornerInset},
}

// film01CornerStart: the corner of the CANVAS each mark starts at, 40 px in.
var film01CornerStart = map[string][2]float64{
	"tl": {40, 40}, "tr": {film01W - 40, 40}, "br": {film01W - 40, film01H - 40}, "bl": {40, film01H - 40},
}

// film01CornerEnd: the corner of the part's box (left, top, right, bottom)
// each mark ends at.
var film01CornerEnd = map[string][2]int{
	"tl": {0, 1}, "tr": {2, 1}, "br": {2, 3}, "bl": {0, 3},
}

func afF64Ptr(v float64) *float64 { return &v }

// film01SVGDir returns the directory holding the film's standalone drawings.
// These are generated artifacts (reports/film-01/make-corners.mjs), not
// checked into this repository; tests skip cleanly when the directory is not
// configured or missing.
func film01SVGDir(t *testing.T) string {
	t.Helper()
	dir := os.Getenv("FILM01_SVG_DIR")
	if dir == "" {
		t.Skip("FILM01_SVG_DIR not set (point at the exported film-01 drawings directory)")
	}
	if _, err := os.Stat(dir); err != nil {
		t.Skipf("FILM01_SVG_DIR not available (%s): %v", dir, err)
	}
	return dir
}

// svgImage is image for a drawing that is not a package: the viewfinder's
// corners are moved by the host, so they are not frozen into packages (a
// package is a part that moves by itself) — but they are still drawings the
// tools accepted. `file` is a drawing under FILM01_SVG_DIR.
func (s *film01Stage) svgImage(id, file string, x, y, w, h float64, from, to int, fades bool, extra ...func(*videoapp.Element)) videoapp.Element {
	s.t.Helper()
	svg, err := os.ReadFile(filepath.Join(film01SVGDir(s.t), file+".svg"))
	require.NoError(s.t, err, "%s.svg: export the film-01 drawings and set FILM01_SVG_DIR", file)
	require.True(s.t, strings.HasPrefix(strings.TrimSpace(string(svg)), "<svg"), "%s.svg: an SVG drawing", file)
	key := "video/ws-demo/film01/" + s.unique(id) + ".svg"
	s.store.objects[key] = svg
	s.declared[key] = "image/svg+xml"
	el := videoapp.Element{ID: s.unique(id), Type: videoapp.ElementImage, Src: key, X: x, Y: y, W: w, H: h, Z: 20 + len(s.ir.Elements)}
	s.window(id, &el, from, to, fades)
	for _, f := range extra {
		f(&el)
	}
	s.ir.Elements = append(s.ir.Elements, el)
	return el
}

// Act II as the film has it. The film (buildFilm01) puts it on the stage with
// this, and the test that holds it to pixels builds the same thing with this
// — ONE definition of the act, so that what is verified IS what the film
// shows. (It was not, for a while: the film's call passed a frame number
// where the viewfinder takes a duration, the marks took 240 frames to close
// in instead of 24, and the test — which had its own, correct call — was
// green. The finished film is what showed it.)
//
// The stage is the caller's: the backdrop is the film's, not the act's.
func buildFilm01ActII(t *testing.T, s *film01Stage) {
	t.Helper()
	s.text("title-2", "量一量，冻起来", 60, 200, 960, 160, 96, 700, "#fff3d6", beatF(16), beatF(48), true, film01TitleLook)
	// the part stands in the main band until the cards come: it is frozen for
	// exactly that long (a node is as long as its package), 20 beats
	measured := loadFilm01Part(t, "char-z-measured")
	mx, my := film01Seat(measured)
	s.part(measured, mx, my, beatF(16), beatF(film01MeasuredGoneBeat))
	film01Viewfinder(t, s, measured, 16, 18, 20, film01MeasuredGoneBeat)
	s.caption("caption-2a", "它画到了哪？", 16, 24)
	s.caption("caption-2b", "量出来：留 6 像素余量", 24, 28)
	film01StampAtBeat(t, s, measured, 28, film01MeasuredGoneBeat)
	s.caption("caption-2c", "冻结成一个包，有了身份", 28, film01MeasuredGoneBeat)
	film01PutCards(s, 48)
	s.caption("caption-2d", "每个零件都是一个包", film01MeasuredGoneBeat+2, 48)
}

// film01Viewfinder puts the four corner marks on the stage around `part`
// (already seated): each appears at its corner of the canvas on beat `from`,
// travels to the corner of the part's box from beat `move` and arrives on
// beat `arrived`, and stays until beat `until`. Everything is in BEATS: a
// duration worked out by the caller is one more number that can be wrong.
func film01Viewfinder(t *testing.T, s *film01Stage, part film01Part, from, move, arrived, until int) {
	t.Helper()
	require.Greater(t, arrived, move, "the viewfinder must take time to close in")
	x, y := film01Seat(part)
	box := [4]float64{x, y, x + part.Viewport.Width, y + part.Viewport.Height}
	for name, at := range film01CornerAt {
		start, e := film01CornerStart[name], film01CornerEnd[name]
		startX, startY := start[0]-at[0], start[1]-at[1]
		endX, endY := box[e[0]]-at[0], box[e[1]]-at[1]
		s.svgImage("corner-"+name, "corner-"+name, startX, startY, film01CornerSize, film01CornerSize, beatF(from), beatF(until), true, func(el *videoapp.Element) {
			el.Animations = append(el.Animations, videoapp.ElementAnimation{
				ID: "corner-" + name + "-in", Type: "move", To: &videoapp.Point{X: endX, Y: endY},
				AtFrame: afIntPtr(s.at(beatF(move))), DurationFrames: beatF(arrived) - beatF(move), Easing: "power3.out",
			})
		})
	}
}

// The stamp: where it is put and how it comes down. It lands on the part's
// LOWER RIGHT corner, the way a stamp is put to a page — over the middle it
// hid the part's face, which is the thing the act is about (seen on the
// frames, not by any number).
//
// The drawing put up is stamp-ring.svg: the stamp cut down to a square round
// its ring (reports/film-01/make-stamp.mjs). It was drawn on the film's whole
// canvas, 1080x1920, with the ring in the middle; put in a square box, THAT is
// fitted by its taller side, and the ring came out 216 px in a 520 px box
// (measured — and the assertion that assumed otherwise is what caught it).
// The square cut fills its box both ways, so the side of the box is about the
// ring.
//
// The ring's share (below) is measure_scene's, which counts the glow's faint
// outer haze as ink; the pixel judge here counts a pixel only 40 levels away
// from the backdrop, which that haze does not reach — so the box it reads is
// about 20 px smaller on each side than side x share (measured: 470 against
// 512 in a 520 box). The assertion allows for that.
const (
	film01StampSide   = 400.0
	film01StampRing   = 870.0 / 884.0 // the ring's share of the cut's side (make-stamp.mjs)
	film01StampHaze   = 20.0          // the glow's haze on each side, ink to the tool and not to the judge
	film01StampFrom   = 1.6           // it starts at 1.6x its size...
	film01StampFrames = 12            // ...and is at rest 12 frames later, with a bounce
	// Where on the part the stamp lands, as a share of its box. It must be
	// clear of two things at once, and both are asserted in pixels below:
	// the viewfinder's corner marks and the part's face.
	//   (0.78, 0.80)  the ring's edge sat on the lower right mark, half its
	//                 L under the stamp (seen on the frames)
	//   (0.74, 0.52)  clear of the marks, but 98 px of the face's features
	//                 under the ring — "it shows the face" was what the
	//                 frames looked like; the pixels said otherwise
	//   (0.74, 0.58)  clear of both (the face 0 px, the nearest mark's L
	//                 135 px away), and the least move from where it was
	// The places were measured one frame each, not worked out: at this size
	// only a few places are clear of both, and smaller sizes read worse.
	film01StampAtX, film01StampAtY = 0.74, 0.58
)

// film01StampSeat is where the stamp's box goes: its centre at the point
// film01StampAt of the part's box.
func film01StampSeat(part film01Part) (x, y float64) {
	px, py := film01Seat(part)
	cx, cy := px+part.Viewport.Width*film01StampAtX, py+part.Viewport.Height*film01StampAtY
	return cx - film01StampSide/2, cy - film01StampSide/2
}

// film01StampAtBeat puts the stamp on the part's lower right corner: it comes
// down on beat `beat` and stays until beat `until`. In BEATS, like the rest
// of the act (see film01Viewfinder).
func film01StampAtBeat(t *testing.T, s *film01Stage, part film01Part, beat, until int) {
	t.Helper()
	x, y := film01StampSeat(part)
	s.svgImage("stamp", "stamp-ring", x, y, film01StampSide, film01StampSide, beatF(beat), beatF(until), false, func(e *videoapp.Element) {
		e.Animations = append(e.Animations, videoapp.ElementAnimation{
			ID: "stamp-down", Type: "scaleIn", FromValue: afF64Ptr(film01StampFrom), ToValue: afF64Ptr(1), AtFrame: afIntPtr(s.at(beatF(beat))), DurationFrames: film01StampFrames, Easing: "back.out",
		})
	})
}

// pxAdded: does `frame` paint something at this pixel that `blank` does not?
// "Paints" is the same 40 levels away as everywhere else here (animFar), so
// a faint glow laid over the backdrop does not count.
func pxAdded(frame, blank color.Color) bool {
	fr, fg, fb, _ := frame.RGBA()
	br, bg, bb, _ := blank.RGBA()
	return animFar(fr>>8, br>>8) || animFar(fg>>8, bg>>8) || animFar(fb>>8, bb>>8)
}

// paintNear counts the pixels within `radius` of the point (x, y) that differ
// from the backdrop frame: is a corner mark's glowing stroke there?
func paintNear(frame, backdrop image.Image, x, y, radius int) int {
	n := 0
	for yy := y - radius; yy <= y+radius; yy++ {
		for xx := x - radius; xx <= x+radius; xx++ {
			fr, fg, fb, _ := frame.At(xx, yy).RGBA()
			br, bg, bb, _ := backdrop.At(xx, yy).RGBA()
			if animFar(fr>>8, br>>8) || animFar(fg>>8, bg>>8) || animFar(fb>>8, bb>>8) {
				n++
			}
		}
	}
	return n
}

func TestFilm01_ActII_TheHostMoves(t *testing.T) {
	rt := newBeatRuntime(t)
	defer rt.Close()
	rend, err := rt.Renderer()
	require.NoError(t, err)

	// the window on act II: one frame before the act to its last frame
	from, to := beatF(16)-1, beatF(48)
	st := stage{Stage: struct{ Width, Height int }{film01W, film01H}, FPS: film01FPS, TotalFrames: to - from}
	part := loadFilm01Part(t, "char-z-measured")
	x, y := film01Seat(part)
	box := [4]float64{x, y, x + part.Viewport.Width, y + part.Viewport.Height}

	// act II as the film builds it — the film's own function, not a copy of
	// its calls: backdrop, part, viewfinder, stamp, title and captions
	act := newFilm01StageFrom(t, from, to-1)
	act.part(loadFilm01Part(t, "stage-act2w"), 0, 0, 0, 0)
	buildFilm01ActII(t, act)

	// (the last frame read is the one before the fades begin with which the
	// part, the viewfinder and the stamp go to make room for the cards. It
	// was the frame before they go — and on that frame the corner marks,
	// which fade out, had already faded to nothing: an element with a
	// fade-out has nothing left on the last frame of its window. The stamp
	// does not fade, and is there on both.)
	gone := beatF(film01MeasuredGoneBeat)
	frames := []int{beatF(16), beatF(18), beatF(19), beatF(20), beatF(24), beatF(28) - 1, beatF(28), beatF(28) + 6, beatF(28) + 12, gone - 7}
	own := make([]int, len(frames))
	for i, f := range frames {
		own[i] = f - from
	}

	// The controls are the SAME stage with something taken off it. They were
	// built by hand at first, with "the same things", and twice that was not
	// the same: once the control for the stamp lacked the four corner marks,
	// and once (when the act came to include its title and captions) it
	// lacked those — and what the stamp "added to the picture" came out as
	// the corner marks, then as the caption of the moment. A control built
	// by hand is a second copy of the thing under test.
	//
	// build(drop) builds the film's act again and leaves out the elements
	// whose id begins with one of the given prefixes.
	build := func(drop ...string) map[int]image.Image {
		s := newFilm01StageFrom(t, from, to-1)
		s.part(loadFilm01Part(t, "stage-act2w"), 0, 0, 0, 0)
		buildFilm01ActII(t, s)
		kept := []videoapp.Element{}
		for _, el := range s.ir.Elements {
			out := false
			for _, p := range drop {
				if strings.HasPrefix(el.ID, p) {
					out = true
					break
				}
			}
			if !out {
				kept = append(kept, el)
			}
		}
		s.ir.Elements = kept
		return renderFrames(t, rend, s.html(), st, own...)
	}
	bareFrames := build("corner-", "stamp") // no viewfinder, no stamp: the control for the corner marks
	noStampFrames := build("stamp")         // everything but the stamp: the control for the stamp

	actFrames := renderFrames(t, rend, act.html(), st, own...)

	// ---- the corners: at the canvas corners, then at the part's corners ----
	for name, start := range film01CornerStart {
		e := film01CornerEnd[name]
		sx, sy := int(start[0]), int(start[1])
		ex, ey := int(box[e[0]]), int(box[e[1]])
		before := paintNear(actFrames[own[0]], bareFrames[own[0]], sx, sy, 14)
		early := paintNear(actFrames[own[0]], bareFrames[own[0]], ex, ey, 14)
		after := paintNear(actFrames[own[3]], bareFrames[own[3]], ex, ey, 14)
		gone := paintNear(actFrames[own[3]], bareFrames[own[3]], sx, sy, 14)
		t.Logf("%s: canvas corner (%d,%d) before %d px / after %d px    part corner (%d,%d) before %d px / after %d px",
			name, sx, sy, before, gone, ex, ey, early, after)
		require.Greaterf(t, before, 150, "%s: its stroke is at the canvas corner on frame %d", name, frames[0])
		require.Lessf(t, early, 20, "%s: nothing at the part's corner before it moves (frame %d)", name, frames[0])
		require.Greaterf(t, after, 150, "%s: its stroke is at the part's corner on frame %d", name, frames[3])
		require.Lessf(t, gone, 20, "%s: gone from the canvas corner on frame %d", name, frames[3])
		// and it stays: beat 24, and until the marks fade to make room. (That
		// they are gone after is the cards' test's to say: it reads the frame
		// they go on.)
		for _, i := range []int{4, 9} {
			require.Greaterf(t, paintNear(actFrames[own[i]], bareFrames[own[i]], ex, ey, 14), 150, "%s: still at the part's corner on frame %d", name, frames[i])
		}
	}

	// ---- the corners have STOPPED when they arrive ----
	// "It is at the part's corner on frame X" is also true of a mark that is
	// still travelling whenever X is late enough — and "still there on frame
	// Y" of one that arrives early and drifts. Neither is the film. The film
	// has marks that arrive ON beat 20 and then do not move again, so two
	// frames AFTER that are compared in each mark's own box: the box must be
	// pixel for pixel the same (the stamp is not up yet, the caption of the
	// moment is not in these boxes).
	arrived := []int{beatF(20) + 1, beatF(20) + 2}
	arrivedOwn := []int{arrived[0] - from, arrived[1] - from}
	arrivedFrames := renderFrames(t, rend, act.html(), st, arrivedOwn...)
	for name, e := range film01CornerEnd {
		at := film01CornerAt[name]
		cx, cy := int(box[e[0]]), int(box[e[1]])
		r := region{cx - int(at[0]) - 8, cy - int(at[1]) - 8, cx - int(at[0]) + int(film01CornerSize) + 8, cy - int(at[1]) + int(film01CornerSize) + 8}
		d := boxDifference(arrivedFrames[arrivedOwn[0]], arrivedFrames[arrivedOwn[1]], r)
		require.Zerof(t, d, "%s: its box is the same on frames %d and %d — it has arrived and stopped (mean difference %.3f)", name, arrived[0], arrived[1], d)
	}

	// ---- the stamp: absent, then film01StampFrom x, then its own size ----
	// What is measured is the box of what the stamp ADDS to the picture: the
	// act against the same stage without it. What "its own size" and "its
	// place" are, is read off the frame where it has come to rest (frame
	// 348), not assumed; the frame it lands on (336) is held to
	// film01StampFrom x that size about the same centre. (With the stamp over
	// the middle of the canvas at 2.2x the ring ran off both sides and only
	// the height could be compared; on the part's corner at 1.6x it fits, so
	// both are.)
	_, _, _, _, painted := animBox(actFrames[own[5]], noStampFrames[own[5]], film01W, film01H)
	require.Falsef(t, painted, "frame %d: the stamp is not there before its beat", frames[5])
	rx0, ry0, rx1, ry1, ok := animBox(actFrames[own[8]], noStampFrames[own[8]], film01W, film01H)
	require.True(t, ok, "frame %d: the stamp has come to rest", frames[8])
	t.Logf("frame %d: the stamp at rest paints x %d..%d, y %d..%d  (%d x %d)", frames[8], rx0, rx1-1, ry0, ry1-1, rx1-rx0, ry1-ry0)
	for _, i := range []int{5, 6, 7, 8, 9} { // frame 335, 336, 342, 348, 480
		x0, y0, x1, y1, ok := animBox(actFrames[own[i]], noStampFrames[own[i]], film01W, film01H)
		if !ok {
			t.Logf("frame %d: the stamp paints nothing", frames[i])
			continue
		}
		t.Logf("frame %d: the stamp paints x %d..%d, y %d..%d  (%d x %d)", frames[i], x0, x1-1, y0, y1-1, x1-x0, y1-y0)
	}
	// at rest: a ring as wide as it is tall, about the side of its box times
	// the ring's share of the cut
	require.InDeltaf(t, float64(ry1-ry0), float64(rx1-rx0), 6, "frame %d: the stamp is round", frames[8])
	require.InDeltaf(t, (film01StampSide-2*film01StampHaze)*film01StampRing, float64(ry1-ry0), 12, "frame %d: the stamp at rest is the ring of its box", frames[8])
	lx0, ly0, lx1, ly1, _ := animBox(actFrames[own[6]], noStampFrames[own[6]], film01W, film01H)
	for _, g := range []struct {
		what         string
		landed, rest float64
	}{
		{"height", float64(ly1 - ly0), float64(ry1 - ry0)},
		{"width", float64(lx1 - lx0), float64(rx1 - rx0)},
	} {
		require.InDeltaf(t, film01StampFrom, g.landed/g.rest, 0.06, "frame %d: the stamp lands at %.1fx its %s (%.0f px landed, %.0f px at rest)", frames[6], film01StampFrom, g.what, g.landed, g.rest)
	}
	require.InDeltaf(t, float64(ry0+ry1)/2, float64(ly0+ly1)/2, 6, "frame %d: it comes down about its own centre (y)", frames[6])
	require.InDeltaf(t, float64(rx0+rx1)/2, float64(lx0+lx1)/2, 6, "frame %d: it comes down about its own centre (x)", frames[6])
	// and it is NOT over the part's face. The face is on the slanted bar (the
	// two eyes, the nose and the two cheeks); over the middle of the part the
	// stamp hid it (seen, in the round before last). Where the face is, is
	// read off the frozen drawing (film01FaceBox), and the check is made in
	// pixels, so that it says exactly the thing: no pixel where the stamp
	// draws is a pixel where the face is drawn.
	//
	// What is compared, each against the bare backdrop: the stamp's ink is
	// what a stage holding the stamp (and the backdrop) paints; the FACE is
	// what the part's features paint — a drawing of just the features (the
	// two eyes, the nose, the two cheeks of char-z), put exactly where and
	// how big the part is (reports/film-01/make-face.mjs). Not a box round
	// them: a box holds the blank bar between them too (measured, with the
	// stamp beside the face: 1782 px inside the face's box under the ring,
	// and not one of them a feature).
	//
	// "Paints" is 40 levels away from the backdrop (animFar), so what this
	// does NOT see is the stamp's faint glow lying over the face — only its
	// ring, fill and lettering. The glow is looked for on the frames
	// (FILM01_LOOK).
	alone := func(put func(s *film01Stage)) image.Image {
		s := newFilm01StageFrom(t, from, to-1)
		s.part(loadFilm01Part(t, "stage-act2w"), 0, 0, 0, 0)
		if put != nil {
			put(s)
		}
		return renderFrames(t, rend, s.html(), st, own[8])[own[8]]
	}
	blankFrame := alone(nil)
	// each alone on the backdrop, over the beats it is up in the act
	up := [2]int{beatF(16), beatF(film01MeasuredGoneBeat)}
	stampFrame := alone(func(s *film01Stage) { film01StampAtBeat(t, s, part, 28, film01MeasuredGoneBeat) })
	faceFrame := alone(func(s *film01Stage) {
		// the part's own box: where the part sits and how big it is shown
		s.svgImage("face", "char-z-face", x, y, part.Viewport.Width, part.Viewport.Height, up[0], up[1], false)
	})
	partFrame := alone(func(s *film01Stage) { s.part(part, x, y, up[0], up[1]) })

	facePx, stampPx, onFace, offThePart := 0, 0, 0, 0
	for yy := 0; yy < film01H; yy++ {
		for xx := 0; xx < film01W; xx++ {
			isFace := pxAdded(faceFrame.At(xx, yy), blankFrame.At(xx, yy))
			isStamp := pxAdded(stampFrame.At(xx, yy), blankFrame.At(xx, yy))
			if isFace {
				facePx++
				if !pxAdded(partFrame.At(xx, yy), blankFrame.At(xx, yy)) {
					offThePart++ // the face drawing is not where the part is: the count below would mean nothing
				}
				if isStamp {
					onFace++
				}
			}
			if isStamp {
				stampPx++
			}
		}
	}
	t.Logf("the face's features: %d px; the stamp's ink: %d px; of the face under the stamp: %d px; face px not on the part (must be 0): %d px", facePx, stampPx, onFace, offThePart)
	require.Greaterf(t, facePx, 400, "the face drawing must paint the features")
	require.Zerof(t, offThePart, "every pixel of the face drawing must be on a pixel of the part — else it is not where the part is")
	require.Zerof(t, onFace, "frame %d: no pixel of the face's features is under the stamp's ink", frames[8])
	// at rest it stays
	for _, i := range []int{8, 9} {
		x0, y0, x1, y1, _ := animBox(actFrames[own[i]], noStampFrames[own[i]], film01W, film01H)
		require.Equalf(t, [4]int{rx0, ry0, rx1, ry1}, [4]int{x0, y0, x1, y1}, "frame %d: the stamp at rest is where it came to rest", frames[i])
	}
	// ---- and it covers no corner mark ----
	// In each mark's own box the picture must be pixel for pixel what it is
	// without the stamp — its glow included, which reaches further than its
	// stroke. (It did cover one: at (0.78, 0.80) of the part the ring's edge
	// sat on the lower right mark, and half its L was under the stamp.)
	for name, e := range film01CornerEnd {
		at := film01CornerAt[name]
		cx, cy := int(box[e[0]]), int(box[e[1]])
		r := region{cx - int(at[0]) - 8, cy - int(at[1]) - 8, cx - int(at[0]) + int(film01CornerSize) + 8, cy - int(at[1]) + int(film01CornerSize) + 8}
		for _, i := range []int{8, 9} {
			d := boxDifference(actFrames[own[i]], noStampFrames[own[i]], r)
			require.Zerof(t, d, "%s: the stamp leaves its mark alone on frame %d (mean difference %.3f in the mark's box)", name, frames[i], d)
		}
	}

	// ---- the act as a viewer gets it: frames written out to be LOOKED at ----
	// Numbers say where things are; whether the act reads is seen. Written
	// when FILM01_LOOK is set (the look is a judgement, not an assertion).
	if os.Getenv("FILM01_LOOK") != "" {
		dir := filepath.Join(film01Root, "look")
		require.NoError(t, os.MkdirAll(dir, 0o755))
		for i, f := range frames {
			file, err := os.Create(filepath.Join(dir, "act2-F"+strconv.Itoa(f)+".png"))
			require.NoError(t, err)
			require.NoError(t, png.Encode(file, actFrames[own[i]]))
			require.NoError(t, file.Close())
		}
		t.Logf("frames written to %s", dir)
	}
}
