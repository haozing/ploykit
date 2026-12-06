//go:build capx

package l1

// Node public events → host beat choreography, real render (remediation plan
// Task 7 Step 3, F-03). One 6s@30 composition where every host beat is
// anchored on a node's PUBLIC event window (BeatMoment.NodeEvent →
// ResolveNodeEvent):
//
//	hero-enter = hero.enter.start  (comparison-demo, 90f, events enter {0,12})
//	                 → native title fadeIn at +2, caption fadeIn at +8 and a
//	                   pulse effect at +4 — one event driving three host
//	                   moments (native element / subtitle / "sfx" instant).
//	char-done  = char.complete.end (char-probe, 60f, events enter {0,0},
//	                   complete {0,60})
//	                 → the SECOND node (trailer, loop-char 120f) is placed via
//	                   node.atBeat on that moment: window [60,180).
//
// The event windows come from the verified manifests only
// (DescriptorFromManifest → NodeRef.Events) — the test fabricates nothing.
//
// Fixture mapping note: the packages verified on this machine declare
// enter/complete only, so the plan's `hero.step.reveal` reads as the package's
// public `enter` boundary here; the +event.Start arithmetic against a
// non-zero window start and the full fail-closed matrix (undeclared names,
// internal ids, wrong boundaries) are pinned at unit level in
// app/node_events_test.go.
//
// Run:
//	cd example && CAPX_TEST_CHROME='<chrome.exe>' go test -tags capx \
//	  ./internal/video/testdata -run 'TestNodeEventChoreography' -count=1

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/haozing/ploykit/platform/capx"
	"github.com/haozing/ploykit/platform/storagex"
	"github.com/stretchr/testify/require"

	videoapp "myproduct/internal/video/app"
)

// choreographyIR builds the full positive fixture. All three packages are
// loaded through the hash-verifying loader so the NodeRef event snapshots are
// manifest truth.
func choreographyIR(t *testing.T) (*videoapp.IR, *task27Store, *videoapp.NodePackageLoader) {
	t.Helper()
	store := newTask27Store()
	loader := &videoapp.NodePackageLoader{Store: store, Workspace: "ws-demo"}

	heroRef := fpsLoadComparison(t, store, loader)              // window [0,90), enter {0,12}
	charRef := auditLoadNode(t, store, loader, "audit-node", 0) // window [0,60), complete {0,60}
	trailerRef := auditLoadNode(t, store, loader, "audit-node-loop", 0)
	trailerRef.AtFrame = nil
	trailerRef.AtBeat = &videoapp.BeatRef{Moment: "char-done"} // event-anchored window [60,180)

	ir := &videoapp.IR{
		SchemaVersion: videoapp.IRSchemaVersion,
		Meta:          videoapp.Meta{FPS: 30, Width: 1080, Height: 1920, DurationSec: 6},
		Script:        "Node 公开事件编排：hero.enter 驱动标题/字幕/音效时刻，char.complete.end 驱动第二节点。",
		Elements: []videoapp.Element{
			{ID: "hero", Type: videoapp.ElementNode, X: 60, Y: 100, W: 960, H: 540, Z: 1, Node: heroRef},
			{ID: "char", Type: videoapp.ElementNode, X: 60, Y: 700, W: 240, H: 220, Z: 2, Node: charRef},
			{ID: "trailer", Type: videoapp.ElementNode, X: 360, Y: 700, W: 240, H: 260, Z: 2, Node: trailerRef},
			{ID: "title", Type: "text", Text: "事件驱动标题", Color: "#FF3D8A", FontSize: 72,
				X: 60, Y: 1300, W: 900, H: 120, Z: 5,
				// Visibility rides the element window ([StartFrame+1, EndFrame],
				// ordinary-element semantics), opacity rides the fadeIn — the
				// two axes are orthogonal by design (timeline-builder P0-2).
				// The window start is the SAME event-derived frame the fade
				// anchors on (flat-frame bridge; asserted below).
				StartFrame: afIntPtr(2), EndFrame: afIntPtr(180),
				Animations: []videoapp.ElementAnimation{{
					ID: "title-in", Type: "fadeIn", DurationFrames: 12,
					AtBeat: &videoapp.BeatRef{Moment: "hero-enter", OffsetFrames: 2},
				}},
			},
			{ID: "caption", Type: "text", Text: "同一事件驱动字幕", Color: "#FFC53D", FontSize: 48,
				X: 60, Y: 1460, W: 900, H: 90, Z: 5,
				StartFrame: afIntPtr(8), EndFrame: afIntPtr(180),
				Animations: []videoapp.ElementAnimation{{
					ID: "caption-in", Type: "fadeIn", DurationFrames: 12,
					AtBeat: &videoapp.BeatRef{Moment: "hero-enter", OffsetFrames: 8},
				}},
			},
		},
		Effects: []videoapp.Effect{{
			ID: "fx-pop", Type: "pulse", TargetElementID: "title",
			// Effects carry the pre-existing word-or-atFrame base gate, so the
			// event-anchored effect ships its resolved AtFrame alongside the
			// AtBeat — Validate's checkRef enforces the agreement (the same
			// TimeContract unification check elements get).
			AtFrame: afIntPtr(4),
			AtBeat:  &videoapp.BeatRef{Moment: "hero-enter", OffsetFrames: 4},
			Params:  json.RawMessage(`{"scale":1.25}`),
		}},
		Beats: &videoapp.BeatGrid{BPM: 120, Bars: 64, Moments: []videoapp.BeatMoment{
			{ID: "hero-enter", NodeEvent: &videoapp.NodeEventRef{
				ElementID: "hero", Name: "enter", Boundary: videoapp.EventStart}},
			{ID: "char-done", NodeEvent: &videoapp.NodeEventRef{
				ElementID: "char", Name: "complete", Boundary: videoapp.EventEnd}},
		}},
	}
	require.NoError(t, videoapp.Validate(ir))
	return ir, store, loader
}

