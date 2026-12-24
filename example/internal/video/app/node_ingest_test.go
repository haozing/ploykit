package videoapp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/haozing/ploykit/platform/webx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Stage 3.7: IngestNodePackage is the controlled entry for node packages. It
// is exercised with a nil-pool service (no DB) and a fake store, the same
// DB-free pattern as service_node_assetrefs_test.go.

// ingestFixture is the real task27 package (node_package_manifest.json +
// node_package_bundle.json). The manifest is NOT content-addressed, so tests
// rewrite its fields without touching the bundle or any hash.
type ingestFixture struct {
	bundleBytes []byte
	manifest    map[string]any
}

func newIngestFixture(t *testing.T) ingestFixture {
	t.Helper()
	manifestBytes := readNodeFixture(t, "node_package_manifest.json")
	bundleBytes := readNodeFixture(t, "node_package_bundle.json")
	var manifest map[string]any
	require.NoError(t, json.Unmarshal(manifestBytes, &manifest))
	return ingestFixture{bundleBytes: bundleBytes, manifest: manifest}
}

// forWorkspace points the manifest's keys at the given workspace, as a
// legitimate exporter would for that workspace (buildNodePackage does the
// same), and returns the manifest bytes.
func (f ingestFixture) forWorkspace(workspace string) []byte {
	hash := f.manifest["bundleHash"].(string)
	f.manifest["manifestKey"] = "video/" + workspace + "/nodes/" + hash + ".manifest.json"
	f.manifest["bundleKey"] = "video/" + workspace + "/nodes/" + hash + ".bundle.json"
	return f.bytes()
}

func (f ingestFixture) bytes() []byte {
	raw, err := json.Marshal(f.manifest)
	if err != nil {
		panic(err)
	}
	return raw
}

type ingestMembership struct{ allow bool }

func (m ingestMembership) IsMember(context.Context, string, string) (bool, error) {
	return m.allow, nil
}
func (m ingestMembership) RoleOf(context.Context, string, string) (string, bool, error) {
	return "admin", m.allow, nil
}

func ingestSvc(store *fakeNodeStore, allow bool) *ProjectService {
	return NewProjectService(nil, Ports{Store: store, Membership: ingestMembership{allow: allow}}, testLogger())
}

func ingestPrincipal(ws string) *webx.Principal {
	return &webx.Principal{UserID: "u1", WorkspaceID: ws, Source: webx.SourceSession}
}

func requireIngestRejected(t *testing.T, err error, detail string) {
	t.Helper()
	require.Error(t, err)
	var we *webx.Error
	require.Truef(t, errorAs(err, &we), "expected a *webx.Error, got %T: %v", err, err)
	assert.Equal(t, 400, we.Status, "a rejected package is a client error: %s", we.Message)
	assert.Equal(t, "E_VIDEO_NODE_PACKAGE_INVALID", we.Code)
	assert.Contains(t, we.Message, detail)
}

func TestIngestNodePackage_AcceptsValidPackage(t *testing.T) {
	fixture := newIngestFixture(t)
	store := newFakeNodeStore()
	svc := ingestSvc(store, true)
	manifestBytes := fixture.forWorkspace("ws-demo")

	result, err := svc.IngestNodePackage(t.Context(), ingestPrincipal("ws-demo"), manifestBytes, fixture.bundleBytes)
	require.NoError(t, err)

	hash := fixture.manifest["bundleHash"].(string)
	assert.Equal(t, "video/ws-demo/nodes/"+hash+".manifest.json", result.ManifestKey)
	assert.Equal(t, "video/ws-demo/nodes/"+hash+".bundle.json", result.BundleKey)
	assert.Equal(t, hash, result.BundleHash)
	assert.Equal(t, 120, result.FrameCount)
	assert.Equal(t, 960.0, result.ViewportW)
	assert.Equal(t, 540.0, result.ViewportH)
	assert.Equal(t, NodeBackgroundPage, result.Background)
	assert.False(t, result.AlreadyExisted)

	// Both objects are stored, byte-exact, under content-addressed keys.
	assert.Equal(t, manifestBytes, store.objects[result.ManifestKey])
	assert.Equal(t, fixture.bundleBytes, store.objects[result.BundleKey])
	assert.Len(t, store.objects, 2, "exactly two objects, nothing else")

	// What was stored loads through the real loader: the ingest did not weaken
	// any verification. (The package names one font, bound here as a caller
	// would when placing it on a timeline.)
	loader := &NodePackageLoader{Store: store, Workspace: "ws-demo"}
	ref, err := loader.DescriptorFromManifest(t.Context(), result.ManifestKey)
	require.NoError(t, err)
	ref.AtFrame = intp(0)
	var stored nodePackageManifestV9
	require.NoError(t, json.Unmarshal(manifestBytes, &stored))
	fontBytes := []byte("ingest test font")
	fontKey := "video/ws-demo/fonts/ingest.woff2"
	store.objects[fontKey] = fontBytes
	for _, family := range stored.FontFamilies {
		ref.Fonts = append(ref.Fonts, NodeFontBinding{
			ArtifactFamily: family, Key: fontKey, Family: "Ingest", SHA256: nodeSHA256Hex(fontBytes),
		})
	}
	loaded, err := loader.Load(t.Context(), ref)
	require.NoError(t, err)
	assert.Equal(t, fixture.bundleBytes, loaded.BundleBytes)
	assert.Empty(t, loaded.Degraded)
}

