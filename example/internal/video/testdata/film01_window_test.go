//go:build capx

package l1

// The film's stage can be a WINDOW on the film (newFilm01StageFrom(t, 576)):
// what is put on it is written in the film's frame numbers all the same, and
// the stage shifts them. That is only worth having if it shows the same
// picture — this test holds the two to each other, frame for frame.
//
// Known answer first: the same act, built through the whole film (origin 0,
// the way TestFilm01_ActIII_OnTheBeat renders it) and through the window
// (origin 576), must be the same pixels on every frame that is rendered. If
// they are not, the window is measuring something other than the film, and a
// test that used it would be reading a different film — faster, and wrong.

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// film01ActIIIFirst is the first frame of act III of the film: beat 48.
const film01ActIIIFirst = 48 * film01Beat

// film01ActIIIWindowFrom is where the window on act III OPENS: one frame
// before the act. An element whose first frame is the window's own frame 0
// has no "frame before it" to carry its StartFrame (the host refuses a
// negative one), and the host then treats it as having no window at all —
// visible in full on frame 0, its fade-in never played. Measured: through
// the whole film the act's title is one frame into its fade on frame 576;
// through a window that opens ON 576 it is fully up. Opening the window one
// frame earlier gives every element of the act the same window it has in the
// film.
const film01ActIIIWindowFrom = film01ActIIIFirst - 1

// film01ActIIIWindowLen is how many frames that window holds: from one frame
// before the act to the act's last frame, 289. The backdrop put on it is
// frozen for exactly that (stage-act3w, the same drawing as the film's).
const film01ActIIIWindowLen = 72*film01Beat - film01ActIIIWindowFrom

func TestFilm01_WindowOnTheFilm_ShowsTheSamePicture(t *testing.T) {
	rt := newBeatRuntime(t)
	defer rt.Close()
	rend, err := rt.Renderer()
	require.NoError(t, err)
	wholeStage := stage{Stage: struct{ Width, Height int }{film01W, film01H}, FPS: film01FPS, TotalFrames: film01Total}
	windowStage := stage{Stage: struct{ Width, Height int }{film01W, film01H}, FPS: film01FPS, TotalFrames: film01ActIIIWindowLen}

	// frames OF THE FILM that touch every kind of edge the act has: its first
	// frame, the frame a part comes in on, a half beat later, the frame before
	// and after a caption is fully in, the act's last frame
	film := []int{beatF(48), beatF(48) + 1, beatF(48) + 6, beatF(48) + 12, beatF(55), beatF(56) - 1, beatF(56), beatF(56) + 6, beatF(64) + 30, beatF(72) - 1}
	// the window renders from its own frame 0: the same frames, renumbered
	own := make([]int, len(film))
	for i, f := range film {
		own[i] = f - film01ActIIIWindowFrom
	}

	build := func(origin, length int, backdrop string) []byte {
		s := newFilm01StageFrom(t, origin, length)
		s.part(loadFilm01Part(t, backdrop), 0, 0, 0, 0)
		buildFilm01ActIII(t, s)
		return s.html()
	}
	// the film: its backdrop is up for the whole 900 frames
	whole := renderFrames(t, rend, build(0, 0, "stage"), wholeStage, film...)
	// the window: one frame before the act to its last frame (289 frames), on
	// a backdrop frozen for exactly that
	window := renderFrames(t, rend, build(film01ActIIIWindowFrom, film01ActIIIWindowLen, "stage-act3w"), windowStage, own...)

	for i, f := range film {
		a, b := whole[f], window[own[i]]
		require.NotNilf(t, a, "frame %d was not rendered through the whole film", f)
		require.NotNilf(t, b, "frame %d was not rendered through the window (its own frame %d)", f, own[i])
		n := pixelsDifferingOutside(a, b, region{-1, -1, -1, -1})
		require.Zerof(t, n, "frame %d differs between the whole film and the window on it: %d pixels", f, n)
	}
}
