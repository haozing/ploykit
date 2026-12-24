//go:build capx

package l1

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/haozing/ploykit/platform/capx"
	"github.com/haozing/ploykit/platform/storagex"
	"github.com/stretchr/testify/require"

	videoapp "myproduct/internal/video/app"
)

// Composition pilot acceptance: one 960x540 NodePackage contains several
// black-box child components. The matrix covers free frames (manual layout),
// grid tracks and flow rows; all variants share the NodePackage/consumer path.
// This proves NodePackages compose multiple components in one frame, not just
// one component per node, and that the parent layout never reads child internals.

type compositeIndex struct {
	Scenes []struct {
		Package    string   `json:"package"`
		FrameCount int      `json:"frameCount"`
		Mid        int      `json:"mid"`
		Offset     int      `json:"offset"`
		Assets     []string `json:"assets"`
	} `json:"scenes"`
}

func compositeLoad(t *testing.T, store *task27Store, loader *videoapp.NodePackageLoader, name, fontKey, fontSHA string) (videoapp.NodeRef, int) {
	t.Helper()
	dir := filepath.Join("composite-node", name)
	manifestBytes, err := os.ReadFile(filepath.Join(dir, "node.manifest.json"))
	require.NoError(t, err)
	var keys task27ManifestKeys
	require.NoError(t, json.Unmarshal(manifestBytes, &keys))
	bundleBytes, err := os.ReadFile(filepath.Join(dir, "node.bundle.json"))
	require.NoError(t, err)
	store.objects[keys.ManifestKey] = manifestBytes
	store.objects[keys.BundleKey] = bundleBytes

	fixtureBytes, err := os.ReadFile(filepath.Join(dir, "fixture.json"))
	require.NoError(t, err)
	var fixture struct {
		Assets []string `json:"assets"`
		Mid    int      `json:"mid"`
	}
	require.NoError(t, json.Unmarshal(fixtureBytes, &fixture))

	ref, err := loader.DescriptorFromManifest(t.Context(), keys.ManifestKey)
	require.NoError(t, err)
	ref.AtFrame = afIntPtr(0)
	for _, family := range keys.FontFamilies {
		ref.Fonts = append(ref.Fonts, videoapp.NodeFontBinding{
			ArtifactFamily: family, Key: fontKey, Family: "KaiTi Sub", SHA256: fontSHA,
		})
	}
	for _, asset := range fixture.Assets {
		bytes, aerr := os.ReadFile(filepath.Join(dir, asset))
		require.NoError(t, aerr)
		key := "video/ws-demo/assets/" + asset
		store.objects[key] = bytes
		ref.Assets = append(ref.Assets, videoapp.NodeAssetBinding{AssetID: asset, Key: key, SHA256: task27SHA(bytes)})
	}
	_, err = loader.Load(t.Context(), ref)
	require.NoError(t, err)
	return *ref, fixture.Mid
}

func compositeCheckFrame(t *testing.T, dir string, refFile string, actual []byte, label string, maxMae float64) {
	t.Helper()
	refBytes, err := os.ReadFile(filepath.Join("composite-node", dir, refFile))
	require.NoError(t, err)
	mae, refInk, actualInk := task27MAE(task27DecodePNG(t, refBytes), task27DecodePNG(t, actual))
	t.Logf("%s: MAE=%.2f/255 refInk=%d actualInk=%d", label, mae, refInk, actualInk)
	require.Lessf(t, mae, maxMae, "%s: cross-rasterizer MAE must stay bounded", label)
	require.Greater(t, actualInk, 1000, "%s: browser frame must paint content", label)
	ratio := float64(actualInk) / float64(task27Max(refInk, 1))
	require.Greaterf(t, ratio, 0.75, "%s: ink coverage too low", label)
	require.Lessf(t, ratio, 1.25, "%s: ink coverage too high", label)
}