func TestIngestNodePackage_IsIdempotentPerContent(t *testing.T) {
	fixture := newIngestFixture(t)
	store := newFakeNodeStore()
	svc := ingestSvc(store, true)
	p := ingestPrincipal("ws-demo")

	first, err := svc.IngestNodePackage(t.Context(), p, fixture.forWorkspace("ws-demo"), fixture.bundleBytes)
	require.NoError(t, err)
	assert.False(t, first.AlreadyExisted)

	second, err := svc.IngestNodePackage(t.Context(), p, fixture.forWorkspace("ws-demo"), fixture.bundleBytes)
	require.NoError(t, err)
	assert.True(t, second.AlreadyExisted, "the same content re-uploaded is a no-op")
	assert.Equal(t, first.BundleKey, second.BundleKey)
	assert.Len(t, store.objects, 2, "no extra objects on re-upload")
}

func TestIngestNodePackage_NeverOverwritesADifferentObject(t *testing.T) {
	// A different object squatting under the content-addressed key is an
	// error, never silently replaced.
	for _, key := range []string{"manifest", "bundle"} {
		key := key
		t.Run(key, func(t *testing.T) {
			fixture := newIngestFixture(t)
			store := newFakeNodeStore()
			svc := ingestSvc(store, true)
			hash := fixture.manifest["bundleHash"].(string)
			var target string
			if key == "manifest" {
				target = "video/ws-demo/nodes/" + hash + ".manifest.json"
			} else {
				target = "video/ws-demo/nodes/" + hash + ".bundle.json"
			}
			store.objects[target] = []byte(`{"someone":"else"}`)
			_, err := svc.IngestNodePackage(t.Context(), ingestPrincipal("ws-demo"), fixture.forWorkspace("ws-demo"), fixture.bundleBytes)
			requireIngestRejected(t, err, "never overwritten")
			assert.Equal(t, []byte(`{"someone":"else"}`), store.objects[target], "the existing object is untouched")
			assert.Len(t, store.objects, 1, "nothing new is written")
		})
	}
}

