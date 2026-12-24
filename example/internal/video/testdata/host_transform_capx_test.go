//go:build capx

package l1

// Host transform real render (remediation plan Task 8 Step 3, F-04). One
// comparison-demo node (the fps fixture: 960x540 white page background) under
// two host transforms:
//
//	A) translate (100,200) → (300,400) over 60 frames (linear): the white
//	   page-background blob's top-left corner must land on those host coords
//	   at frame 0 (hold From), mid-window, and after frame 60 (hold To).
//	B) opacity 0→1 over 20 frames + scale 1→2 over frames 20–60, element
//	   centred at (540,670): sampled mid-opacity grey levels, the scaled
//	   blob's bounding-box height must be ≈2× and its CENTRE must not drift.
//
// Seek determinism rides on the consumer's own sampling (host_transform.go
// and node-consumer.js share the GSAP-identical formulas); the seek-vs-walk
// PNG equality below pins it end to end.
//
// Run:
//	cd example && CAPX_TEST_CHROME='<chrome.exe>' go test -tags capx \
//	  ./internal/video/testdata -run 'TestHostTransform' -count=1

import (
	"context"
	"io"
	"testing"

	"github.com/haozing/ploykit/platform/capx"
	"github.com/haozing/ploykit/platform/storagex"
	"github.com/stretchr/testify/require"

	videoapp "myproduct/internal/video/app"
)

func hostTestNodes(t *testing.T, mutate func(ref *videoapp.NodeRef)) (*videoapp.IR, *task27Store, *videoapp.NodePackageLoader) {
	t.Helper()
	store := newTask27Store()
	loader := &videoapp.NodePackageLoader{Store: store, Workspace: "ws-demo"}
	ref := fpsLoadComparison(t, store, loader)
	mutate(ref)
	ir := &videoapp.IR{
		SchemaVersion: videoapp.IRSchemaVersion,
		Meta:          videoapp.Meta{FPS: 30, Width: 1080, Height: 1920, DurationSec: 4},
		Script:        "HostTransform 实渲：宿主对整只节点做平移/透明度/等比缩放。",
		Elements: []videoapp.Element{
			{ID: "hero", Type: videoapp.ElementNode, X: 60, Y: 400, W: 960, H: 540, Z: 1, Node: ref},
		},
	}
	require.NoError(t, videoapp.Validate(ir))
	return ir, store, loader
}

func hostRenderFrames(t *testing.T, ir *videoapp.IR, store *task27Store, loader *videoapp.NodePackageLoader, frames []int) map[int][]byte {
	t.Helper()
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

	walk := map[int][]byte{}
	err = rend.RenderFrames(t.Context(),
		capx.Doc{HTML: string(html), TimelineID: "main"},
		capx.FrameSpec{Width: 1080, Height: 1920, FPS: 30, DurationFrames: 120},
		func(_ context.Context, frame capx.Frame) error {
			for _, want := range frames {
				if frame.Index == want {
					walk[frame.Index] = frame.PNG
				}
			}
			return nil
		})
	require.NoError(t, err)
	require.Len(t, walk, len(frames))
	return walk
}

// blobOrigin 在探测窗内找 whiteish 像素的最小 x/y（白色页面背景块左上角）。
func blobOrigin(t *testing.T, png []byte, probe [4]int) (int, int) {
	t.Helper()
	img := dec(t, png)
	minX, minY := -1, -1
	for y := probe[1]; y < probe[3] && minY < 0; y++ {
		for x := probe[0]; x < probe[2]; x++ {
			r, g, b, _ := img.At(x, y).RGBA()
			if whiteish(uint8(r>>8), uint8(g>>8), uint8(b>>8)) {
				if minX < 0 || x < minX {
					minX = x
				}
				if minY < 0 {
					minY = y
					break
				}
			}
		}
	}
	return minX, minY
}

