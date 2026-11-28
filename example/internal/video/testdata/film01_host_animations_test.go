//go:build capx

package l1

// How the host's animations on ORDINARY elements move, measured against
// answers worked out by hand. Every rule here is one the film relies on when
// the HOST moves a drawing (the viewfinder closing in, the stamp coming
// down); each was read from the page (timeline-builder.js) and then held to
// pixels before it was used.
//
// The judge is the box of the pixels that differ from an empty stage
// (box against `empty`), and it is calibrated first: on a scene with no
// animation at all it must report the element where the element is.
//
// One element on the stage at a time, and every animation uses the LINEAR
// easing so that the answer at any frame can be worked out by hand:
//
//	move      To is an ABSOLUTE canvas position: x = x0 + (x1 - x0) * p
//	scaleIn   about the element's centre (its own origin if it states one):
//	          the box grows from the centre, s = from + (to - from) * p
//	resize    the top-left corner stays: w and h go from `from` to `to`
//
// and p = (frame - at) / duration, clamped to [0, 1].

import (
	"image"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
	videoapp "myproduct/internal/video/app"
)

const (
	animW, animH    = 1000, 1000
	animTotal       = 61
	animA, animB    = 300.0, 400.0 // the element's box: x 300..500, y 400..500
	animC, animD    = 500.0, 500.0
	animTolerancePx = 2.0
)

// animBox is the box [x0,x1) x [y0,y1) of the pixels of img that differ from
// the empty stage by MORE THAN 40 LEVELS on some channel (animFar). ok=false:
// nothing was painted.
//
// It is for a bright thing on an empty stage — the cards and the corner marks
// these tests were written for — where 40 is well under the thing and well
// above the noise. It is NOT a general "where does it paint": a dark thing on
// a dark backdrop is under 40 on every channel and is left out of the box.
// That happened on act IV — the top bar's end and the antenna of char-z, dark
// green, stood on a lighter part of the backdrop and were inside the box, and
// at the top of the jump, 90 px higher on a darker part, they were outside it:
// the same picture read as a character that had risen 68 px at its top edge
// and 90 at its bottom. Where everything a thing paints is wanted, whatever
// its colour, use inkBox.
func animBox(img, empty image.Image, w, h int) (x0, y0, x1, y1 int, ok bool) {
	return boxWhere(img, empty, w, h, animFar)
}

// inkBox is the box of the pixels of img that differ from the empty stage by
// more than compositing rounding (channelDiff > 2 — the same test
// pixelsDifferingOutside counts by): everything a thing paints, dark on dark
// included. ok=false: nothing was painted.
func inkBox(img, empty image.Image, w, h int) (x0, y0, x1, y1 int, ok bool) {
	return boxWhere(img, empty, w, h, func(a, b uint32) bool {
		return channelDiff(a, b) > 2
	})
}

// boxWhere: the tight box of the pixels where img and empty are "far apart"
// as far asks on some channel.
func boxWhere(img, empty image.Image, w, h int, far func(a, b uint32) bool) (x0, y0, x1, y1 int, ok bool) {
	minX, minY, maxX, maxY := 1<<30, 1<<30, -1, -1
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			ar, ag, ab, _ := img.At(x, y).RGBA()
			br, bg, bb, _ := empty.At(x, y).RGBA()
			if far(ar>>8, br>>8) || far(ag>>8, bg>>8) || far(ab>>8, bb>>8) {
				minX, minY = min(minX, x), min(minY, y)
				maxX, maxY = max(maxX, x), max(maxY, y)
			}
		}
	}
	if maxX < 0 {
		return 0, 0, 0, 0, false
	}
	return minX, minY, maxX + 1, maxY + 1, true
}

// animFar: two 8-bit levels further apart than 40. (Its comment used to say
// "further apart than compositing rounding", which is what inkBox asks.)
func animFar(a, b uint32) bool {
	d := int(a) - int(b)
	return d > 40 || d < -40
}

