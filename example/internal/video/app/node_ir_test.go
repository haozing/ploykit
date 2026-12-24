package videoapp

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Task 23: NodeRef is an exchange descriptor, not a compiler. Validation is
// fail-closed: window fields, native viewport, FPS, storage prefixes, hashes
// and binding uniqueness are all checked before any loader touches bytes.

const testHash = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func nodeTestIR() *IR {
	return &IR{
		Meta:   Meta{FPS: 30, Width: 960, Height: 540, DurationSec: 4},
		Script: "node ref",
		Beats: &BeatGrid{BPM: 120, Bars: 2, Moments: []BeatMoment{
			{ID: "start", Bar: 1, Beat: 0},
		}},
	}
}

func validNodeElement(atFrame int) Element {
	return Element{
		ID:   "node-embed",
		Type: ElementNode,
		X:    0, Y: 0, W: 960, H: 540,
		Node: &NodeRef{
			ManifestKey:       "video/ws-demo/nodes/pkg.manifest.json",
			BundleKey:         "video/ws-demo/nodes/pkg.bundle.json",
			BundleHash:        testHash,
			BundleBytesSHA256: testHash,
			AtFrame:           intp(atFrame),
			FrameCount:        60,
			FPS:               30,
			ViewportW:         960,
			ViewportH:         540,
			Assets: []NodeAssetBinding{{
				AssetID: "logo",
				Key:     "video/ws-demo/assets/logo.svg",
				SHA256:  testHash,
			}},
			Fonts: []NodeFontBinding{{
				ArtifactFamily: "Noto Sans SC",
				Key:            "video/ws-demo/fonts/noto.woff2",
				Family:         "Noto Sans SC Sub",
				SHA256:         testHash,
			}},
		},
	}
}

func TestValidate_NodeRef(t *testing.T) {
	withElement := func(mutate func(el *Element)) *IR {
		ir := nodeTestIR()
		el := validNodeElement(30)
		if mutate != nil {
			mutate(&el)
		}
		ir.Elements = []Element{el}
		return ir
	}

	t.Run("accepts a complete native-size node", func(t *testing.T) {
		require.NoError(t, Validate(withElement(nil)))
	})

	t.Run("rejects missing node payload", func(t *testing.T) {
		err := Validate(withElement(func(el *Element) { el.Node = nil }))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "node payload is required")
	})

	t.Run("rejects ordinary startFrame/endFrame on nodes", func(t *testing.T) {
		err := Validate(withElement(func(el *Element) {
			el.StartFrame = intp(10)
			el.EndFrame = intp(20)
		}))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "must not set startFrame/endFrame")
	})

	t.Run("rejects animations on the host element", func(t *testing.T) {
		err := Validate(withElement(func(el *Element) {
			el.Animations = []ElementAnimation{{ID: "a", Type: "fadeIn", DurationFrames: 10}}
		}))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "no host animations")
	})

	t.Run("atFrame and atBeat are mutually exclusive", func(t *testing.T) {
		err := Validate(withElement(func(el *Element) {
			el.Node.AtBeat = &BeatRef{Moment: "start"}
		}))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "mutually exclusive")
	})

	t.Run("exactly one anchor is required", func(t *testing.T) {
		err := Validate(withElement(func(el *Element) { el.Node.AtFrame = nil }))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "exactly one of atFrame/atBeat")
	})

	t.Run("rejects non-native viewport", func(t *testing.T) {
		err := Validate(withElement(func(el *Element) { el.W = 480; el.H = 270 }))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "native viewport")
	})

	t.Run("rejects mismatched effective FPS", func(t *testing.T) {
		err := Validate(withElement(func(el *Element) { el.Node.FPS = 24 }))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "effective render FPS")
	})

	t.Run("rejects malformed hashes and non-storage keys", func(t *testing.T) {
		err := Validate(withElement(func(el *Element) { el.Node.BundleHash = "short" }))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "sha256")
		err = Validate(withElement(func(el *Element) {
			el.Node.Assets[0].Key = "https://evil.example/logo.svg"
		}))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "storage key")
	})

	t.Run("rejects duplicate asset bindings", func(t *testing.T) {
		err := Validate(withElement(func(el *Element) {
			el.Node.Assets = append(el.Node.Assets, el.Node.Assets[0])
		}))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "more than once")
	})

	t.Run("rejects a window beyond the composition", func(t *testing.T) {
		err := Validate(withElement(func(el *Element) { el.Node.AtFrame = intp(90) }))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "exceeds durationFrames")
	})

	t.Run("beat anchor requires a beats grid", func(t *testing.T) {
		ir := nodeTestIR()
		ir.Beats = nil
		el := validNodeElement(30)
		el.Node.AtFrame = nil
		el.Node.AtBeat = &BeatRef{Moment: "start"}
		ir.Elements = []Element{el}
		err := Validate(ir)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "without a beats grid")
	})
}

