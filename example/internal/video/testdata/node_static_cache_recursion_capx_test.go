//go:build capx

package l1

// Static-subtree cache recursion — real-render proof (delivery audit P0-03,
// 2026-12-04; the JS-level stats counterpart is
// app/TestNodeConsumer_StaticCacheRecursionAndStats via
// node_consumer_static_cache_runner.mjs).
//
// The cache decision used to look ONLY at the root artifact's motion.tracks,
// so "root static + children dynamic" (the composite knowledge-grid package:
// 0 root tracks, 6/15/5/8 child tracks) was cached WHOLE — frame 0's child
// picture got cloned into every later frame. These tests use exactly that
// fixture because it is the bug's own shape:
//
//  1. TestNodeStaticCacheRecursion_DynamicChildrenAnimate — the discriminator:
//     frame 0 vs frame 60 vs frame 110 must DIFFER (the metric/chart children
//     animate opacity + progress). Under the bug the three frames were
//     pixel-identical; a threshold keeps the assertion robust while still
//     separating "frozen clone" from "real animation" by an order of
//     magnitude.
//  2. TestNodeStaticCacheRecursion_OffLaneParity — the honest on/off
//     comparison the audit demanded: the DEFAULT (cache on) document vs a
//     WithStaticCache(false) document are genuinely DIFFERENT boot scripts,
//     rendered in separate sessions; every sampled frame must be
//     byte-identical across lanes (the cache key IS the output identity).
//  3. TestNodeStaticCacheRecursion_RandomSeeks — out-of-order seek
//     determinism of the (now recursively gated) cache path: seek
//     [60, 0, 110, 30] must land the same bytes as walking 0..110 and
//     picking the same frames (state is a pure function of frame).
//
// Run:
//	cd example && CAPX_TEST_CHROME='<chrome.exe>' go test -tags capx \
//	  ./internal/video/testdata -run 'TestNodeStaticCacheRecursion' -count=1

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/haozing/ploykit/platform/capx"
	"github.com/haozing/ploykit/platform/storagex"
	"github.com/stretchr/testify/require"

	videoapp "myproduct/internal/video/app"
)

// kgLoad wires the composite knowledge-grid package (static root + 4 dynamic
// children) exactly the way the composite lane does, returning the NodeRef.
func kgLoad(t *testing.T, store *task27Store, loader *videoapp.NodePackageLoader, fontKey, fontSHA string) *videoapp.NodeRef {
	t.Helper()
	dir := filepath.Join("composite-node", "knowledge-grid")
	manifestBytes, err := os.ReadFile(filepath.Join(dir, "node.manifest.json"))
	require.NoError(t, err)
	var keys task27ManifestKeys
	require.NoError(t, json.Unmarshal(manifestBytes, &keys))
	bundleBytes, err := os.ReadFile(filepath.Join(dir, "node.bundle.json"))
	require.NoError(t, err)
	store.objects[keys.ManifestKey] = manifestBytes
	store.objects[keys.BundleKey] = bundleBytes
	// The package declares one font family; bind it the way compositeLoad does.
	for _, family := range keys.FontFamilies {
		store.objects[fontKey] = fontBytesFor(t)
		ref, lerr := loader.DescriptorFromManifest(t.Context(), keys.ManifestKey)
		require.NoError(t, lerr)
		ref.AtFrame = afIntPtr(0)
		ref.Fonts = append(ref.Fonts, videoapp.NodeFontBinding{
			ArtifactFamily: family, Key: fontKey, Family: "KaiTi Sub", SHA256: fontSHA,
		})
		_, lerr = loader.Load(t.Context(), ref)
		require.NoError(t, lerr)
		return ref
	}
	t.Fatal("knowledge-grid manifest declares no font families")
	return nil
}

func fontBytesFor(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("composite-node", "kai-subset.woff2"))
	require.NoError(t, err)
	return b
}