func animPoint(x, y float64) *videoapp.Point { return &videoapp.Point{X: x, Y: y} }

// animShape is a red rectangle at (x, y) sized w x h, with no window (up for
// the whole page), carrying anims.
func animShape(x, y, w, h float64, anims ...videoapp.ElementAnimation) videoapp.Element {
	return videoapp.Element{ID: "a", Type: videoapp.ElementShape, X: x, Y: y, W: w, H: h, Color: "#ff3020", Animations: anims}
}

func TestFilm01_HostAnimationsOnOrdinaryElements(t *testing.T) {
	rt := newBeatRuntime(t)
	defer rt.Close()
	rend, err := rt.Renderer()
	require.NoError(t, err)
	st := stage{Stage: struct{ Width, Height int }{animW, animH}, FPS: film01FPS, TotalFrames: animTotal}
	page := func(t *testing.T, els ...videoapp.Element) []byte {
		t.Helper()
		ir := &videoapp.IR{
			SchemaVersion: videoapp.IRSchemaVersion,
			Meta:          videoapp.Meta{FPS: film01FPS, Width: animW, Height: animH, DurationSec: float64(animTotal) / film01FPS},
			Elements:      els,
		}
		require.NoError(t, videoapp.Validate(ir))
		html, err := videoapp.NewProjector(videoapp.DataURIResolver{}).HTML(t.Context(), ir, "")
		require.NoError(t, err)
		return html
	}
	empty := renderFrames(t, rend, page(t), st, 0)[0]

	type answer func(frame int) (x0, y0, x1, y1 float64, visible bool)
	const (
		w, h   = animC - animA, animD - animB // 200 x 100
		cx, cy = (animA + animC) / 2, (animB + animD) / 2
	)
	// scaled: the element's box at scale s about its centre
	scaled := func(s float64) (float64, float64, float64, float64) {
		return cx - w/2*s, cy - h/2*s, cx + w/2*s, cy + h/2*s
	}
	at := func(x0, y0, x1, y1 float64) answer {
		return func(int) (float64, float64, float64, float64, bool) { return x0, y0, x1, y1, true }
	}
	// progress at a frame for an animation that starts at `start` and lasts `dur`
	progress := func(start, dur int) func(int) float64 {
		return func(fr int) float64 { return min(max(float64(fr-start)/float64(dur), 0), 1) }
	}

	cases := []struct {
		name   string
		el     videoapp.Element
		frames []int
		want   answer
	}{
		// ---- calibration: no animation ----
		{"still: the box is the element's box", animShape(animA, animB, w, h), []int{0, 30, 60}, at(animA, animB, animC, animD)},

		// ---- move, from frame 0 ----
		{"move: absolute position, linear", animShape(animA, animB, w, h,
			videoapp.ElementAnimation{ID: "m", Type: "move", To: animPoint(700, animB), AtFrame: afIntPtr(0), DurationFrames: 30, Easing: "linear"}),
			[]int{0, 15, 30, 60},
			func(fr int) (float64, float64, float64, float64, bool) {
				p := progress(0, 30)(fr)
				return animA + 400*p, animB, animA + 400*p + w, animD, true
			}},
		// ---- move, starting LATER: until it starts the element sits still ----
		{"move starting at frame 20: still before it starts", animShape(animA, animB, w, h,
			videoapp.ElementAnimation{ID: "m", Type: "move", To: animPoint(700, animB), AtFrame: afIntPtr(20), DurationFrames: 20, Easing: "linear"}),
			[]int{0, 10, 19, 20, 30, 40, 60},
			func(fr int) (float64, float64, float64, float64, bool) {
				p := progress(20, 20)(fr)
				return animA + 400*p, animB, animA + 400*p + w, animD, true
			}},

		// ---- scaleIn: the default is 0 -> 1, about the centre ----
		{"scaleIn: 0 -> 1 about the centre", animShape(animA, animB, w, h,
			videoapp.ElementAnimation{ID: "s", Type: "scaleIn", AtFrame: afIntPtr(0), DurationFrames: 30, Easing: "linear"}),
			[]int{0, 15, 30, 60},
			func(fr int) (float64, float64, float64, float64, bool) {
				p := progress(0, 30)(fr)
				x0, y0, x1, y1 := scaled(p)
				return x0, y0, x1, y1, p > 0.05
			}},
		// ---- scaleIn from ABOVE 1: a stamp coming down ----
		{"scaleIn: 2.2 -> 1 (a stamp coming down)", animShape(animA, animB, w, h,
			videoapp.ElementAnimation{ID: "s", Type: "scaleIn", FromValue: afF64Ptr(2.2), ToValue: afF64Ptr(1), AtFrame: afIntPtr(0), DurationFrames: 12, Easing: "linear"}),
			[]int{0, 6, 12, 60},
			func(fr int) (float64, float64, float64, float64, bool) {
				x0, y0, x1, y1 := scaled(2.2 - 1.2*progress(0, 12)(fr))
				return x0, y0, x1, y1, true
			}},
		// ---- scaleIn about a corner the element names ----
		{"scaleIn: about the top-left corner", func() videoapp.Element {
			el := animShape(animA, animB, w, h, videoapp.ElementAnimation{ID: "s", Type: "scaleIn", AtFrame: afIntPtr(0), DurationFrames: 30, Easing: "linear"})
			el.TransformOrigin = "top left"
			return el
		}(),
			[]int{0, 15, 30, 60},
			func(fr int) (float64, float64, float64, float64, bool) {
				p := progress(0, 30)(fr)
				return animA, animB, animA + w*p, animB + h*p, p > 0.05
			}},

		// ---- resize: the top-left stays, w and h go from `from` to `to` ----
		{"resize: 600x600 -> 200x100, top-left fixed", animShape(animA, animB, w, h,
			videoapp.ElementAnimation{ID: "r", Type: "resize", From: animPoint(600, 600), To: animPoint(w, h), AtFrame: afIntPtr(0), DurationFrames: 30, Easing: "linear"}),
			[]int{0, 15, 30, 60},
			func(fr int) (float64, float64, float64, float64, bool) {
				p := progress(0, 30)(fr)
				return animA, animB, animA + 600 - 400*p, animB + 600 - 500*p, true
			}},
		{"resize starting at frame 20: its own size until it starts", animShape(animA, animB, w, h,
			videoapp.ElementAnimation{ID: "r", Type: "resize", From: animPoint(600, 600), To: animPoint(w, h), AtFrame: afIntPtr(20), DurationFrames: 20, Easing: "linear"}),
			[]int{0, 10, 19, 20, 30, 40, 60},
			func(fr int) (float64, float64, float64, float64, bool) {
				if fr < 20 {
					return animA, animB, animC, animD, true
				}
				p := progress(20, 20)(fr)
				return animA, animB, animA + 600 - 400*p, animB + 600 - 500*p, true
			}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			frames := renderFrames(t, rend, page(t, tc.el), st, tc.frames...)
			for _, fr := range tc.frames {
				x0, y0, x1, y1, ok := animBox(frames[fr], empty, animW, animH)
				wx0, wy0, wx1, wy1, visible := tc.want(fr)
				require.Equal(t, visible, ok, "frame %d: painted", fr)
				if !ok {
					continue
				}
				for _, g := range [][2]float64{{float64(x0), wx0}, {float64(y0), wy0}, {float64(x1), wx1}, {float64(y1), wy1}} {
					require.InDeltaf(t, g[1], g[0], animTolerancePx, "frame %d: box %d,%d - %d,%d, want %.0f,%.0f - %.0f,%.0f", fr, x0, y0, x1, y1, wx0, wy0, wx1, wy1)
				}
			}
		})
	}
}

