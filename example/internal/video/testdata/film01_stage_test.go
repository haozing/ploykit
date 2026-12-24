//go:build capx

package l1

// Film 01's stage: the one place that knows how to put things on it.
//
// The film is one composition of 900 frames (30 s at 30 fps) on a portrait
// stage, 1080x1920, at 150 bpm — a beat is 12 frames, a bar 48. Every act is
// a range of frames in it, and the film is assembled by adding to ONE stage:
//
//	s.part(...)   a frozen package, placed and timed
//	s.text(...)   a line of type, shown over a range of frames
//	s.html()      the page the host renders
//
// Three rules of the host that this file is built around, each learned by
// being refused or by measuring:
//
//   - A node's length IS its package's length. When a part leaves is decided
//     when it is frozen; the host refuses a node whose window runs past the
//     end of the film.
//   - VISIBILITY belongs to an element's time window; fadeIn and fadeOut own
//     OPACITY only. An element with a fade and no window is visible from
//     frame 0. With a window, fades that carry no anchor follow the window:
//     fadeIn starts where the window opens, fadeOut ends where it closes.
//   - The window is [StartFrame+1, EndFrame]: it opens one frame AFTER
//     StartFrame and EndFrame is the last frame of the window. StartFrame
//     must be >= 0. (EndFrame is the last frame the element MAY show: one
//     that fades out has nothing left on it — the fade ends where the window
//     closes. Measured in act I: the title and the coloured char-z add 0 px
//     on the act's last frame, the two that do not fade add their full
//     count. "The last frame shown" was written here before, and is true
//     only of what does not fade.)
//
// And three about a WINDOW on the film (newFilm01StageFrom), each measured
// against the whole film before the window was used for anything:
//
//   - Open it one frame BEFORE the act. An element whose first frame is the
//     window's own frame 0 has no frame before it to carry StartFrame (a
//     negative one is refused), and the host then treats it as having no
//     window: fully visible on frame 0, its fade-in never played.
//   - A text that was already up when the window opens has played its
//     fade-in: it must not be given another (it came up in full on frame 0
//     and was gone by frame 6).
//   - The backdrop must be a package of the window's own length — a node's
//     length is its package's, on a window as anywhere else.
//   - An element that ends exactly where the window ends still has an end
//     frame. Judged by the window's own end it looked as if it ran to the
//     end of the film and got none — and an element with a fade and no
//     window has its fadeOut resolved to frame 0: act I's title was gone by
//     frame 12 on the window, and was never gone in the film. (window()
//     judges "to the end" by the caller's to, before clamping.)

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/haozing/ploykit/platform/storagex"
	"github.com/stretchr/testify/require"
	videoapp "myproduct/internal/video/app"
)

const film01Root = "film-01"

const (
	film01W, film01H = 1080, 1920
	film01FPS        = 30
	film01Beat       = 12  // frames: 150 bpm at 30 fps
	film01Bars       = 18  // + 3 beats of outro
	film01Total      = 900 // frames: 30 s
)

type film01Part struct {
	Name       string                          `json:"name"`
	Motion     string                          `json:"motion"`
	Viewport   struct{ Width, Height float64 } `json:"viewport"`
	FrameCount int                             `json:"frameCount"`
	AssetHash  string                          `json:"assetHash"`
	Pad        float64                         `json:"pad"`
}

func loadFilm01Part(t *testing.T, name string) film01Part {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(film01Root, "parts", name, "part.json"))
	require.NoError(t, err, "run reports/film-01/make-part.mjs or make-still.mjs first")
	var p film01Part
	require.NoError(t, json.Unmarshal(raw, &p))
	p.Name = name
	return p
}

// film01Seat centres a part in the main band of the portrait stage
// (y 460..1400, 940 px): centred horizontally, its bottom on the band's floor.
func film01Seat(p film01Part) (x, y float64) {
	return (film01W - p.Viewport.Width) / 2, 1400 - p.Viewport.Height
}

// beatF is the frame a beat of the score falls on.
func beatF(beat int) int { return beat * film01Beat }

