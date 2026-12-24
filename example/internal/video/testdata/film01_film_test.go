//go:build capx

package l1

// Film 01, the whole film: four acts on one stage.
//
//	900 frames, portrait 1080x1920, 30 fps, 150 bpm — a beat is 12 frames
//
//	act I    beats  0..15   frames   0..191   "drawn"              a part drawn stroke by stroke (film01_act1_test.go)
//	act II   beats 16..47   frames 192..575   "measured, frozen"   the viewfinder, the stamp, the cards (film01_act2_test.go, film01_cards_test.go)
//	act III  beats 48..71   frames 576..863   "combined"           three solos, looping (film01_act3_test.go)
//	act IV   beats 72..74   frames 864..899   "a film"             the flash, the three jumping, the film's name (film01_act4_test.go)
//
// Each act is put on by its own function (buildFilm01ActI..IV), and the test
// that holds an act to pixels calls the function the film calls: what is
// verified IS what the film shows.
//
// Every rule of the host the stage relies on is written at the top of
// film01_stage_test.go, each learned by being refused or by measuring.
//
// One caption at a time, throughout: every caption's range is next to the
// previous one's, never on top of it (two captions in one band pile up).

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/haozing/ploykit/platform/capx"
	"github.com/stretchr/testify/require"
	videoapp "myproduct/internal/video/app"
)

// film01TitleLook styles a title of the film: the gold face, the dark outline,
// the shadow.
func film01TitleLook(e *videoapp.Element) {
	e.StrokeColor, e.StrokeWidth = "#14181f", 10
	e.TextShadow = &videoapp.TextShadow{Color: "#000000", Y: 8, Blur: 18}
}

// buildFilm01 puts the whole film on a stage.
func buildFilm01(t *testing.T) *film01Stage {
	t.Helper()
	s := newFilm01Stage(t)
	// The backdrop: one freely drawn drawing, frozen for the whole film.
	s.part(loadFilm01Part(t, "stage"), 0, 0, 0, film01Total)

	// ---- act I: drawn (beats 0..15) ----
	buildFilm01ActI(t, s)

	// ---- act II: measured, frozen (beats 16..47) ----
	buildFilm01ActII(t, s)

	// ---- act III: combined (beats 48..71) ----
	buildFilm01ActIII(t, s)

	// ---- act IV: a film (beats 72..74) ----
	buildFilm01ActIV(t, s)
	return s
}

func TestFilm01_TheFilm(t *testing.T) {
	rt := newBeatRuntime(t)
	defer rt.Close()
	rend, err := rt.Renderer()
	require.NoError(t, err)
	html := buildFilm01(t).html()

	// ---- every frame, encoded ----
	path := filepath.Join(film01Root, "film-01.mp4")
	out, err := os.Create(path)
	require.NoError(t, err)
	defer out.Close()
	pr, pw, err := os.Pipe()
	require.NoError(t, err)
	fw := capx.NewFrameWriter(pw)
	done := make(chan error, 1)
	go func() {
		e := rt.EncodePNGStream(t.Context(), out, capx.FrameSpec{Width: film01W, Height: film01H, FPS: film01FPS, DurationFrames: film01Total}, pr, capx.EncodeOptions{CRF: 18, Preset: "medium"})
		_ = pr.Close()
		done <- e
	}()
	err = rend.RenderFrames(t.Context(), capx.Doc{HTML: string(html), TimelineID: "main"},
		capx.FrameSpec{Width: film01W, Height: film01H, FPS: film01FPS, DurationFrames: film01Total},
		func(_ context.Context, f capx.Frame) error { return fw.WriteFrame(f.PNG) })
	if ce := pw.Close(); ce != nil && err == nil {
		err = ce
	}
	if ee := <-done; ee != nil && err == nil {
		err = ee
	}
	require.NoError(t, err)
	info, err := os.Stat(path)
	require.NoError(t, err)
	t.Logf("film: %s — %s, %d frames = %.1fs", path, fmt.Sprintf("%d bytes", info.Size()), film01Total, float64(film01Total)/film01FPS)
}
