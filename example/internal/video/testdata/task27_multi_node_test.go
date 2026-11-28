//go:build capx

package l1

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/haozing/ploykit/platform/capx"
	"github.com/haozing/ploykit/platform/storagex"
	"github.com/stretchr/testify/require"

	videoapp "myproduct/internal/video/app"
)

// Task 27 multi-node matrix: three node elements (A, B, A) with sequential
// half-open windows on one timeline. A is a flat element package; B is a
// recursive package with two child instances. Proves multi-node composition,
// window sequencing, recursive rendering and loader reuse in a real capx render.

func TestTask27_MultiNode_CapxRender(t *testing.T) {
	// ---- packages ----
	aManifestBytes, err := os.ReadFile(filepath.Join("task27-node", "node.manifest.json"))
	require.NoError(t, err)
	var aKeys task27ManifestKeys
	require.NoError(t, json.Unmarshal(aManifestBytes, &aKeys))
	aBundleBytes, err := os.ReadFile(filepath.Join("task27-node", "node.bundle.json"))
	require.NoError(t, err)

	bManifestBytes, err := os.ReadFile("node_package_manifest.json")
	require.NoError(t, err)
	var bKeys task27ManifestKeys
	require.NoError(t, json.Unmarshal(bManifestBytes, &bKeys))
	bBundleBytes, err := os.ReadFile("node_package_bundle.json")
	require.NoError(t, err)

	fontBytes, err := os.ReadFile(filepath.Join("..", "app", "assets", "fonts", "notosanssc-vf-subset.woff2"))
	require.NoError(t, err)
	fontKey := "video/ws-demo/fonts/noto.woff2"
	store := newTask27Store()
	store.objects[aKeys.ManifestKey] = aManifestBytes
	store.objects[aKeys.BundleKey] = aBundleBytes
	store.objects[bKeys.ManifestKey] = bManifestBytes
	store.objects[bKeys.BundleKey] = bBundleBytes
	store.objects[fontKey] = fontBytes
	loader := &videoapp.NodePackageLoader{Store: store, Workspace: "ws-demo"}

	refA, err := loader.DescriptorFromManifest(t.Context(), aKeys.ManifestKey)
	require.NoError(t, err)
	refA.AtFrame = afIntPtr(0)
	refA.Fonts = []videoapp.NodeFontBinding{{
		ArtifactFamily: aKeys.FontFamilies[0], Key: fontKey, Family: "Noto Sans SC Sub", SHA256: task27SHA(fontBytes),
	}}
	_, err = loader.Load(t.Context(), refA)
	require.NoError(t, err)

	refB, err := loader.DescriptorFromManifest(t.Context(), bKeys.ManifestKey)
	require.NoError(t, err)
	refB.AtFrame = afIntPtr(90)
	refB.Fonts = []videoapp.NodeFontBinding{{
		ArtifactFamily: bKeys.FontFamilies[0], Key: fontKey, Family: "Noto Sans SC Sub", SHA256: task27SHA(fontBytes),
	}}
	_, err = loader.Load(t.Context(), refB)
	require.NoError(t, err)

	refA2 := *refA
	refA2.AtFrame = afIntPtr(210)

	ir := &videoapp.IR{
		SchemaVersion: videoapp.IRSchemaVersion,
		Meta:          videoapp.Meta{FPS: 30, Width: 960, Height: 540, DurationSec: 10.0},
		Script:        "task27 multi node",
		Elements: []videoapp.Element{
			{ID: "node-a1", Type: videoapp.ElementNode, X: 0, Y: 0, W: 960, H: 540, Node: refA},
			{ID: "node-b", Type: videoapp.ElementNode, X: 0, Y: 0, W: 960, H: 540, Node: refB},
			{ID: "node-a2", Type: videoapp.ElementNode, X: 0, Y: 0, W: 960, H: 540, Node: &refA2},
		},
	}
	require.NoError(t, videoapp.Validate(ir))

	resolver := videoapp.DataURIResolver{Loader: func(ctx context.Context, key string) (io.ReadCloser, storagex.Object, error) {
		return store.Open(ctx, key)
	}}
	html, err := videoapp.NewProjector(resolver).WithNodes(loader).HTML(t.Context(), ir, "")
	require.NoError(t, err)

	enabled := true
	rt, err := capx.New(capx.Config{Enabled: &enabled, ChromePath: chromePath(t), FFMpegPath: ffmpegPath(t), PoolSize: 1})
	require.NoError(t, err)
	defer rt.Close()
	rend, err := rt.Renderer()
	require.NoError(t, err)

	spec := capx.FrameSpec{Width: 960, Height: 540, FPS: 30, DurationFrames: 300}
	kept := map[int]bool{44: true, 149: true, 254: true}
	actual := map[int][]byte{}
	err = rend.RenderFrames(t.Context(), capx.Doc{HTML: string(html), TimelineID: "main"}, spec,
		func(_ context.Context, frame capx.Frame) error {
			if kept[frame.Index] {
				actual[frame.Index] = frame.PNG
			}
			return nil
		})
	require.NoError(t, err)
	require.Len(t, actual, 3)

	cases := []struct {
		frame int
		ref   string
		out   string
		name  string
	}{
		{44, "ref-mid.png", "multi-a1.png", "A1 local 44"},
		{149, "ref-composition-mid.png", "multi-b.png", "B local 59"},
		{254, "ref-mid.png", "multi-a2.png", "A2 local 44"},
	}
	for _, item := range cases {
		require.NoError(t, os.WriteFile(filepath.Join("task27-node", item.out), actual[item.frame], 0o644))
		refBytes, rerr := os.ReadFile(filepath.Join("task27-node", item.ref))
		require.NoError(t, rerr)
		mae, _, _ := task27MAE(task27DecodePNG(t, refBytes), task27DecodePNG(t, actual[item.frame]))
		t.Logf("%s (host F%d): MAE=%.2f/255", item.name, item.frame, mae)
		require.Lessf(t, mae, 12.0, "%s: cross-rasterizer MAE", item.name)
	}
	require.NotEqual(t, actual[44], actual[149], "different packages render differently")
}