// kgIR builds the 4s@30 film carrying ONE knowledge-grid node (120 frames,
// window [0,120)) — the composed pilot whose children animate.
func kgIR(t *testing.T) (*videoapp.IR, *task27Store, *videoapp.NodePackageLoader) {
	t.Helper()
	store := newTask27Store()
	fontBytes := fontBytesFor(t)
	fontKey := "video/ws-demo/fonts/kai.woff2"
	fontSHA := task27SHA(fontBytes)
	store.objects[fontKey] = fontBytes
	loader := &videoapp.NodePackageLoader{Store: store, Workspace: "ws-demo"}
	ref := kgLoad(t, store, loader, fontKey, fontSHA)
	ir := &videoapp.IR{
		SchemaVersion: videoapp.IRSchemaVersion,
		Meta:          videoapp.Meta{FPS: 30, Width: 960, Height: 540, DurationSec: 4},
		Script:        "静态缓存递归修复：静态根 + 动态子件必须逐帧重采样。",
		Elements: []videoapp.Element{
			{ID: "kg", Type: videoapp.ElementNode, X: 0, Y: 0, W: 960, H: 540, Z: 1, Node: ref},
		},
	}
	require.NoError(t, videoapp.Validate(ir))
	return ir, store, loader
}

// kgProject renders the IR through the projector with the given cache flag.
func kgProject(t *testing.T, ir *videoapp.IR, store *task27Store, loader *videoapp.NodePackageLoader, staticCache bool) string {
	t.Helper()
	resolver := videoapp.DataURIResolver{Loader: func(ctx context.Context, key string) (io.ReadCloser, storagex.Object, error) {
		return store.Open(ctx, key)
	}}
	p := videoapp.NewProjector(resolver).WithNodes(loader)
	if !staticCache {
		p = p.WithStaticCache(false)
	}
	html, err := p.HTML(t.Context(), ir, "")
	require.NoError(t, err)
	return string(html)
}

// kgRenderFrames renders the listed frames (in order) from one session.
func kgRenderFrames(t *testing.T, html string, frames []int) map[int][]byte {
	t.Helper()
	enabled := true
	rt, err := capx.New(capx.Config{
		Enabled: &enabled, ChromePath: chromePath(t), FFMpegPath: ffmpegPath(t), PoolSize: 1,
	})
	require.NoError(t, err)
	defer rt.Close()
	require.True(t, rt.Available())
	rend, err := rt.Renderer()
	require.NoError(t, err)

	want := map[int]bool{}
	for _, f := range frames {
		want[f] = true
	}
	got := map[int][]byte{}
	err = rend.RenderFrames(t.Context(),
		capx.Doc{HTML: html, TimelineID: "main"},
		capx.FrameSpec{Width: 960, Height: 540, FPS: 30, DurationFrames: 120},
		func(_ context.Context, frame capx.Frame) error {
			if want[frame.Index] {
				got[frame.Index] = frame.PNG
			}
			return nil
		})
	require.NoError(t, err)
	require.Len(t, got, len(frames))
	return got
}

// grayDiff is the mean absolute gray difference between two same-size PNGs
// (0 = identical; the parity lanes use a strict bound, the animation lane an
// order-of-magnitude threshold).
func grayDiff(t *testing.T, a, b []byte) float64 {
	t.Helper()
	ia, ib := task27DecodePNG(t, a), task27DecodePNG(t, b)
	sa, sb := ia.Bounds(), ib.Bounds()
	if sa.Dx() != sb.Dx() || sa.Dy() != sb.Dy() {
		return 1e9
	}
	var sum float64
	for y := 0; y < sa.Dy(); y++ {
		for x := 0; x < sa.Dx(); x++ {
			r1, g1, b1, _ := ia.At(x, y).RGBA()
			r2, g2, b2, _ := ib.At(x, y).RGBA()
			ga := (int(r1>>8) + int(g1>>8) + int(b1>>8)) / 3
			gb := (int(r2>>8) + int(g2>>8) + int(b2>>8)) / 3
			d := ga - gb
			if d < 0 {
				d = -d
			}
			sum += float64(d)
		}
	}
	return sum / float64(sa.Dx()*sa.Dy())
}

