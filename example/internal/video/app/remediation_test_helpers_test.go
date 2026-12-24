package videoapp

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
)

// Shared fixtures for the video-component architecture remediation plan
// (docs/superpowers/plans/2026-12-03-video-component-architecture-remediation.md,
// §22.1). Remediation tasks EXTEND THIS FILE with the remaining §22.1
// helpers — validSceneSpec, validSceneSpecWithLayout, validSceneSpecWithBadge
// and validComponentBundle are still pending (T10/T12 types). The component
// source/variant helpers below landed with Task 4; do not start a same-named
// fixture in another test file (§22.1: one meaning per name, no divergent
// copies).
//
// intp is already defined in ir_test.go and is shared package-wide; this file
// only adds float64p.

const (
	// remediationNodeFrames is the node length carried by the IR fixtures
	// below: a 90-frame window (3s @30fps), the same magnitude the plan's
	// TimeContract examples use.
	remediationNodeFrames = 90
	// remediationWindowMargin leaves slack after the node window so the
	// fixture stays valid (EndFrameExclusive <= DurationFrames) for every fps
	// in validFPS without each caller having to size the timeline itself.
	remediationWindowMargin = 30
	// remediationNodeHash is a fixed 64-character lowercase sha256 hex
	// stand-in for validateNodeRef's hash gates (the fixtures are never
	// loaded through NodePackageLoader; only Validate sees them).
	remediationNodeHash = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
)

// remediationNodeFixture builds the one node element IR the remediation tests
// share: a single Type=node element on a full-canvas native viewport, window
// [start, start+90) via node.atFrame, plus the non-nil beat grid (BPM 120,
// 64 bars, no moments) so event/beat-sensitive tests are never disturbed by a
// nil grid (§22.1). The Meta duration is sized so the window always fits:
// DurationFrames = snapAndCeil(durationSec × fps) = start+120, giving the
// same snap-tolerance float handling as DurationFrames.
func remediationNodeFixture(width, height, fps, start int) *IR {
	durationSec := float64(start+remediationNodeFrames+remediationWindowMargin) / float64(fps)
	return &IR{
		Meta:   Meta{FPS: fps, Width: width, Height: height, DurationSec: durationSec},
		Script: "整改夹具：单个 node 元素。",
		Beats:  &BeatGrid{BPM: 120, Bars: 64, Moments: []BeatMoment{}},
		Elements: []Element{{
			ID: "node_hero", Type: ElementNode,
			X: 0, Y: 0, W: float64(width), H: float64(height), Z: 1,
			Node: &NodeRef{
				ManifestKey:       "video/ws-remediation/nodes/fixture/manifest.json",
				BundleKey:         "video/ws-remediation/nodes/fixture/bundle.json",
				BundleHash:        remediationNodeHash,
				BundleBytesSHA256: remediationNodeHash,
				AtFrame:           intp(start),
				FrameCount:        remediationNodeFrames,
				FPS:               fps,
				ViewportW:         float64(width),
				ViewportH:         float64(height),
			},
		}},
	}
}

// validIRWithNode returns a valid IR whose only element is a node of
// remediationNodeFrames frames anchored at frame 0. width/height must be
// within the Validate bounds (360-2160) and fps must be a validFPS value for
// the result to pass Validate as-is.
func validIRWithNode(width, height, fps int) *IR {
	return remediationNodeFixture(width, height, fps, 0)
}

// validIRWithNodeAtFrame returns a valid IR with the node window placed at
// [start, start+remediationNodeFrames) on the standard 1080x1920@30 canvas;
// the Meta duration grows with start so the fixture stays valid for any
// start >= 0.
func validIRWithNodeAtFrame(start int) *IR {
	return remediationNodeFixture(1080, 1920, 30, start)
}