// film01Stage is the film being assembled. Everything on it is added through
// a method, and every frame number given to those methods is a frame OF THE
// FILM (0..899).
//
// A stage can also be a WINDOW on the film: newFilm01StageFrom(t, 576) builds
// a stage on which film frame 576 is frame 0 and the film ends 288 frames
// later. What is put on it is written with the film's frame numbers all the
// same — the stage shifts them. The host renders frame by frame from 0, so
// verifying an act that starts at frame 576 through the full film costs three
// times the render for nothing.
type film01Stage struct {
	t      *testing.T
	store  *task27Store
	loader *videoapp.NodePackageLoader
	ir     *videoapp.IR
	origin int // the film frame that is frame 0 on this stage
	length int // how many frames of the film this stage holds
	// declared is the MIME type each image put up with image() is served as:
	// the type its package declared for its asset, by storage key.
	declared map[string]string
}

func newFilm01Stage(t *testing.T) *film01Stage {
	t.Helper()
	return newFilm01StageFrom(t, 0, 0)
}

// newFilm01StageFrom builds a stage that is a WINDOW on the film: it holds
// the film's frames [origin, origin+length). length <= 0: to the end of the
// film (the whole film when origin is 0 too).
//
// What is put on the window is written in the film's frame numbers all the
// same; the stage shifts them. The host renders a page frame by frame from
// its frame 0, so verifying an act that starts at frame 576 through the whole
// film costs three times the render for nothing.
//
// A package on a window must still fit it: a node's length is its package's,
// and the host refuses a node whose window runs past the end of the page. So
// a part that spans the act is frozen for the act's length (the backdrop of
// act III is its own package, 288 frames long, the same drawing as the
// film's). TestFilm01_WindowOnTheFilm_ShowsTheSamePicture holds the window
// to the whole film, pixel for pixel.
func newFilm01StageFrom(t *testing.T, origin, length int) *film01Stage {
	t.Helper()
	if length <= 0 {
		length = film01Total - origin
	}
	s := &film01Stage{
		t:        t,
		origin:   origin,
		length:   length,
		store:    newTask27Store(),
		declared: map[string]string{},
		ir: &videoapp.IR{
			SchemaVersion: videoapp.IRSchemaVersion,
			Meta:          videoapp.Meta{FPS: film01FPS, Width: film01W, Height: film01H, DurationSec: float64(length) / film01FPS},
			Script:        "film 01: parts drawn freely, frozen, put on the beat",
			Beats:         &videoapp.BeatGrid{BPM: 150, Bars: film01Bars},
		},
	}
	s.loader = &videoapp.NodePackageLoader{Store: s.store, Workspace: "ws-demo"}
	return s
}

// at is the stage's own frame for a frame of the film.
func (s *film01Stage) at(filmFrame int) int { return filmFrame - s.origin }

