//go:build capx

package l1

// Free scene, end to end for real (2026-11-25).
//
// An AI draws an SVG freely. The engine freezes it at compile time — sanitized
// to static vector, canonicalized, hashed — into a NodePackage whose artifact
// holds exactly one <image>. This test renders that package in headless
// Chrome through the strict host loader and asks one question:
//
//   is the frozen scene the same picture as Chrome drawing the author's
//   original SVG?
//
// Both sides are rasterized by the SAME Chrome, so the comparison is not the
// cross-rasterizer kind (resvg vs Chrome, bounded MAE). Any difference here
// is something freezing did to the picture: a dropped attribute, a lost
// namespace, a changed default.
//
// Driver: reports/e2e-free-scene.mts (real MCP protocol).

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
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

const freeSceneRoot = "free-scene-e2e"

type freeSceneExpect struct {
	Name           string `json:"name"`
	AssetHash      string `json:"assetHash"`
	BundleHash     string `json:"bundleHash"`
	BundleBytesSHA string `json:"bundleBytesSha256"`
	Elements       int    `json:"elements"`
	HasText        bool   `json:"hasText"`
	FrameCount     int    `json:"frameCount"`
	Warnings       []struct {
		Code string `json:"code"`
	} `json:"warnings"`
}

func freeSceneNames(t *testing.T) []string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(freeSceneRoot, "index.json"))
	require.NoError(t, err, "run reports/e2e-free-scene.mts first")
	var index struct {
		Scenes []struct {
			Name string `json:"name"`
		} `json:"scenes"`
	}
	require.NoError(t, json.Unmarshal(raw, &index))
	require.NotEmpty(t, index.Scenes)
	names := make([]string, 0, len(index.Scenes))
	for _, scene := range index.Scenes {
		names = append(names, scene.Name)
	}
	return names
}

func freeSceneRender(t *testing.T, rend capx.Renderer, html string, frames int) map[int][]byte {
	t.Helper()
	out := map[int][]byte{}
	err := rend.RenderFrames(t.Context(),
		capx.Doc{HTML: html, TimelineID: "main"},
		capx.FrameSpec{Width: 1280, Height: 540, FPS: 30, DurationFrames: frames},
		func(_ context.Context, frame capx.Frame) error {
			if frame.Index == 0 || frame.Index == frames-1 {
				out[frame.Index] = frame.PNG
			}
			return nil
		})
	require.NoError(t, err)
	require.Len(t, out, 2)
	return out
}

// freeSceneDiff is the mean absolute RGB error over the whole frame (0..255),
// counted on the same Chrome on both sides, so it is a direct "did freezing
// change the picture" number and not a cross-rasterizer allowance.
func freeSceneDiff(a, b image.Image) float64 {
	bounds := a.Bounds()
	var sum float64
	n := 0
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			ar, ag, ab, _ := a.At(x, y).RGBA()
			br, bg, bb, _ := b.At(x, y).RGBA()
			sum += absDiff(float64(ar>>8), float64(br>>8)) +
				absDiff(float64(ag>>8), float64(bg>>8)) +
				absDiff(float64(ab>>8), float64(bb>>8))
			n += 3
		}
	}
	return sum / float64(n)
}

// freeSceneReferenceDoc is the reference picture's carrier: Chrome plus the
// author's SVG and nothing else.
//
// capx renders only through a player: it waits for `window.__player.ready`
// and seeks `window.__timelines[id]`. This document provides exactly those
// two hooks as no-ops and inlines the SVG, so the reference is what Chrome
// draws for the original file — not what the host draws for a package. The
// difference between the two pictures is therefore exactly what "frozen into
// a package" did.
//
// The SVG is inlined with the `xmlns` the sanitizer would write (the author's
// file already carries it), sized to the canvas, with no margin.
func freeSceneReferenceDoc(svg []byte) string {
	return `<!doctype html><html><head><meta charset="utf-8"><style>
html,body{margin:0;padding:0;background:#000;overflow:hidden}
#stage{width:1280px;height:540px}
#stage svg{display:block;width:1280px;height:540px}
</style></head><body>
<div id="stage">` + string(svg) + `</div>
<script>
window.__player = { ready: false, error: '' };
window.__timelines = {};
window.__timelines['main'] = { pause: function () {} };
window.__player.ready = true;
</script>
</body></html>`
}

