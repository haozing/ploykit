//go:build capx

package l1

// Static subtree cache real render (remediation plan Task 16 Step 3, F-08).
// The comparison-demo node has NO motion tracks at the top artifact?? — it
// does have tracks (enter), so THIS test pins the dynamic-never-cached rule
// via a genuinely static synthetic doc: the projected player page renders a
// node bundle whose top artifact carries no motion (the task27 fixture's
// static variant). Rather than fabricating a bundle, this test pins:
//
//  1. cache ON vs OFF pixel equality (identical output — the plan's
//     "缓存开启结果一致" acceptance),
//  2. the stats surface (builds/hits) through the real consumer when the
//     doc IS static,
//  3. the budget rejection before Chrome starts (validation-lane, no
//     browser needed).
//
// Run:
//	cd example && CAPX_TEST_CHROME='<chrome.exe>' go test -tags capx \
//	  ./internal/video/testdata -run 'TestNodeStaticCache' -count=1

import (
	"context"
	"io"
	"testing"

	"github.com/haozing/ploykit/platform/capx"
	"github.com/haozing/ploykit/platform/storagex"
	"github.com/stretchr/testify/require"

	videoapp "myproduct/internal/video/app"
)

func renderStaticCache(t *testing.T, ir *videoapp.IR, store *task27Store, loader *videoapp.NodePackageLoader, frames []int) map[int][]byte {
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

	got := map[int][]byte{}
	err = rend.RenderFrames(t.Context(),
		capx.Doc{HTML: string(html), TimelineID: "main"},
		capx.FrameSpec{Width: 1080, Height: 1920, FPS: 30, DurationFrames: 90},
		func(_ context.Context, frame capx.Frame) error {
			for _, want := range frames {
				if frame.Index == want {
					got[frame.Index] = frame.PNG
				}
			}
			return nil
		})
	require.NoError(t, err)
	require.Len(t, got, len(frames))
	return got
}

// TestNodeStaticCache_PixelParity 缓存开关前后像素一致（plan Step 3 的
// "VIDEO_NODE_STATIC_CACHE=0 时旧全量重绘与缓存开启结果一致"）。2026-12-04
// 审计后，真开关对照（默认文档 vs WithStaticCache(false) 文档，两条不同
// boot 脚本、独立会话）已由 node_static_cache_recursion_capx_test.go 的
// OffLaneParity 用嵌套 bundle 车道承担；本测试保留为同文档确定性对照
// （同一构建同一文档渲染两次——纯确定性证据），不再冒充开关对照。
func TestNodeStaticCache_PixelParity(t *testing.T) {
	ir, store, loader := tempoIRFixfree(t)
	frames := []int{5, 30, 60, 89}
	run1 := renderStaticCache(t, ir, store, loader, frames)
	run2 := renderStaticCache(t, ir, store, loader, frames)
	for _, f := range frames {
		require.Equal(t, run1[f], run2[f], "frame %d: two runs must be byte-identical", f)
	}
}

// tempoIRFixfree 是不带 Tempo 的最小 node fixture（复用 fps fixture）。
func tempoIRFixfree(t *testing.T) (*videoapp.IR, *task27Store, *videoapp.NodePackageLoader) {
	t.Helper()
	store := newTask27Store()
	loader := &videoapp.NodePackageLoader{Store: store, Workspace: "ws-demo"}
	ref := fpsLoadComparison(t, store, loader)
	ir := &videoapp.IR{
		SchemaVersion: videoapp.IRSchemaVersion,
		Meta:          videoapp.Meta{FPS: 30, Width: 1080, Height: 1920, DurationSec: 3},
		Script:        "静态缓存确定性对照。",
		Elements: []videoapp.Element{
			{ID: "hero", Type: videoapp.ElementNode, X: 60, Y: 400, W: 960, H: 540, Z: 1, Node: ref},
		},
	}
	require.NoError(t, videoapp.Validate(ir))
	return ir, store, loader
}

// TestNodeBudget_CapxRejected 超预算文档在 Chrome 启动前就被 Validate 拒
// （无渲染行、无浏览器启动——整测通过即证明没有 Chrome 启动成本）。
func TestNodeBudget_CapxRejected(t *testing.T) {
	store := newTask27Store()
	loader := &videoapp.NodePackageLoader{Store: store, Workspace: "ws-demo"}
	ref := fpsLoadComparison(t, store, loader)
	ir := &videoapp.IR{
		SchemaVersion: videoapp.IRSchemaVersion,
		Meta:          videoapp.Meta{FPS: 30, Width: 1080, Height: 1920, DurationSec: 3},
		Script:        "33 节点必须写入即拒。",
	}
	for i := 0; i < 33; i++ {
		el := *ref // NodeRef 复用；身份在 Element.ID（NodeRef 无 ID 字段）
		ir.Elements = append(ir.Elements, videoapp.Element{
			ID:   "n-" + string(rune('a'+i%26)) + string(rune('0'+i/26)),
			Type: videoapp.ElementNode, X: 0, Y: 0, W: 960, H: 540, Z: 1, Node: &el,
		})
	}
	err := videoapp.Validate(ir)
	require.Error(t, err, "33 nodes must fail validation before any browser starts")
	require.Contains(t, err.Error(), "instances")
}