// part loads one frozen package through the strict loader and places it at
// (x, y), up from frame `from` for its own length. from < 0: up from frame 0.
//
// The length is the package's own (the host refuses anything else), so the
// part must have been frozen for as long as it stays — and it must fit before
// the end of the film.
// until is the film frame the part must be GONE by — its window is [from,
// until) — and the package must be exactly that long (see the check inside).
// until <= 0: no such check (a verification stage that holds one part only).
func (s *film01Stage) part(p film01Part, x, y float64, from, until int) videoapp.Element {
	t := s.t
	t.Helper()
	dir := filepath.Join(film01Root, "parts", p.Name)
	manifestBytes, err := os.ReadFile(filepath.Join(dir, "node.manifest.json"))
	require.NoError(t, err)
	bundleBytes, err := os.ReadFile(filepath.Join(dir, "node.bundle.json"))
	require.NoError(t, err)
	sceneBytes, err := os.ReadFile(filepath.Join(dir, "scene.svg"))
	require.NoError(t, err)
	require.Equal(t, p.AssetHash, task27SHA(sceneBytes), "%s: the frozen bytes must hash to the identity", p.Name)
	var manifest struct {
		Assets     []struct{ AssetID, Hash string } `json:"assets"`
		FrameCount int                              `json:"frameCount"`
		Viewport   struct{ Width, Height float64 }  `json:"viewport"`
	}
	require.NoError(t, json.Unmarshal(manifestBytes, &manifest))
	require.Len(t, manifest.Assets, 1)
	require.Equal(t, p.Viewport.Width, manifest.Viewport.Width, "%s: package width", p.Name)
	require.Equal(t, p.Viewport.Height, manifest.Viewport.Height, "%s: package height", p.Name)
	require.Equal(t, p.FrameCount, manifest.FrameCount, "%s: the package is as long as part.json says", p.Name)
	if from < 0 {
		from = 0
	}
	// The part must fit before the end of what this stage holds: the film, or
	// the window on it. (On a window a part that was already up when the
	// window opens starts at the window's frame 0, so what must fit is its
	// whole length from there — the stage does not shorten a package.)
	end := s.origin + s.length
	require.LessOrEqualf(t, max(from, s.origin)+manifest.FrameCount, end, "%s: from frame %d it runs past the end of %s (frame %d) — freeze it for as long as it is up",
		p.Name, from, map[bool]string{true: "the film", false: "this window on the film"}[s.origin == 0 && s.length == film01Total], end)
	// The part must be up for exactly as long as it was MEANT to be. The host
	// will happily keep a node up until its package runs out, so a package
	// frozen for the wrong length does not fail anywhere: it just stays on
	// the stage into the next act. (Both happened in this film: a stamp frozen
	// for 384 frames sat 144 frames into the act after its own, and a frame
	// frozen for 576 — the frame its act STARTS on, taken for its length —
	// for 192. Neither was a host error; both were read off the picture.)
	// A part meant for [from, until) must be exactly until-from frames long.
	if until > 0 {
		require.Equalf(t, until-from, manifest.FrameCount, "%s: it is up over frames [%d, %d) and so must be %d frames long — freeze it for that", p.Name, from, until, until-from)
	}
	var keys task27ManifestKeys
	require.NoError(t, json.Unmarshal(manifestBytes, &keys))
	s.store.objects[keys.ManifestKey] = manifestBytes
	s.store.objects[keys.BundleKey] = bundleBytes
	assetKey := "video/ws-demo/assets/" + p.AssetHash + ".svg"
	s.store.objects[assetKey] = sceneBytes
	ref, err := s.loader.DescriptorFromManifest(t.Context(), keys.ManifestKey)
	require.NoError(t, err)
	// the node's window is in the STAGE's frames; before the stage's origin the
	// part is simply already up (its own first frame is what shows at frame 0)
	at := s.at(from)
	if at < 0 {
		at = 0
	}
	ref.AtFrame = afIntPtr(at)
	ref.FrameCount = manifest.FrameCount
	ref.FPS = film01FPS
	ref.Assets = []videoapp.NodeAssetBinding{{AssetID: manifest.Assets[0].AssetID, Key: assetKey, SHA256: task27SHA(sceneBytes)}}
	if _, err := s.loader.Load(t.Context(), ref); err != nil {
		t.Fatalf("%s does not load: %v", p.Name, err)
	}
	el := videoapp.Element{
		ID: s.unique(p.Name), Type: videoapp.ElementNode, X: x, Y: y, W: manifest.Viewport.Width, H: manifest.Viewport.Height, Z: len(s.ir.Elements), Node: ref,
	}
	s.ir.Elements = append(s.ir.Elements, el)
	return el
}

// text puts a line of type on the stage over the frames [from, to): the
// first frame it shows is `from` and the last is to-1. to <= 0: to the end
// of the film.
//
// fades: it fades in over 6 frames where it comes in and fades out over the
// last 6. The fades carry no anchor on purpose — on an element with a window
// the host starts a fadeIn where the window opens and ends a fadeOut where it
// closes. (The window is [StartFrame+1, EndFrame], hence from-1 and to-1.)
func (s *film01Stage) text(id, line string, x, y, w, h, size float64, weight float64, color string, from, to int, fades bool, extra ...func(*videoapp.Element)) videoapp.Element {
	el := videoapp.Element{
		ID: s.unique(id), Type: videoapp.ElementText, Text: line, X: x, Y: y, W: w, H: h, Z: 40 + len(s.ir.Elements),
		FontSize: size, FontWeight: weight, Color: color, TextAlign: "center", FontFamily: "Noto Sans SC Sub",
	}
	s.window(id, &el, from, to, fades)
	for _, f := range extra {
		f(&el)
	}
	s.ir.Elements = append(s.ir.Elements, el)
	return el
}

