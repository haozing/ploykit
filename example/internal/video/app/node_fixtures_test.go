package videoapp

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Gap F (stage 3.5), non-rendering gate: every node package under testdata
// must load through the strict loader with the `background` declaration it
// carries, and the value must agree with the scene layout that places the
// package. This is what the capx suites do implicitly (they would fail at
// loader.Load) minus the browser, so a mis-stamped or unstamped fixture is
// caught here without the shared Chrome pool.
//
// The expected value is recomputed from the layout with the old consumer's
// full-bleed predicate —
//
//	page <=> element at 0,0 and sized to the scene canvas
//
// i.e. exactly what the heuristic used to decide. tovideo's
// reports/probe-reexport-manifest.mts derives its verdict with the same
// predicate from the same files, so this test and that script check each
// other rather than one quoting the other.

// nodeFixturePlacement is where a host test puts one package.
type nodeFixturePlacement struct {
	x, y             float64
	canvasW, canvasH float64
	// declared, when set, is the background this fixture's OWN contract
	// requires; the placement is then not consulted.
	//
	// It is set for exactly one kind of fixture: freely drawn scenes frozen
	// after the heuristic was deleted. They did not exist when the full-bleed
	// predicate was replaced by the declaration, so they are not evidence
	// that the replacement was behaviour-preserving, and checking them
	// against the predicate asks the wrong question. They are the clearest
	// case of WHY it was replaced: a frozen scene sits alone at 0,0 filling
	// its canvas — which the predicate reads as "page" — and yet it is a
	// layer, because whether a drawing owns the whole page is the author's
	// decision and cannot be read off where it was put. The first freeze
	// entry said "page" on that assumption, and every scene without a
	// backdrop of its own came out on the default style's white.
	declared string
	// refusedBy, when set, names the test that checks this fixture for being
	// REFUSED. Such a fixture exists to break a host rule on purpose, so the
	// strict loader rejecting it is the fixture working, not the gate failing.
	// The gate still accounts for it (it is counted, and it must be refused),
	// so no package on disk is ever unchecked — it is just checked for the
	// opposite outcome.
	refusedBy string
}

// placedAt is a placement of an ordinary, loadable fixture: it sits at (x, y)
// on a canvas of the given size and its background is whatever the old
// full-bleed predicate says for that position. Written as a function so that
// adding a field to nodeFixturePlacement cannot silently break the legacy
// literals (it did, twice).
func placedAt(x, y, canvasW, canvasH float64) nodeFixturePlacement {
	return nodeFixturePlacement{x: x, y: y, canvasW: canvasW, canvasH: canvasH}
}

// expectedBackground is the old fullBleed predicate evaluated on the
// placement, unless the fixture declares its background itself.
// The element box is the node's own viewport (the host requires el.W/H ==
// ref.Viewport), so the size comparison is viewport == canvas.
func (p nodeFixturePlacement) expectedBackground(viewportW, viewportH float64) string {
	if p.declared != "" {
		return p.declared
	}
	if p.x == 0 && p.y == 0 && viewportW == p.canvasW && viewportH == p.canvasH {
		return NodeBackgroundPage
	}
	return NodeBackgroundTransparent
}

