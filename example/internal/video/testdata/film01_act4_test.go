//go:build capx

package l1

// Film 01, act IV ("a film"): the last hit, and the film's name.
//
//	the film: 900 frames, portrait 1080x1920, 30 fps, 150 bpm (a beat is 12 frames)
//	act IV:  beats 72..74 = frames 864..899
//
//	beat 72  frame 864  the flash (brightest on the hit, gone 6 frames later);
//	                    the three characters pop in together (8 frames)
//	beat 73  frame 876  they jump, all three at once (up in 6 frames); the
//	                    film's name fades in over them, and the line under
//	beat 74  frame 888  they land (6 frames), and the film ends on its name
//
// The three are put up as images, not as their looping packages: the loops
// are eight beats long and this act is three, and a node is as long as its
// package. The jump is the host's move — up film01Jump px, back film01Jump px
// — the same for all three, so that they jump together.
//
// Each motion has a beat of its own. (They used to start together, on the
// hit: the pop's overshoot — scaleIn with back.out goes past 1 and comes back
// — was still on when the jump was at its top, so that the top edge of char-z
// read 796 at the top of the jump against 801 five frames later and nothing
// could be said of either. Two motions on one element at one time cannot be
// read, and do not read on the screen either.)
//
// The portrait stage holds one character at full size; here the three stand
// together by being made smaller: char-z over the two others.

import (
	"testing"

	videoapp "myproduct/internal/video/app"
)

// Where each character stands in act IV: the package whose scene.svg is put
// up, how big it is shown (as a share of its part's viewport), and where.
//
// The three stand on ONE line (their feet together, film01FinaleFloor) with
// the two small ones in front, at the edges, and char-z between and behind
// them — the way a group is photographed. (A first placing put the two small
// ones far apart at the bottom of the frame with char-z floating above the
// gap between them — seen on the frames: they did not read as together.)
//
// (A second sizing — char-z at 0.52, the floor at 1280 — passed every number
// and read small on the screen: the three took the lower quarter of the
// frame under an empty sky. Sizes and the floor were raised until the three
// filled the middle of the frame, looked at after each change.)
var film01Finale = []struct {
	part  string
	share float64
	x     float64
}{
	{"char-z-act2", 0.62, 322},
	{"char-k-enter", 0.85, 10},
	{"char-c-enter", 0.85, 790},
}

// film01FinaleFloor is the line the three stand on: the bottom of each one's box.
const film01FinaleFloor = 1330.0

const (
	film01FinalePopBeat = 72 // they appear on the hit... (not film01PopBeat:
	// that is act I's, the beat its two sidekicks pop in on — the same name
	// was refused by the compiler, which is what it is for)
	film01JumpBeat = 73 // ...go up on the next beat...
	film01LandBeat = 74 // ...and come down on the last
	// A jump of 28 px — a 60th of the frame — could not be told from standing
	// still except by putting two frames side by side. 90 px is about a sixth
	// of char-z's height here.
	film01Jump       = 90.0
	film01JumpFrames = 6

	film01FinalePopFrom   = 0.6
	film01FinalePopFrames = 8

	film01FlashBeat   = 72
	film01FlashFrames = 6
)

// buildFilm01ActIV puts act IV on the stage. The stage is the caller's — the
// backdrop is the film's, and the caller has already put it up.
//
// Everything here is up to the end of the film and fades IN only: a title
// that vanishes as the film ends reads as a mistake, and an element whose
// window has no closing edge has no fade-out to follow.
func buildFilm01ActIV(t *testing.T, s *film01Stage) {
	t.Helper()

	// ---- the flash on the hit ----
	s.svgImage("flash", "flash", 0, 0, film01W, film01H, beatF(film01FlashBeat), 0, false, func(e *videoapp.Element) {
		e.Animations = []videoapp.ElementAnimation{{
			ID: "flash-out", Type: "fadeOut", DurationFrames: film01FlashFrames,
			AtFrame: afIntPtr(s.at(beatF(film01FlashBeat))),
		}}
	})

	// ---- the three characters: in together, up together, down together ----
	for _, c := range film01Finale {
		p := loadFilm01Part(t, c.part)
		w, h := p.Viewport.Width*c.share, p.Viewport.Height*c.share
		y := film01FinaleFloor - h // its feet on the line
		s.image(c.part, c.part, c.x, y, w, h, beatF(film01FinalePopBeat), 0, false, func(e *videoapp.Element) {
			pop, up, land := s.at(beatF(film01FinalePopBeat)), s.at(beatF(film01JumpBeat)), s.at(beatF(film01LandBeat))
			e.Animations = append(e.Animations,
				videoapp.ElementAnimation{
					ID: c.part + "-pop", Type: "scaleIn", FromValue: afF64Ptr(film01FinalePopFrom), ToValue: afF64Ptr(1),
					AtFrame: afIntPtr(pop), DurationFrames: film01FinalePopFrames, Easing: "back.out",
				},
				videoapp.ElementAnimation{
					ID: c.part + "-jump", Type: "move", To: &videoapp.Point{X: c.x, Y: y - film01Jump},
					AtFrame: afIntPtr(up), DurationFrames: film01JumpFrames, Easing: "power2.out",
				},
				videoapp.ElementAnimation{
					// From is given on purpose. A move without one starts from
					// the element's own left/top (timeline-builder.js, move) —
					// which is where it STANDS — so "move back to where it
					// stands" started and ended at the same place: the landing
					// was not a fall but a jump cut from the top of the jump
					// to the floor, on the frame this begins. (Found by
					// calibrating the test: the landing was made two frames
					// late, and the frame it was read on had not moved.)
					ID: c.part + "-land", Type: "move",
					From: &videoapp.Point{X: c.x, Y: y - film01Jump}, To: &videoapp.Point{X: c.x, Y: y},
					AtFrame: afIntPtr(land), DurationFrames: film01JumpFrames, Easing: "power2.inOut",
				},
			)
		})
	}

	// ---- the film's name ----
	// Over their heads, with room for the jump. Read with inkBox (everything
	// a thing paints): char-z's top is at 792 standing and 702 at the top of
	// the jump; the name is 400..620, its stroke and shadow reach about 646.
	// (The name was first at 500, then moved to 310 on a wrong diagnosis —
	// that its shadow covered char-z in the air. It did not: what was read as
	// char-z's top edge going up only 68 px was animBox leaving out the dark
	// end of its top bar on a darker part of the backdrop. See inkBox.)
	s.text("title-4", "AI 画 · 引擎拍", 60, 400, 960, 220, 120, 700, "#fff3d6", beatF(73), 0, false, film01TitleLook,
		func(e *videoapp.Element) {
			e.Animations = []videoapp.ElementAnimation{{ID: "title-4-in", Type: "fadeIn", DurationFrames: 6}}
		})
	s.text("caption-4", "tovideo × ploykit", 60, 1480, 960, 80, 44, 500, "#e8e2f5", beatF(73), 0, false,
		func(e *videoapp.Element) {
			e.Animations = []videoapp.ElementAnimation{{ID: "caption-4-in", Type: "fadeIn", DurationFrames: 6}}
		})
}
