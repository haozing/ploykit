//go:build capx

package l1

// Film 01, act IV, held to pixels. Everything is built by buildFilm01ActIV —
// the film's own function — on a window on the act; the controls are the
// same stage with the elements of one group left out, by exact id.
//
// What is asked:
//
//	the flash: on the hit, and nothing left of it six frames later
//	each character: already visible on the hit (the pop starts at 0.6x),
//	    standing still once the pop is over, UP by film01Jump px at the top
//	    of the jump — the same at its top and its bottom edge, so that it
//	    moved and did not grow — and back where it stood, still, once it has
//	    landed; the same for all three, read as POSITION (the edges of what
//	    it paints, against the stage without it), not as a pixel difference.
//	    One motion at a time: the pop is over before the jump begins.
//	the film's name and the line under it: not there on the hit, there
//	    once faded in, and there to the last frame (the film ends ON its name)
//
// The moments are NAMED and the frames rendered from the names. The window's
// own frame 0 (the frame before beat 72) is not among them: on it the host
// shows everything the act puts up in full — a zero-duration set is not
// applied by a seek to 0 — which is a boundary of the host at t=0, not of
// the act (in the film that frame is act III's last).

import (
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
	videoapp "myproduct/internal/video/app"
)

func TestFilm01_ActIV_TheLastHit(t *testing.T) {
	rt := newBeatRuntime(t)
	defer rt.Close()
	rend, err := rt.Renderer()
	require.NoError(t, err)

	from, to := beatF(72)-1, film01Total
	st := stage{Stage: struct{ Width, Height int }{film01W, film01H}, FPS: film01FPS, TotalFrames: to - from}

	hit := beatF(film01FinalePopBeat)
	up, top := beatF(film01JumpBeat), beatF(film01JumpBeat)+film01JumpFrames
	landed := beatF(film01LandBeat) + film01JumpFrames
	moment := map[string]int{
		"the hit":                   hit, // the flash, and the pop begins
		"the flash is gone":         hit + film01FlashFrames,
		"the pop is done":           hit + film01FinalePopFrames,
		"standing, before the jump": up - 1, // the pop over, the jump not begun: THE resting place
		"half way up":               up + film01JumpFrames/2,
		"the top of the jump":       top,
		"before the name":           beatF(73) - 1,
		"the name is in":            beatF(73) + 6,
		"still up, before the fall": beatF(film01LandBeat) - 1,
		"half way down":             beatF(film01LandBeat) + film01JumpFrames/2,
		"landed":                    landed,
		"still after landing":       landed + 3,
		"the film's last frame":     film01Total - 1,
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
	own := make([]int, len(frames))
	for i, f := range frames {
		own[i] = f - from
	}
	// the film's frames are shifted into the window's on the way in and back
	// on the way out, so that every reading speaks of the film's frames
	render := func(drop ...string) map[int]image.Image {
		s := newFilm01StageFrom(t, from, to-1)
		s.part(loadFilm01Part(t, "stage-act4w"), 0, 0, 0, 0)
		buildFilm01ActIV(t, s)
		if len(drop) > 0 {
			kept := []videoapp.Element{}
			for _, el := range s.ir.Elements {
				out := false
				for _, id := range drop {
					if el.ID == id {
						out = true
						break
					}
				}
				if !out {
					kept = append(kept, el)
				}
			}
			s.ir.Elements = kept
		}
		rendered := renderFrames(t, rend, s.html(), st, own...)
		back := make(map[int]image.Image, len(rendered))
		for i, f := range frames {
			back[f] = rendered[own[i]]
		}
		return back
	}
	act := render()
	// The act's frames, written out when FILM01_LOOK is set — BEFORE anything
	// is asked of them, so that a failed run leaves its frames too. (They
	// were not written at all for a while, and what was looked at after each
	// change was the frames a probe had left in look/ fifty minutes before:
	// three changes were made to a picture that was not on the screen.)
	if os.Getenv("FILM01_LOOK") != "" {
		for _, f := range frames {
			file, ferr := os.Create(filepath.Join(film01Root, "look", "act4-F"+strconv.Itoa(f)+".png"))
			require.NoError(t, ferr)
			require.NoError(t, png.Encode(file, act[f]))
			require.NoError(t, file.Close())
		}
	}
	type group struct {
		name string
		ids  []string
	}
	groups := []group{{"the flash", []string{"flash"}}, {"the name", []string{"title-4"}}, {"the line", []string{"caption-4"}}}
	for _, c := range film01Finale {
		groups = append(groups, group{c.part, []string{c.part}})
	}
	adds := map[string]map[string]int{}
	boxes := map[string]map[string][4]int{} // where a group paints, read against the stage without it
	for _, g := range groups {
		without := render(g.ids...)
		adds[g.name], boxes[g.name] = map[string]int{}, map[string][4]int{}
		for name, f := range moment {
			adds[g.name][name] = pixelsDifferingOutside(act[f], without[f], region{-1, -1, -1, -1})
			// inkBox, not animBox: the box of EVERYTHING the group paints.
			// animBox leaves out what is under 40 levels from the stage, which
			// took the dark green end of char-z's top bar and its antenna out
			// of its box at the top of the jump (90 px higher, on a darker part
			// of the backdrop) — and the character then read as risen 68 px at
			// its top edge against 90 at its bottom.
			x0, y0, x1, y1, ok := inkBox(act[f], without[f], film01W, film01H)
			if ok {
				boxes[g.name][name] = [4]int{x0, y0, x1, y1}
			} else {
				boxes[g.name][name] = [4]int{-1, -1, -1, -1} // paints nothing
			}
		}
	}
	add := func(g, name string) int {
		v, ok := adds[g][name]
		require.Truef(t, ok, "%s has no reading for %q", g, name)
		return v
	}
	box := func(g, name string) [4]int {
		v, ok := boxes[g][name]
		require.Truef(t, ok, "%s has no box for %q", g, name)
		return v
	}
	for _, g := range groups {
		line := ""
		for _, name := range sortedMoments(moment) {
			line += name + ":" + strconv.Itoa(adds[g.name][name]) + "  "
		}
		t.Logf("%s\n    %s", g.name, line)
		// where it paints, as a box (x0 y0 x1 y1; -1 = nothing): the position
		// readings the assertions below are made of
		where := ""
		for _, name := range sortedMoments(moment) {
			b := boxes[g.name][name]
			where += fmt.Sprintf("%s:[%d %d %d %d]  ", name, b[0], b[1], b[2], b[3])
		}
		t.Logf("    boxes of %s\n    %s", g.name, where)
	}

	// ---- the flash ----
	require.Greaterf(t, add("the flash", "the hit"), 400000, "the flash is on the whole frame on the hit (frame %d)", at("the hit"))
	require.Zerof(t, add("the flash", "the flash is gone"), "the flash is gone %d frames later (frame %d)", film01FlashFrames, at("the flash is gone"))

	// ---- the three: visible on the hit, up together, down together ----
	// The resting place is read on the frame BEFORE the jump begins, with the
	// pop over: one motion at a time. (It was read on the frame the pop ended
	// while the jump was already at its top — the two motions on one element
	// at once, and the top edge 796 against 801 five frames later.)
	for _, c := range film01Finale {
		g := c.part
		require.Greaterf(t, add(g, "the hit"), 1000, "%s is already visible ON the hit: the pop starts at %.1fx (frame %d)", g, film01FinalePopFrom, at("the hit"))
		stood, highest, back, after := box(g, "standing, before the jump"), box(g, "the top of the jump"), box(g, "landed"), box(g, "still after landing")
		require.NotEqualf(t, [4]int{-1, -1, -1, -1}, stood, "%s paints where it stands", g)
		// the pop is over by then: the frame the pop ends and the frame before
		// the jump are the same picture
		require.Equalf(t, box(g, "the pop is done"), stood, "%s does not move between the end of the pop and the beginning of the jump (frames %d..%d)", g, at("the pop is done"), at("standing, before the jump"))
		require.InDeltaf(t, stood[1]-film01Jump, float64(highest[1]), 2, "%s is up by %.0f px at the top of the jump: top edge %d, standing %d (frame %d)", g, film01Jump, highest[1], stood[1], at("the top of the jump"))
		require.InDeltaf(t, stood[0], float64(highest[0]), 2, "%s goes straight up: its left edge does not move (frame %d)", g, at("the top of the jump"))
		// the whole of it went up, by as much as its top edge did: it moved, it
		// did not grow (and did not have its feet left behind). (This was first
		// written as "the bottom edge in the air equals the bottom edge
		// standing" — which asked for a jump that does not move — and the
		// reading refused it, by exactly the jump.)
		require.InDeltaf(t, stood[3]-film01Jump, float64(highest[3]), 2, "%s keeps its size in the air: its bottom edge is up by the same %.0f px: bottom edge %d, standing %d (frame %d)", g, film01Jump, highest[3], stood[3], at("the top of the jump"))
		require.InDeltaf(t, float64(stood[3]-stood[1]), float64(highest[3]-highest[1]), 1, "%s is as tall in the air as standing: %d px against %d (frame %d)", g, highest[3]-highest[1], stood[3]-stood[1], at("the top of the jump"))
		// It RISES and it FALLS: half way through each half it is strictly
		// between the floor and the top. (The landing used to be a move from
		// where the element stands to where the element stands — a move with
		// no From starts from the element's own left/top — so the character
		// stayed at the top of its jump until the landing began and was on the
		// floor on that frame. Reading the landing on its last frame alone
		// called that a landing.)
		halfUp, stillUp, halfDown := box(g, "half way up"), box(g, "still up, before the fall"), box(g, "half way down")
		require.Greaterf(t, halfUp[1], highest[1]+1, "%s is off the ground but not at the top half way up: top edge %d, standing %d, top %d (frame %d)", g, halfUp[1], stood[1], highest[1], at("half way up"))
		require.Lessf(t, halfUp[1], stood[1]-1, "%s is off the ground half way up: top edge %d, standing %d (frame %d)", g, halfUp[1], stood[1], at("half way up"))
		require.Equalf(t, highest, stillUp, "%s is still at the top of its jump the frame before the fall (frame %d)", g, at("still up, before the fall"))
		require.Greaterf(t, halfDown[1], highest[1]+1, "%s has left the top half way down: top edge %d, top %d (frame %d)", g, halfDown[1], highest[1], at("half way down"))
		require.Lessf(t, halfDown[1], stood[1]-1, "%s is not on the floor yet half way down: top edge %d, standing %d (frame %d)", g, halfDown[1], stood[1], at("half way down"))
		require.InDeltaf(t, stood[1], float64(back[1]), 2, "%s is back where it stood once it has landed: top edge %d, standing %d (frame %d)", g, back[1], stood[1], at("landed"))
		require.Equalf(t, back, after, "%s does not move after it has landed (frames %d..%d)", g, at("landed"), at("still after landing"))
		require.Greaterf(t, add(g, "the film's last frame"), 1000, "%s is there to the film's last frame", g)
	}
	// and they do jump TOGETHER: on the frame the jump is at its top, every
	// one of the three is higher than it stood
	for _, c := range film01Finale[1:] {
		require.Equalf(t, box(film01Finale[0].part, "the top of the jump")[1] < box(film01Finale[0].part, "standing, before the jump")[1], box(c.part, "the top of the jump")[1] < box(c.part, "standing, before the jump")[1], "%s is up on the same frame as %s", c.part, film01Finale[0].part)
	}

	// ---- the name and the line: in after the hit, and there to the end ----
	for _, g := range []string{"the name", "the line"} {
		require.Zerof(t, add(g, "the hit"), "%s is not there on the hit", g)
		require.Zerof(t, add(g, "before the name"), "%s is not there the frame before its beat", g)
		require.Greaterf(t, add(g, "the name is in"), 1000, "%s is there once faded in (frame %d)", g, at("the name is in"))
		require.Greaterf(t, add(g, "the film's last frame"), 1000, "%s is there on the film's last frame — the film ends on its name", g)
	}
}
