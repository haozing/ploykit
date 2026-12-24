package videoapp

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/haozing/ploykit/platform/storagex"
)

// ElementNode is the host element kind that embeds a compiled node package.
// It is deliberately NOT a normal image/text/shape element: the host only
// places a window, while the package owns everything inside it.
const ElementNode = "node"

// NodeRef is the host-side descriptor for one embedded node package.
// It is an exchange contract, not a compiler: Go loads/validates/projects;
// the fixed browser consumer samples the ArtifactBundle.
//
// Remediation Task 6 adds the optional component lineage fields: SourceID/
// VariantID name the workspace-scoped component rows the artifact was
// compiled from (present only when the package was placed through the
// component authoring path — pre-remediation embeds stay without them), and
// Events carries the variant's public event windows so Task 7's beat wiring
// can resolve them without reopening the bundle. Only the Replace/
// RestoreVariant flow writes these fields; it derives them from the verified
// variant row, never from client input.
type NodeRef struct {
	ManifestKey       string                     `json:"manifestKey"`
	BundleKey         string                     `json:"bundleKey"`
	BundleHash        string                     `json:"bundleHash"`
	BundleBytesSHA256 string                     `json:"bundleBytesSha256"`
	SourceID          string                     `json:"sourceId,omitempty"`
	VariantID         string                     `json:"variantId,omitempty"`
	Events            map[string]NodeEventWindow `json:"events,omitempty"`
	AtFrame           *int                       `json:"atFrame,omitempty"`
	AtBeat            *BeatRef                   `json:"atBeat,omitempty"`
	FrameCount        int                        `json:"frameCount"`
	FPS               int                        `json:"fps"`
	ViewportW         float64                    `json:"viewportW"`
	ViewportH         float64                    `json:"viewportH"`
	Assets            []NodeAssetBinding         `json:"assets,omitempty"`
	Fonts             []NodeFontBinding          `json:"fonts,omitempty"`
	// Host is the restricted host-side transform (opacity/uniform scale/
	// translate tweens, Task 8). Declared as the pointer here so the lineage
	// contract is complete; validation/sampling semantics are Task 8's —
	// Replace/Restore preserve it verbatim and never generate one.
	Host *HostTransform `json:"host,omitempty"`
}

// NodeAssetBinding maps an artifact assetId to a workspace storage key and
// the raw bytes SHA-256 the loader must verify.
type NodeAssetBinding struct {
	AssetID string `json:"assetId"`
	Key     string `json:"key"`
	SHA256  string `json:"sha256"`
}

// NodeFontBinding maps an artifact font family to a registered FontAsset.
// Family is the host-side family name the consumer must use; no re-measuring.
type NodeFontBinding struct {
	ArtifactFamily string `json:"artifactFamily"`
	Key            string `json:"key"`
	Family         string `json:"family"`
	Weight         string `json:"weight,omitempty"`
	SHA256         string `json:"sha256"`
}

// NodeWindow is the derived half-open host window `[Start, EndExclusive)`.
// Ordinary Element windows are `[StartFrame+1, EndFrame]` inclusive; node
// elements do not reuse that arithmetic, so the consumer owns the boundary.
type NodeWindow struct {
	StartFrame        int
	EndFrameExclusive int
	FrameCount        int
}

const (
	maxNodeAssets = 64
	maxNodeFonts  = 16
)