func translateHostIR(t *testing.T) (*videoapp.IR, *task27Store, *videoapp.NodePackageLoader) {
	return hostTestNodes(t, func(ref *videoapp.NodeRef) {
		ref.Host = &videoapp.HostTransform{
			Translate: &videoapp.PointTween{
				From: videoapp.Point{X: 100, Y: 200}, To: videoapp.Point{X: 300, Y: 400},
				AtFrame: afIntPtr(0), DurationFrames: 60,
			},
		}
	})
}

func TestHostTransform_Capx(t *testing.T) {
	// A) translate: the whole component moves from (60,400)+(100,200) to
	// (60,400)+(300,400) — the host translate adds to the element's own box.
	translateIR, store, loader := translateHostIR(t)
	translated := hostRenderFrames(t, translateIR, store, loader, []int{0, 30, 60, 89})

	// frame 0: hold From → the white blob's top-left sits at (100,200).
	x0, y0 := blobOrigin(t, translated[0], [4]int{0, 0, 1080, 1920})
	require.InDelta(t, 160, x0, 1, "translate hold-From origin x (element 60 + host 100)")
	require.InDelta(t, 600, y0, 1, "translate hold-From origin y (element 400 + host 200)")

	// frame 30 (midpoint): (200,300).
	xm, ym := blobOrigin(t, translated[30], [4]int{0, 0, 1080, 1920})
	require.InDelta(t, 260, xm, 1)
	require.InDelta(t, 700, ym, 1)

	// frame 60+ : hold To → (300,400).
	x1, y1 := blobOrigin(t, translated[60], [4]int{0, 0, 1080, 1920})
	require.InDelta(t, 360, x1, 1)
	require.InDelta(t, 800, y1, 1)
	// Frame 89: still inside the NODE's own window [0,90) but 29 frames past
	// the translate window end — the To pose keeps holding there.
	x2, y2 := blobOrigin(t, translated[89], [4]int{0, 0, 1080, 1920})
	require.InDelta(t, 360, x2, 1, "past the tween window the To pose keeps holding")
	require.InDelta(t, 800, y2, 1)

	// Seek determinism: absolute seek to the same frames must be
	// byte-identical to the walk captures (the consumer samples statelessly).
	seekIR, seekStore, seekLoader := translateHostIR(t)
	resolver := videoapp.DataURIResolver{Loader: func(ctx context.Context, key string) (io.ReadCloser, storagex.Object, error) {
		return seekStore.Open(ctx, key)
	}}
	html, err := videoapp.NewProjector(resolver).WithNodes(seekLoader).HTML(t.Context(), seekIR, "")
	require.NoError(t, err)
	enabled := true
	rt, err := capx.New(capx.Config{
		Enabled: &enabled, ChromePath: chromePath(t), FFMpegPath: ffmpegPath(t), PoolSize: 1,
	})
	require.NoError(t, err)
	defer rt.Close()
	rend, err := rt.Renderer()
	require.NoError(t, err)
	seeker, ok := rend.(capx.FrameSeeker)
	require.True(t, ok, "renderer must implement FrameSeeker")
	require.NoError(t, seeker.SeekFrames(t.Context(),
		capx.Doc{HTML: string(html), TimelineID: "main"},
		capx.FrameSpec{Width: 1080, Height: 1920, FPS: 30, DurationFrames: 120},
		[]int{89, 0, 30}, func(_ context.Context, frame capx.Frame) error {
			require.Equal(t, translated[frame.Index], frame.PNG, "seek frame %d must equal walk", frame.Index)
			return nil
		}))

	// B) opacity 0→1 (0–20) + scale 1→2 (20–60), element centre (540,670).
	scaleIR, scaleStore, scaleLoader := hostTestNodes(t, func(ref *videoapp.NodeRef) {
		ref.Host = &videoapp.HostTransform{
			Opacity: &videoapp.ScalarTween{From: 0, To: 1, AtFrame: afIntPtr(0), DurationFrames: 20},
			Scale:   &videoapp.ScalarTween{From: 1, To: 2, AtFrame: afIntPtr(20), DurationFrames: 40, Easing: "linear"},
		}
	})
	scaled := hostRenderFrames(t, scaleIR, scaleStore, scaleLoader, []int{14, 17, 19, 20, 29, 60})

	// Opacity rides the WHOLE component. The node's internal content keeps
	// animating past its enter window, so the assertion runs against a
	// CONTROL render — the same IR with the opacity tween removed (scale
	// identical). At every probed frame the two renders share the same
	// geometry/content frame, so
	//   meanHost(f) / meanHost(29) == (f/20) × meanControl(f) / meanControl(29)
	// is content-independent by construction.
	meanRegion := func(png []byte) float64 {
		img := dec(t, png)
		var sum float64
		for y := 400; y < 940; y += 4 {
			for x := 60; x < 1020; x += 4 {
				r, g, b, _ := img.At(x, y).RGBA()
				sum += 0.299*float64(r>>8) + 0.587*float64(g>>8) + 0.114*float64(b>>8)
			}
		}
		return sum
	}
	controlIR, controlStore, controlLoader := hostTestNodes(t, func(ref *videoapp.NodeRef) {
		ref.Host = &videoapp.HostTransform{
			Scale: &videoapp.ScalarTween{From: 1, To: 2, AtFrame: afIntPtr(20), DurationFrames: 40, Easing: "linear"},
		}
	})
	control := hostRenderFrames(t, controlIR, controlStore, controlLoader, []int{14, 17, 19, 29})

	base := meanRegion(scaled[29])
	require.Greater(t, base, 0.0, "hero region must paint something")
	for _, tc := range []struct {
		frame int
		op    float64
	}{
		{14, 0.70}, {17, 0.85}, {19, 0.95},
	} {
		expected := tc.op * meanRegion(control[tc.frame]) / meanRegion(control[29])
		got := meanRegion(scaled[tc.frame]) / base
		require.InDelta(t, expected, got, 0.02, "opacity %.2f control-normalised luminance", tc.op)
	}

	// Scale bounding box: 1× blob height 540 (y 400..940); 2× blob height
	// 1080, centre y stays 670 (no drift). transform-origin is the mount
	// container centre = the component centre.
	blobRows := func(idx int) (minY, maxY int) {
		img := dec(t, scaled[idx])
		minY, maxY = -1, -1
		for y := 0; y < 1920; y++ {
			r, g, b, _ := img.At(540, y).RGBA()
			if whiteish(uint8(r>>8), uint8(g>>8), uint8(b>>8)) {
				if minY < 0 {
					minY = y
				}
				maxY = y
			}
		}
		return
	}
	minA, maxA := blobRows(20) // scale holds From = 1 at its start frame
	require.InDelta(t, 540, maxA-minA+1, 2, "1x blob height")
	require.InDelta(t, 670, float64(minA+maxA)/2, 2, "centre must not drift at 1x")
	minB, maxB := blobRows(60) // scale To = 2 held
	require.InDelta(t, 1080, maxB-minB+1, 4, "2x blob height")
	require.InDelta(t, 670, float64(minB+maxB)/2, 2, "centre must not drift at 2x")
}

// 非法 Host 值写入即拒（无需渲染）：scale To:0 经 validateNodeRef 的 host
// 分支成为字段级错误。
func TestHostTransform_FailClosed(t *testing.T) {
	store := newTask27Store()
	loader := &videoapp.NodePackageLoader{Store: store, Workspace: "ws-demo"}
	ref := fpsLoadComparison(t, store, loader)
	ref.Host = &videoapp.HostTransform{
		Scale: &videoapp.ScalarTween{From: 1, To: 0, AtFrame: afIntPtr(0), DurationFrames: 10},
	}
	ir := &videoapp.IR{
		SchemaVersion: videoapp.IRSchemaVersion,
		Meta:          videoapp.Meta{FPS: 30, Width: 1080, Height: 1920, DurationSec: 4},
		Script:        "非法 host 值必须写入即拒。",
		Elements: []videoapp.Element{
			{ID: "hero", Type: videoapp.ElementNode, X: 60, Y: 400, W: 960, H: 540, Z: 1, Node: ref},
		},
	}
	err := videoapp.Validate(ir)
	require.Error(t, err)
	require.Contains(t, err.Error(), "host")
}