func TestIngestNodePackage_RejectsHashMismatch(t *testing.T) {
	fixture := newIngestFixture(t)
	svc := ingestSvc(newFakeNodeStore(), true)
	p := ingestPrincipal("ws-demo")

	t.Run("uploaded bundle bytes differ from bundleBytesSha256", func(t *testing.T) {
		tampered := append(append([]byte(nil), fixture.bundleBytes...), ' ')
		_, err := svc.IngestNodePackage(t.Context(), p, fixture.forWorkspace("ws-demo"), tampered)
		requireIngestRejected(t, err, "bundleBytesSha256 does not match")
	})

	t.Run("manifest bundleBytesSha256 is wrong", func(t *testing.T) {
		fixture := newIngestFixture(t)
		fixture.manifest["bundleBytesSha256"] = strings.Repeat("a", 64)
		_, err := svc.IngestNodePackage(t.Context(), p, fixture.forWorkspace("ws-demo"), fixture.bundleBytes)
		requireIngestRejected(t, err, "bundleBytesSha256 does not match")
	})

	t.Run("bundle altered but raw hash updated (semantic hash catches it)", func(t *testing.T) {
		// A well-formed bundle whose nodeId was changed: the attacker also
		// fixes the raw sha, so only the semantic bundleHash can object.
		fixture := newIngestFixture(t)
		var bundle map[string]any
		require.NoError(t, json.Unmarshal(fixture.bundleBytes, &bundle))
		bundle["artifact"].(map[string]any)["nodeId"] = "tampered-but-well-formed"
		rawBundle, err := json.Marshal(bundle)
		require.NoError(t, err)
		fixture.bundleBytes = rawBundle
		fixture.manifest["bundleBytesSha256"] = nodeSHA256Hex(rawBundle)
		fixture.manifest["nodeId"] = "tampered-but-well-formed"
		_, err = svc.IngestNodePackage(t.Context(), p, fixture.forWorkspace("ws-demo"), fixture.bundleBytes)
		requireIngestRejected(t, err, "does not match the bundle's semantic hash")
	})
}

func TestIngestNodePackage_RejectsCrossWorkspace(t *testing.T) {
	fixture := newIngestFixture(t)

	t.Run("manifest keys point at another tenant", func(t *testing.T) {
		// The manifest claims the package lives under video/ws-other/ while
		// the caller is in ws-demo: refused, and nothing is written anywhere.
		store := newFakeNodeStore()
		svc := ingestSvc(store, true)
		_, err := svc.IngestNodePackage(t.Context(), ingestPrincipal("ws-demo"), fixture.forWorkspace("ws-other"), fixture.bundleBytes)
		requireIngestRejected(t, err, "cross-workspace keys are rejected")
		assert.Empty(t, store.objects, "a rejected ingest writes nothing")
	})

	t.Run("a package exported for another workspace is re-derivable, not accepted as is", func(t *testing.T) {
		// The same package legitimately belongs to ws-other when uploaded BY
		// ws-other: the caller's own workspace is what the keys are derived
		// from.
		store := newFakeNodeStore()
		svc := ingestSvc(store, true)
		result, err := svc.IngestNodePackage(t.Context(), ingestPrincipal("ws-other"), fixture.forWorkspace("ws-other"), fixture.bundleBytes)
		require.NoError(t, err)
		assert.True(t, strings.HasPrefix(result.BundleKey, "video/ws-other/nodes/"))
	})

	t.Run("caller without membership is 403", func(t *testing.T) {
		store := newFakeNodeStore()
		svc := ingestSvc(store, false)
		_, err := svc.IngestNodePackage(t.Context(), ingestPrincipal("ws-demo"), fixture.forWorkspace("ws-demo"), fixture.bundleBytes)
		require.Error(t, err)
		var we *webx.Error
		require.True(t, errorAs(err, &we))
		assert.Equal(t, 403, we.Status)
		assert.Empty(t, store.objects, "membership denial writes nothing")
	})
}

func TestIngestNodePackage_RejectsWrongProfile(t *testing.T) {
	store := newFakeNodeStore()
	svc := ingestSvc(store, true)
	for _, profile := range []string{"reference-svg-v9@2", "reference-svg-v8@1", "", "REFERENCE-SVG-V9@1"} {
		fixture := newIngestFixture(t)
		fixture.manifest["consumerProfile"] = profile
		_, err := svc.IngestNodePackage(t.Context(), ingestPrincipal("ws-demo"), fixture.forWorkspace("ws-demo"), fixture.bundleBytes)
		requireIngestRejected(t, err, "consumerProfile")
	}
	assert.Empty(t, store.objects)
}