// A drawing put on the stage with the stage's own image() — the way the film
// puts up a drawing the HOST has to move — is where it is put and moves as
// its animation says. The drawing is the film's stamp (a ring with a glow, so
// its box is read against the bare stage, not the empty page).
//
// The stamp's scene.svg is a whole 1080x1920 canvas with the ring in the
// middle of it; put in a smaller element box it is fitted inside (contain),
// so where the ring lands is MEASURED here first (the still frame), and the
// coming-down is held to that measured place.
func TestFilm01_ImageOnTheStage_MovesAsTold(t *testing.T) {
	rt := newBeatRuntime(t)
	defer rt.Close()
	rend, err := rt.Renderer()
	require.NoError(t, err)
	st := stage{Stage: struct{ Width, Height int }{film01W, film01H}, FPS: film01FPS, TotalFrames: 120}

	// the stamp alone, still, at a known place: where does it paint?
	bare := newFilm01StageFrom(t, 0, 120)
	bareFrames := renderFrames(t, rend, bare.html(), st, 0)
	only := newFilm01StageFrom(t, 0, 120)
	only.image("stamp", "stamp-act2", 240, 760, 600, 400, 0, 0, false)
	still := renderFrames(t, rend, only.html(), st, 0)[0]
	x0, y0, x1, y1, ok := animBox(still, bareFrames[0], film01W, film01H)
	require.True(t, ok, "the stamp must paint")
	cx, cy := float64(x0+x1)/2, float64(y0+y1)/2
	// the element box is 240..840 x 760..1160 and its centre is 540, 960: the
	// ring is in the middle of its canvas, so it must land about there
	require.InDelta(t, 540, cx, 6, "the ring is centred in the element box: x")
	require.InDelta(t, 960, cy, 6, "the ring is centred in the element box: y")
	t.Logf("stamp still in the box 240,760 600x400: paints x %d..%d, y %d..%d (%d x %d)", x0, x1-1, y0, y1-1, x1-x0, y1-y0)

	// the same stamp, coming down from 2.2x to 1 over 12 frames from frame 30
	moved := newFilm01StageFrom(t, 0, 120)
	moved.image("stamp", "stamp-act2", 240, 760, 600, 400, 0, 0, false, func(e *videoapp.Element) {
		e.Animations = append(e.Animations, videoapp.ElementAnimation{ID: "stamp-down", Type: "scaleIn", FromValue: afF64Ptr(2.2), ToValue: afF64Ptr(1), AtFrame: afIntPtr(30), DurationFrames: 12, Easing: "linear"})
	})
	frames := renderFrames(t, rend, moved.html(), st, 0, 29, 30, 36, 42, 60)
	for _, fr := range []int{0, 29} {
		require.Equal(t, 0, pixelsDifferingOutside(frames[fr], still, region{-1, -1, -1, -1}), "frame %d: before it starts the stamp must sit still", fr)
	}
	ew, eh := float64(x1-x0), float64(y1-y0)
	for _, tc := range []struct {
		frame int
		scale float64
	}{{30, 2.2}, {36, 1.6}, {42, 1}, {60, 1}} {
		bx0, by0, bx1, by1, _ := animBox(frames[tc.frame], bareFrames[0], film01W, film01H)
		for _, g := range [][2]float64{{cx - ew/2*tc.scale, float64(bx0)}, {cy - eh/2*tc.scale, float64(by0)}, {cx + ew/2*tc.scale, float64(bx1)}, {cy + eh/2*tc.scale, float64(by1)}} {
			require.InDeltaf(t, g[0], g[1], 4, "frame %d: the stamp's box at scale %.1f (box %d,%d - %d,%d)", tc.frame, tc.scale, bx0, by0, bx1, by1)
		}
		t.Logf("frame %2d: scale %.1f  box %d,%d - %d,%d", tc.frame, tc.scale, bx0, by0, bx1, by1)
	}
}