func isHexSHA256(value string) bool {
	if len(value) != 64 {
		return false
	}
	for _, r := range value {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

func isStorageKey(value, field string) error {
	if len(value) == 0 {
		return ve(field, "is required")
	}
	if containsString(value, "://") || len(value) >= 5 && value[:5] == "data:" {
		return ve(field, "must be a video/<workspace>/ storage key; external URLs are rejected")
	}
	if !storagex.ValidKey(value) {
		return ve(field, "must be a valid video/<workspace_id>/ storage key (no traversal segments, backslashes or control characters)")
	}
	parts := strings.SplitN(value, "/", 3)
	if len(parts) != 3 || parts[0] != "video" || parts[1] == "" || parts[2] == "" {
		return ve(field, "must start with video/<workspace_id>/")
	}
	return nil
}

func containsString(value, part string) bool {
	for i := 0; i+len(part) <= len(value); i++ {
		if value[i:i+len(part)] == part {
			return true
		}
	}
	return false
}

// validArtifactFontFamily guards the artifact-side family string. Artifact
// families are CSS family STACKS, and real bundles ship values like
// `"KaiTi", "楷体", "STKaiti", "Segoe Print", cursive` (quotes, commas and CJK
// included), so this is deliberately looser than validFontFamilyRe. What it
// rejects is the CSS-string escape surface — control characters and
// backslashes — because the fixed consumer splices the value into a quoted
// @font-face family after stripping quote characters.
func validArtifactFontFamily(value string) bool {
	if len(value) == 0 || len(value) > 200 {
		return false
	}
	for _, r := range value {
		if unicode.IsControl(r) || r == '\\' {
			return false
		}
	}
	return true
}

// validateNodeRef is the fail-closed write gate for one embedded node.
func validateNodeRef(ir *IR, field string, el *Element) error {
	ref := el.Node
	if ref == nil {
		return ve(field+".node", "node payload is required")
	}
	if el.StartFrame != nil || el.EndFrame != nil {
		return ve(field, "node elements must not set startFrame/endFrame; use node.atFrame/node.atBeat")
	}
	if len(el.Animations) > 0 {
		return ve(field+".animations", "node elements carry no host animations; internal motion lives in the bundle")
	}
	if el.W != ref.ViewportW || el.H != ref.ViewportH {
		return ve(field, fmt.Sprintf("node element must use its native viewport (w=%v h=%v)", ref.ViewportW, ref.ViewportH))
	}
	if err := isStorageKey(ref.ManifestKey, field+".node.manifestKey"); err != nil {
		return err
	}
	if err := isStorageKey(ref.BundleKey, field+".node.bundleKey"); err != nil {
		return err
	}
	if !isHexSHA256(ref.BundleHash) {
		return ve(field+".node.bundleHash", "must be a 64-character lowercase sha256 hex string")
	}
	if !isHexSHA256(ref.BundleBytesSHA256) {
		return ve(field+".node.bundleBytesSha256", "must be a 64-character lowercase sha256 hex string")
	}
	if ref.FrameCount <= 0 {
		return ve(field+".node.frameCount", "must be a positive integer")
	}
	// Events (Task 7) are a host-recorded snapshot of the variant's PUBLIC
	// event windows; here only the shape is gated (fail closed): valid
	// half-open windows inside the node's own frame window. The snapshot's
	// agreement with the artifact manifest is verified by NodePackageLoader.Load
	// (and by Replace against the variant manifest), so a hand-forged window
	// can never survive into a projection.
	for name, w := range ref.Events {
		ef := fmt.Sprintf("%s.node.events[%s]", field, name)
		if name == "" {
			return ve(ef, "event name is required")
		}
		if w.Start < 0 || w.End < w.Start {
			return ve(ef, fmt.Sprintf("window [%d,%d) is not a valid half-open window", w.Start, w.End))
		}
		if w.End > ref.FrameCount {
			return ve(ef, fmt.Sprintf("window [%d,%d) exceeds the node frame window [0,%d)",
				w.Start, w.End, ref.FrameCount))
		}
	}
	if ref.FPS <= 0 {
		return ve(field+".node.fps", "must be a positive integer")
	}
	if ir != nil && ir.Meta.FPS != ref.FPS {
		return ve(field+".node.fps", fmt.Sprintf("must equal the effective render FPS (%d)", ir.Meta.FPS))
	}
	if ref.ViewportW <= 0 || ref.ViewportH <= 0 {
		return ve(field+".node.viewport", "viewport w/h must be > 0")
	}
	if ref.AtFrame != nil && ref.AtBeat != nil {
		return ve(field+".node", "atFrame and atBeat are mutually exclusive")
	}
	if ref.AtFrame == nil && ref.AtBeat == nil {
		return ve(field+".node", "exactly one of atFrame/atBeat is required")
	}
	if ref.AtFrame != nil && *ref.AtFrame < 0 {
		return ve(field+".node.atFrame", "must be >= 0")
	}
	if ref.AtBeat != nil {
		// Delivery audit P1-05: a Tempo map is a legal beat document here
		// too (BeatFrame prefers IR.Tempo); only a document with NEITHER
		// beat document is a shape error.
		if ir == nil || (ir.Beats == nil && ir.Tempo == nil) {
			return ve(field+".node.atBeat", "beat anchor used without a beats grid or tempo map")
		}
		if _, err := BeatFrame(ir, ref.AtBeat); err != nil {
			return ve(field+".node.atBeat", err.Error())
		}
	}
	if window, err := resolveNodeWindow(ir, *el); err != nil {
		return ve(field+".node", err.Error())
	} else if window.EndFrameExclusive > DurationFrames(ir, ir.Meta.FPS) {
		return ve(field+".node", fmt.Sprintf("node window [%d,%d) exceeds durationFrames (%d)",
			window.StartFrame, window.EndFrameExclusive, DurationFrames(ir, ir.Meta.FPS)))
	}
	// Host (Task 8): the restricted host-side transform rides the mount
	// container. Shape gates + beat-anchor resolvability both run here — an
	// unresolvable atBeat must fail at write time, not at projection time
	// (the projector resolves before writing the payload).
	if ref.Host != nil {
		if err := ValidateHostTransform(ref.Host, DefaultHostProfile); err != nil {
			return ve(field+".node.host", err.Error())
		}
		if _, err := ResolveHostTransform(ref.Host, ir); err != nil {
			return ve(field+".node.host", err.Error())
		}
	}
	if len(ref.Assets) > maxNodeAssets {
		return ve(field+".node.assets", fmt.Sprintf("assets exceeds %d entries", maxNodeAssets))
	}
	assetIDs := map[string]bool{}
	for i, binding := range ref.Assets {
		bf := fmt.Sprintf("%s.node.assets[%d]", field, i)
		if binding.AssetID == "" {
			return ve(bf+".assetId", "is required")
		}
		if assetIDs[binding.AssetID] {
			return ve(bf+".assetId", "assetId is bound more than once")
		}
		assetIDs[binding.AssetID] = true
		if err := isStorageKey(binding.Key, bf+".key"); err != nil {
			return err
		}
		if !isHexSHA256(binding.SHA256) {
			return ve(bf+".sha256", "must be a 64-character lowercase sha256 hex string")
		}
	}
	if len(ref.Fonts) > maxNodeFonts {
		return ve(field+".node.fonts", fmt.Sprintf("fonts exceeds %d entries", maxNodeFonts))
	}
	families := map[string]bool{}
	for i, binding := range ref.Fonts {
		bf := fmt.Sprintf("%s.node.fonts[%d]", field, i)
		if binding.ArtifactFamily == "" {
			return ve(bf+".artifactFamily", "is required")
		}
		if families[binding.ArtifactFamily] {
			return ve(bf+".artifactFamily", "artifactFamily is bound more than once")
		}
		families[binding.ArtifactFamily] = true
		if !validArtifactFontFamily(binding.ArtifactFamily) {
			return ve(bf+".artifactFamily",
				"artifactFamily must be 1-200 characters with no control characters or backslashes (it is spliced into a quoted @font-face family by the consumer)")
		}
		if binding.Family == "" {
			return ve(bf+".family", "is required")
		}
		// The host-side Family is emitted verbatim as the @font-face
		// font-family and is also the name the artifact is remapped onto, so
		// it shares FontAsset's CSS-metacharacter-free charset
		// (validFontFamilyRe): quotes/semicolons/braces would be an injection
		// vector in the projected rule.
		if !validFontFamilyRe.MatchString(binding.Family) {
			return ve(bf+".family",
				"family must match ^[A-Za-z0-9 _-]+$ (no quotes/semicolons — it is spliced into the projected @font-face)")
		}
		if binding.Weight != "" && !validFontWeightRe.MatchString(binding.Weight) {
			return ve(bf+".weight", `weight must look like "800" or "400 900" (CSS weight digits and spaces only)`)
		}
		if err := isStorageKey(binding.Key, bf+".key"); err != nil {
			return err
		}
		if !isHexSHA256(binding.SHA256) {
			return ve(bf+".sha256", "must be a 64-character lowercase sha256 hex string")
		}
	}
	return nil
}
