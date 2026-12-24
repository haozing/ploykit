package videoapp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/haozing/ploykit/platform/storagex"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Task 24: the loader verifies descriptor, manifest, bytes, recursive
// invariants, tenant prefixes and asset/font binding bytes. Nothing executes.

type fakeNodeStore struct {
	objects map[string][]byte
}

func newFakeNodeStore() *fakeNodeStore {
	return &fakeNodeStore{objects: map[string][]byte{}}
}

func (s *fakeNodeStore) Put(_ context.Context, key, _ string, r io.Reader) (storagex.Object, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return storagex.Object{}, err
	}
	s.objects[key] = data
	return storagex.Object{Key: key, Size: int64(len(data)), SHA256: nodeSHA256Hex(data)}, nil
}

func (s *fakeNodeStore) Open(_ context.Context, key string) (io.ReadCloser, storagex.Object, error) {
	data, ok := s.objects[key]
	if !ok {
		return nil, storagex.Object{}, os.ErrNotExist
	}
	return io.NopCloser(bytes.NewReader(data)), storagex.Object{
		Key: key, Size: int64(len(data)), SHA256: nodeSHA256Hex(data),
	}, nil
}

func (s *fakeNodeStore) List(_ context.Context, _ string) ([]storagex.Object, error) {
	return nil, nil
}

func (s *fakeNodeStore) Delete(_ context.Context, key string) error {
	delete(s.objects, key)
	return nil
}

func (s *fakeNodeStore) DeleteMulti(ctx context.Context, keys ...string) error {
	for _, key := range keys {
		_ = s.Delete(ctx, key)
	}
	return nil
}

func (s *fakeNodeStore) URL(key string) string { return "/api/video/files/" + key }

func (s *fakeNodeStore) Presign(_ context.Context, _ string, _ time.Duration) (string, error) {
	return "", nil
}

func readNodeFixture(t *testing.T, name string) []byte {
	t.Helper()
	path := filepath.Join("..", "testdata", name)
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	return raw
}

type nodePackageFixture struct {
	store         *fakeNodeStore
	ref           *NodeRef
	manifestBytes []byte
	bundleBytes   []byte
	fontKey       string
	fontBytes     []byte
}

func newNodePackageFixture(t *testing.T) nodePackageFixture {
	t.Helper()
	bundleBytes := readNodeFixture(t, "node_package_bundle.json")
	manifestBytes := readNodeFixture(t, "node_package_manifest.json")
	var manifest nodePackageManifestV9
	require.NoError(t, json.Unmarshal(manifestBytes, &manifest))

	fontKey := "video/ws-demo/fonts/node-test-font.woff2"
	fontBytes := []byte("node test font bytes")
	ref := &NodeRef{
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
			SHA256:         nodeSHA256Hex(fontBytes),
		}},
	}
	store := newFakeNodeStore()
	store.objects[manifest.ManifestKey] = manifestBytes
	store.objects[manifest.BundleKey] = bundleBytes
	store.objects[fontKey] = fontBytes
	return nodePackageFixture{
		store: store, ref: ref, manifestBytes: manifestBytes, bundleBytes: bundleBytes,
		fontKey: fontKey, fontBytes: fontBytes,
	}
}

func (f nodePackageFixture) loader() *NodePackageLoader {
	return &NodePackageLoader{Store: f.store, Workspace: "ws-demo"}
}

func TestNodePackageLoader_LoadsVerifiedPackage(t *testing.T) {
	fixture := newNodePackageFixture(t)
	loaded, err := fixture.loader().Load(context.Background(), fixture.ref)
	require.NoError(t, err)
	assert.Equal(t, "comparison", loaded.Manifest.NodeID)
	assert.Equal(t, 120, loaded.Manifest.FrameCount)
	assert.Equal(t, fixture.bundleBytes, loaded.BundleBytes)
	assert.Equal(t, "9", loaded.Bundle.Artifact.ProtocolVersion)
}

func TestNodePackageLoader_TamperedBundleBytes(t *testing.T) {
	fixture := newNodePackageFixture(t)
	fixture.store.objects[fixture.ref.BundleKey] = append(append([]byte(nil), fixture.bundleBytes...), ' ')
	_, err := fixture.loader().Load(context.Background(), fixture.ref)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "SHA-256")
}

