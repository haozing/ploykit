//go:build capx

package l1

// Film 01, the cards of act II, held to pixels. Everything is built by
// buildFilm01ActII — the film's own function — on a window on the act; the
// controls are the same stage with the elements of one group left out (by
// EXACT id: a prefix "card-char-z-measured" is also the beginning of
// "...-drawing" and "...-back"), never a copy of its calls.
//
// What is asked of each group, on named moments, is what it ADDS to the
// picture: the act against the act without it. 0 where it is not up, not 0
// where it is — and that is all this test needs, because each fault it
// guards against shows as exactly that:
//
//	a group of the hash not there on its beat, or there before it
//	the part still there after it made room for the cards (a node does not
//	    fade: it is there on the last frame of its window and gone on the next)
//	a card not up on the frame its flight ends, or up before it begins
//	the front of the first card not gone when the card is edge-on, the back
//	    not there the frame after — and the other way round on the turn back
//
// The moments are NAMED and the frames are rendered from the names, so that
// no assertion can ask for a frame that was not rendered (one did, in the
// test of act I, and a map gave it 0).
//
// The frames are also written out when FILM01_LOOK is set: the numbers say
// where things are; whether the cards read is seen.

import (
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

func TestFilm01_ActII_TheCards(t *testing.T) {
	rt := newBeatRuntime(t)
	defer rt.Close()
	rend, err := rt.Renderer()
	require.NoError(t, err)

	from, to := beatF(16)-1, beatF(48)
	st := stage{Stage: struct{ Width, Height int }{film01W, film01H}, FPS: film01FPS, TotalFrames: to - from}

	first := film01Cards[0]
	over, back := beatF(film01CardTurnOverBeat), beatF(film01CardTurnBackBeat)
	moment := map[string]int{
		"before the hash":               beatF(film01HashBeat0) - 1,
		"hash group 1's beat":           beatF(film01HashBeat0),
		"hash group 2's beat":           beatF(film01HashBeat0 + 1),
		"hash group 3's beat":           beatF(film01HashBeat0 + 2),
		"hash group 4's beat":           beatF(film01HashBeat0 + 3),
		"the last frame of the part":    beatF(film01MeasuredGoneBeat) - 1,
		"the part is gone":              beatF(film01MeasuredGoneBeat),
		"the hash is gone":              beatF(film01MeasuredGoneBeat) + 8,
		"before the first card":         beatF(first.beat) - 1,
		"the first card begins":         beatF(first.beat),
		"the first card is coming in":   beatF(first.beat) + 1,
		"the first card is up":          beatF(first.beat) + film01CardFlyFrames,
		"the turn begins":               over,
		"edge-on":                       over + film01CardTurn,
		"the frame after edge-on":       over + film01CardTurn + 1,
		"the back is full":              over + 2*film01CardTurn,
		"the turn back begins":          back,
		"edge-on again":                 back + film01CardTurn,
		"the frame after edge-on again": back + film01CardTurn + 1,
		"the front is full":             back + 2*film01CardTurn,
		"before the second card":        beatF(film01Cards[1].beat) - 1,
		"the second card is up":         beatF(film01Cards[1].beat) + film01CardFlyFrames,
		"before the third card":         beatF(film01Cards[2].beat) - 1,
		"the third card is up":          beatF(film01Cards[2].beat) + film01CardFlyFrames,
		"the fades begin":               beatF(48) - 7,
		"the act's last frame":          beatF(48) - 1,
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

	// the frames are named in the FILM's numbers; the window renders its own
	// (the film's less where the window opens), so they are shifted on the way
	// in and back on the way out — and what comes back is keyed by the film's
	// numbers, so every reading below speaks of frame 480, not of 289.
	// (A first version passed the film's numbers straight in: the page is 385
	// frames long, the film's frames 360..564 were asked for, and four of the
	// twenty-four came back.)
	own := make([]int, len(frames))
	for i, f := range frames {
		own[i] = f - from
	}
	render := func(drop ...string) map[int]image.Image {
		s := newFilm01StageFrom(t, from, to-1)
		s.part(loadFilm01Part(t, "stage-act2w"), 0, 0, 0, 0)
		buildFilm01ActII(t, s)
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

	// the groups: a name, and the exact ids of the elements that make it up
	type group struct {
		name string
		ids  []string
	}
	groups := []group{{"the part", []string{first.part}}}
	for i := 0; i < 4; i++ {
		groups = append(groups, group{"hash group " + strconv.Itoa(i+1), []string{"hash-" + strconv.Itoa(i)}})
	}
	for _, c := range film01Cards {
		groups = append(groups,
			group{"the front of " + c.part, []string{"card-" + c.part + "-front", "card-" + c.part + "-drawing"}},
			group{"the back of " + c.part, []string{"card-" + c.part + "-back"}},
		)
	}
	adds := map[string]map[string]int{}
	for _, g := range groups {
		without := render(g.ids...)
		adds[g.name] = map[string]int{}
		for name, f := range moment {
			adds[g.name][name] = pixelsDifferingOutside(act[f], without[f], region{-1, -1, -1, -1})
		}
	}
	add := func(g, name string) int {
		v, ok := adds[g][name]
		require.Truef(t, ok, "%s has no reading for %q", g, name)
		return v
	}
	// the table, read out
	for _, g := range groups {
		line := ""
		for _, name := range sortedMoments(moment) {
			line += name + ":" + strconv.Itoa(adds[g.name][name]) + "  "
		}
		t.Logf("%s\n    %s", g.name, line)
	}

	// ---- the hash: one group on each beat, none before, all gone with the part ----
	for i := 0; i < 4; i++ {
		g, n := "hash group "+strconv.Itoa(i+1), strconv.Itoa(i+1)
		require.Zerof(t, add(g, "before the hash"), "%s is not there before the hash begins", g)
		if i > 0 {
			require.Zerof(t, add(g, "hash group "+strconv.Itoa(i)+"'s beat"), "%s is not there on the beat of the group before it", g)
		}
		require.Greaterf(t, add(g, "hash group "+n+"'s beat"), 100, "%s is there on its beat (frame %d)", g, at("hash group "+n+"'s beat"))
		require.Zerof(t, add(g, "the hash is gone"), "%s is gone once the part has made room", g)
	}

	// ---- the part made room ----
	require.Greaterf(t, add("the part", "the last frame of the part"), 3000, "the part is there on the last frame of its window")
	require.Zerof(t, add("the part", "the part is gone"), "the part is gone on the frame its window closes")

	// ---- the first card: up on its beat, turned over and back ----
	front, backOf := "the front of "+first.part, "the back of "+first.part
	require.Zerof(t, add(front, "before the first card"), "the first card is not there before it flies")
	// It begins to fly from BELOW the frame, so on that frame it is wholely
	// outside the picture and adds nothing — unlike a part that pops in,
	// which is on the stage from its first frame. (The assertion here was
	// the pop's, copied: "already visible on the frame it begins", and it
	// read 0.) What is asked of a card is that it is coming in on the frame
	// after, and up when the flight ends.
	require.Zerof(t, add(front, "the first card begins"), "the first card is still below the frame when its flight begins (frame %d)", at("the first card begins"))
	require.Greaterf(t, add(front, "the first card is coming in"), 0, "the first card is coming into the picture on the frame after (frame %d)", at("the first card is coming in"))
	require.Greaterf(t, add(front, "the first card is up"), 20000, "the first card is up when its flight ends (frame %d)", at("the first card is up"))
	// ---- the turn, and the turn back ----
	// On the frame a tilt begins the element is already turning (measured:
	// the front, 152845 px up, adds 9379 on the frame its tilt begins), and
	// on the frame the card is edge-on neither face paints anything: the
	// front has reached 90°, and the back's window opens on that frame with
	// its tilt beginning there — its first frame IS 90°. So each face is
	// asked to be there on the frame BEFORE it begins to turn, and to be
	// coming over on the frame AFTER the card is edge-on.
	//
	//   turn begins         the front turning (less than when it is up)
	//   edge-on             nothing of either face
	//   the frame after     the back coming over, nothing of the front
	//   two half turns on   the back in full
	//   the turn back       the back in full, until it begins to turn
	//   edge-on again       nothing of either face
	//   the frame after     the front coming back, nothing of the back
	//   two half turns on   the front in full
	require.Greaterf(t, add(front, "the first card is up"), 20000, "the front is up before the turn begins")
	require.Zerof(t, add(backOf, "the turn begins"), "the back is not there before the turn")
	require.Zerof(t, add(front, "edge-on"), "the front paints nothing when the card is edge-on (frame %d)", at("edge-on"))
	require.Zerof(t, add(backOf, "edge-on"), "the back paints nothing on the frame its window opens either: it is edge-on (frame %d)", at("edge-on"))
	require.Greaterf(t, add(backOf, "the frame after edge-on"), 1000, "the back is coming over the frame after (frame %d)", at("the frame after edge-on"))
	require.Zerof(t, add(front, "the frame after edge-on"), "…and the front still paints nothing")
	require.Greaterf(t, add(backOf, "the back is full"), 20000, "…and is fully over two half turns after the turn began (frame %d)", at("the back is full"))
	require.Zerof(t, add(front, "the back is full"), "the front paints nothing while the back is in full")
	// the turn back
	require.Greaterf(t, add(backOf, "the back is full"), 20000, "the back is there as it turns back")
	require.Zerof(t, add(front, "edge-on again"), "the front paints nothing when the card is edge-on again (frame %d)", at("edge-on again"))
	require.Zerof(t, add(backOf, "edge-on again"), "the back has turned away to nothing again")
	require.Greaterf(t, add(front, "the frame after edge-on again"), 1000, "the front is coming back the frame after (frame %d)", at("the frame after edge-on again"))
	require.Zerof(t, add(backOf, "the frame after edge-on again"), "…and the back still paints nothing")
	require.Greaterf(t, add(front, "the front is full"), 20000, "…and the front is fully back two half turns after (frame %d)", at("the front is full"))
	require.Zerof(t, add(backOf, "the front is full"), "the back paints nothing once the front is back")

	// ---- the other two cards: up after their flights ----
	// (the names of the moments are built as the table spells them — a name
	// built another way once read "second card is up" for "the second card
	// is up", and add() refused it: which is what add() is for)
	for i, c := range film01Cards[1:] {
		g := "the front of " + c.part
		which := []string{"second", "third"}[i]
		before, up := "before the "+which+" card", "the "+which+" card is up"
		require.Zerof(t, add(g, before), "%s is not there before it flies", g)
		require.Greaterf(t, add(g, up), 20000, "%s is up when its flight ends (frame %d)", g, at(up))
		require.Zerof(t, add("the back of "+c.part, up), "the back of a card that does not turn is never shown")
	}

	// ---- all three are up together, and fade out with the act ----
	// (the third lands on frame 560 and the act's fades begin on 570: ten
	// frames with the three of them up — the cards were late so that the
	// turn of the first could be read first)
	for _, c := range film01Cards {
		g := "the front of " + c.part
		require.Greaterf(t, add(g, "the fades begin"), 20000, "%s is up with the others the frame the fades begin (frame %d)", g, at("the fades begin"))
		require.Zerof(t, add(g, "the act's last frame"), "%s has faded out by the act's last frame (frame %d)", g, at("the act's last frame"))
	}

	if os.Getenv("FILM01_LOOK") != "" {
		dir := filepath.Join(film01Root, "look")
		require.NoError(t, os.MkdirAll(dir, 0o755))
		for _, f := range frames {
			file, ferr := os.Create(filepath.Join(dir, "cards-F"+strconv.Itoa(f)+".png"))
			require.NoError(t, ferr)
			require.NoError(t, png.Encode(file, act[f]))
			require.NoError(t, file.Close())
		}
		t.Logf("frames written to %s", dir)
	}
}

// sortedMoments: the names of the moments, in the order of their frames.
func sortedMoments(moment map[string]int) []string {
	type pair struct {
		name string
		f    int
	}
	var ps []pair
	for n, f := range moment {
		ps = append(ps, pair{n, f})
	}
	sort.Slice(ps, func(i, j int) bool { return ps[i].f < ps[j].f })
	names := make([]string, len(ps))
	for i, p := range ps {
		names[i] = p.name
	}
	return names
}
