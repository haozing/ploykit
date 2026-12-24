//go:build capx

package l1

// Film 01, act II, the cards: after the stamp has come down the part has an
// identity — and so has every part. Three identity cards come up, one for
// each part, and the first of them is turned over.
//
//	beat 30..33  frame 360..407  the hash of the measured part, four groups,
//	                            one on each beat, under the part
//	beat 36      frame 432      the part, the viewfinder, the stamp and the
//	                            hash go (they have said what they had to say)
//	beat 37      frame 444      the first card flies up from below the frame
//	                            into the first of three seats (8 frames)
//	beat 39      frame 468      it turns over: its front to 90° (6 frames —
//	                            edge-on it paints nothing), and its back from
//	                            90° on the frame after (6 frames)
//	beat 41      frame 492      it turns back: its back to 90°, and its front
//	                            from 90° on the frame after (6 frames each)
//	beat 44      frame 528      the second card flies up
//	beat 46      frame 552      the third card flies up
//
// A CARD on the stage is three elements the host places, not one: the card's
// front (its ground and what it says — one drawing), the part's own drawing
// beside it (the package's scene.svg, as an image), and the card's back (a
// light ground: the other side is plainly the other side). To turn over, the
// front and the drawing tilt to 90° about the card's vertical axis and the
// back tilts from 90° to 0: past 90° the host shows the same picture seen
// through (measured in TestFilm01_HostTilt_Past90ShowsTheBack), so a card
// with two faces is two elements, and nothing else will do. There is no
// perspective either (TestFilm01_HostTilt_IsOrthographic): a card turning is
// a card flattening to a line and opening again.
//
// Everything a card says was read off the part's package when the drawings
// were made (reports/film-01/make-cards.mjs) — the name, the first twelve
// characters of the bundle hash, the viewport, the frame count — and the
// viewport is read here again off the same manifest, to place the drawing:
// the card cannot say one thing and show another.

import (
	"strconv"

	videoapp "myproduct/internal/video/app"
)

// The cards, in the order they come up: the part, its seat (0 at the top)
// and the beat it flies up on. The first is the part the act measured.
var film01Cards = []struct {
	part string
	seat int
	beat int
}{
	{"char-z-measured", 0, 37},
	{"char-k", 1, 44},
	{"char-c", 2, 46},
}

// The first card is the one that turns over: on these beats.
const film01CardTurnOverBeat, film01CardTurnBackBeat = 39, 41

const (
	// the card's box on the stage, and where the three of them sit
	film01CardW, film01CardH = 900.0, 170.0
	film01CardX              = (film01W - film01CardW) / 2
	// the column is centred between the title (its band ends at y 360) and
	// the captions (their band begins at y 1512). It was at y 520, and the
	// lower half of the frame stood empty under it (seen on the frames)
	film01CardGap = 30.0
	// the part's drawing on the card: this tall, this far in from the card's
	// left edge (make-cards.mjs leaves it that room)
	film01CardDrawingH = 130.0
	film01CardDrawingX = 28.0

	film01CardFlyFrames = 8 // a card flies up from below the frame in this many frames
	film01CardTurn      = 6 // half a turn: edge-on in this many frames, back from it in as many

	// the hash under the part: four groups, this wide and this far apart,
	// centred on one line under the part, from beat film01HashBeat0
	film01HashBeat0  = 30
	film01HashGroupW = 110.0
	film01HashH      = 46.0
	film01HashGap    = 30.0
	film01HashY      = 1416.0

	// when the part, the viewfinder, the stamp and the hash go
	film01MeasuredGoneBeat = 36
)

// film01CardY is where the card in `seat` sits.
// film01CardFirstY is where the column of cards begins: centred in the room
// between the title's band and the captions' (the band of a caption is read
// off film01CaptionY, so that if the captions move the cards follow).
func film01CardFirstY() float64 {
	const titleBottom = 360.0
	column := float64(len(film01Cards))*film01CardH + float64(len(film01Cards)-1)*film01CardGap
	room := film01CaptionY - titleBottom
	return titleBottom + (room-column)/2
}

// film01CardY is where the card in `seat` sits.
func film01CardY(seat int) float64 {
	return film01CardFirstY() + float64(seat)*(film01CardH+film01CardGap)
}

// film01HashX is where the hash group `i` sits.
func film01HashX(i int) float64 {
	total := 4*film01HashGroupW + 3*film01HashGap
	return (film01W-total)/2 + float64(i)*(film01HashGroupW+film01HashGap)
}

// film01Tilt is the animation that turns an element about its vertical axis
// from degFrom to deg, starting on frame `at` and taking `n` frames, at an
// even rate (a card turns evenly).
func film01Tilt(id string, degFrom, deg float64, at, n int) videoapp.ElementAnimation {
	return videoapp.ElementAnimation{
		ID: id, Type: "tilt", From: &videoapp.Point{X: 0, Y: degFrom}, To: &videoapp.Point{X: 0, Y: deg},
		AtFrame: afIntPtr(at), DurationFrames: n, Easing: "linear",
	}
}