// A caption: the one line of type under the main band that says what is
// going on. There are several in the film and they all look the same, so
// they are made here — the look is written once, in this function.
//
// It was 40 px in an 80 px box at y 1540 and read faint on the frames
// (seen, not measured). The box is now centred on the same line as before,
// so the caption sits where it did.
const (
	film01CaptionY    = 1512.0 // the top of the caption's box
	film01CaptionH    = 104.0
	film01CaptionSize = 52.0
	film01CaptionInk  = "#efeaf8"
)

// caption puts a line in the caption band from beat `from` to beat `until`
// (until <= 0: to the end of the film), fading in where it comes and out
// where it goes. In BEATS.
func (s *film01Stage) caption(id, line string, from, until int) videoapp.Element {
	el := videoapp.Element{
		ID: s.unique(id), Type: videoapp.ElementText, Text: line, X: 60, Y: film01CaptionY, W: 960, H: film01CaptionH, Z: 40 + len(s.ir.Elements),
		FontSize: film01CaptionSize, FontWeight: 500, Color: film01CaptionInk, TextAlign: "center", FontFamily: "Noto Sans SC Sub",
	}
	to := 0
	if until > 0 {
		to = beatF(until)
	}
	s.window(id, &el, beatF(from), to, true)
	s.ir.Elements = append(s.ir.Elements, el)
	return el
}

// window sets an element's time window and its fades over the film's frames
// [from, to): the first frame it shows is `from` and the last is to-1
// (to <= 0: to the end of the film). It is what text and image share —
// VISIBILITY belongs to the window, the fades to opacity.
func (s *film01Stage) window(id string, el *videoapp.Element, from, to int, fades bool) {
	t := s.t
	t.Helper()
	require.GreaterOrEqualf(t, from, 0, "%s: from", id)
	if to <= 0 {
		to = film01Total
	}
	require.Lessf(t, from, to, "%s: an empty range", id)
	// whether the element is up to the END of the film is the caller's to,
	// read before the window is clamped to what this stage holds
	toTheEnd := to >= film01Total
	// the window is in the STAGE's frames; clamp it to what the stage holds
	opensBeforeWindow := from < s.origin
	from, to = max(s.at(from), 0), min(s.at(to), s.length)
	if from > 0 {
		el.StartFrame = afIntPtr(from - 1)
	}
	if !toTheEnd {
		// it ends on a frame of the film, and that frame is the last one of
		// the stage when the stage is a window that ends where it does
		// (act I's title ends on beat 16 and the window on act I ends on beat
		// 16 too). Judged by the clamped to, it looked as if it ran to the
		// end and got no EndFrame at all — and an element with a fade and no
		// window has its fadeOut resolved to frame 0: the title was gone by
		// frame 12 ON THE WINDOW, and was never gone in the film.
		el.EndFrame = afIntPtr(to - 1)
	}
	// The fades carry no anchor on purpose — on an element with a window the
	// host starts a fadeIn where the window opens and ends a fadeOut where it
	// closes. A text that was ALREADY UP when a window on the film opens has
	// played its fade-in before the window: giving it one here would play it
	// again over the window's first frames (measured: fully up on frame 0,
	// gone by frame 6). So it fades out only.
	if fades && from+6 < to {
		anims := []videoapp.ElementAnimation{}
		if !opensBeforeWindow {
			anims = append(anims, videoapp.ElementAnimation{ID: s.unique(id + "-in"), Type: "fadeIn", DurationFrames: 6})
		}
		anims = append(anims, videoapp.ElementAnimation{ID: s.unique(id + "-out"), Type: "fadeOut", DurationFrames: 6})
		el.Animations = append(el.Animations, anims...)
	}
}

// fadeOutBefore makes an element already on the stage fade out over the six
// frames that end on frame `until` — whether or not it was put up with
// fades. For an element that must be VISIBLE on the frame it comes in (a
// part that pops in: its first frame already shows it at 0.6x) and must not
// be cut off at the end of its act: the fades flag would fade it in as
// well, and on the frame it comes in it would be transparent — which is
// the fault the pop was put there to cure.
//
// The fade carries its own frame (AtFrame), so it does not depend on the
// element having a window at its end: on a window on the film, as anywhere.
//
// `id` is the element's id on the stage — what part, text, image or
// svgImage returned. The element is looked up and changed THERE: the first
// version took a pointer to the element the putter returned and changed
// that — a copy, since the putters append the element to the stage and hand
// back their own — and the fade was written into nothing (measured: the
// sidekick's animations held its pop and no fade, and 83506 px of it were
// still on the act's last frame).
func (s *film01Stage) fadeOutBefore(id string, until int) {
	at := s.at(until) - 6
	require.GreaterOrEqualf(s.t, at, 0, "%s: the fade-out must begin on or after the stage's first frame", id)
	for i := range s.ir.Elements {
		if s.ir.Elements[i].ID != id {
			continue
		}
		s.ir.Elements[i].Animations = append(s.ir.Elements[i].Animations, videoapp.ElementAnimation{
			ID: s.unique(id + "-out"), Type: "fadeOut", DurationFrames: 6, AtFrame: afIntPtr(at),
		})
		return
	}
	s.t.Fatalf("fadeOutBefore: no element on the stage has the id %q", id)
}

