//go:build capx

package l1

// Multi-segment TempoMap real render (remediation plan Task 14 Step 4, F-05):
// one composition, one IR — a 150 BPM segment takes over from 120 BPM at
// frame 120 — with native fade-ins anchored on beats from BOTH segments.
// The transition frame must be exact (no re-render-per-BPM, no concat).
//
// Run:
//	cd example && CAPX_TEST_CHROME='<chrome.exe>' go test -tags capx \
//	  ./internal/video/testdata -run 'TestTempoMap' -count=1

import (
	"context"
	"io"
	"testing"

	"github.com/haozing/ploykit/platform/capx"
	"github.com/haozing/ploykit/platform/storagex"
	"github.com/stretchr/testify/require"

	videoapp "myproduct/internal/video/app"
)

func tempoIR(t *testing.T) (*videoapp.IR, *task27Store, *videoapp.NodePackageLoader) {
	t.Helper()
	store := newTask27Store()
	loader := &videoapp.NodePackageLoader{Store: store, Workspace: "ws-demo"}
	ref := fpsLoadComparison(t, store, loader)

	ir := &videoapp.IR{
		SchemaVersion: videoapp.IRSchemaVersion,
		Meta:          videoapp.Meta{FPS: 30, Width: 1080, Height: 1920, DurationSec: 8},
		Script:        "多段 TempoMap：120BPM → 150BPM @帧120，原生动画锚在两段的节拍上。",
		Elements: []videoapp.Element{
			{ID: "hero", Type: videoapp.ElementNode, X: 60, Y: 100, W: 960, H: 540, Z: 1, Node: ref},
			// 段 a 的节拍锚（120BPM bar2 = 120f——正是转场帧）：fadeIn +2。
			{ID: "a-title", Type: "text", Text: "120 段标题", Color: "#FF3D8A", FontSize: 64,
				X: 60, Y: 1300, W: 900, H: 100, Z: 5,
				StartFrame: afIntPtr(122), EndFrame: afIntPtr(200),
				Animations: []videoapp.ElementAnimation{{
					ID: "a-in", Type: "fadeIn", DurationFrames: 10,
					AtBeat: &videoapp.BeatRef{Segment: segp("a"), Bar: ip(2), Beat: fp(0), OffsetFrames: 2},
				}},
			},
			// 段 b 的节拍锚（150BPM bar1 = 120+48 = 168f）：fadeIn +2。
			{ID: "b-title", Type: "text", Text: "150 段标题", Color: "#FFC53D", FontSize: 64,
				X: 60, Y: 1460, W: 900, H: 100, Z: 5,
				StartFrame: afIntPtr(170), EndFrame: afIntPtr(240),
				Animations: []videoapp.ElementAnimation{{
					ID: "b-in", Type: "fadeIn", DurationFrames: 10,
					AtBeat: &videoapp.BeatRef{Segment: segp("b"), Bar: ip(1), Beat: fp(0), OffsetFrames: 2},
				}},
			},
		},
		Tempo: &videoapp.TempoMap{Segments: []videoapp.TempoSegment{
			{ID: "a", StartFrame: 0, BPM: 120, BeatsPerBar: 4},
			{ID: "b", StartFrame: 120, BPM: 150, BeatsPerBar: 4},
		}},
	}
	require.NoError(t, videoapp.Validate(ir))
	require.NoError(t, videoapp.ResolveBeats(ir))
	// 解析后的统一计算钉住转场：段 a bar2 = 120（转场帧精确）、段 b bar1 = 168。
	aFrame, err := videoapp.BeatFrame(ir, &videoapp.BeatRef{Segment: segp("a"), Bar: ip(2), Beat: fp(0)})
	require.NoError(t, err)
	require.Equal(t, 120, aFrame, "segment-a bar2 lands exactly on the transition frame")
	bFrame, err := videoapp.BeatFrame(ir, &videoapp.BeatRef{Segment: segp("b"), Bar: ip(1), Beat: fp(0)})
	require.NoError(t, err)
	require.Equal(t, 168, bFrame)
	require.Equal(t, 122, *ir.Elements[1].Animations[0].AtFrame)
	require.Equal(t, 170, *ir.Elements[2].Animations[0].AtFrame)
	return ir, store, loader
}

func ip(i int) *int         { return &i }
func fp(f float64) *float64 { return &f }
func segp(s string) *string { return &s }

func TestTempoMap_Capx(t *testing.T) {
	ir, store, loader := tempoIR(t)
	resolver := videoapp.DataURIResolver{Loader: func(ctx context.Context, key string) (io.ReadCloser, storagex.Object, error) {
		return store.Open(ctx, key)
	}}
	html, err := videoapp.NewProjector(resolver).WithNodes(loader).HTML(t.Context(), ir, "")
	require.NoError(t, err)

	enabled := true
	rt, err := capx.New(capx.Config{
		Enabled: &enabled, ChromePath: chromePath(t), FFMpegPath: ffmpegPath(t), PoolSize: 1,
	})
	require.NoError(t, err)
	defer rt.Close()
	require.True(t, rt.Available())
	rend, err := rt.Renderer()
	require.NoError(t, err)

	kept := map[int]bool{118: true, 124: true, 166: true, 172: true}
	frames := map[int][]byte{}
	err = rend.RenderFrames(t.Context(),
		capx.Doc{HTML: string(html), TimelineID: "main"},
		capx.FrameSpec{Width: 1080, Height: 1920, FPS: 30, DurationFrames: 240},
		func(_ context.Context, frame capx.Frame) error {
			if kept[frame.Index] {
				frames[frame.Index] = frame.PNG
			}
			return nil
		})
	require.NoError(t, err)
	require.Len(t, frames, len(kept))

	// 段 a 标题锚（122）：118 无、124 已现（粉）。
	aRegion := [4]int{60, 1290, 1000, 1410}
	require.Zero(t, countRegion(dec(t, frames[118]), aRegion, pinkish), "120-segment title absent before its beat anchor")
	require.Greater(t, countRegion(dec(t, frames[124]), aRegion, pinkish), 200, "120-segment title fading in at beat+2")

	// 段 b 标题锚（170）：166 无、172 已现（琥珀）。
	bRegion := [4]int{60, 1450, 1000, 1570}
	require.Zero(t, countRegion(dec(t, frames[166]), bRegion, amberish), "150-segment title absent before its beat anchor")
	require.Greater(t, countRegion(dec(t, frames[172]), bRegion, amberish), 200, "150-segment title fading in at beat+2")
}