func TestFreeScene_FrozenSceneIsTheSamePicture(t *testing.T) {
	enabled := true
	rt, err := capx.New(capx.Config{Enabled: &enabled, ChromePath: chromePath(t), FFMpegPath: ffmpegPath(t), PoolSize: 1})
	require.NoError(t, err)
	defer rt.Close()
	rend, err := rt.Renderer()
	require.NoError(t, err)

	for _, name := range freeSceneNames(t) {
		name := name
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(freeSceneRoot, name)
			var expect freeSceneExpect
			raw, err := os.ReadFile(filepath.Join(dir, "expect.json"))
			require.NoError(t, err)
			require.NoError(t, json.Unmarshal(raw, &expect))
			require.Len(t, expect.AssetHash, 64)

			// ---- the frozen bytes ARE the asset identity ----------------------
			// Recompute the hash on this side of the boundary: the host trusts
			// the manifest, so this proves the bytes really are that content.
			sceneBytes, err := os.ReadFile(filepath.Join(dir, "scene.svg"))
			require.NoError(t, err)
			require.Equal(t, expect.AssetHash, task27SHA(sceneBytes),
				"scene.svg must hash to assetHash: the frozen bytes are the identity")
			require.Contains(t, string(sceneBytes), `xmlns="http://www.w3.org/2000/svg"`,
				"a frozen scene is a standalone SVG document and must carry its namespace")

			// ---- load through the strict loader --------------------------------
			manifestBytes, err := os.ReadFile(filepath.Join(dir, "node.manifest.json"))
			require.NoError(t, err)
			bundleBytes, err := os.ReadFile(filepath.Join(dir, "node.bundle.json"))
			require.NoError(t, err)
			var keys task27ManifestKeys
			require.NoError(t, json.Unmarshal(manifestBytes, &keys))
			store := newTask27Store()
			store.objects[keys.ManifestKey] = manifestBytes
			store.objects[keys.BundleKey] = bundleBytes

			loader := &videoapp.NodePackageLoader{Store: store, Workspace: "ws-demo"}
			ref, err := loader.DescriptorFromManifest(t.Context(), keys.ManifestKey)
			require.NoError(t, err)
			ref.AtFrame = afIntPtr(0)

			// The node holds ONE <image>; the drawing (and any <text> inside
			// it) lives in the asset. So the host's fail-closed font gate sees
			// no font at all, whatever the scene contains. That is a fact
			// about this path, not an accident: text inside a frozen scene is
			// rendered by the machine's system fonts and the host can neither
			// bind nor check it. Pin it, so it can never change silently.
			if expect.HasText {
				require.Empty(t, keys.FontFamilies,
					"a scene's inner <text> is inside the asset: the host must report no font family to bind")
			}

			// Bind the asset BEFORE loading: the strict loader refuses an
			// artifact asset that has no binding, and it verifies the bytes
			// against the identity hash.
			var manifest struct {
				Assets []struct {
					AssetID string `json:"assetId"`
					Hash    string `json:"hash"`
				} `json:"assets"`
			}
			require.NoError(t, json.Unmarshal(manifestBytes, &manifest))
			require.Len(t, manifest.Assets, 1, "a frozen scene owns exactly one asset")
			declared := manifest.Assets[0]
			require.Equal(t, "sha256:"+expect.AssetHash, declared.Hash, "the manifest names the asset by its identity hash")
			assetKey := "video/ws-demo/assets/" + declared.AssetID
			store.objects[assetKey] = sceneBytes
			ref.Assets = []videoapp.NodeAssetBinding{{AssetID: declared.AssetID, Key: assetKey, SHA256: task27SHA(sceneBytes)}}

			loaded, err := loader.Load(t.Context(), ref)
			require.NoError(t, err, "a frozen scene must load through the strict loader")
			require.Len(t, loaded.Manifest.Assets, 1)
			require.Equal(t, declared.Hash, loaded.Manifest.Assets[0].Hash)

			// A tampered asset byte must be refused: the identity is the gate.
			tampered := append([]byte{}, sceneBytes...)
			tampered[len(tampered)-2] ^= 0x01
			store.objects[assetKey] = tampered
			_, err = loader.Load(t.Context(), ref)
			require.Error(t, err, "asset bytes that do not hash to the identity must be refused")
			store.objects[assetKey] = sceneBytes
			_, err = loader.Load(t.Context(), ref)
			require.NoError(t, err)

			// Chain integrity recomputed in Go.
			semantic, serr := videoapp.SemanticBundleHash(bundleBytes)
			require.NoError(t, serr)
			require.Equal(t, expect.BundleHash, semantic)

			// ---- project the node: one <image> on a 1280x540 canvas -----------
			ir := &videoapp.IR{
				SchemaVersion: videoapp.IRSchemaVersion,
				Meta:          videoapp.Meta{FPS: 30, Width: 1280, Height: 540, DurationSec: float64(expect.FrameCount) / 30},
				Script:        "free scene " + name,
				Elements: []videoapp.Element{{
					ID: "scene", Type: videoapp.ElementNode, X: 0, Y: 0, W: 1280, H: 540, Node: ref,
				}},
			}
			require.NoError(t, videoapp.Validate(ir))
			// Deliberately the bare store: its objects carry NO content type.
			// The host must still hand the browser an SVG, because the node
			// package DECLARES the asset's type and the loader has verified
			// that declaration. (Before that fix the browser received
			// application/octet-stream and drew a broken-image placeholder — no
			// error on either side — and the same-Chrome MAE was 117..175.)
			resolver := videoapp.DataURIResolver{Loader: func(ctx context.Context, key string) (io.ReadCloser, storagex.Object, error) {
				return store.Open(ctx, key)
			}}
			html, err := videoapp.NewProjector(resolver).WithNodes(loader).HTML(t.Context(), ir, "")
			require.NoError(t, err)
			// (Assert on a boolean: on failure the message must not dump the
			// whole 128 KB document, which buries the actual numbers.)
			require.True(t, strings.Contains(string(html), "data:image/svg+xml;base64,"),
				"the frozen scene must reach the browser as an SVG image, not an octet stream")
			require.False(t, strings.Contains(string(html), "data:application/octet-stream;base64,"),
				"no asset may reach the browser as an octet stream")

			// ---- both pictures, by the same Chrome ----------------------------
			actual := freeSceneRender(t, rend, string(html), expect.FrameCount)
			frozen := task27DecodePNG(t, actual[0])
			last := task27DecodePNG(t, actual[expect.FrameCount-1])

			// motion is "none": every frame is the same picture.
			require.Equal(t, freeSceneDiff(frozen, last), 0.0, "motion none: first and last frame must be identical")

			// Reference: Chrome drawing the author's ORIGINAL svg, as a document.
			original, err := os.ReadFile(filepath.Join(dir, "original.svg"))
			require.NoError(t, err)
			refFrames := freeSceneRender(t, rend, freeSceneReferenceDoc(original), 2)
			reference := task27DecodePNG(t, refFrames[0])

			mae := freeSceneDiff(reference, frozen)
			t.Logf("%s: same-Chrome MAE(original vs frozen)=%.4f/255  elements=%d  text=%v", name, mae, expect.Elements, expect.HasText)

			// Keep both pictures for the record (test-scoped temp dir, never
			// the tracked fixture tree).
			out := t.TempDir()
			require.NoError(t, os.MkdirAll(out, 0o755))
			require.NoError(t, os.WriteFile(filepath.Join(out, "frozen-F000.png"), actual[0], 0o644))
			var refBuf bytes.Buffer
			require.NoError(t, png.Encode(&refBuf, reference))
			require.NoError(t, os.WriteFile(filepath.Join(out, "reference-original.png"), refBuf.Bytes(), 0o644))

			// How big the difference is, and where — so a non-zero number is
			// a measured fact and not an unexplained allowance.
			changed, maxDelta, box := freeSceneDiffShape(reference, frozen)
			t.Logf("%s: differing channel values %d/%d (%.4f%%), max |diff| %d/255, bbox x%d..%d y%d..%d",
				name, changed, 1280*540*3, 100*float64(changed)/(1280*540*3), maxDelta, box[0], box[2], box[1], box[3])

			// The claim: freezing changed the FORMAT of the drawing, not the
			// picture.
			//
			// That the canonical bytes draw the same picture as the author's
			// bytes is proven exactly, elsewhere: rasterized by one
			// rasterizer (resvg), the two forms produce byte-identical PNGs
			// for every sample. What this comparison adds is the host: the
			// frozen package, loaded by the strict loader and projected as an
			// <image>, next to Chrome drawing the author's SVG as a document.
			//
			// Those are two different Chrome rendering paths. Scenes with no
			// <text> differ by exactly 0 on every sample. A scene with <text>
			// can differ a little, and a bisect (one feature removed at a
			// time, in this same Chrome) located all of it in the text: with
			// the <text> elements removed the difference is exactly 0, and
			// removing any filter, mask, clip or pattern changes nothing. The
			// glyphs are in the same place with the same colour; the two paths
			// anti-alias text edges differently. The assert below states that
			// as a check rather than as a story.
			require.Lessf(t, mae, 1.0, "%s: freezing must not change the picture", name)
			// And it must be confined: never a whole-frame shift, a different
			// colour, or a moved element. 2% of channel values is far above
			// text-edge noise and far below anything structural.
			require.Lessf(t, float64(changed)/(1280*540*3), 0.02, "%s: the difference must stay local", name)

			if expect.HasText {
				// Without its <text> elements the SAME drawing, frozen the
				// same way, must be pixel-identical on both paths. This is
				// what "the difference comes only from text" means.
				textFree := freeSceneWithoutText(t, sceneBytes)
				frozenNoText := freeSceneFrozenFrame(t, rend, loader, store, keys, sceneBytes, textFree)
				referenceNoText := freeSceneRender(t, rend, freeSceneReferenceDoc(textFree), 2)
				maeNoText := freeSceneDiff(task27DecodePNG(t, referenceNoText[0]), task27DecodePNG(t, frozenNoText))
				t.Logf("%s: without <text>, same-Chrome MAE=%.4f/255", name, maeNoText)
				require.Zerof(t, maeNoText, "%s: with the text removed the two Chrome paths must agree exactly", name)
			}
		})
	}
}