// Task 0.7 (stage 0, gap 4): NodeFontBinding.Family used to be checked for
// non-emptiness only. It is spliced verbatim into the projected @font-face
// rule by the fixed consumer, so it shares FontAsset's CSS-metacharacter-free
// charset. ArtifactFamily is a CSS family STACK (real bundles ship
// `"KaiTi", "楷体", ..., cursive`), so its gate only strips the CSS-string
// escape surface (control characters / backslashes).
func TestValidate_NodeFontBindingCharset(t *testing.T) {
	withFont := func(mutate func(*NodeFontBinding)) error {
		ir := nodeTestIR()
		el := validNodeElement(0)
		mutate(&el.Node.Fonts[0])
		ir.Elements = []Element{el}
		return Validate(ir)
	}

	t.Run("rejects CSS metacharacters in Family", func(t *testing.T) {
		for _, family := range []string{`Bad;Family`, `Bad"Family`, "Bad{Family}", `Bad\Family`} {
			err := withFont(func(b *NodeFontBinding) { b.Family = family })
			require.Error(t, err, "family %q must be rejected", family)
			assert.Contains(t, err.Error(), "node.fonts[0].family")
		}
	})

	t.Run("rejects control characters and backslashes in ArtifactFamily", func(t *testing.T) {
		for _, artifact := range []string{"Inter\nsans-serif", "Inter\\,\"evil", "Inter\x00"} {
			err := withFont(func(b *NodeFontBinding) { b.ArtifactFamily = artifact })
			require.Error(t, err, "artifactFamily %q must be rejected", artifact)
			assert.Contains(t, err.Error(), "node.fonts[0].artifactFamily")
		}
	})

	t.Run("accepts a real quoted CJK font stack", func(t *testing.T) {
		// The music-visual fixtures ship exactly this shape of artifact family.
		stack := `"KaiTi", "楷体", "STKaiti", "Segoe Print", "Comic Sans MS", cursive`
		err := withFont(func(b *NodeFontBinding) { b.ArtifactFamily = stack })
		require.NoError(t, err)
	})

	t.Run("validates Weight when present", func(t *testing.T) {
		err := withFont(func(b *NodeFontBinding) { b.Weight = "800" })
		require.NoError(t, err, `"800" is a legal CSS weight`)
		err = withFont(func(b *NodeFontBinding) { b.Weight = "800 900" })
		require.NoError(t, err, `"800 900" is a legal weight range`)
		err = withFont(func(b *NodeFontBinding) { b.Weight = "800;} body{color:red" })
		require.Error(t, err)
		assert.Contains(t, err.Error(), "node.fonts[0].weight")
	})

	t.Run("still rejects duplicate artifact families", func(t *testing.T) {
		err := withFont(func(b *NodeFontBinding) {
			b.ArtifactFamily = "Noto Sans SC"
		})
		require.NoError(t, err)
		ir := nodeTestIR()
		el := validNodeElement(0)
		el.Node.Fonts = append(el.Node.Fonts, el.Node.Fonts[0])
		ir.Elements = []Element{el}
		err = Validate(ir)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "bound more than once")
	})
}

func TestNodeRef_LegacyProjectionBytesStayFreeOfNode(t *testing.T) {
	ir := nodeTestIR()
	ir.Elements = []Element{{ID: "shape", Type: ElementShape, X: 0, Y: 0, W: 10, H: 10}}
	raw, err := json.Marshal(ir)
	require.NoError(t, err)
	assert.False(t, strings.Contains(string(raw), "\"node\"") == true && strings.Contains(string(raw), "\"node\":{\"manifestKey\""),
		"legacy IRs must not emit a node payload")
}

func TestNodeWindow_RejectsIntOverflow(t *testing.T) {
	maxInt := int(^uint(0) >> 1)
	ir := nodeTestIR()
	el := validNodeElement(0)
	at := maxInt - 1
	el.Node.AtFrame = &at
	el.Node.FrameCount = 10
	ir.Elements = []Element{el}
	err := Validate(ir)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "overflows")

	// Malformed key shape (missing workspace/rest segments) is rejected.
	ir2 := nodeTestIR()
	el2 := validNodeElement(0)
	el2.Node.BundleKey = "video/x"
	ir2.Elements = []Element{el2}
	err = Validate(ir2)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "video/<workspace_id>/")
}