// tilt: what a card does to turn over. The builder's comment says #canvas
// carries a perspective and that past a few degrees a tilt "shears visibly";
// the page's style sets no perspective at all. What the host DOES, measured
// on a card whose left half is red and whose right half is blue, tilted
// about its vertical axis (rotationY):
//
//	there is NO perspective: the width of what it paints is the card's
//	  width x |cos(angle)| at every angle asked for (0, 30, 45, 60, 75, 89);
//	at 90° it paints nothing at all — a card turned edge-on is a line of
//	  zero width, which is exactly what turning over needs;
//	past 90° it is the SAME image seen through: the red, which is on the
//	  left on the front, is on the right. Nothing hides the back and nothing
//	  swaps the picture — so a card with two faces is two elements, the front
//	  turning to 90° and the back turning from it.
//
// One element, the linear easing over one frame, read on the frame after:
// the angle there is the one asked for.
func TestFilm01_HostTilt_IsOrthographic(t *testing.T) {
	rt := newBeatRuntime(t)
	defer rt.Close()
	rend, err := rt.Renderer()
	require.NoError(t, err)
	// two frames long: the host walks a page from its first frame to its last
	st := stage{Stage: struct{ Width, Height int }{animW, animH}, FPS: film01FPS, TotalFrames: 2}
	const cw, ch = 600.0, 400.0
	x, y := (animW-cw)/2, (animH-ch)/2

	project := func(els ...videoapp.Element) map[int]image.Image {
		ir := &videoapp.IR{
			SchemaVersion: videoapp.IRSchemaVersion,
			Meta:          videoapp.Meta{FPS: film01FPS, Width: animW, Height: animH, DurationSec: 2.0 / film01FPS},
			Elements:      els,
		}
		require.NoError(t, videoapp.Validate(ir))
		html, err := videoapp.NewProjector(videoapp.DataURIResolver{}).HTML(t.Context(), ir, "")
		require.NoError(t, err)
		return renderFrames(t, rend, html, st, 0, 1)
	}
	card := func(anims ...videoapp.ElementAnimation) videoapp.Element {
		return videoapp.Element{ID: "card", Type: videoapp.ElementShape, X: x, Y: y, W: cw, H: ch, Color: "#ff3020", Animations: anims}
	}
	// the empty stage holds NO element (a first version took frame 0 of the
	// card's own page for it, and read the card against itself)
	empty := project()[0]

	for _, tc := range []struct {
		angle int
		width float64 // -1: nothing must be painted
	}{
		{0, 600}, {30, 520}, {45, 424}, {60, 300}, {75, 156}, {89, 10}, {90, -1}, {91, 10}, {105, 156}, {120, 300}, {135, 424}, {150, 520}, {180, 600},
	} {
		frames := project(card(videoapp.ElementAnimation{
			ID: "tilt", Type: "tilt", From: animPoint(0, 0), To: animPoint(0, float64(tc.angle)), AtFrame: afIntPtr(0), DurationFrames: 1, Easing: "linear",
		}))
		// the calibration: before the tilt the card is the card — where it was
		// put, as wide as it was made (the expected box is worked out from x, y
		// and the card's size, not written out: a hand-written one had 300 for
		// 200, a number copied from another test)
		x0, y0, x1, y1, ok := animBox(frames[0], empty, animW, animH)
		require.True(t, ok)
		require.Equal(t, [4]int{int(x), int(y), int(x + cw), int(y + ch)}, [4]int{x0, y0, x1, y1}, "before the tilt the card is where it was put, %.0f x %.0f", cw, ch)

		x0, y0, x1, y1, ok = animBox(frames[1], empty, animW, animH)
		if tc.width < 0 {
			require.Falsef(t, ok, "at %d° the card paints nothing (box %d,%d - %d,%d)", tc.angle, x0, y0, x1, y1)
			continue
		}
		require.Truef(t, ok, "at %d° the card paints", tc.angle)
		require.InDeltaf(t, tc.width, float64(x1-x0), 2, "at %d°: the width is 600 x |cos| — there is no perspective (box %d..%d)", tc.angle, x0, x1-1)
		require.InDeltaf(t, ch, float64(y1-y0), 2, "at %d°: the height does not change (box %d..%d)", tc.angle, y0, y1-1)
		require.InDeltaf(t, x+cw/2, float64(x0+x1)/2, 2, "at %d°: it turns about its own centre", tc.angle)
	}
}