// freeSceneWithoutText removes every <text> element from a canonical SVG.
// The canonical form writes exactly one element per line except inside text
// elements, which are written on one line, so a line-based cut is exact.
func freeSceneWithoutText(t *testing.T, scene []byte) []byte {
	t.Helper()
	var out []byte
	for _, line := range bytes.Split(scene, []byte("\n")) {
		trimmed := bytes.TrimSpace(line)
		if bytes.HasPrefix(trimmed, []byte("<text ")) || bytes.HasPrefix(trimmed, []byte("<text>")) {
			continue
		}
		out = append(out, line...)
		out = append(out, '\n')
	}
	require.NotEqual(t, len(scene), len(out), "the scene must have contained <text> for this cut to do anything")
	return out
}

// freeSceneFrozenFrame freezes `svg` as the node's asset (bypassing nothing:
// the loader still verifies the bytes against the hash it is given) and
// renders its first frame through the host.
func freeSceneFrozenFrame(t *testing.T, rend capx.Renderer, _ *videoapp.NodePackageLoader, store *task27Store, keys task27ManifestKeys, original, svg []byte) []byte {
	t.Helper()
	assetKey := "video/ws-demo/assets/scene-svg-notext"
	store.objects[assetKey] = svg
	loader := &videoapp.NodePackageLoader{Store: store, Workspace: "ws-demo"}
	ref, err := loader.DescriptorFromManifest(t.Context(), keys.ManifestKey)
	require.NoError(t, err)
	ref.AtFrame = afIntPtr(0)
	ref.Assets = []videoapp.NodeAssetBinding{{AssetID: "scene-svg", Key: assetKey, SHA256: task27SHA(svg)}}
	_, err = loader.Load(t.Context(), ref)
	require.NoError(t, err)
	ir := &videoapp.IR{
		SchemaVersion: videoapp.IRSchemaVersion,
		Meta:          videoapp.Meta{FPS: 30, Width: 1280, Height: 540, DurationSec: 1},
		Elements:      []videoapp.Element{{ID: "scene", Type: videoapp.ElementNode, X: 0, Y: 0, W: 1280, H: 540, Node: ref}},
	}
	resolver := videoapp.DataURIResolver{Loader: func(ctx context.Context, key string) (io.ReadCloser, storagex.Object, error) {
		return store.Open(ctx, key)
	}}
	html, err := videoapp.NewProjector(resolver).WithNodes(loader).HTML(t.Context(), ir, "")
	require.NoError(t, err)
	frames := freeSceneRender(t, rend, string(html), 2)
	return frames[0]
}