// nodeIRWithFrames is the plan Task 3 FPS-resampling fixture
// (nodeIRWithFrames(90,30) in the plan's Step 1 test): a timeline of EXACTLY
// `frames` source frames at `fps` — durationSec = frames/fps, so the film and
// the node are the same 3 seconds — whose node window [0, frames) spans the
// whole film. Unlike remediationNodeFixture (whose meta duration pads all
// validFPS rates so windows always fit), this fixture makes the output-frame
// formula directly observable: ceil(frames/fps × outputFPS) must be the whole
// encoded film at every sampling rate, with the node window never truncated.
func nodeIRWithFrames(frames, fps int) *IR {
	ir := remediationNodeFixture(1080, 1920, fps, 0)
	ir.Meta.DurationSec = float64(frames) / float64(fps)
	ir.Elements[0].Node.FrameCount = frames
	return ir
}

// float64p is the float twin of ir_test.go's intp (§22.1 pointer helpers).
func float64p(v float64) *float64 { return &v }

// validComponentSource is the §22.1 component-source fixture: a native
// (go-ir) component "hero-title@3" with a minimal inputs/context payload. The
// JSON key order inside inputs is deliberately unsorted — canonical hashing
// must not depend on it (plan Task 4: reuse the Node canonical rules).
func validComponentSource() ComponentSource {
	return ComponentSource{
		WorkspaceID:   "ws-components",
		DefinitionRef: "hero-title@3",
		Kind:          ComponentNative,
		Inputs:        json.RawMessage(`{"title":"春天","accentColor":"#FF3D8A","lines":2}`),
		Context: SourceContext{
			AlgorithmSetVersion: "as-2026-12",
			Seed:                42,
			Assets:              json.RawMessage(`{"background":"bg-dawn.png"}`),
			Measurements:        json.RawMessage(`{"safeArea":[64,64]}`),
		},
	}
}

// variant returns the §22.1 variant fixture with the given ID: the standard
// draft variant of validComponentSource under midnightStyle at the portrait
// 1080x1920@30 viewport (same shape variantFor produces; the caller only
// pins the ID).
func variant(id string) ComponentVariant {
	v := variantFor(validComponentSource(), midnightStyle(), Viewport{Width: 1080, Height: 1920}, 30)
	v.ID = id
	return v
}

// variantFor derives the §22.1 variant fixture: the deterministic draft
// variant identity (sourceHash + style + viewport + fps + consumer profile)
// of source under style/viewport/fps. Hash errors cannot happen for plan
// fixtures (finite tokens, valid JSON); the panic turns a broken fixture into
// an immediate, loud test failure instead of a silently empty hash.
func variantFor(source ComponentSource, style StyleProfile, viewport Viewport, fps int) ComponentVariant {
	v, err := DeriveVariant(source, style, viewport, fps)
	if err != nil {
		panic("remediation fixture variantFor: " + err.Error())
	}
	return v
}

// midnightStyle is the §22.1 dark style fixture ("midnight@1"): a full token
// set over the standard node style ref, used to prove variant identity
// discriminates on style.
func midnightStyle() StyleProfile {
	// 统一到 T9 的 midnightProfile（power2.out 白名单 easing、Layout tokens
	// 归零）：两个 midnight 构造曾各自漂移——T4 原体的 ease-out 不在 IR
	// easing 白名单里，T9 的封闭校验会拒。
	return midnightProfile()
}

// validSceneSpec（§22.1）：一个原生 title + 一个 hero 组件实例，覆盖换肤
// 测试的两条 lowering 路径（native content bag / component instance）。
// hero 的 VariantID 由调用方在 DB 车道里指向真实变体行；纯单测走 Raw 路径。
func validSceneSpec() SceneSpec {
	return validSceneSpecWithLayout("", "")
}