// TestNodeEventChoreography_FailClosed pins the write-gate negatives on the
// real fixture WITHOUT rendering: an undeclared (private) event name, a
// node-internal id and a wrong boundary are all field-level errors.
func TestNodeEventChoreography_FailClosed(t *testing.T) {
	cases := []struct {
		name    string
		mutate  func(m *videoapp.BeatMoment)
		wantErr string
	}{
		{
			name:    "undeclared event name",
			mutate:  func(m *videoapp.BeatMoment) { m.NodeEvent.Name = "step.reveal" },
			wantErr: "does not declare public event",
		},
		{
			name:    "node-internal id is not host-addressable",
			mutate:  func(m *videoapp.BeatMoment) { m.NodeEvent.ElementID = "hero-inner-card" },
			wantErr: "no element with this id",
		},
		{
			name:    "wrong boundary",
			mutate:  func(m *videoapp.BeatMoment) { m.NodeEvent.Boundary = "middle" },
			wantErr: "boundary",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ir, _, _ := choreographyIR(t)
			m := ir.Beats.Moment("hero-enter")
			require.NotNil(t, m)
			tc.mutate(m)
			err := videoapp.Validate(ir)
			require.Error(t, err)
			require.Contains(t, err.Error(), tc.wantErr)
			require.Contains(t, err.Error(), "nodeEvent", "error must be field-level: %v", err)
		})
	}
}