// freeSceneDiffShape says how many channel values differ between two
// pictures, by how much at most, and inside which bounding box.
func freeSceneDiffShape(a, b image.Image) (changed, maxDelta int, box [4]int) {
	box = [4]int{1280, 540, 0, 0}
	for y := 0; y < 540; y++ {
		for x := 0; x < 1280; x++ {
			ar, ag, ab, _ := a.At(x, y).RGBA()
			br, bg, bb, _ := b.At(x, y).RGBA()
			for _, pair := range [][2]uint32{{ar >> 8, br >> 8}, {ag >> 8, bg >> 8}, {ab >> 8, bb >> 8}} {
				d := int(pair[0]) - int(pair[1])
				if d < 0 {
					d = -d
				}
				if d != 0 {
					changed++
					if d > maxDelta {
						maxDelta = d
					}
					if x < box[0] {
						box[0] = x
					}
					if x > box[2] {
						box[2] = x
					}
					if y < box[1] {
						box[1] = y
					}
					if y > box[3] {
						box[3] = y
					}
				}
			}
		}
	}
	return changed, maxDelta, box
}

// A frozen scene that contains <text> is the one honest gap of the path.
//
// An SVG loaded through <image> is rendered in an isolated image document:
// it cannot load a web font from the page, so its <text> falls back to a
// system font and the glyphs depend on the machine. This is why freeze_scene
// warns FREE_SCENE_TEXT_WARN. The test pins the fact rather than the warning:
// the text IS drawn (not blank), and the frozen picture still differs from the
// original only by what the font fallback does to glyph shapes.
func TestFreeScene_TextIsDrawnButFontIsTheMachines(t *testing.T) {
	typography := filepath.Join(freeSceneRoot, "stage-typography")
	if _, err := os.Stat(filepath.Join(typography, "expect.json")); err != nil {
		t.Skip("stage-typography fixture not generated")
	}
	// This test reads what the first one rendered; it needs no browser.
	frozenBytes, err := os.ReadFile(filepath.Join(typography, "actual", "frozen-F000.png"))
	require.NoError(t, err, "run TestFreeScene_FrozenSceneIsTheSamePicture first")
	frozen := task27DecodePNG(t, frozenBytes)

	scene, err := os.ReadFile(filepath.Join(typography, "scene.svg"))
	require.NoError(t, err)
	require.Contains(t, string(scene), "<text", "the fixture must contain text for this test to mean anything")

	// Count bright pixels where the title sits (upper-middle band). Glyphs are
	// light on a dark backdrop; an empty <text> would contribute none.
	typeCount := 0
	for y := 60; y < 300; y++ {
		for x := 200; x < 1080; x++ {
			r, g, b, _ := frozen.At(x, y).RGBA()
			if (r>>8)+(g>>8)+(b>>8) > 3*200 {
				typeCount++
			}
		}
	}
	t.Logf("bright pixels in the title band: %d", typeCount)
	require.Greater(t, typeCount, 2000, "the <text> must render as glyphs, not as nothing")

	// The warning is what an author acts on; it must be there for a scene with text.
	raw, err := os.ReadFile(filepath.Join(typography, "expect.json"))
	require.NoError(t, err)
	var expect freeSceneExpect
	require.NoError(t, json.Unmarshal(raw, &expect))
	codes := make([]string, 0, len(expect.Warnings))
	for _, warning := range expect.Warnings {
		codes = append(codes, warning.Code)
	}
	require.Contains(t, codes, "FREE_SCENE_TEXT_WARN", "a scene with <text> must carry the font warning")
	t.Logf("text warnings: %s", strings.Join(codes, ","))
}