func TestComposite_MultiComponentCapx(t *testing.T) {
	fontBytes, err := os.ReadFile(filepath.Join("composite-node", "kai-subset.woff2"))
	require.NoError(t, err)
	fontKey := "video/ws-demo/fonts/kai.woff2"
	fontSHA := task27SHA(fontBytes)
	store := newTask27Store()
	store.objects[fontKey] = fontBytes
	loader := &videoapp.NodePackageLoader{Store: store, Workspace: "ws-demo"}
	resolver := videoapp.DataURIResolver{Loader: func(ctx context.Context, key string) (io.ReadCloser, storagex.Object, error) {
		body, obj, oerr := store.Open(ctx, key)
		if oerr == nil && strings.HasSuffix(key, ".svg") {
			obj.ContentType = "image/svg+xml"
		}
		if oerr == nil && strings.HasSuffix(key, ".png") {
			obj.ContentType = "image/png"
		}
		return body, obj, oerr
	}}

	indexBytes, err := os.ReadFile(filepath.Join("composite-node", "index.json"))
	require.NoError(t, err)
	var index compositeIndex
	require.NoError(t, json.Unmarshal(indexBytes, &index))
	require.Len(t, index.Scenes, 6)

	refs := make([]videoapp.NodeRef, len(index.Scenes))
	mids := make([]int, len(index.Scenes))
	elements := make([]videoapp.Element, len(index.Scenes))
	totalFrames := 0
	for i, scene := range index.Scenes {
		refs[i], mids[i] = compositeLoad(t, store, loader, scene.Package, fontKey, fontSHA)
		refs[i].AtFrame = afIntPtr(scene.Offset)
		elements[i] = videoapp.Element{ID: "node-" + scene.Package, Type: videoapp.ElementNode, X: 0, Y: 0, W: 960, H: 540, Node: &refs[i]}
		totalFrames = scene.Offset + scene.FrameCount
	}
	ir := &videoapp.IR{
		SchemaVersion: videoapp.IRSchemaVersion,
		Meta:          videoapp.Meta{FPS: 30, Width: 960, Height: 540, DurationSec: float64(totalFrames) / 30.0},
		Script:        "composite pilots",
		Elements:      elements,
	}
	require.NoError(t, videoapp.Validate(ir))
	html, err := videoapp.NewProjector(resolver).WithNodes(loader).HTML(t.Context(), ir, "")
	require.NoError(t, err)

	enabled := true
	rt, err := capx.New(capx.Config{Enabled: &enabled, ChromePath: chromePath(t), FFMpegPath: ffmpegPath(t), PoolSize: 1})
	require.NoError(t, err)
	defer rt.Close()
	rend, err := rt.Renderer()
	require.NoError(t, err)

	kept := map[int]bool{}
	for _, scene := range index.Scenes {
		kept[scene.Offset+scene.Mid] = true
	}
	actual := map[int][]byte{}
	err = rend.RenderFrames(t.Context(), capx.Doc{HTML: string(html), TimelineID: "main"},
		capx.FrameSpec{Width: 960, Height: 540, FPS: 30, DurationFrames: totalFrames},
		func(_ context.Context, frame capx.Frame) error {
			if kept[frame.Index] {
				actual[frame.Index] = frame.PNG
			}
			return nil
		})
	require.NoError(t, err)

	outDir := t.TempDir()
	for _, scene := range index.Scenes {
		require.NoError(t, os.WriteFile(filepath.Join(outDir, scene.Package+"-actual-mid.png"), actual[scene.Offset+scene.Mid], 0o644))
		// Photographic generated-scene assets rasterize differently across
		// backends; 12/255 was calibrated for vector/text scenes only.
		maxMae := 12.0
		if strings.HasPrefix(scene.Package, "generated-scene") {
			maxMae = 60.0
		}
		compositeCheckFrame(t, scene.Package, "ref-mid.png", actual[scene.Offset+scene.Mid], "composite "+scene.Package, maxMae)
	}
	require.NotEqual(t, actual[index.Scenes[0].Offset+mids[0]], actual[index.Scenes[len(index.Scenes)-1].Offset+mids[len(mids)-1]])

	mp4Path := filepath.Join(t.TempDir(), "composite.mp4")
	require.NoError(t, task27RenderMP4(t, t.Context(), rt, string(html),
		capx.FrameSpec{Width: 960, Height: 540, FPS: 30, DurationFrames: totalFrames}, mp4Path))
	info, statErr := os.Stat(mp4Path)
	require.NoError(t, statErr)
	require.Greater(t, info.Size(), int64(10_000))
	t.Logf("composite MP4: %d bytes, %d frames", info.Size(), totalFrames)
}
