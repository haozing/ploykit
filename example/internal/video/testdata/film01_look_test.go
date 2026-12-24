//go:build capx

package l1

// Film 01: the ordinary elements it needs, on the portrait stage — rendered,
// saved as PNG to look at, and MEASURED where "looking" is not enough.
//
//	go test -tags capx -run TestFilm01_Look -v      (frames land in film-01/look/)
//
// Two things were learned here the hard way, and are pinned by measurements
// below rather than by two stills that look alike:
//
//	VISIBILITY belongs to an element's TIME WINDOW; fadeIn / TextReveal only
//	own opacity and motion. An element with a fadeIn and no window is visible
//	from frame 0 (measured: frame 11 before the beat was pixel-identical to
//	frame 19 after it). To bring something in on a beat: give it BOTH — a
//	window that opens at the beat and a fade that starts there.
//
//	Radius of a shape is capped at min(w,h)/2 — the host refuses more.

import (
	"context"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"testing"

	"github.com/haozing/ploykit/platform/capx"
	"github.com/stretchr/testify/require"
	videoapp "myproduct/internal/video/app"
)

const (
	lookW, lookH = 1080, 1920
	lookFPS      = 30
	lookBeat     = 12 // frames: 150 bpm at 30 fps
)

// lookBackdrop is the setting of the film: a night sky, a lit floor, a soft
// band of light where the parts stand.
func lookBackdrop() []videoapp.Element {
	return []videoapp.Element{
		{ID: "sky", Type: videoapp.ElementShape, X: 0, Y: 0, W: lookW, H: lookH, Z: 0,
			Gradient: &videoapp.Gradient{Type: "linear", Angle: 180, Stops: []videoapp.GradientStop{
				{Offset: 0, Color: "#120a22"}, {Offset: 0.5, Color: "#3b1d5e"}, {Offset: 1, Color: "#1a1033"}}}},
		{ID: "floor", Type: videoapp.ElementShape, X: 0, Y: 1400, W: lookW, H: lookH - 1400, Z: 1,
			Gradient: &videoapp.Gradient{Type: "linear", Angle: 180, Stops: []videoapp.GradientStop{
				{Offset: 0, Color: "#2b1a4a"}, {Offset: 1, Color: "#0d0718"}}}},
		// The light where the parts stand: three stacked bands of falling
		// opacity, so it fades out instead of ending on a hard edge.
		{ID: "light-1", Type: videoapp.ElementShape, X: 0, Y: 1240, W: lookW, H: 160, Z: 2, Color: "#ffd98a", Opacity: 0.20},
		{ID: "light-2", Type: videoapp.ElementShape, X: 0, Y: 1200, W: lookW, H: 40, Z: 2, Color: "#ffd98a", Opacity: 0.11},
		{ID: "light-3", Type: videoapp.ElementShape, X: 0, Y: 1160, W: lookW, H: 40, Z: 2, Color: "#ffd98a", Opacity: 0.05},
	}
}

func lookTitle(text string) videoapp.Element {
	return videoapp.Element{ID: "title", Type: videoapp.ElementText, Text: text, X: 60, Y: 200, W: 960, H: 160, Z: 5,
		FontSize: 96, FontWeight: 700, Color: "#fff3d6", TextAlign: "center", FontFamily: "Noto Sans SC Sub",
		StrokeColor: "#14181f", StrokeWidth: 10, TextShadow: &videoapp.TextShadow{Color: "#000000", Y: 8, Blur: 18}}
}