// tilt past 90° shows the back of the picture: the same image, mirrored. A
// card whose left half is red and whose right half is blue is turned about
// its vertical axis; on the frame after the tilt the red is on the left up
// to 90° and on the right from 91° on.
func TestFilm01_HostTilt_Past90ShowsTheBack(t *testing.T) {
	rt := newBeatRuntime(t)
	defer rt.Close()
	rend, err := rt.Renderer()
	require.NoError(t, err)
	// the film's own stage size: the backdrop package the stage puts up is
	// the film's, 1080 x 1920, so the page is that too
	st := stage{Stage: struct{ Width, Height int }{film01W, film01H}, FPS: film01FPS, TotalFrames: 2}
	const cw, ch = 600.0, 400.0
	x, y := (film01W-cw)/2, (film01H-ch)/2
	// the card's drawing, left half red, right half blue, written where the
	// stage reads drawings from and taken away after the test
	svg := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 600 400" width="600" height="400">` +
		`<rect x="0" y="0" width="300" height="400" fill="#ff3020"/>` +
		`<rect x="300" y="0" width="300" height="400" fill="#2050ff"/></svg>`
	file := filepath.Join("D:/code/tovideo/reports/film-01/parts/svg", "probe-card.svg")
	require.NoError(t, os.WriteFile(file, []byte(svg), 0o644))
	t.Cleanup(func() { _ = os.Remove(file) })

	// the mean x of the card's red pixels and of its blue ones. Red is "well
	// more red than blue", blue the reverse — and nothing else: a test on
	// the green channel was added when this was rewritten (the blue is
	// #2050ff, whose green is exactly 0x50) and it counted no blue at all.
	meanX := func(frame image.Image) (red, blue float64) {
		var rs, bs, rn, bn float64
		for yy := int(y); yy < int(y+ch); yy++ {
			for xx := int(x); xx < int(x+cw); xx++ {
				r, _, b, _ := frame.At(xx, yy).RGBA()
				rr, bb := int(r>>8), int(b>>8)
				switch {
				case rr-bb > 60:
					rs, rn = rs+float64(xx), rn+1
				case bb-rr > 60:
					bs, bn = bs+float64(xx), bn+1
				}
			}
		}
		require.Positivef(t, rn, "the card paints red (%.0f px)", rn)
		require.Positivef(t, bn, "the card paints blue (%.0f px)", bn)
		return rs / rn, bs / bn
	}
	for _, tc := range []struct {
		angle int
		back  bool
	}{{0, false}, {45, false}, {89, false}, {91, true}, {135, true}, {180, true}} {
		s := newFilm01StageFrom(t, 0, 2)
		s.part(loadFilm01Part(t, "stage-tiny"), 0, 0, 0, 0)
		s.svgImage("card", "probe-card", x, y, cw, ch, 0, 0, false, func(e *videoapp.Element) {
			e.Animations = append(e.Animations, videoapp.ElementAnimation{
				ID: "tilt", Type: "tilt", From: animPoint(0, 0), To: animPoint(0, float64(tc.angle)), AtFrame: afIntPtr(0), DurationFrames: 1, Easing: "linear",
			})
		})
		frame := renderFrames(t, rend, s.html(), st, 1)[1]
		red, blue := meanX(frame)
		t.Logf("at %3d°: red is centred on x %.0f, blue on x %.0f", tc.angle, red, blue)
		if tc.back {
			require.Greaterf(t, red, blue, "at %d° the red is on the RIGHT: the back of the picture", tc.angle)
		} else {
			require.Lessf(t, red, blue, "at %d° the red is on the left: the front", tc.angle)
		}
	}
}