// validSceneSpecWithLayout 同上，带 Task 11 的版式槽位（T10 阶段 layout
// 为空 = absolute 直传；T11 注册表接管后由 LayoutDefinition 解释）。
func validSceneSpecWithLayout(elementSlot, layoutRef string) SceneSpec {
	spec := SceneSpec{
		SchemaVersion: SceneSpecSchemaVersion,
		Meta:          Meta{FPS: 30, Width: 1080, Height: 1920, DurationSec: 3},
		Elements: []SceneElement{{
			ID:   "title",
			Type: "text",
			Role: "title",
			Content: json.RawMessage(
				`{"text":"语义标题","fontSize":72}`),
			Placement: PlacementSpec{Mode: "absolute", X: 60, Y: 200, W: 960, H: 120, Z: 5},
		}},
		Components: []ComponentInstance{{
			ID:        "hero",
			VariantID: "variant-hero",
			X:         60, Y: 700, Z: 2,
			AtFrame: intp(0),
		}},
	}
	if elementSlot != "" {
		spec.Elements[0].Placement.Slot = elementSlot
	}
	if layoutRef != "" {
		spec.Elements[0].Placement.Mode = layoutRef
	}
	return spec
}

// validSceneSpecWithBadge（§22.1，Task 11）：一个 two-line-badge 复合元素
// （ElementRegistry 注册后降低）+ 指定版式模式。
func validSceneSpecWithBadge(elementRef, layoutRef string) SceneSpec {
	spec := SceneSpec{
		SchemaVersion: SceneSpecSchemaVersion,
		Meta:          Meta{FPS: 30, Width: 1080, Height: 1920, DurationSec: 3},
		Elements: []SceneElement{{
			ID:        "badge",
			Type:      elementRef,
			Content:   json.RawMessage(`{"line1":"主行","line2":"副行"}`),
			Placement: PlacementSpec{Mode: layoutRef, X: 60, Y: 300, W: 480, H: 160, Z: 5},
		}},
	}
	return spec
}

// ---- visual review gate fixtures (delivery audit R-02) ---------------------

// fixtureEvidencePNG is a real, tiny, non-uniform PNG — the evidence gate
// DECODES what it verifies, so plain bytes never pass for evidence.
func fixtureEvidencePNG(tint uint8) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			img.Set(x, y, color.RGBA{tint + uint8(x*9), tint + uint8(y*7), tint, 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		panic("fixtureEvidencePNG: " + err.Error())
	}
	return buf.Bytes()
}

// verifiedReview is the report of a row that PASSED its visual review:
// evidence images, their digest and a passing human conclusion bound to it.
// Structural only — for fixture rows read by the embed gates and the catalog
// (nothing here touches storage).
func verifiedReview(v ComponentVariant) json.RawMessage {
	ws := v.WorkspaceID
	if ws == "" {
		ws = "ws-components"
	}
	images := map[string]string{
		"contact-sheet": ReviewEvidenceKey(ws, EvidenceKindVariant, v.VariantHash, "contact-sheet"),
		"motion-strip":  ReviewEvidenceKey(ws, EvidenceKindVariant, v.VariantHash, "motion-strip"),
	}
	hashes := map[string]string{"contact-sheet": nodeSHA256Hex([]byte("sheet")), "motion-strip": nodeSHA256Hex([]byte("strip"))}
	digest := EvidenceDigestOf(images, hashes)
	return mustMarshalReview(&ReviewReport{
		SourceHash: v.SourceHash, VariantHash: v.VariantHash, Status: ReviewPass,
		Checks:         []ReviewCheck{{Code: "AUTOMATED_PASS", Status: ReviewPass, Message: "fixture: automated checks clean"}},
		Images:         images,
		ImageHashes:    hashes,
		EvidenceDigest: digest,
		Visual: &VisualVerdict{
			Decision: ReviewPass, Note: "fixture: reviewed", Reviewer: VisualReviewerHuman,
			Actor: "u1", EvidenceDigest: digest,
		},
	})
}

// markVisuallyVerified stamps a seeded PUBLISHED fixture row with its passing
// review (delivery audit R-02: published alone no longer embeds — the row
// must carry a passing visual review). Call it AFTER the row's identity
// fields (VariantHash/WorkspaceID) are final.
func markVisuallyVerified(v *ComponentVariant) *ComponentVariant {
	v.Status = VariantStatusPublished
	v.Review = verifiedReview(*v)
	return v
}