// TestNodeEventChoreography_Capx renders the composition through the real
// capx path and asserts each host moment lands on its event-derived frame in
// actual pixels.
func TestNodeEventChoreography_Capx(t *testing.T) {
	ir, store, loader := choreographyIR(t)

	// Unified computation pins BEFORE rendering (ResolveBeats is idempotent —
	// the projector re-resolves the same values).
	require.NoError(t, videoapp.ResolveBeats(ir))
	title, err := videoapp.BeatFrame(ir, &videoapp.BeatRef{Moment: "hero-enter", OffsetFrames: 2})
	require.NoError(t, err)
	require.Equal(t, 2, title, "hero S=0 + enter.start 0 + offset 2")
	caption, err := videoapp.BeatFrame(ir, &videoapp.BeatRef{Moment: "hero-enter", OffsetFrames: 8})
	require.NoError(t, err)
	require.Equal(t, 8, caption)
	pulse, err := videoapp.BeatFrame(ir, &videoapp.BeatRef{Moment: "hero-enter", OffsetFrames: 4})
	require.NoError(t, err)
	require.Equal(t, 4, pulse)
	require.Equal(t, 2, *ir.Elements[3].Animations[0].AtFrame)
	require.Equal(t, 8, *ir.Elements[4].Animations[0].AtFrame)
	require.Equal(t, 4, *ir.Effects[0].AtFrame)
	trailerWindow, err := videoapp.ResolveNodeEvent(ir, videoapp.NodeEventRef{
		ElementID: "char", Name: "complete", Boundary: videoapp.EventEnd,
	})
	require.NoError(t, err)
	require.Equal(t, 60, trailerWindow, "char S=0 + complete.end 60")

	resolver := videoapp.DataURIResolver{Loader: func(ctx context.Context, key string) (io.ReadCloser, storagex.Object, error) {
		return store.Open(ctx, key)
	}}
	html, err := videoapp.NewProjector(resolver).WithNodes(loader).HTML(t.Context(), ir, "")
	require.NoError(t, err)
	require.Contains(t, string(html), "NodeConsumer")

	enabled := true
	rt, err := capx.New(capx.Config{
		Enabled: &enabled, ChromePath: chromePath(t), FFMpegPath: ffmpegPath(t), PoolSize: 1,
	})
	require.NoError(t, err)
	defer rt.Close()
	require.True(t, rt.Available())
	rend, err := rt.Renderer()
	require.NoError(t, err)

	kept := map[int]bool{1: true, 6: true, 14: true, 59: true, 61: true}
	frames := map[int][]byte{}
	err = rend.RenderFrames(t.Context(),
		capx.Doc{HTML: string(html), TimelineID: "main"},
		capx.FrameSpec{Width: 1080, Height: 1920, FPS: 30, DurationFrames: 180},
		func(_ context.Context, frame capx.Frame) error {
			if kept[frame.Index] {
				frames[frame.Index] = frame.PNG
			}
			return nil
		})
	require.NoError(t, err)
	require.Len(t, frames, len(kept))

	for idx := range kept {
		require.NoError(t, os.MkdirAll(filepath.Join("node-event-choreography"), 0o755))
		require.NoError(t, os.WriteFile(
			filepath.Join("node-event-choreography", "frame-"+itoaPad(idx)+".png"),
			frames[idx], 0o644))
	}

	// Sanity: the hero node (page background) really paints.
	heroInk := countRegion(dec(t, frames[1]), [4]int{60, 100, 1020, 640}, whiteish)
	require.Greater(t, heroInk, 10000, "hero node must paint its page background")

	// hero-enter.start +2 drives the native title: absent before frame 2,
	// visibly fading in by frame 6 (opacity ≈ 1/3), caption still absent
	// (its +8 anchor has not fired).
	titleRegion := [4]int{60, 1290, 1000, 1430}
	require.Zero(t, countRegion(dec(t, frames[1]), titleRegion, pinkish),
		"title must be invisible before its event-derived anchor")
	titleAt6 := countRegion(dec(t, frames[6]), titleRegion, pinkish)
	require.Greaterf(t, titleAt6, 200, "title must fade in after frame 2 (got %d px)", titleAt6)

	// The SAME event drives the caption (+8) and the pulse (+4): caption still
	// absent at 6, present at 14; the pulse re-anchored the title's scale, so
	// also assert the effect frame was resolved above (== 4).
	captionRegion := [4]int{60, 1450, 1000, 1560}
	require.Zero(t, countRegion(dec(t, frames[6]), captionRegion, amberish),
		"caption must be invisible before its +8 anchor on the same event")
	captionAt14 := countRegion(dec(t, frames[14]), captionRegion, amberish)
	require.Greaterf(t, captionAt14, 200, "caption must be visible after frame 8 (got %d px)", captionAt14)

	// char-probe window [0,60): visible at 59, gone at 61.
	charRegion := [4]int{60, 700, 300, 920}
	require.Greater(t, countRegion(dec(t, frames[59]), charRegion, blueish), 100,
		"char node must be visible inside its own window")
	require.Zero(t, countRegion(dec(t, frames[61]), charRegion, blueish),
		"char node must hide once its frameCount is exhausted")

	// char.complete.end drives the trailer node: window [60,180) — absent at
	// 59, present at 61. This is the second-node choreography leg.
	trailerRegion := [4]int{360, 700, 600, 960}
	require.Zero(t, countRegion(dec(t, frames[59]), trailerRegion, blueish),
		"trailer must not exist before char.complete.end")
	trailerAt61 := countRegion(dec(t, frames[61]), trailerRegion, blueish)
	require.Greaterf(t, trailerAt61, 100, "trailer must appear exactly after char.complete.end (got %d px)", trailerAt61)
}

// ---- pixel predicates -------------------------------------------------------

func dec(t *testing.T, data []byte) image.Image {
	t.Helper()
	img, err := png.Decode(bytes.NewReader(data))
	require.NoError(t, err)
	return img
}

func countRegion(img image.Image, reg [4]int, pred func(r, g, b uint8) bool) int {
	count := 0
	for y := reg[1]; y < reg[3]; y++ {
		for x := reg[0]; x < reg[2]; x++ {
			r, g, b, _ := img.At(x, y).RGBA()
			if pred(uint8(r>>8), uint8(g>>8), uint8(b>>8)) {
				count++
			}
		}
	}
	return count
}

func itoaPad(v int) string {
	return string([]byte{byte('0' + (v/10)%10), byte('0' + v%10)})
}

func whiteish(r, g, b uint8) bool { return r > 200 && g > 200 && b > 200 }
func pinkish(r, g, b uint8) bool  { return r > 60 && r > g*2 && uint16(r) > uint16(b)+uint16(b)/2 }
func amberish(r, g, b uint8) bool { return r > 80 && g > 60 && uint16(r)+uint16(g) > uint16(b)*2+40 }
func blueish(r, g, b uint8) bool  { return int(b) > int(r)+50 && int(b) > int(g)+10 }