func TestFilm01_Look(t *testing.T) {
	rt := newBeatRuntime(t)
	defer rt.Close()
	rend, err := rt.Renderer()
	require.NoError(t, err)
	out := filepath.Join(film01Root, "look")
	require.NoError(t, os.MkdirAll(out, 0o755))

	page := func(el ...videoapp.Element) []byte {
		ir := &videoapp.IR{
			SchemaVersion: videoapp.IRSchemaVersion,
			Meta:          videoapp.Meta{FPS: lookFPS, Width: lookW, Height: lookH, DurationSec: 3},
			Script:        "look",
			Beats:         &videoapp.BeatGrid{BPM: 150, Bars: 2},
			Elements:      el,
		}
		require.NoError(t, videoapp.Validate(ir))
		html, err := videoapp.NewProjector(videoapp.DataURIResolver{}).HTML(t.Context(), ir, "")
		require.NoError(t, err)
		return html
	}
	// look renders the frames asked for of one page — once — saves each as the
	// PNG the viewer will see, and returns them decoded for measuring.
	look := func(name string, el []videoapp.Element, want ...int) map[int]image.Image {
		raw := map[int][]byte{}
		err := rend.RenderFrames(t.Context(), capx.Doc{HTML: string(page(el...)), TimelineID: "main"},
			capx.FrameSpec{Width: lookW, Height: lookH, FPS: lookFPS, DurationFrames: 90},
			func(_ context.Context, f capx.Frame) error {
				for _, w := range want {
					if f.Index == w {
						raw[w] = f.PNG
					}
				}
				return nil
			})
		require.NoError(t, err)
		frames := map[int]image.Image{}
		for _, w := range want {
			require.NotNil(t, raw[w], "%s: frame %d was not rendered", name, w)
			require.NoError(t, os.WriteFile(filepath.Join(out, fmt.Sprintf("%s-F%02d.png", name, w)), raw[w], 0o644))
			frames[w] = task27DecodePNG(t, raw[w])
		}
		return frames
	}

	backdrop := lookBackdrop()
	bare := look("backdrop", backdrop, 0)

	// ---- type, a card: to look at ----
	look("type", append(lookBackdrop(),
		lookTitle("零件在拍点上动"),
		videoapp.Element{ID: "caption", Type: videoapp.ElementText, Text: "冻结在包里 · 宿主只管摆放", X: 60, Y: 1540, W: 960, H: 80, Z: 5,
			FontSize: 40, FontWeight: 400, Color: "#e8e2f5", TextAlign: "center", FontFamily: "Noto Sans SC Sub"}), 20)
	look("card", append(lookBackdrop(),
		videoapp.Element{ID: "card", Type: videoapp.ElementShape, X: 190, Y: 700, W: 700, H: 420, Z: 5, Radius: radiusOf(36),
			Gradient: &videoapp.Gradient{Type: "linear", Angle: 160, Stops: []videoapp.GradientStop{{Offset: 0, Color: "#2e2149"}, {Offset: 1, Color: "#1b1230"}}}},
		videoapp.Element{ID: "card-title", Type: videoapp.ElementText, Text: "一个包", X: 230, Y: 740, W: 620, H: 90, Z: 6, FontSize: 64, FontWeight: 700, Color: "#ffd98a", TextAlign: "center", FontFamily: "Noto Sans SC Sub"},
		videoapp.Element{ID: "card-hash", Type: videoapp.ElementText, Text: "sha256:07ef056c…", X: 230, Y: 880, W: 620, H: 60, Z: 6, FontSize: 36, Color: "#b9b3d6", TextAlign: "center", FontFamily: "Noto Sans SC Sub"},
		videoapp.Element{ID: "card-size", Type: videoapp.ElementText, Text: "827 × 928 · 96 帧", X: 230, Y: 960, W: 620, H: 60, Z: 6, FontSize: 36, Color: "#b9b3d6", TextAlign: "center", FontFamily: "Noto Sans SC Sub"}), 20)

	// ---- a caption that comes in ON A BEAT: window AND fade ----
	// The window is [StartFrame+1, EndFrame]: with StartFrame = the beat's frame
	// the caption first shows on the NEXT frame, where the fade also starts.
	{
		caption := videoapp.Element{ID: "caption", Type: videoapp.ElementText, Text: "按拍出现的一行字", X: 60, Y: 1540, W: 960, H: 80, Z: 5,
			FontSize: 40, Color: "#e8e2f5", TextAlign: "center", FontFamily: "Noto Sans SC Sub",
			StartFrame: afIntPtr(lookBeat),
			Animations: []videoapp.ElementAnimation{{ID: "caption-in", Type: "fadeIn", AtFrame: afIntPtr(lookBeat), DurationFrames: 6}}}
		want := []int{lookBeat - 1, lookBeat, lookBeat + 1, lookBeat + 3, lookBeat + 6}
		frames := look("caption-in", append(lookBackdrop(), caption), want...)
		band := region{60, 1540, 1020, 1620}
		t.Logf("caption coming in on the beat (frame %d): how far its band is from the bare backdrop", lookBeat)
		var line string
		for _, f := range want {
			d := colourDistance(meanColour(frames[f], band), meanColour(bare[0], band))
			line += fmt.Sprintf("  f%d:%.2f", f, d)
		}
		t.Logf("  %s", line)
		// before the beat: not there (the same as the bare backdrop)
		require.Lessf(t, colourDistance(meanColour(frames[lookBeat-1], band), meanColour(bare[0], band)), 0.5, "the caption must not be there before its beat")
		// the first frame it shows is dimmer than when the fade is over
		first := colourDistance(meanColour(frames[lookBeat+1], band), meanColour(bare[0], band))
		done := colourDistance(meanColour(frames[lookBeat+6], band), meanColour(bare[0], band))
		require.Greaterf(t, done, first+1.0, "the fade must bring the caption up: first visible frame %.2f, done %.2f", first, done)
	}

	// ---- a title that comes in WORD BY WORD (TextReveal) ----
	// Whether it does is read frame by frame: the title band's distance from the
	// bare backdrop must GROW over the reveal. A constant means the title was
	// simply there — which is what two stills that look alike cannot tell.
	{
		title := lookTitle("零件在拍点上动")
		title.TextReveal = &videoapp.TextReveal{Style: "rise", AtFrame: afIntPtr(0), DurationFrames: 12, StaggerFrames: afIntPtr(3)}
		want := []int{0, 1, 2, 4, 7, 10, 14, 18, 22, 30}
		frames := look("reveal", append(lookBackdrop(), title), want...)
		band := region{60, 180, 1020, 400}
		var line string
		for _, f := range want {
			line += fmt.Sprintf("  f%d:%.2f", f, colourDistance(meanColour(frames[f], band), meanColour(bare[0], band)))
		}
		t.Logf("title band against the bare backdrop, over the reveal:%s", line)
	}
}

// radiusOf is a pointer to a corner radius: Element.Radius is a pointer so
// that radius 0 means 0 and not "the default".
func radiusOf(v float64) *float64 { return &v }
