package videoapp

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Task 25: the fixed consumer must reproduce the TypeScript semantic vectors
// exactly (1e-9). Browser/capx rendering is a Task 27 gate; this test runs the
// same script in Node/V8 and locks the sampling math.

func TestNodeConsumer_SemanticVectors(t *testing.T) {
	nodeBinary, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node binary not available")
	}
	runner := filepath.Join("..", "testdata", "node_consumer_runner.mjs")
	require.FileExists(t, runner)
	cmd := exec.Command(nodeBinary, runner)
	cmd.Dir = mustGetwd(t)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "consumer vector harness failed:\n%s", out)
	assert.Contains(t, string(out), "PASS", "harness reports PASS")
}

func mustGetwd(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	require.NoError(t, err)
	return wd
}

// Task 0.5/0.7 (stage 0): the fixed consumer's runtime failure path must set
// window.__player.error (NODE_CONSUMER_ERROR + cause), leave no frame content
// behind, and latch; ensureFonts must register every mounted node's fonts,
// deduped by storage key. Runs the same fixed script in Node/V8 with a DOM
// stub — no browser, no broken node package.
func TestNodeConsumer_RuntimeErrorAndMultiNodeFonts(t *testing.T) {
	nodeBinary, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node binary not available")
	}
	runner := filepath.Join("..", "testdata", "node_consumer_error_runner.mjs")
	require.FileExists(t, runner)
	cmd := exec.Command(nodeBinary, runner)
	cmd.Dir = mustGetwd(t)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "consumer runtime harness failed:\n%s", out)
	assert.Contains(t, string(out), "PASS", "harness reports PASS")
}

// Gap F (stage 3.5): who paints a node's page background is the exporter's
// declaration (payload.background, from manifest.background) — never a layout
// measurement. The old consumer guessed it from the browser ("fullBleed":
// element at 0,0 and box ~= canvas), so a scene moved 1px silently lost its
// background and two stacked full-screen nodes each painted an opaque page.
// The harness (same Node/V8 + DOM-stub style as the error runner) pins:
// page -> full-viewport rect first; transparent -> none, even in the exact
// pose the old heuristic called full bleed; absent/unknown -> none; layout is
// never read; nested children never own the page.
func TestNodeConsumer_BackgroundOwnership_IsDeclared(t *testing.T) {
	nodeBinary, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node binary not available")
	}
	runner := filepath.Join("..", "testdata", "node_consumer_background_runner.mjs")
	require.FileExists(t, runner)
	cmd := exec.Command(nodeBinary, runner)
	cmd.Dir = mustGetwd(t)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "consumer background harness failed:\n%s", out)
	assert.Contains(t, string(out), "PASS", "harness reports PASS")
}

// Delivery audit P0-03 (2026-12-04): the static-subtree cache decision must
// recurse — a static root composing DYNAMIC children animates through its
// children, so caching the whole tree froze frame one's child state into
// every later frame. This harness pins the recursion both ways (root static
// + child dynamic; root dynamic + child static), the fully-static build=1 /
// hits>0 contract, the off flag (window.__nodeStaticCache=false restores the
// rebuild path), and the asset-binding cache-key rule — all direct stats
// assertions through NodeConsumer.stats(), no browser. The real-render
// counterpart lives in testdata/node_static_cache_recursion_capx_test.go.
func TestNodeConsumer_StaticCacheRecursionAndStats(t *testing.T) {
	nodeBinary, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node binary not available")
	}
	runner := filepath.Join("..", "testdata", "node_consumer_static_cache_runner.mjs")
	require.FileExists(t, runner)
	cmd := exec.Command(nodeBinary, runner)
	cmd.Dir = mustGetwd(t)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "consumer static-cache harness failed:\n%s", out)
	assert.Contains(t, string(out), "PASS", "harness reports PASS")
}

// The heuristic must stay deleted, not merely unused: no layout measurement
// and no fullBleed token anywhere in the fixed, hash-pinned consumer.
func TestNodeConsumer_HasNoLayoutMeasuredBackground(t *testing.T) {
	source, err := NodeConsumerJS()
	require.NoError(t, err)
	text := string(source)
	assert.NotContains(t, text, "fullBleed", "the full-bleed heuristic must not come back")
	for _, read := range []string{"offsetWidth", "offsetHeight", "clientWidth", "clientHeight", "parentElement"} {
		assert.NotContains(t, text, read, "the consumer must not measure layout to decide the page background")
	}
	assert.Contains(t, text, "payload.background === 'page'", "the page background follows the explicit declaration")
}

type staticNodeProvider struct {
	pkg *LoadedNodePackage
}

func (p staticNodeProvider) LoadNodePackage(_ context.Context, _ *NodeRef) (*LoadedNodePackage, error) {
	return p.pkg, nil
}

type staticNodeResolver struct{}

func (staticNodeResolver) URL(_ context.Context, key string) (string, error) {
	return "data:application/octet-stream;base64," + key, nil
}

func loadNodeFixturePackage(t *testing.T) *LoadedNodePackage {
	t.Helper()
	bundleBytes := readNodeFixture(t, "node_package_bundle.json")
	var bundle nodeBundleV9
	require.NoError(t, json.Unmarshal(bundleBytes, &bundle))
	manifestBytes := readNodeFixture(t, "node_package_manifest.json")
	var manifest nodePackageManifestV9
	require.NoError(t, json.Unmarshal(manifestBytes, &manifest))
	return &LoadedNodePackage{Manifest: manifest, Bundle: bundle, BundleBytes: bundleBytes}
}

func TestProjector_EmbedsNodePayload(t *testing.T) {
	pkg := loadNodeFixturePackage(t)
	manifest := pkg.Manifest
	fontKey := "video/ws-demo/fonts/node-test-font.woff2"
	ir := &IR{
		Meta:   Meta{FPS: 30, Width: 960, Height: 540, DurationSec: 4},
		Script: "node projection",
		Elements: []Element{{
			ID: "node-embed", Type: ElementNode, X: 0, Y: 0, W: 960, H: 540,
			Node: &NodeRef{
				ManifestKey:       manifest.ManifestKey,
				BundleKey:         manifest.BundleKey,
				BundleHash:        manifest.BundleHash,
				BundleBytesSHA256: manifest.BundleBytesSHA256,
				AtFrame:           intp(0),
				FrameCount:        manifest.FrameCount,
				FPS:               manifest.FrameRate.Numerator,
				ViewportW:         manifest.Viewport.Width,
				ViewportH:         manifest.Viewport.Height,
				Fonts: []NodeFontBinding{{
					ArtifactFamily: manifest.FontFamilies[0],
					Key:            fontKey,
					Family:         "Node Test",
					SHA256:         testHash,
				}},
			},
		}},
	}
	require.NoError(t, Validate(ir))
	projector := NewProjector(staticNodeResolver{}).WithNodes(staticNodeProvider{pkg: pkg})
	html, err := projector.HTML(context.Background(), ir, "")
	require.NoError(t, err)
	text := string(html)
	assert.Contains(t, text, "nodePackage", "element payload carries the verified package")
	assert.Contains(t, text, "NodeConsumer", "fixed consumer is embedded")
	assert.Contains(t, text, "\"endExclusive\":120", "half-open window projected")
	require.NotEmpty(t, text)
}
