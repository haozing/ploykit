//go:build capx

package l1

// The host's rules for a node package, pinned from both sides.
//
// The freeze entry (tovideo free-scene) restates three of the host's rules so
// that it refuses up front what the host would refuse later:
//
//   frame rate   an integer frames per second from a fixed set (ir.go
//                validFPS; node_package.go requires the rate over 1), and a
//                node's rate must equal its scene's
//   duration     a scene is at most 600 seconds (ir.go MaxRenderDurationSec)
//
// Each rule is checked here against a package that breaks exactly it. The
// "host-*" fixtures cannot be frozen any more — the entry refuses them — and
// exist for this test: if the host ever widens a rule, the matching row
// fails, which is the signal that the entry's check is now a needless
// restriction on the author.
//
// Nothing here renders. Three gates are exercised, because they refuse
// different things: reading the manifest, agreeing between manifest and
// bundle, and placing the package in a scene.
//
// The EXPECTATIONS come from the fixtures: every fixture whose job is
// "host-rules" names (in expect.json) the gate at which the host must refuse
// it, or 0 when the host must take it. So a new fixture carries its own
// expectation, and a fixture of this kind that nobody checks cannot exist.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/stretchr/testify/require"
	videoapp "myproduct/internal/video/app"
)

func TestFreeSceneLimits_HostRules(t *testing.T) {
	for _, want := range limitSceneNamesWith(t, "host-rules") {
		want := want
		t.Run(want.Name, func(t *testing.T) {
			gate, message := hostVerdict(t, want.Name)
			if want.RefusedAtGate == 0 {
				require.Zero(t, gate, "%s: the host must take this package; refused at gate %d: %s", want.Name, gate, message)
				return
			}
			require.Equal(t, want.RefusedAtGate, gate, "%s: refused at gate %d (%s), expected gate %d — a host rule moved", want.Name, gate, message, want.RefusedAtGate)
			t.Logf("%s: gate %d — %s", want.Name, gate, message)
		})
	}
}

// A fixture kept to be refused must say WHICH gate refuses it: "refused
// somewhere" is not a rule, and a refusal that moved to another gate is
// how a changed host rule shows up.
func TestFreeSceneLimits_RefusedFixturesNameTheirGate(t *testing.T) {
	seen := map[string]bool{}
	for _, want := range limitSceneNamesWith(t, "host-rules") {
		seen[want.Name] = true
		require.Equal(t, "package", want.Kind, "%s: a host-rules fixture is a package", want.Name)
		if want.RefusedAtGate == 0 {
			continue // accepted on purpose: the control for a refused one
		}
		require.Contains(t, []int{1, 2, 3}, want.RefusedAtGate, "%s: gate must be 1, 2 or 3", want.Name)
		require.Contains(t, want.Note, "breaks a host rule", "%s: a refused fixture says what rule it breaks", want.Name)
	}
	// Every host rule the freeze entry restates has a fixture that breaks it.
	for _, required := range []string{"host-frames-over-limit", "host-rate-not-in-set", "host-rate-fractional", "frames-18000"} {
		require.True(t, seen[required], "no host-rules fixture named %q: a rule the freeze entry enforces is no longer checked on the host side", required)
	}
}

// hostVerdict puts one fixture through the host's three gates and reports the
// first that refuses it (0 = none).
func hostVerdict(t *testing.T, name string) (gate int, message string) {
	t.Helper()
	dir := filepath.Join(freeSceneLimitsRoot, name)
	manifestBytes, err := os.ReadFile(filepath.Join(dir, "node.manifest.json"))
	require.NoError(t, err)
	bundleBytes, err := os.ReadFile(filepath.Join(dir, "node.bundle.json"))
	require.NoError(t, err)
	sceneBytes, err := os.ReadFile(filepath.Join(dir, "scene.svg"))
	require.NoError(t, err)
	var keys task27ManifestKeys
	require.NoError(t, json.Unmarshal(manifestBytes, &keys))
	var manifest struct {
		Viewport struct {
			Width  float64 `json:"width"`
			Height float64 `json:"height"`
		} `json:"viewport"`
		FrameCount int `json:"frameCount"`
		FrameRate  struct {
			Numerator   int `json:"numerator"`
			Denominator int `json:"denominator"`
		} `json:"frameRate"`
	}
	require.NoError(t, json.Unmarshal(manifestBytes, &manifest))

	store := newTask27Store()
	store.objects[keys.ManifestKey] = manifestBytes
	store.objects[keys.BundleKey] = bundleBytes
	loader := &videoapp.NodePackageLoader{Store: store, Workspace: "ws-demo"}
	ref, err := loader.DescriptorFromManifest(t.Context(), keys.ManifestKey)
	if err != nil {
		return 1, err.Error()
	}
	ref.AtFrame = afIntPtr(0)
	assetKey := "video/ws-demo/assets/scene-svg"
	store.objects[assetKey] = sceneBytes
	ref.Assets = []videoapp.NodeAssetBinding{{AssetID: "scene-svg", Key: assetKey, SHA256: task27SHA(sceneBytes)}}
	if _, err := loader.Load(t.Context(), ref); err != nil {
		return 2, err.Error()
	}

	// Gate 3: placed alone at 0,0 in a 30 fps scene that runs for the
	// package's duration. The scene keeps a rate the host renders at, so a
	// node frozen for another rate is the mismatch the host must refuse; the
	// duration is the package's own, so an over-long package is over-long.
	rate := float64(manifest.FrameRate.Numerator) / float64(manifest.FrameRate.Denominator)
	ir := &videoapp.IR{
		SchemaVersion: videoapp.IRSchemaVersion,
		Meta: videoapp.Meta{
			FPS: 30, Width: 1280, Height: 540,
			DurationSec: float64(manifest.FrameCount) / rate,
		},
		Script:   "host rule probe " + name,
		Elements: []videoapp.Element{{ID: "scene", Type: videoapp.ElementNode, X: 0, Y: 0, W: manifest.Viewport.Width, H: manifest.Viewport.Height, Node: ref}},
	}
	if err := videoapp.Validate(ir); err != nil {
		return 3, err.Error()
	}
	return 0, ""
}

// limitSceneIndex reads the fixture index, sorted by name.
func limitSceneIndex(t *testing.T) []limitExpect {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(freeSceneLimitsRoot, "index.json"))
	require.NoError(t, err, "run spikes/free-scene-limits/make-fixtures.ts and rebuild-index.ts first")
	var index struct {
		Scenes []limitExpect `json:"scenes"`
	}
	require.NoError(t, json.Unmarshal(raw, &index))
	sort.Slice(index.Scenes, func(i, j int) bool { return index.Scenes[i].Name < index.Scenes[j].Name })
	return index.Scenes
}

// Every fixture on disk is in the index, and every index row is a fixture on
// disk. The host tests iterate the index, so a fixture missing from it is a
// fixture no test sees.
func TestFreeSceneLimits_IndexMatchesDisk(t *testing.T) {
	rows := limitSceneIndex(t)
	indexed := map[string]bool{}
	for _, row := range rows {
		indexed[row.Name] = true
		_, err := os.Stat(filepath.Join(freeSceneLimitsRoot, row.Name, "expect.json"))
		require.NoError(t, err, "index names %q but there is no such fixture", row.Name)
	}
	entries, err := os.ReadDir(freeSceneLimitsRoot)
	require.NoError(t, err)
	onDisk := 0
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		onDisk++
		require.True(t, indexed[entry.Name()], "fixture %q is on disk but not in the index: no test will see it", entry.Name)
	}
	t.Logf("%d fixtures on disk, %d in the index", onDisk, len(rows))
}