func TestIngestNodePackage_RejectsInvalidManifest(t *testing.T) {
	svc := ingestSvc(newFakeNodeStore(), true)
	p := ingestPrincipal("ws-demo")

	cases := map[string]func(f ingestFixture) []byte{
		"background missing": func(f ingestFixture) []byte {
			delete(f.manifest, "background")
			return f.forWorkspace("ws-demo")
		},
		"background invalid": func(f ingestFixture) []byte {
			f.manifest["background"] = "auto"
			return f.forWorkspace("ws-demo")
		},
		"unknown field": func(f ingestFixture) []byte {
			f.manifest["extra"] = true
			return f.forWorkspace("ws-demo")
		},
		"wrong protocol": func(f ingestFixture) []byte {
			f.manifest["artifactProtocol"] = "8"
			return f.forWorkspace("ws-demo")
		},
		"wrong manifestVersion": func(f ingestFixture) []byte {
			f.manifest["manifestVersion"] = "2"
			return f.forWorkspace("ws-demo")
		},
		"malformed JSON": func(f ingestFixture) []byte {
			return []byte(`{"manifestVersion":`)
		},
	}
	for name, build := range cases {
		name, build := name, build
		t.Run(name, func(t *testing.T) {
			_, err := svc.IngestNodePackage(t.Context(), p, build(newIngestFixture(t)), newIngestFixture(t).bundleBytes)
			requireIngestRejected(t, err, "")
		})
	}

	t.Run("empty parts", func(t *testing.T) {
		fixture := newIngestFixture(t)
		_, err := svc.IngestNodePackage(t.Context(), p, nil, fixture.bundleBytes)
		requireIngestRejected(t, err, "are both required")
		_, err = svc.IngestNodePackage(t.Context(), p, fixture.forWorkspace("ws-demo"), nil)
		requireIngestRejected(t, err, "are both required")
	})
}

func TestIngestNodePackage_RejectsOversizedParts(t *testing.T) {
	fixture := newIngestFixture(t)
	svc := ingestSvc(newFakeNodeStore(), true)
	p := ingestPrincipal("ws-demo")

	_, err := svc.IngestNodePackage(t.Context(), p, make([]byte, maxNodeManifestBytes+1), fixture.bundleBytes)
	var we *webx.Error
	require.True(t, errorAs(err, &we))
	assert.Equal(t, "E_VIDEO_ASSET_TOO_LARGE", we.Code)

	_, err = svc.IngestNodePackage(t.Context(), p, fixture.forWorkspace("ws-demo"), make([]byte, maxNodeBundleBytes+1))
	require.True(t, errorAs(err, &we))
	assert.Equal(t, "E_VIDEO_ASSET_TOO_LARGE", we.Code)
}

func TestIngestNodePackage_RejectsUnsupportedCapability(t *testing.T) {
	// An uploaded package asking for a capability the host cannot render is
	// refused at the door (it used to be readable but never checked).
	fixture := newIngestFixture(t)
	var bundle map[string]any
	require.NoError(t, json.Unmarshal(fixture.bundleBytes, &bundle))
	caps := bundle["artifact"].(map[string]any)["boundary"].(map[string]any)["capabilities"].(map[string]any)
	caps["required"] = append(caps["required"].([]any), "video-playback")
	rawBundle, err := json.Marshal(bundle)
	require.NoError(t, err)

	store := newFakeNodeStore()
	svc := ingestSvc(store, true)
	// Keep the manifest self-consistent so the test reaches the capability
	// gate and not a hash check.
	semantic, err := SemanticBundleHash(rawBundle)
	require.NoError(t, err)
	fixture.manifest["bundleHash"] = semantic
	fixture.manifest["bundleBytesSha256"] = nodeSHA256Hex(rawBundle)
	_, err = svc.IngestNodePackage(t.Context(), ingestPrincipal("ws-demo"), fixture.forWorkspace("ws-demo"), rawBundle)
	requireIngestRejected(t, err, `unsupported capability "video-playback"`)
	assert.Empty(t, store.objects)
}

func TestIngestNodePackage_RequiresStorage(t *testing.T) {
	fixture := newIngestFixture(t)
	svc := NewProjectService(nil, Ports{Membership: ingestMembership{allow: true}}, testLogger())
	_, err := svc.IngestNodePackage(t.Context(), ingestPrincipal("ws-demo"), fixture.forWorkspace("ws-demo"), fixture.bundleBytes)
	require.Error(t, err)
	var we *webx.Error
	require.True(t, errorAs(err, &we))
	assert.Equal(t, 503, we.Status)
	assert.Equal(t, "E_NOT_CONFIGURED", we.Code)
}