// film01CardAnim is what the elements of a card are given.
//
// front: the element shows the FRONT of the card (its ground, or the part's
// drawing beside it). The front flies up with the card from below the frame
// to (x, y); the back does not fly — it is first shown when the card is
// edge-on, already in its seat.
//
// turns: the card turns over and back. The front turns away first (0 -> 90)
// and comes back last (90 -> 0); the back comes over as soon as the card is
// edge-on (90 -> 0) and turns away first when it turns back (0 -> 90). So on
// the frames between the two half turns one face is always edge-on, painting
// nothing, and the other is the card.
func film01CardAnim(s *film01Stage, id string, x, y float64, flyAt int, turns, front bool) []videoapp.ElementAnimation {
	var anims []videoapp.ElementAnimation
	if front {
		anims = append(anims, videoapp.ElementAnimation{
			ID: id + "-up", Type: "move", To: &videoapp.Point{X: x, Y: y},
			AtFrame: afIntPtr(s.at(flyAt)), DurationFrames: film01CardFlyFrames, Easing: "power3.out",
		})
	}
	if !turns {
		return anims
	}
	over, back := s.at(beatF(film01CardTurnOverBeat)), s.at(beatF(film01CardTurnBackBeat))
	if front {
		return append(anims,
			film01Tilt(id+"-away", 0, 90, over, film01CardTurn),
			film01Tilt(id+"-back", 90, 0, back+film01CardTurn, film01CardTurn),
		)
	}
	return append(anims,
		film01Tilt(id+"-over", 90, 0, over+film01CardTurn, film01CardTurn),
		film01Tilt(id+"-away", 0, 90, back, film01CardTurn),
	)
}

// film01PutCards puts the hash of the measured part and the three cards on
// the stage, up to the film's frame `until`. It does not put up the part,
// the viewfinder or the stamp: the caller does, and ends them on
// film01MeasuredGoneBeat.
func film01PutCards(s *film01Stage, until int) {
	// ---- the hash of the measured part, one group on each beat ----
	for i := 0; i < 4; i++ {
		s.svgImage("hash-"+strconv.Itoa(i), "hash-"+strconv.Itoa(i), film01HashX(i), film01HashY, film01HashGroupW, film01HashH,
			beatF(film01HashBeat0+i), beatF(film01MeasuredGoneBeat), false)
	}

	// ---- the cards ----
	for _, c := range film01Cards {
		p := loadFilm01Part(s.t, c.part)
		y := film01CardY(c.seat)
		from := film01H + film01CardGap // below the frame
		turns := c.seat == 0
		dx, dy := film01CardX+film01CardDrawingX, y+(film01CardH-film01CardDrawingH)/2
		dw := p.Viewport.Width * film01CardDrawingH / p.Viewport.Height

		// the front: its ground and what it says
		front := s.svgImage("card-"+c.part+"-front", "card-"+c.part+"-front", film01CardX, from, film01CardW, film01CardH,
			beatF(c.beat), beatF(until), false, func(e *videoapp.Element) {
				e.Animations = append(e.Animations, film01CardAnim(s, "card-"+c.part+"-front", film01CardX, y, beatF(c.beat), turns, true)...)
			})
		// the part's drawing, beside the front
		drawing := s.image("card-"+c.part+"-drawing", c.part, dx, from+(film01CardH-film01CardDrawingH)/2, dw, film01CardDrawingH,
			beatF(c.beat), beatF(until), false, func(e *videoapp.Element) {
				e.Animations = append(e.Animations, film01CardAnim(s, "card-"+c.part+"-drawing", dx, dy, beatF(c.beat), turns, true)...)
			})
		// the cards fade out with the act (until they did, the cut into act
		// III was hard: there on frame 575, gone on 576)
		s.fadeOutBefore(front.ID, beatF(until))
		s.fadeOutBefore(drawing.ID, beatF(until))
		if !turns {
			continue
		}
		// the back of the one that turns. Its window opens exactly when its
		// first tilt begins, and not before: an element has no angle of its
		// own — the 90° it starts at lives in the animation's `from`, which the
		// host does not apply before the animation begins (immediateRender is
		// off for an animation that starts after frame 0). Measured: opened on
		// the beat the turn begins, six frames before its tilt, the back stood
		// square over the card for those six frames (152838 px of it on the
		// frame the front began to turn away).
		s.svgImage("card-"+c.part+"-back", "card-"+c.part+"-back", film01CardX, y, film01CardW, film01CardH,
			beatF(film01CardTurnOverBeat)+film01CardTurn, beatF(until), false, func(e *videoapp.Element) {
				e.Animations = append(e.Animations, film01CardAnim(s, "card-"+c.part+"-back", film01CardX, y, beatF(c.beat), turns, false)...)
			})
	}
}