func TestSemanticBundleHash_MatchesTypeScript(t *testing.T) {
	fixture := newNodePackageFixture(t)
	var manifest nodePackageManifestV9
	require.NoError(t, json.Unmarshal(fixture.manifestBytes, &manifest))
	hash, err := SemanticBundleHash(fixture.bundleBytes)
	require.NoError(t, err)
	assert.Equal(t, manifest.BundleHash, hash, "Go canonical hash must equal TS bundleHash")
}

func TestNodePackageLoader_RejectsSemanticHashMismatch(t *testing.T) {
	fixture := newNodePackageFixture(t)
	var bundle map[string]any
	require.NoError(t, json.Unmarshal(fixture.bundleBytes, &bundle))
	bundle["artifact"].(map[string]any)["nodeId"] = "tampered-but-well-formed"
	rawBundle, err := json.Marshal(bundle)
	require.NoError(t, err)
	var manifest map[string]any
	require.NoError(t, json.Unmarshal(fixture.manifestBytes, &manifest))
	sha := nodeSHA256Hex(rawBundle)
	manifest["bundleBytesSha256"] = sha
	rawManifest, err := json.Marshal(manifest)
	require.NoError(t, err)
	fixture.ref.BundleBytesSHA256 = sha
	fixture.store.objects[fixture.ref.BundleKey] = rawBundle
	fixture.store.objects[fixture.ref.ManifestKey] = rawManifest
	_, err = fixture.loader().Load(context.Background(), fixture.ref)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "semantic bundleHash")
}

func TestNodePackageLoader_RejectsUnknownManifestField(t *testing.T) {
	fixture := newNodePackageFixture(t)
	var manifest map[string]any
	require.NoError(t, json.Unmarshal(fixture.manifestBytes, &manifest))
	manifest["extra"] = true
	raw, err := json.Marshal(manifest)
	require.NoError(t, err)
	fixture.store.objects[fixture.ref.ManifestKey] = raw
	_, err = fixture.loader().Load(context.Background(), fixture.ref)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unknown field")
}

func TestNodePackageLoader_RejectsUnknownArtifactField(t *testing.T) {
	fixture := newNodePackageFixture(t)
	var bundle map[string]any
	require.NoError(t, json.Unmarshal(fixture.bundleBytes, &bundle))
	artifact := bundle["artifact"].(map[string]any)
	artifact["extra"] = "rejected"
	rawBundle, err := json.Marshal(bundle)
	require.NoError(t, err)
	var manifest map[string]any
	require.NoError(t, json.Unmarshal(fixture.manifestBytes, &manifest))
	sha := nodeSHA256Hex(rawBundle)
	manifest["bundleBytesSha256"] = sha
	rawManifest, err := json.Marshal(manifest)
	require.NoError(t, err)
	fixture.ref.BundleBytesSHA256 = sha
	fixture.store.objects[fixture.ref.BundleKey] = rawBundle
	fixture.store.objects[fixture.ref.ManifestKey] = rawManifest
	_, err = fixture.loader().Load(context.Background(), fixture.ref)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unknown field")
}

func TestNodePackageLoader_RejectsChildrenInstanceMismatch(t *testing.T) {
	fixture := newNodePackageFixture(t)
	var bundle map[string]any
	require.NoError(t, json.Unmarshal(fixture.bundleBytes, &bundle))
	bundle["children"] = []any{}
	rawBundle, err := json.Marshal(bundle)
	require.NoError(t, err)
	var manifest map[string]any
	require.NoError(t, json.Unmarshal(fixture.manifestBytes, &manifest))
	sha := nodeSHA256Hex(rawBundle)
	manifest["bundleBytesSha256"] = sha
	rawManifest, err := json.Marshal(manifest)
	require.NoError(t, err)
	fixture.ref.BundleBytesSHA256 = sha
	fixture.store.objects[fixture.ref.BundleKey] = rawBundle
	fixture.store.objects[fixture.ref.ManifestKey] = rawManifest
	_, err = fixture.loader().Load(context.Background(), fixture.ref)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "instances but bundle has")
}