// image puts a frozen drawing on the stage as an ORDINARY element over the
// frames [from, to), at (x, y) sized w x h — as opposed to part, which puts
// up a frozen PACKAGE (a node). The difference is who may move it: a node
// carries no host animation (its motion is inside the package), an image may
// carry any of the host's (move, scaleIn, resize...) — so a drawing that the
// HOST has to move (a viewfinder closing in, a stamp coming down) goes up
// this way.
//
// `part` is the name of the frozen package; its scene.svg is what is put up
// (the package itself is not loaded). The drawing is still made and
// sanitized with the freeze tool, and the type it is served as is the one the
// package DECLARES for its asset: the store only has bytes, and served
// without a type they come as application/octet-stream and the browser
// refuses to decode them (measured: "image decode failed").
//
// extra edits the element after it is placed and windowed: give it its
// animations there, in the FILM's frames (shift them with s.at).
func (s *film01Stage) image(id, part string, x, y, w, h float64, from, to int, fades bool, extra ...func(*videoapp.Element)) videoapp.Element {
	t := s.t
	t.Helper()
	dir := filepath.Join(film01Root, "parts", part)
	svg, err := os.ReadFile(filepath.Join(dir, "scene.svg"))
	require.NoError(t, err, "%s: run reports/film-01/make-all.mjs first", part)
	var manifest struct {
		Assets []struct{ AssetID, MimeType, Hash string } `json:"assets"`
	}
	manifestBytes, err := os.ReadFile(filepath.Join(dir, "node.manifest.json"))
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(manifestBytes, &manifest))
	require.Len(t, manifest.Assets, 1, "%s: the package declares one asset", part)
	require.Equal(t, "sha256:"+task27SHA(svg), manifest.Assets[0].Hash, "%s: scene.svg must be the bytes the package declares", part)
	require.NotEmpty(t, manifest.Assets[0].MimeType, "%s: the package declares the type of its asset", part)

	key := "video/ws-demo/film01/" + s.unique(id) + ".svg"
	s.store.objects[key] = svg
	s.declared[key] = manifest.Assets[0].MimeType
	el := videoapp.Element{
		ID: s.unique(id), Type: videoapp.ElementImage, Src: key, X: x, Y: y, W: w, H: h, Z: 20 + len(s.ir.Elements),
	}
	s.window(id, &el, from, to, fades)
	for _, f := range extra {
		f(&el)
	}
	s.ir.Elements = append(s.ir.Elements, el)
	return el
}

// unique gives an element an id no earlier element on the stage has.
func (s *film01Stage) unique(want string) string {
	used := map[string]bool{}
	for _, el := range s.ir.Elements {
		used[el.ID] = true
	}
	id, n := want, 2
	for used[id] {
		id = want + "-" + string(rune('0'+n))
		n++
	}
	return id
}

// html projects the stage.
func (s *film01Stage) html() []byte {
	s.t.Helper()
	require.NoError(s.t, videoapp.Validate(s.ir))
	resolver := videoapp.DataURIResolver{Loader: func(ctx context.Context, key string) (io.ReadCloser, storagex.Object, error) {
		body, obj, err := s.store.Open(ctx, key)
		if err == nil {
			// an image put up with image() is served as the type its package
			// declared; the store itself has no type for an object
			obj.ContentType = s.declared[key]
		}
		return body, obj, err
	}}
	html, err := videoapp.NewProjector(resolver).WithNodes(s.loader).HTML(s.t.Context(), s.ir, "")
	require.NoError(s.t, err)
	return html
}
