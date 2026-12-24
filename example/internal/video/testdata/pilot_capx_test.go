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

// Two-vertical pilot acceptance: every scene of both director-layer recipes
// (knowledge: hook -> concept -> evidence; product: step -> click -> result)
// is exported from tovideo as a NodePackage and rendered through the same
// NodePackage/consumer path as Task 27, in real capx. Cross-rasterizer pixels
// are informational; the gate is bounded MAE, ink parity and real MP4 output.

type pilotIndex struct {
	Recipes []struct {
		ID       string `json:"id"`
		Viewport struct {
			Width  float64 `json:"width"`
			Height float64 `json:"height"`
		} `json:"viewport"`
		Scenes []struct {
			Package    string   `json:"package"`
			FrameCount int      `json:"frameCount"`
			Mid        int      `json:"mid"`
			Offset     int      `json:"offset"`
			Assets     []string `json:"assets"`
		} `json:"scenes"`
	} `json:"recipes"`
}

type pilotFixture struct {
	Assets     []string `json:"assets"`
	FrameCount int      `json:"frameCount"`
	RefFrames  struct {
		First int `json:"first"`
		Mid   int `json:"mid"`
		Last  int `json:"last"`
	} `json:"refFrames"`
}

func pilotLoadPackage(t *testing.T, store *task27Store, loader *videoapp.NodePackageLoader, packageID string, fontKey string, fontSHA string) videoapp.NodeRef {
	t.Helper()
	dir := filepath.Join("pilot-node", packageID)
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
	var fixture pilotFixture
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
		ref.Assets = append(ref.Assets, videoapp.NodeAssetBinding{
			AssetID: asset, Key: key, SHA256: task27SHA(bytes),
		})
	}
	_, err = loader.Load(t.Context(), ref)
	require.NoError(t, err)
	return *ref
}

func pilotCheckFrame(t *testing.T, dir string, refFile string, actual []byte, label string) {
	t.Helper()
	refBytes, err := os.ReadFile(filepath.Join("pilot-node", dir, refFile))
	require.NoError(t, err)
	mae, refInk, actualInk := task27MAE(task27DecodePNG(t, refBytes), task27DecodePNG(t, actual))
	t.Logf("%s: MAE=%.2f/255 refInk=%d actualInk=%d", label, mae, refInk, actualInk)
	require.Lessf(t, mae, 12.0, "%s: cross-rasterizer MAE must stay bounded", label)
	require.Greater(t, actualInk, 1000, "%s: browser frame must paint content", label)
	ratio := float64(actualInk) / float64(task27Max(refInk, 1))
	require.Greaterf(t, ratio, 0.75, "%s: ink coverage too low", label)
	require.Lessf(t, ratio, 1.25, "%s: ink coverage too high", label)
}

func TestPilot_TwoVerticalCapxMatrix(t *testing.T) {
	fontBytes, err := os.ReadFile(filepath.Join("pilot-node", "kai-subset.woff2"))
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

	indexBytes, err := os.ReadFile(filepath.Join("pilot-node", "index.json"))
	require.NoError(t, err)
	var index pilotIndex
	require.NoError(t, json.Unmarshal(indexBytes, &index))
	require.Len(t, index.Recipes, 2)

	enabled := true
	rt, err := capx.New(capx.Config{Enabled: &enabled, ChromePath: chromePath(t), FFMpegPath: ffmpegPath(t), PoolSize: 1})
	require.NoError(t, err)
	defer rt.Close()
	rend, err := rt.Renderer()
	require.NoError(t, err)

	for _, recipe := range index.Recipes {
		require.NotEmpty(t, recipe.Scenes)
		refs := make([]videoapp.NodeRef, len(recipe.Scenes))
		elements := make([]videoapp.Element, len(recipe.Scenes))
		kept := map[int]bool{}
		totalFrames := 0
		for i, scene := range recipe.Scenes {
			refs[i] = pilotLoadPackage(t, store, loader, scene.Package, fontKey, fontSHA)
			refs[i].AtFrame = afIntPtr(scene.Offset)
			elements[i] = videoapp.Element{
				ID: "node-" + scene.Package, Type: videoapp.ElementNode,
				X: 0, Y: 0, W: recipe.Viewport.Width, H: recipe.Viewport.Height, Node: &refs[i],
			}
			kept[scene.Offset] = true
			kept[scene.Offset+scene.Mid] = true
			kept[scene.Offset+scene.FrameCount-1] = true
			totalFrames += scene.FrameCount
		}
		ir := &videoapp.IR{
			SchemaVersion: videoapp.IRSchemaVersion,
			Meta: videoapp.Meta{
				FPS: 30, Width: int(recipe.Viewport.Width), Height: int(recipe.Viewport.Height),
				DurationSec: float64(totalFrames) / 30.0,
			},
			Script:   "pilot recipe " + recipe.ID,
			Elements: elements,
		}
		require.NoError(t, videoapp.Validate(ir))
		html, err := videoapp.NewProjector(resolver).WithNodes(loader).HTML(t.Context(), ir, "")
		require.NoError(t, err)

		actual := map[int][]byte{}
		err = rend.RenderFrames(t.Context(), capx.Doc{HTML: string(html), TimelineID: "main"},
			capx.FrameSpec{Width: int(recipe.Viewport.Width), Height: int(recipe.Viewport.Height), FPS: 30, DurationFrames: totalFrames},
			func(_ context.Context, frame capx.Frame) error {
				if kept[frame.Index] {
					actual[frame.Index] = frame.PNG
				}
				return nil
			})
		require.NoError(t, err)
		require.Len(t, actual, len(kept))

		for _, scene := range recipe.Scenes {
			dir := scene.Package
			require.NoError(t, os.WriteFile(filepath.Join("pilot-node", dir, "actual-first.png"), actual[scene.Offset], 0o644))
			require.NoError(t, os.WriteFile(filepath.Join("pilot-node", dir, "actual-mid.png"), actual[scene.Offset+scene.Mid], 0o644))
			require.NoError(t, os.WriteFile(filepath.Join("pilot-node", dir, "actual-last.png"), actual[scene.Offset+scene.FrameCount-1], 0o644))
			pilotCheckFrame(t, dir, "ref-first.png", actual[scene.Offset], dir+" first")
			pilotCheckFrame(t, dir, "ref-mid.png", actual[scene.Offset+scene.Mid], dir+" mid")
			pilotCheckFrame(t, dir, "ref-last.png", actual[scene.Offset+scene.FrameCount-1], dir+" last")
			require.NotEqual(t, actual[scene.Offset], actual[scene.Offset+scene.FrameCount-1], dir+": first and last frames must differ")
		}

		mp4Path := filepath.Join("pilot-node", recipe.ID+".mp4")
		require.NoError(t, task27RenderMP4(t, t.Context(), rt, string(html),
			capx.FrameSpec{Width: int(recipe.Viewport.Width), Height: int(recipe.Viewport.Height), FPS: 30, DurationFrames: totalFrames}, mp4Path))
		info, statErr := os.Stat(mp4Path)
		require.NoError(t, statErr)
		require.Greater(t, info.Size(), int64(10_000), recipe.ID+": encoded MP4 must contain real frames")
		t.Logf("%s recipe MP4: %d bytes, %d frames", recipe.ID, info.Size(), totalFrames)
	}
}