func TestNodePackageLoader_RequiresFontBindingAndBytes(t *testing.T) {
	t.Run("missing binding", func(t *testing.T) {
		fixture := newNodePackageFixture(t)
		fixture.ref.Fonts = nil
		_, err := fixture.loader().Load(context.Background(), fixture.ref)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "has no binding")
	})
	t.Run("missing bytes", func(t *testing.T) {
		fixture := newNodePackageFixture(t)
		delete(fixture.store.objects, fixture.fontKey)
		_, err := fixture.loader().Load(context.Background(), fixture.ref)
		require.Error(t, err)
	})
	t.Run("wrong sha", func(t *testing.T) {
		fixture := newNodePackageFixture(t)
		fixture.ref.Fonts[0].SHA256 = testHash
		_, err := fixture.loader().Load(context.Background(), fixture.ref)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "binding sha256")
	})
}

func TestNodePackageLoader_EnforcesTenantAndFrameContract(t *testing.T) {
	t.Run("cross-workspace binding key", func(t *testing.T) {
		fixture := newNodePackageFixture(t)
		fixture.ref.Fonts[0].Key = "video/other-workspace/fonts/f.woff2"
		_, err := fixture.loader().Load(context.Background(), fixture.ref)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "cross-workspace")
	})
	t.Run("fps mismatch with manifest", func(t *testing.T) {
		fixture := newNodePackageFixture(t)
		fixture.ref.FPS = 24
		_, err := fixture.loader().Load(context.Background(), fixture.ref)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "frameRate")
	})
	t.Run("unsafe key", func(t *testing.T) {
		fixture := newNodePackageFixture(t)
		fixture.ref.BundleKey = "video/ws-demo/../evil.bundle.json"
		_, err := fixture.loader().Load(context.Background(), fixture.ref)
		require.Error(t, err)
	})
}

// rewriteManifest re-decodes the fixture manifest as a generic map, applies
// mutate, and stores the re-encoded bytes at the manifest key. The manifest is
// not content-addressed (only its hash FIELDS are checked against the NodeRef),
// so this needs no bundle or hash surgery.
func (f nodePackageFixture) rewriteManifest(t *testing.T, mutate func(m map[string]any)) {
	t.Helper()
	var manifest map[string]any
	require.NoError(t, json.Unmarshal(f.manifestBytes, &manifest))
	mutate(manifest)
	raw, err := json.Marshal(manifest)
	require.NoError(t, err)
	f.store.objects[f.ref.ManifestKey] = raw
}

// Gap F (stage 3.5): manifest.background is a REQUIRED, closed declaration of
// who paints the node's page background. The host never infers it.
func TestNodePackageLoader_BackgroundDeclaration(t *testing.T) {
	ctx := context.Background()

	t.Run("fixture is stamped page and loads", func(t *testing.T) {
		// The shared unit fixture is the task27 960x540 package, placed at 0,0
		// on a 960x540 canvas: the old heuristic painted its page, so it must
		// be declared "page" to keep rendering the same.
		fixture := newNodePackageFixture(t)
		loaded, err := fixture.loader().Load(ctx, fixture.ref)
		require.NoError(t, err)
		assert.Equal(t, NodeBackgroundPage, loaded.Manifest.Background)
	})

	for _, declared := range []string{NodeBackgroundPage, NodeBackgroundTransparent} {
		declared := declared
		t.Run("accepts "+declared, func(t *testing.T) {
			fixture := newNodePackageFixture(t)
			fixture.rewriteManifest(t, func(m map[string]any) { m["background"] = declared })
			loaded, err := fixture.loader().Load(ctx, fixture.ref)
			require.NoError(t, err)
			assert.Equal(t, declared, loaded.Manifest.Background)
		})
	}

	t.Run("missing field is rejected (no default)", func(t *testing.T) {
		fixture := newNodePackageFixture(t)
		fixture.rewriteManifest(t, func(m map[string]any) { delete(m, "background") })
		_, err := fixture.loader().Load(ctx, fixture.ref)
		require.Error(t, err)
		assert.Contains(t, err.Error(), `manifest background must be "page" or "transparent", got ""`)
	})

	for _, invalid := range []string{"", "Page", "TRANSPARENT", "none", "auto", "inherit"} {
		invalid := invalid
		t.Run("rejects "+fmt.Sprintf("%q", invalid), func(t *testing.T) {
			fixture := newNodePackageFixture(t)
			fixture.rewriteManifest(t, func(m map[string]any) { m["background"] = invalid })
			_, err := fixture.loader().Load(ctx, fixture.ref)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "manifest background must be")
		})
	}

	t.Run("rejects a non-string value", func(t *testing.T) {
		fixture := newNodePackageFixture(t)
		fixture.rewriteManifest(t, func(m map[string]any) { m["background"] = true })
		_, err := fixture.loader().Load(ctx, fixture.ref)
		require.Error(t, err)
	})

	t.Run("DescriptorFromManifest rejects a missing field too", func(t *testing.T) {
		// The MCP embed tool resolves the descriptor BEFORE the IR write; a
		// manifest without the declaration must fail there, not one step later.
		fixture := newNodePackageFixture(t)
		fixture.rewriteManifest(t, func(m map[string]any) { delete(m, "background") })
		_, err := fixture.loader().DescriptorFromManifest(ctx, fixture.ref.ManifestKey)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "manifest background must be")
	})

	t.Run("background is not part of the content address", func(t *testing.T) {
		// Flipping the declaration leaves both hashes untouched and the
		// package still loads: it is a manifest-side statement, so the same
		// bundle can be exported as a page or as a layer.
		fixture := newNodePackageFixture(t)
		before := fixture.ref.BundleBytesSHA256
		fixture.rewriteManifest(t, func(m map[string]any) { m["background"] = NodeBackgroundTransparent })
		loaded, err := fixture.loader().Load(ctx, fixture.ref)
		require.NoError(t, err)
		assert.Equal(t, before, loaded.Manifest.BundleBytesSHA256)
		assert.Equal(t, fixture.bundleBytes, loaded.BundleBytes)
	})
}