// nodeFixturePlacements reads the scene layout of every fixture family:
//
//	music-visual-*/scene.json   -> each element's x/y + scene canvas
//	pilot-node/index.json       -> recipes[].viewport; placed at 0,0
//	composite-node/index.json   -> 960x540 canvas; placed at 0,0
//	task27-node, "." (node_package_manifest.json) -> 0,0 on 960x540
//	audit-node, audit-node-loop -> local (X:40 + i*250) on 1280x540
//	audit-node-pulse15         -> loader-only; same local family
//
// Key = posix path of the package directory relative to testdata ("." for the
// root unit-test manifest).
func nodeFixturePlacements(t *testing.T) map[string]nodeFixturePlacement {
	t.Helper()
	out := map[string]nodeFixturePlacement{}
	read := func(rel string) []byte {
		raw, err := os.ReadFile(filepath.Join("..", "testdata", filepath.FromSlash(rel)))
		require.NoError(t, err)
		return raw
	}

	for _, sceneRel := range []string{
		"music-visual-8beat/scene.json",
		"music-visual-16beat/scene.json",
		"music-visual-medley/a-120/scene.json",
		"music-visual-medley/b-150/scene.json",
	} {
		var scene struct {
			Width    float64 `json:"width"`
			Height   float64 `json:"height"`
			Elements []struct {
				Package string  `json:"package"`
				X       float64 `json:"x"`
				Y       float64 `json:"y"`
			} `json:"elements"`
		}
		require.NoError(t, json.Unmarshal(read(sceneRel), &scene))
		sceneDir := filepath.ToSlash(filepath.Dir(sceneRel))
		for _, el := range scene.Elements {
			out[sceneDir+"/"+el.Package] = placedAt(el.X, el.Y, scene.Width, scene.Height)
		}
	}

	// pilot-node: canvas from the index; the host test places every package
	// at 0,0 with its own viewport (pilot_capx_test.go).
	var pilot struct {
		Recipes []struct {
			Viewport struct {
				Width  float64 `json:"width"`
				Height float64 `json:"height"`
			} `json:"viewport"`
			Scenes []struct {
				Package string `json:"package"`
			} `json:"scenes"`
		} `json:"recipes"`
	}
	require.NoError(t, json.Unmarshal(read("pilot-node/index.json"), &pilot))
	for _, recipe := range pilot.Recipes {
		for _, scene := range recipe.Scenes {
			out["pilot-node/"+scene.Package] = placedAt(0, 0, recipe.Viewport.Width, recipe.Viewport.Height)
		}
	}

	// composite-node: the index carries no canvas; the 960x540 stage is stated
	// in the host test (composite_node_test.go, Meta{Width: 960, Height: 540}),
	// which places every package at 0,0.
	var composite struct {
		Scenes []struct {
			Package string `json:"package"`
		} `json:"scenes"`
	}
	require.NoError(t, json.Unmarshal(read("composite-node/index.json"), &composite))
	for _, scene := range composite.Scenes {
		out["composite-node/"+scene.Package] = placedAt(0, 0, 960, 540)
	}

	// task27-node and the root unit-test manifest: 0,0 on a 960x540 canvas.
	out["task27-node"] = placedAt(0, 0, 960, 540)
	out["."] = placedAt(0, 0, 960, 540)

	// Audit nodes: small local units placed off the origin (the host
	// capability test uses X:40 + i*250), so they were never full-bleed.
	for _, dir := range []string{"audit-node", "audit-node-loop", "audit-node-pulse15"} {
		out[dir] = placedAt(40, 160, 1280, 540)
	}

	// arrangement-three-tempo: the arrangement layer's own IR drafts. Each
	// segment's ir.json carries the canvas and every element's placement; the
	// host test (testdata/arrangement_capx_test.go) feeds that draft to
	// Validate unchanged, so the placement IS what the file says.
	var arrangement struct {
		Width  float64 `json:"width"`
		Height float64 `json:"height"`
		Concat struct {
			Order []string `json:"order"`
		} `json:"concat"`
	}
	require.NoError(t, json.Unmarshal(read("arrangement-three-tempo/arrangement.json"), &arrangement))
	for _, seg := range arrangement.Concat.Order {
		var ir struct {
			Elements []struct {
				ID string  `json:"id"`
				X  float64 `json:"x"`
				Y  float64 `json:"y"`
			} `json:"elements"`
		}
		require.NoError(t, json.Unmarshal(read("arrangement-three-tempo/"+seg+"/ir.json"), &ir))
		for _, el := range ir.Elements {
			out["arrangement-three-tempo/"+seg+"/"+el.ID] = placedAt(el.X, el.Y, arrangement.Width, arrangement.Height)
		}
	}

	// declarative-e2e: a component registered from a JSON declaration over the
	// real MCP protocol. The host test (testdata/declarative_capx_test.go)
	// places it as a 640x160 layer at (100,60) on a 1280x540 canvas, so it was
	// never full-bleed.
	out["declarative-e2e"] = placedAt(100, 60, 1280, 540)

	// node-big-e2e: the >1 MiB package used by the real-socket upload test
	// (adapters/http/node_upload_tcp_test.go). It is ingested over HTTP and
	// never placed on a canvas; it declares "page" because it is a whole
	// 1280x540 scene, so register it at 0,0 on its own canvas.
	out["node-big-e2e"] = placedAt(0, 0, 1280, 540)

	// free-scene-e2e: freely drawn SVG scenes frozen into NodePackages over
	// the real MCP protocol (reports/e2e-free-scene.mts). Each is a whole
	// 1280x540 scene placed at 0,0 (testdata/free_scene_capx_test.go), so it
	// is a page. The index lists every scene directory.
	var freeScene struct {
		Scenes []struct {
			Name string `json:"name"`
		} `json:"scenes"`
	}
	require.NoError(t, json.Unmarshal(read("free-scene-e2e/index.json"), &freeScene))
	// Declared "transparent": a frozen scene is a layer that paints what its
	// author drew and nothing behind it (see nodeFixturePlacement.declared).
	for _, scene := range freeScene.Scenes {
		out["free-scene-e2e/"+scene.Name] = nodeFixturePlacement{x: 0, y: 0, canvasW: 1280, canvasH: 540, declared: NodeBackgroundTransparent}
	}

	// free-scene-film: the five real scenes frozen WITH a push-in over the
	// real MCP protocol (reports/e2e-free-scene-film.mts), each placed as a
	// full-canvas layer inside its own time window by
	// testdata/free_scene_film_test.go. film.json lists every segment.
	var film struct {
		Width  float64 `json:"width"`
		Height float64 `json:"height"`
		Scenes []struct {
			Name string `json:"name"`
		} `json:"scenes"`
	}
	require.NoError(t, json.Unmarshal(read("free-scene-film/film.json"), &film))
	for _, scene := range film.Scenes {
		out["free-scene-film/"+scene.Name] = nodeFixturePlacement{x: 0, y: 0, canvasW: film.Width, canvasH: film.Height, declared: NodeBackgroundTransparent}
	}

	// free-scene-parts: five drawings frozen SEPARATELY (reports/
	// free-scene-parts/freeze-parts.mts) — a backdrop, three characters and a
	// title — stacked on one stage, each entering on its own beat. Unlike
	// every fixture above, these are not whole canvases: each has its own
	// viewport (the host places a node at its native size) and its own place
	// on a 1280x540 stage. testdata/free_scene_parts_test.go.
	var parts struct {
		Stage struct{ Width, Height float64 } `json:"stage"`
		Parts []struct {
			Name     string                          `json:"name"`
			Viewport struct{ Width, Height float64 } `json:"viewport"`
			X, Y     float64
		} `json:"parts"`
	}
	require.NoError(t, json.Unmarshal(read("free-scene-parts/parts.json"), &parts))
	for _, part := range parts.Parts {
		out["free-scene-parts/"+part.Name] = nodeFixturePlacement{
			x: part.X, y: part.Y, canvasW: parts.Stage.Width, canvasH: parts.Stage.Height, declared: NodeBackgroundTransparent,
		}
	}

	// free-scene-parts-loop: three characters frozen with a BEAT-LOCKED LOOP
	// (reports/free-scene-parts/freeze-loop.mts), each with a still twin of
	// the same drawing and viewport, plus the backdrop. The loop is baked
	// into keyframes inside the package; the host places it like any other.
	// testdata/free_scene_loop_test.go.
	var loop struct {
		Stage struct{ Width, Height float64 } `json:"stage"`
		Parts []struct {
			Name      string                          `json:"name"`
			Viewport  struct{ Width, Height float64 } `json:"viewport"`
			X, Y      float64
			StillHash *string `json:"stillAssetHash"`
		} `json:"parts"`
	}
	require.NoError(t, json.Unmarshal(read("free-scene-parts-loop/loop.json"), &loop))
	for _, part := range loop.Parts {
		out["free-scene-parts-loop/"+part.Name] = nodeFixturePlacement{
			x: part.X, y: part.Y, canvasW: loop.Stage.Width, canvasH: loop.Stage.Height, declared: NodeBackgroundTransparent,
		}
		if part.StillHash != nil {
			out["free-scene-parts-loop/"+part.Name+"-still"] = nodeFixturePlacement{
				x: part.X, y: part.Y, canvasW: loop.Stage.Width, canvasH: loop.Stage.Height, declared: NodeBackgroundTransparent,
			}
		}
	}

	// free-scene-parts-enter-exit: parts that come in on a beat, loop while
	// they are up, and leave on a beat (reports/free-scene-parts/
	// freeze-enter-exit.mts). A node's length must equal its package's, so a
	// part that stays four beats is frozen four beats long: WHEN it leaves is
	// in the package. testdata/free_scene_enter_exit_test.go.
	var enterExit struct {
		Stage struct{ Width, Height float64 } `json:"stage"`
		Parts []struct {
			Name     string                          `json:"name"`
			Viewport struct{ Width, Height float64 } `json:"viewport"`
			X, Y     float64
		} `json:"parts"`
	}
	require.NoError(t, json.Unmarshal(read("free-scene-parts-enter-exit/enter-exit.json"), &enterExit))
	for _, part := range enterExit.Parts {
		out["free-scene-parts-enter-exit/"+part.Name] = nodeFixturePlacement{
			x: part.X, y: part.Y, canvasW: enterExit.Stage.Width, canvasH: enterExit.Stage.Height, declared: NodeBackgroundTransparent,
		}
	}

	// free-scene-parts-agent: parts made with the tools alone (reports/
	// free-scene-parts/agent-way.mts) — measure_scene said where each drawing
	// paints, freeze_scene made the package, and the script kept no number of
	// its own. agent-way.json has no seats (the agent did not place them), so
	// the seat is the one testdata/free_scene_agent_way_test.go derives from
	// the packages' own viewports: side by side, bottoms aligned, centred.
	var agentWay struct {
		Parts []struct {
			Name     string                          `json:"name"`
			Viewport struct{ Width, Height float64 } `json:"viewport"`
		} `json:"parts"`
	}
	require.NoError(t, json.Unmarshal(read("free-scene-parts-agent/agent-way.json"), &agentWay))
	{
		const stageW, stageH, gap, floor = 1280.0, 540.0, 16.0, 24.0
		rowWidth := -gap
		for _, part := range agentWay.Parts {
			rowWidth += part.Viewport.Width + gap
		}
		require.LessOrEqual(t, rowWidth, stageW)
		x := (stageW - rowWidth) / 2
		for _, part := range agentWay.Parts {
			out["free-scene-parts-agent/"+part.Name] = nodeFixturePlacement{
				x: x, y: stageH - floor - part.Viewport.Height, canvasW: stageW, canvasH: stageH, declared: NodeBackgroundTransparent,
			}
			x += part.Viewport.Width + gap
		}
	}

	// free-scene-beat: frozen scenes placed on the host's BEAT GRID (reports/
	// e2e-free-scene-beat.mts), one package per (tempo, scene), each a
	// full-canvas layer that enters at a beat anchor and lasts two beats.
	// testdata/free_scene_beat_test.go. beat.json lists every package.
	var beat struct {
		Width  float64 `json:"width"`
		Height float64 `json:"height"`
		Tempos []struct {
			BPM    float64 `json:"bpm"`
			Scenes []struct {
				Name string `json:"name"`
			} `json:"scenes"`
		} `json:"tempos"`
	}
	require.NoError(t, json.Unmarshal(read("free-scene-beat/beat.json"), &beat))
	for _, tempo := range beat.Tempos {
		for _, scene := range tempo.Scenes {
			out[fmt.Sprintf("free-scene-beat/bpm-%.0f/%s", tempo.BPM, scene.Name)] = nodeFixturePlacement{
				x: 0, y: 0, canvasW: beat.Width, canvasH: beat.Height, declared: NodeBackgroundTransparent,
			}
		}
	}

	// free-scene-limits: scenes built at the limits of the path (spikes/
	// free-scene-limits in tovideo). The index names each fixture's job:
	//
	//   render      a frozen package, placed at 0,0 on 1280x540 by
	//               testdata/free_scene_limits_capx_test.go
	//   host-rules  a package put through the host's gates by
	//               testdata/free_scene_limits_hostgate_test.go. One that
	//               states refusedAtGate breaks a host rule on purpose, is
	//               never placed, and must be REFUSED (refusedBy).
	//   scale       a bare drawing with no package: not seen by this gate,
	//               which walks node manifests.
	var limits struct {
		Scenes []struct {
			Name          string `json:"name"`
			Kind          string `json:"kind"`
			Job           string `json:"job"`
			RefusedAtGate int    `json:"refusedAtGate"`
		} `json:"scenes"`
	}
	require.NoError(t, json.Unmarshal(read("free-scene-limits/index.json"), &limits))
	for _, scene := range limits.Scenes {
		if scene.Kind != "package" {
			continue
		}
		out["free-scene-limits/"+scene.Name] = nodeFixturePlacement{
			x: 0, y: 0, canvasW: 1280, canvasH: 540, declared: NodeBackgroundTransparent,
			refusedBy: map[bool]string{true: "TestFreeSceneLimits_HostRules", false: ""}[scene.RefusedAtGate != 0],
		}
	}

	// film-01: the 30 s portrait film (tovideo/reports/film-01): drawings made
	// with the tools alone (measure_scene -> freeze_scene), each package with
	// a part.json beside it that says what it is and how big it is on the
	// stage. testdata/film01_*_test.go.
	//
	// Every one declares its background transparent, the backdrops too: they
	// were frozen after the full-bleed predicate was replaced by the
	// declaration, and whether a drawing owns the page is the author's
	// decision — a frozen backdrop sits alone at 0,0 filling its canvas and
	// is still a layer (the film's title and captions are drawn over it).
	//
	// The seat is read off the package, the same way the stage of the film
	// seats it (film01Seat in testdata/film01_stage_test.go): a character
	// part centred in the main band, bottom on 1400; a full-canvas backdrop
	// or prop at 0,0. The canvas is the film's, 1080x1920.
	entries, err := os.ReadDir(filepath.Join("..", "testdata", "film-01", "parts"))
	require.NoError(t, err)
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		var part struct {
			Viewport struct{ Width, Height float64 } `json:"viewport"`
		}
		require.NoError(t, json.Unmarshal(read("film-01/parts/"+entry.Name()+"/part.json"), &part))
		x, y := (1080.0-part.Viewport.Width)/2, 1400.0-part.Viewport.Height
		if part.Viewport.Width == 1080 && part.Viewport.Height == 1920 {
			x, y = 0, 0
		}
		out["film-01/parts/"+entry.Name()] = nodeFixturePlacement{x: x, y: y, canvasW: 1080, canvasH: 1920, declared: NodeBackgroundTransparent}
	}
	return out
}