// TestNodeStaticCacheRecursion_DynamicChildrenAnimate: the knowledge-grid
// package (static root + four dynamic children) must actually animate —
// frames 0, 60 and 110 must differ well above noise. Under the P0-03 bug the
// whole tree was cached at frame 0 and every later frame replayed it, so
// this assertion IS the discriminator: identical frames fail the test.
func TestNodeStaticCacheRecursion_DynamicChildrenAnimate(t *testing.T) {
	ir, store, loader := kgIR(t)
	html := kgProject(t, ir, store, loader, true)
	frames := kgRenderFrames(t, html, []int{0, 60, 110})

	d060 := grayDiff(t, frames[0], frames[60])
	d0110 := grayDiff(t, frames[0], frames[110])
	t.Logf("diff frame0→60=%.4f frame0→110=%.4f (frozen-clone bug renders 0)", d060, d0110)
	require.Greater(t, d060, 1.0, "frame 60 must differ from frame 0: dynamic children must animate under the default cache")
	require.Greater(t, d0110, 1.0, "frame 110 must differ from frame 0: the tree must not be frozen at frame 0")
}

// TestNodeStaticCacheRecursion_OffLaneParity is the honest on/off control the
// audit demanded: the ON lane is the default document, the OFF lane is a
// genuinely different document (WithStaticCache(false) flips the boot script
// the projector emits — pinned at unit level in app/projector_budget_test.go),
// rendered in its own Chrome session. Every sampled frame must be
// byte-identical across lanes (identical pixels by construction; a mismatch
// means the cache path changed output, not just cost).
func TestNodeStaticCacheRecursion_OffLaneParity(t *testing.T) {
	ir, store, loader := kgIR(t)
	htmlOn := kgProject(t, ir, store, loader, true)
	htmlOff := kgProject(t, ir, store, loader, false)
	require.NotEqual(t, htmlOn, htmlOff, "the off lane must be a different document, not the same one twice")

	frames := []int{0, 7, 30, 60, 89, 110}
	on := kgRenderFrames(t, htmlOn, frames)
	off := kgRenderFrames(t, htmlOff, frames)
	for _, f := range frames {
		require.Equal(t, off[f], on[f], "frame %d: cache-on and cache-off documents must render byte-identically", f)
	}
}

// TestNodeStaticCacheRecursion_RandomSeeks: the recursively-gated cache path
// stays seek-deterministic — out-of-order absolute seeks ([60,0,110,30]) must
// land byte-identical frames to the sequential walk over the same frame set.
func TestNodeStaticCacheRecursion_RandomSeeks(t *testing.T) {
	ir, store, loader := kgIR(t)
	html := kgProject(t, ir, store, loader, true)

	frames := []int{60, 0, 110, 30}
	enabled := true
	rt, err := capx.New(capx.Config{
		Enabled: &enabled, ChromePath: chromePath(t), FFMpegPath: ffmpegPath(t), PoolSize: 1,
	})
	require.NoError(t, err)
	defer rt.Close()
	require.True(t, rt.Available())
	rend, err := rt.Renderer()
	require.NoError(t, err)

	seeker, ok := rend.(capx.FrameSeeker)
	require.True(t, ok, "local renderer must support direct seeks")
	seeked := map[int][]byte{}
	require.NoError(t, seeker.SeekFrames(t.Context(),
		capx.Doc{HTML: html, TimelineID: "main"},
		capx.FrameSpec{Width: 960, Height: 540, FPS: 30, DurationFrames: 120},
		frames, func(_ context.Context, f capx.Frame) error {
			seeked[f.Index] = f.PNG
			return nil
		}))
	walk := kgRenderFrames(t, html, frames)
	for _, f := range frames {
		require.Equal(t, walk[f], seeked[f], "frame %d: random seek must match the sequential walk byte-for-byte", f)
	}
	fmt.Fprint(io.Discard, "") // keep io import honest if logs change
}