// The two entry points — the HTTP/MCP ingest (admitting bytes) and the loader
// (using stored bytes, e.g. from video_embed_node) — must agree on what a
// valid package is. They share verifyNodePackageBytes; this pins that
// agreement by feeding both the SAME mutations and asserting the same
// verdict, so neither side can gain (or lose) a check and drift from the
// other unnoticed.
func TestIngestAndLoader_AgreeOnPackageValidity(t *testing.T) {
	// rebundle returns a self-consistent manifest+bundle pair after mutate
	// (both hashes recomputed, keys re-derived for ws-demo).
	type pair struct{ manifest, bundle []byte }
	rebundle := func(t *testing.T, mutateBundle func(bundle map[string]any), mutateManifest func(m map[string]any)) pair {
		t.Helper()
		fixture := newIngestFixture(t)
		var bundle map[string]any
		require.NoError(t, json.Unmarshal(fixture.bundleBytes, &bundle))
		if mutateBundle != nil {
			mutateBundle(bundle)
		}
		rawBundle, err := json.Marshal(bundle)
		require.NoError(t, err)
		semantic, err := SemanticBundleHash(rawBundle)
		require.NoError(t, err)
		fixture.manifest["bundleHash"] = semantic
		fixture.manifest["bundleBytesSha256"] = nodeSHA256Hex(rawBundle)
		if mutateManifest != nil {
			mutateManifest(fixture.manifest)
		}
		return pair{fixture.forWorkspace("ws-demo"), rawBundle}
	}

	cases := map[string]pair{
		"valid": rebundle(t, nil, nil),
		"unsupported capability in a child": rebundle(t, func(b map[string]any) {
			children := b["children"].([]any)
			child := children[0].(map[string]any)
			child["artifact"].(map[string]any)["boundary"].(map[string]any)["capabilities"] =
				map[string]any{"required": []any{"video-playback"}, "optional": []any{}}
		}, nil),
		"requirements disagree with the manifest": rebundle(t, nil, func(m map[string]any) {
			m["requirements"] = []any{"rect"}
		}),
		"nodeId disagrees with the artifact": rebundle(t, nil, func(m map[string]any) {
			m["nodeId"] = "someone-else"
		}),
		"background missing": rebundle(t, nil, func(m map[string]any) { delete(m, "background") }),
	}

	for name, pkg := range cases {
		name, pkg := name, pkg
		t.Run(name, func(t *testing.T) {
			store := newFakeNodeStore()
			_, ingestErr := ingestSvc(store, true).IngestNodePackage(
				t.Context(), ingestPrincipal("ws-demo"), pkg.manifest, pkg.bundle)

			// The loader path: store the same bytes first (as a successful
			// ingest would have) and load them with a complete font binding,
			// so any error is about the package, not a missing binding.
			var stored nodePackageManifestV9
			require.NoError(t, json.Unmarshal(pkg.manifest, &stored))
			loaderStore := newFakeNodeStore()
			loaderStore.objects[stored.ManifestKey] = pkg.manifest
			loaderStore.objects[stored.BundleKey] = pkg.bundle
			fontBytes := []byte("shared font bytes")
			fontKey := "video/ws-demo/fonts/shared.woff2"
			loaderStore.objects[fontKey] = fontBytes
			loader := &NodePackageLoader{Store: loaderStore, Workspace: "ws-demo"}
			var loadErr error
			ref, err := loader.DescriptorFromManifest(t.Context(), stored.ManifestKey)
			if err != nil {
				loadErr = err
			} else {
				ref.AtFrame = intp(0)
				for _, family := range stored.FontFamilies {
					ref.Fonts = append(ref.Fonts, NodeFontBinding{
						ArtifactFamily: family, Key: fontKey, Family: "Shared", SHA256: nodeSHA256Hex(fontBytes),
					})
				}
				_, loadErr = loader.Load(t.Context(), ref)
			}

			// Same verdict either way.
			if name == "valid" {
				require.NoError(t, ingestErr)
				require.NoError(t, loadErr)
				return
			}
			require.Error(t, ingestErr, "ingest must reject: %s", name)
			require.Error(t, loadErr, "loader must reject: %s", name)
			// And the same REASON: both surface the shared verifier's message.
			var we *webx.Error
			require.True(t, errorAs(ingestErr, &we), "ingest wraps rejections in a webx error")
			assert.Contains(t, we.Message, loadErr.Error(),
				"the ingest error must carry the loader's own message (one verifier, one wording)")
		})
	}
}