// The declaration must reach the consumer through the projected payload; the
// consumer is forbidden from reading it off the manifest object.
func TestProjector_NodePayloadCarriesBackgroundDeclaration(t *testing.T) {
	for _, declared := range []string{NodeBackgroundPage, NodeBackgroundTransparent} {
		declared := declared
		t.Run(declared, func(t *testing.T) {
			pkg := loadNodeFixturePackage(t)
			pkg.Manifest.Background = declared
			ir := nodeTestIR()
			el := validNodeElement(0)
			// Use the fixture's real hashes/keys so validation sees a coherent ref.
			el.Node = &NodeRef{
				ManifestKey: pkg.Manifest.ManifestKey, BundleKey: pkg.Manifest.BundleKey,
				BundleHash: pkg.Manifest.BundleHash, BundleBytesSHA256: pkg.Manifest.BundleBytesSHA256,
				AtFrame: intp(0), FrameCount: pkg.Manifest.FrameCount, FPS: pkg.Manifest.FrameRate.Numerator,
				ViewportW: pkg.Manifest.Viewport.Width, ViewportH: pkg.Manifest.Viewport.Height,
				Fonts: []NodeFontBinding{{
					ArtifactFamily: pkg.Manifest.FontFamilies[0],
					Key:            "video/ws-demo/fonts/node-test-font.woff2",
					Family:         "Node Test", SHA256: testHash,
				}},
			}
			el.W, el.H = el.Node.ViewportW, el.Node.ViewportH
			ir.Elements = []Element{el}
			require.NoError(t, Validate(ir))
			projector := NewProjector(staticNodeResolver{}).WithNodes(staticNodeProvider{pkg: pkg})
			html, err := projector.HTML(context.Background(), ir, "")
			require.NoError(t, err)
			assert.Contains(t, string(html), `"background":"`+declared+`"`,
				"the payload carries the declaration as its own field")
		})
	}
}