// nodeFixtureManifests lists every node manifest under testdata as
// <posix dir relative to testdata, on-disk path>.
func nodeFixtureManifests(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	root := filepath.Join("..", "testdata")
	require.NoError(t, filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		// "<hash>.manifest.json" (exported packages) and the non-standard
		// root unit-test fixture node_package_manifest.json.
		if !strings.HasSuffix(info.Name(), ".manifest.json") && info.Name() != "node_package_manifest.json" {
			return nil
		}
		rel, rerr := filepath.Rel(root, filepath.Dir(path))
		if rerr != nil {
			return rerr
		}
		out[filepath.ToSlash(rel)] = path
		return nil
	}))
	return out
}

func sha256HexOf(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func TestNodeFixtures_LoadWithDeclaredBackground(t *testing.T) {
	placements := nodeFixturePlacements(t)
	manifests := nodeFixtureManifests(t)
	require.NotEmpty(t, manifests)

	fontBytes := []byte("node fixture font bytes")
	fontKey := "video/ws-demo/fonts/node-fixture-font.woff2"
	store := newFakeNodeStore()
	store.objects[fontKey] = fontBytes

	dirs := make([]string, 0, len(manifests))
	for dir := range manifests {
		dirs = append(dirs, dir)
	}
	sort.Strings(dirs)

	counts := map[string]int{}
	for _, dir := range dirs {
		dir := dir
		manifestPath := manifests[dir]
		t.Run(dir, func(t *testing.T) {
			placement, ok := placements[dir]
			require.True(t, ok, "no placement is known for this fixture; add it (with its provenance) instead of assuming a value")

			manifestBytes, err := os.ReadFile(manifestPath)
			require.NoError(t, err)
			var manifest nodePackageManifestV9
			require.NoError(t, strictDecodeJSON(manifestBytes, &manifest, "manifest"))

			// The bundle sits next to the manifest as node.bundle.json /
			// node_package_bundle.json (the hashed name is the STORAGE key).
			bundlePath := filepath.Join(filepath.Dir(manifestPath), "node.bundle.json")
			if _, serr := os.Stat(bundlePath); serr != nil {
				bundlePath = filepath.Join(filepath.Dir(manifestPath), "node_package_bundle.json")
			}
			bundleBytes, err := os.ReadFile(bundlePath)
			require.NoError(t, err)
			require.Equal(t, manifest.BundleBytesSHA256, sha256HexOf(bundleBytes),
				"the stored bundle must still match the manifest (the background back-fill must not touch bundle bytes)")

			store.objects[manifest.ManifestKey] = manifestBytes
			store.objects[manifest.BundleKey] = bundleBytes

			loader := &NodePackageLoader{Store: store, Workspace: "ws-demo"}

			// A fixture that exists to break a host rule must be refused — by
			// the manifest reader or by the loader — and that is all this gate
			// asks of it. Its exact refusal (which rule, which message) is
			// asserted by the test named in refusedBy.
			if placement.refusedBy != "" {
				ref, err := loader.DescriptorFromManifest(t.Context(), manifest.ManifestKey)
				if err == nil {
					ref.AtFrame = intp(0)
					_, err = loader.Load(t.Context(), ref)
				}
				require.Error(t, err, "a host-rule probe must be refused by the strict loader (checked by %s)", placement.refusedBy)
				counts["refused"]++
				return
			}

			ref, err := loader.DescriptorFromManifest(t.Context(), manifest.ManifestKey)
			require.NoError(t, err, "the manifest must be loadable at all (background present and valid)")
			ref.AtFrame = intp(0)
			for _, family := range manifest.FontFamilies {
				ref.Fonts = append(ref.Fonts, NodeFontBinding{
					ArtifactFamily: family, Key: fontKey, Family: "Node Fixture", SHA256: sha256HexOf(fontBytes),
				})
			}
			missingAssetBytes := false
			for _, asset := range manifest.Assets {
				// Bind the fixture's own asset bytes: the loader requires the
				// binding hash to equal the package-declared asset hash. The
				// declared bytes live next to the manifest (scene.svg /
				// mv-hero.png); find the file whose sha256 matches.
				want := strings.TrimPrefix(asset.Hash, "sha256:")
				pkgDir := filepath.Dir(manifestPath)
				entries, derr := os.ReadDir(pkgDir)
				require.NoError(t, derr)
				var bytes []byte
				for _, entry := range entries {
					if entry.IsDir() {
						continue
					}
					b, rerr := os.ReadFile(filepath.Join(pkgDir, entry.Name()))
					if rerr == nil && sha256HexOf(b) == want {
						bytes = b
						break
					}
				}
				if bytes == nil {
					// Two legacy pilot-node fixtures carry a declared hash
					// whose original asset bytes were never committed (the
					// PNG beside them is the reference render, a different
					// image). The strict loader must refuse a substituted
					// binding, so this gate cannot load them; their declared
					// background is still asserted directly below.
					missingAssetBytes = true
					continue
				}
				key := "video/ws-demo/assets/" + asset.AssetID
				store.objects[key] = bytes
				ref.Assets = append(ref.Assets, NodeAssetBinding{AssetID: asset.AssetID, Key: key, SHA256: want})
			}
			expected := placement.expectedBackground(manifest.Viewport.Width, manifest.Viewport.Height)
			if missingAssetBytes {
				assert.Equal(t, expected, manifest.Background,
					"background must be what this fixture requires (x=%v y=%v viewport=%vx%v canvas=%vx%v; placement.declared=%q)",
					placement.x, placement.y, manifest.Viewport.Width, manifest.Viewport.Height, placement.canvasW, placement.canvasH, placement.declared)
				counts[manifest.Background]++
				return
			}
			loaded, err := loader.Load(t.Context(), ref)
			require.NoError(t, err)

			assert.Equal(t, expected, loaded.Manifest.Background,
				"background must be what this fixture requires (x=%v y=%v viewport=%vx%v canvas=%vx%v; placement.declared=%q)",
				placement.x, placement.y, manifest.Viewport.Width, manifest.Viewport.Height, placement.canvasW, placement.canvasH, placement.declared)
			counts[loaded.Manifest.Background]++
		})
	}
	t.Logf("%d node packages: page=%d transparent=%d refused-by-design=%d",
		len(dirs), counts[NodeBackgroundPage], counts[NodeBackgroundTransparent], counts["refused"])
}

// The families the capx suites render must all be covered by the walk above,
// so none of them can silently fall outside the non-rendering gate.
func TestNodeFixtures_CoversEveryPackageDirectory(t *testing.T) {
	manifests := nodeFixtureManifests(t)
	for _, dir := range []string{
		"composite-node/knowledge-grid", "pilot-node/knowledge-hook", "task27-node", ".",
		"music-visual-8beat/stage-title", "music-visual-16beat/stage-rig",
		"music-visual-medley/a-120/stage-rig", "music-visual-medley/b-150/stage-rig",
		"audit-node", "audit-node-loop", "audit-node-pulse15",
		// Stage 4 + stage 2 + 3.7 fixtures (2026-11-25).
		"arrangement-three-tempo/a-100/stage-rig", "arrangement-three-tempo/b-120/beam-left",
		"arrangement-three-tempo/c-150/equalizer", "declarative-e2e", "node-big-e2e",
		// Freely drawn scenes frozen through the real MCP protocol.
		"free-scene-e2e/stage-glow", "free-scene-e2e/stage-full",
		"free-scene-e2e/stage-coverage",
		// Scenes built at the limits of the path (spikes/free-scene-limits).
		"free-scene-limits/far-opacity",
		"free-scene-limits/rx-negative-zero", "free-scene-limits/rx-tiny", "free-scene-limits/rx-zero",
		"free-scene-limits/rx-healthy",
		// On the coordinate-range rule's own line: the freeze entry takes
		// these, so Chrome must draw them complete.
		"free-scene-limits/range-extent-at-limit", "free-scene-limits/range-extent-inside",
		"free-scene-limits/range-origin-at-limit",
		// Packages frozen from inputs exactly at the published budgets.
		"free-scene-limits/budget-max-elements", "free-scene-limits/budget-max-depth",
		"free-scene-limits/budget-max-path-commands", "free-scene-limits/budget-max-text-length",
		// Host-rule probes: packages the freeze entry refuses to produce, kept
		// so the host's own rules stay tested (free_scene_limits_hostgate_test.go).
		"free-scene-limits/host-frames-over-limit", "free-scene-limits/host-rate-fractional",
		"free-scene-limits/host-rate-not-in-set",
		"free-scene-limits/frames-10001", "free-scene-limits/frames-18000",
		// The film: five real scenes, frozen with a push-in.
		"free-scene-film/stage-glow", "free-scene-film/stage-characters", "free-scene-film/stage-typography",
		"free-scene-film/stage-full", "free-scene-film/stage-coverage",
		// Scenes on the beat grid, one set per tempo.
		"free-scene-beat/bpm-120/stage-characters", "free-scene-beat/bpm-150/stage-full",
		"free-scene-beat/bpm-90/stage-coverage",
		// Parts: five drawings frozen separately, each its own viewport.
		"free-scene-parts/backdrop", "free-scene-parts/char-z", "free-scene-parts/char-k",
		"free-scene-parts/char-c", "free-scene-parts/title",
		// Parts that loop on the beat, and their still twins.
		"free-scene-parts-loop/char-z", "free-scene-parts-loop/char-k", "free-scene-parts-loop/char-c",
		"free-scene-parts-loop/char-z-still", "free-scene-parts-loop/char-k-still", "free-scene-parts-loop/char-c-still",
		// Parts that enter, loop and leave on the beat.
		"free-scene-parts-enter-exit/backdrop", "free-scene-parts-enter-exit/char-z", "free-scene-parts-enter-exit/char-c",
		// Parts made with the tools alone (measure_scene -> freeze_scene).
		"free-scene-parts-agent/char-c", "free-scene-parts-agent/char-k", "free-scene-parts-agent/char-z",
		// Film 01 (tovideo/reports/film-01): the film's packages — the backdrop
		// in as many lengths as there are pages to put it on (the film's, an
		// act's for the test of that act, two frames for a probe), the parts
		// that move by themselves (the loops of act III), the part the act II
		// measures (a node for as long as it stands there), the drawings the
		// host places (the two that pop in; char-z, whose strokes and coloured
		// drawing are cut as char-z-act2, which is itself put up as an image),
		// and the stamp, which is the known answer of
		// TestFilm01_ImageOnTheStage_MovesAsTold (a whole-canvas drawing in a
		// small box is fitted by its taller side).
		"film-01/parts/stage", "film-01/parts/stage-act1w", "film-01/parts/stage-act2w", "film-01/parts/stage-act3w", "film-01/parts/stage-act4w", "film-01/parts/stage-tiny",
		"film-01/parts/stamp-act2",
		"film-01/parts/char-k-enter", "film-01/parts/char-c-enter", "film-01/parts/char-z-act2", "film-01/parts/char-z-measured",
		"film-01/parts/char-z", "film-01/parts/char-k", "film-01/parts/char-c",
	} {
		assert.Contains(t, manifests, dir)
	}
	// 46 original packages + 17 arrangement packages (3 segments) + the
	// declarative-e2e package + the >1 MiB node-big-e2e package + 5 frozen
	// free-scene packages + the free-scene-limits packages + the free-scene
	// film (5) + the beat grid (12) + the parts (5) + the looping parts and
	// their still twins (7) + the enter-loop-exit parts (3) + the agent's-way
	// parts (3) + film 01 (14), plus the root node_package_manifest.json. The
	// count is asserted on purpose: a new fixture directory must be
	// registered in nodeFixturePlacements, not just dropped on disk.
	assert.Len(t, manifests, 137,
		"one entry per node manifest on disk (136 packages + node_package_manifest.json)")
}