// Stage 3.6: capabilities.required is enforced. The fixed consumer implements
// a known set; anything else is rejected with a stable error. Nothing is
// silently ignored.
func TestNodePackageLoader_CapabilitiesRequired(t *testing.T) {
	ctx := context.Background()

	// rebundle re-encodes the fixture bundle after mutate, recomputes BOTH
	// hashes (raw bytes + semantic) and writes them into the manifest and the
	// NodeRef, so the package is internally consistent and the test reaches
	// the capability gate rather than failing on a hash check.
	rebundle := func(t *testing.T, fixture nodePackageFixture, mutate func(bundle map[string]any)) {
		t.Helper()
		var bundle map[string]any
		require.NoError(t, json.Unmarshal(fixture.bundleBytes, &bundle))
		mutate(bundle)
		rawBundle, err := json.Marshal(bundle)
		require.NoError(t, err)
		bytesSHA := nodeSHA256Hex(rawBundle)
		semantic, err := SemanticBundleHash(rawBundle)
		require.NoError(t, err)
		require.NotEqual(t, fixture.ref.BundleHash, semantic, "mutation must change the semantic identity")
		// Keys are content-addressed by bundleHash: move manifest + bundle.
		oldManifestKey, oldBundleKey := fixture.ref.ManifestKey, fixture.ref.BundleKey
		fixture.ref.ManifestKey = strings.TrimSuffix(oldManifestKey, fixture.ref.BundleHash+".manifest.json") + semantic + ".manifest.json"
		fixture.ref.BundleKey = strings.TrimSuffix(oldBundleKey, fixture.ref.BundleHash+".bundle.json") + semantic + ".bundle.json"
		fixture.ref.BundleHash = semantic
		fixture.ref.BundleBytesSHA256 = bytesSHA
		delete(fixture.store.objects, oldManifestKey)
		delete(fixture.store.objects, oldBundleKey)
		fixture.store.objects[fixture.ref.BundleKey] = rawBundle
		var manifest map[string]any
		require.NoError(t, json.Unmarshal(fixture.manifestBytes, &manifest))
		manifest["manifestKey"] = fixture.ref.ManifestKey
		manifest["bundleKey"] = fixture.ref.BundleKey
		manifest["bundleHash"] = semantic
		manifest["bundleBytesSha256"] = bytesSHA
		rawManifest, err := json.Marshal(manifest)
		require.NoError(t, err)
		fixture.store.objects[fixture.ref.ManifestKey] = rawManifest
	}
	caps := func(bundle map[string]any) map[string]any {
		return bundle["artifact"].(map[string]any)["boundary"].(map[string]any)["capabilities"].(map[string]any)
	}

	t.Run("the fixture's real capabilities are all supported (nothing degraded)", func(t *testing.T) {
		fixture := newNodePackageFixture(t)
		loaded, err := fixture.loader().Load(ctx, fixture.ref)
		require.NoError(t, err)
		// svg-path, stroke-draw, text, text-metrics, rect
		assert.Empty(t, loaded.Degraded)
	})

	for _, name := range []string{"video-frame-sampling", "video-playback"} {
		name := name
		t.Run("rejects unsupported "+name, func(t *testing.T) {
			fixture := newNodePackageFixture(t)
			rebundle(t, fixture, func(bundle map[string]any) {
				c := caps(bundle)
				c["required"] = append(c["required"].([]any), name)
			})
			_, err := fixture.loader().Load(ctx, fixture.ref)
			require.Error(t, err)
			assert.Contains(t, err.Error(), `unsupported capability "`+name+`"`)
		})
	}

	for _, name := range []string{"hologram", "svg-path ", "Rect", ""} {
		name := name
		t.Run(fmt.Sprintf("rejects out-of-vocabulary %q", name), func(t *testing.T) {
			fixture := newNodePackageFixture(t)
			rebundle(t, fixture, func(bundle map[string]any) {
				c := caps(bundle)
				c["required"] = append(c["required"].([]any), name)
			})
			_, err := fixture.loader().Load(ctx, fixture.ref)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "unsupported capability")
		})
	}

	t.Run("rejects a malformed capabilities object", func(t *testing.T) {
		for _, shape := range []any{
			[]any{"rect"},                       // array instead of object
			map[string]any{"require": []any{}},  // misspelled key
			map[string]any{"required": "rect"},  // required must be an array
			map[string]any{"required": nil},     // null must not skip the gate
			map[string]any{"optional": []any{}}, // required missing altogether
			map[string]any{},                    // empty object
			nil,                                 // capabilities: null
			"rect",                              // not an object at all
		} {
			fixture := newNodePackageFixture(t)
			rebundle(t, fixture, func(bundle map[string]any) {
				bundle["artifact"].(map[string]any)["boundary"].(map[string]any)["capabilities"] = shape
			})
			_, err := fixture.loader().Load(ctx, fixture.ref)
			require.Error(t, err, "shape %#v must be rejected", shape)
		}
	})

	t.Run("an empty required array is valid", func(t *testing.T) {
		// `[]` is a real declaration ("this artifact needs nothing special"),
		// unlike null/absent.
		fixture := newNodePackageFixture(t)
		rebundle(t, fixture, func(bundle map[string]any) {
			caps(bundle)["required"] = []any{}
		})
		loaded, err := fixture.loader().Load(ctx, fixture.ref)
		require.NoError(t, err)
		assert.Empty(t, loaded.Degraded)
	})

	t.Run("a duplicated capability is rejected", func(t *testing.T) {
		fixture := newNodePackageFixture(t)
		rebundle(t, fixture, func(bundle map[string]any) {
			c := caps(bundle)
			c["required"] = append(c["required"].([]any), "rect")
		})
		_, err := fixture.loader().Load(ctx, fixture.ref)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "repeats")
	})

	t.Run("line-boil without a lineBoil declaration is rejected", func(t *testing.T) {
		// A bare requirement cannot be attributed to the compiler's documented
		// static fallback, so it is treated like any unsupported capability.
		fixture := newNodePackageFixture(t)
		rebundle(t, fixture, func(bundle map[string]any) {
			c := caps(bundle)
			c["required"] = append(c["required"].([]any), "line-boil")
		})
		_, err := fixture.loader().Load(ctx, fixture.ref)
		require.Error(t, err)
		assert.Contains(t, err.Error(), `unsupported capability "line-boil"`)
	})

	t.Run("line-boil with an unknown algorithm is rejected", func(t *testing.T) {
		fixture := newNodePackageFixture(t)
		rebundle(t, fixture, func(bundle map[string]any) {
			c := caps(bundle)
			c["required"] = append(c["required"].([]any), "line-boil")
			scene := bundle["artifact"].(map[string]any)["scene"].(map[string]any)
			style := scene["style"].(map[string]any)
			style["lineBoil"] = map[string]any{"algorithm": "boil-spline@v9", "amplitude": 1.2, "cadence": 3}
		})
		_, err := fixture.loader().Load(ctx, fixture.ref)
		require.Error(t, err)
		assert.Contains(t, err.Error(), `unsupported capability "line-boil"`)
	})

	t.Run("line-boil with the compiler declaration is accepted and REPORTED as degraded", func(t *testing.T) {
		fixture := newNodePackageFixture(t)
		rebundle(t, fixture, func(bundle map[string]any) {
			c := caps(bundle)
			c["required"] = append(c["required"].([]any), "line-boil")
			scene := bundle["artifact"].(map[string]any)["scene"].(map[string]any)
			style := scene["style"].(map[string]any)
			style["lineBoil"] = map[string]any{"algorithm": "boil-polyline@v1", "amplitude": 1.2, "cadence": 3}
		})
		loaded, err := fixture.loader().Load(ctx, fixture.ref)
		require.NoError(t, err)
		assert.Equal(t, []string{"line-boil"}, loaded.Degraded,
			"the fallback is a recorded decision, never a silent one")
	})

	t.Run("optional capabilities are not required and do not reject", func(t *testing.T) {
		// optional is a "nice to have" list: the host may ignore it.
		fixture := newNodePackageFixture(t)
		rebundle(t, fixture, func(bundle map[string]any) {
			caps(bundle)["optional"] = []any{"video-playback"}
		})
		loaded, err := fixture.loader().Load(ctx, fixture.ref)
		require.NoError(t, err)
		assert.Empty(t, loaded.Degraded)
	})

	t.Run("a child artifact's capabilities are checked too", func(t *testing.T) {
		// Children are rendered by the same consumer; an unsupported capability
		// buried one level down is still not renderable.
		fixture := newNodePackageFixture(t)
		rebundle(t, fixture, func(bundle map[string]any) {
			children := bundle["children"].([]any)
			require.NotEmpty(t, children)
			child := children[0].(map[string]any)
			child["artifact"].(map[string]any)["boundary"].(map[string]any)["capabilities"] =
				map[string]any{"required": []any{"video-playback"}, "optional": []any{}}
		})
		_, err := fixture.loader().Load(ctx, fixture.ref)
		require.Error(t, err)
		assert.Contains(t, err.Error(), `unsupported capability "video-playback"`)
	})
}

func TestVerifyNodeBindings_RequiresDeclaredAssetHash(t *testing.T) {
	ref := &NodeRef{Assets: []NodeAssetBinding{{
		AssetID: "logo", Key: "video/ws/a/logo.png", SHA256: strings.Repeat("b", 64),
	}}}
	assets := []nodeAssetRefV9{{
		AssetID: "logo", MimeType: "image/png", Hash: "sha256:" + strings.Repeat("a", 64),
	}}
	err := verifyNodeBindings(ref, assets, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "package-declared asset hash")

	// Matching the declared hash passes.
	ref.Assets[0].SHA256 = strings.Repeat("a", 64)
	require.NoError(t, verifyNodeBindings(ref, assets, nil))
}
