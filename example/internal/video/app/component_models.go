package videoapp

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Component author-layer DTOs (remediation plan Task 4). Three object kinds
// that the audit found conflated now have separate schemas:
//
//   - ComponentDefinition: WHAT a component is — declared interface
//     (inputs/slots/variants/capabilities/events/anchors). Static, shipped
//     with the component.
//   - ComponentSource: an authored INSTANCE recipe — definition ref + kind +
//     concrete inputs + generation context. Content-identified by SourceHash;
//     same hash ⇒ same source (idempotent upsert).
//   - ComponentVariant: source × style × viewport × fps compiled into an
//     immutable Artifact (node-bundle or go-ir snapshot). Identified by
//     VariantHash; artifacts are never overwritten in place — any change
//     produces a new hash and a new variant (rollback = point at the old one).

// ComponentKind selects the compile lane: native templates compile to a
// canonical go-ir snapshot; node and free-scene components compile to a
// NodePackage v9 bundle through the tovideo compiler (never Node.js inside a
// render frame — compilation happens at author/variant time only).
type ComponentKind string

const (
	ComponentNative    ComponentKind = "native"
	ComponentNode      ComponentKind = "node"
	ComponentFreeScene ComponentKind = "free-scene"
)

// Valid reports whether k is one of the three legal component kinds.
func (k ComponentKind) Valid() bool {
	switch k {
	case ComponentNative, ComponentNode, ComponentFreeScene:
		return true
	}
	return false
}

// Artifact kinds (plan Task 4 Step 2). Both keep bundleHash /
// bundleBytesSha256 so every variant carries the same integrity evidence —
// but a go-ir snapshot is NEVER uploaded as a Node bundle: the two lanes
// have different consumers and different validation.
const (
	// ArtifactKindNodeBundle — Node/FreeScene components; artifact is the
	// NodePackage v9 {manifest,bundle} pair at the nodes key (see
	// NodeBundleKeys).
	ArtifactKindNodeBundle = "node-bundle"
	// ArtifactKindGoIR — native templates; artifact is a canonical IR
	// snapshot stored at the variants key (see GoIRVariantKeys).
	ArtifactKindGoIR = "go-ir"
)

// Variant lifecycle statuses (1012 CHECK constraint mirrors this set;
// draft is the default — publication only after review passes, Task 15).
const (
	VariantStatusDraft     = "draft"
	VariantStatusPublished = "published"
	VariantStatusRejected  = "rejected"
)

// Consumer profiles are part of the variant identity: the hash changes when
// the host capability profile changes, so an artifact compiled for one host
// is never replayed against another.
const (
	// NodeConsumerProfileV9 is the fixed NodePackage v9 host profile the Go
	// consumer implements (single constant for the literal that
	// node_ingest.go / node_package.go validate against).
	NodeConsumerProfileV9 = "reference-svg-v9@1"
	// GoIRConsumerProfile names the Go host that replays canonical go-ir
	// snapshots. The tovideo compiler side must use the same literal when
	// deriving variant identity (plan Task 5).
	GoIRConsumerProfile = "go-ir@1"
)

// ManifestVersionV1 is the ComponentVariantManifest schema version.
const ManifestVersionV1 = "1"

// Viewport is the authoring/compile viewport of a variant in CSS pixels.
// Scaling THIS value is a re-layout (SceneSpec recompile), not an output
// scale — output scaling keeps the CSS canvas and applies ResolveGeometry
// (Task 2). Part of the variant identity: a different aspect ratio means a
// different variant.
type Viewport struct {
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

// Valid reports whether the viewport is positive and finite.
func (v Viewport) Valid() bool {
	return v.Width > 0 && v.Height > 0 &&
		!math.IsNaN(v.Width) && !math.IsNaN(v.Height) &&
		!math.IsInf(v.Width, 0) && !math.IsInf(v.Height, 0)
}

// TempoSegment is one constant-BPM segment of the musical grid (plan Task 4
// interface block; Task 14 generalizes this into a multi-segment TempoMap
// over the same segment shape — PhaseFrame anchors the segment in frames).
type TempoSegment struct {
	ID          string  `json:"id"`
	StartFrame  int     `json:"startFrame"`
	BPM         float64 `json:"bpm"`
	BeatsPerBar int     `json:"beatsPerBar"`
	PhaseFrame  int     `json:"phaseFrame"`
}

// NodeEventWindow is the half-open [Start, End) host frame window in which a
// node's public event fires (Task 7 wires these into the beat timeline).
type NodeEventWindow struct {
	Start int `json:"start"`
	End   int `json:"end"`
}

// HostTransform is the restricted host-side transform a node may carry
// (Task 8): opacity / uniform scale / translate only, expressed as tweens —
// arbitrary CSS/WAAPI stays out of the host contract.
type HostTransform struct {
	Opacity   *ScalarTween `json:"opacity,omitempty"`
	Scale     *ScalarTween `json:"scale,omitempty"`
	Translate *PointTween  `json:"translate,omitempty"`
}

// ScalarTween animates one scalar between two values over DurationFrames,
// anchored at AtFrame or AtBeat (exactly one addressing mode, same rule as
// ElementAnimation).
type ScalarTween struct {
	From           float64  `json:"from"`
	To             float64  `json:"to"`
	AtFrame        *int     `json:"atFrame,omitempty"`
	AtBeat         *BeatRef `json:"atBeat,omitempty"`
	DurationFrames int      `json:"durationFrames"`
	Easing         string   `json:"easing,omitempty"`
}

// PointTween animates a 2D offset; same anchor rule as ScalarTween.
type PointTween struct {
	From           Point    `json:"from"`
	To             Point    `json:"to"`
	AtFrame        *int     `json:"atFrame,omitempty"`
	AtBeat         *BeatRef `json:"atBeat,omitempty"`
	DurationFrames int      `json:"durationFrames"`
	Easing         string   `json:"easing,omitempty"`
}

// ComponentDefinition is the static declared interface of a component
// (WHAT it is — not an authored instance). Ref names the definition
// (e.g. "hero-title@3"); inputSchema/slots/variants are JSON schemas or
// descriptors; capabilities/events/anchors enumerate what the component
// supports (host capability checks + Task 7 event wiring read these).
type ComponentDefinition struct {
	Ref          string          `json:"ref"` // e.g. hero-title@3
	Kind         ComponentKind   `json:"kind"`
	InputSchema  json.RawMessage `json:"inputSchema"`
	Slots        json.RawMessage `json:"slots,omitempty"`
	Variants     json.RawMessage `json:"variants"`
	Capabilities []string        `json:"capabilities"`
	Events       []string        `json:"events"`
	Anchors      []string        `json:"anchors"`
}

// SourceContext captures the generation context that produced the inputs
// (algorithm set version, seed, referenced assets, measurements). It is part
// of the source identity: the same definition + inputs under a different
// seed/algorithm set is a DIFFERENT source, reproducible from this record.
type SourceContext struct {
	AlgorithmSetVersion string          `json:"algorithmSetVersion"`
	Seed                int64           `json:"seed"`
	Assets              json.RawMessage `json:"assets"`
	Measurements        json.RawMessage `json:"measurements"`
}

// ComponentSource is one authored instance recipe, content-identified by
// SourceHash = sha256(canonicalJSON(definitionRef+kind+inputs+context)).
type ComponentSource struct {
	ID            string          `json:"id"`
	WorkspaceID   string          `json:"workspaceId"`
	DefinitionRef string          `json:"definitionRef"`
	Kind          ComponentKind   `json:"kind"`
	Inputs        json.RawMessage `json:"inputs"`
	Context       SourceContext   `json:"context"`
	SourceHash    string          `json:"sourceHash"`
}

// ComputeSourceHash fills SourceHash with
// sha256(canonicalJSON(definitionRef+kind+inputs+context)) under the Node
// canonical rules (CanonicalBundleJSON): object keys sorted, ECMAScript
// number formatting — byte order / Go map order never move the hash. Invalid
// JSON anywhere in inputs/context is an error (fail closed, no silent hash).
func (s *ComponentSource) ComputeSourceHash() error {
	payload, err := json.Marshal(map[string]any{
		"definitionRef": s.DefinitionRef,
		"kind":          string(s.Kind),
		"inputs":        s.Inputs,
		"context": map[string]any{
			"algorithmSetVersion": s.Context.AlgorithmSetVersion,
			"seed":                s.Context.Seed,
			"assets":              s.Context.Assets,
			"measurements":        s.Context.Measurements,
		},
	})
	if err != nil {
		return fmt.Errorf("source hash payload: %w", err)
	}
	canonical, err := CanonicalBundleJSON(payload)
	if err != nil {
		return fmt.Errorf("source hash canonicalization: %w", err)
	}
	sum := sha256.Sum256([]byte(canonical))
	s.SourceHash = hex.EncodeToString(sum[:])
	return nil
}

// Validate enforces the storage invariants for a source row. ComputeSourceHash
// must have run first (the repository computes it when empty before storing).
func (s *ComponentSource) Validate() error {
	if s.WorkspaceID == "" {
		return fmt.Errorf("component source: workspaceId is required")
	}
	if s.DefinitionRef == "" {
		return fmt.Errorf("component source: definitionRef is required")
	}
	if !s.Kind.Valid() {
		return fmt.Errorf("component source: unknown kind %q (want native|node|free-scene)", s.Kind)
	}
	if !isHexSHA256(s.SourceHash) {
		return fmt.Errorf("component source: sourceHash must be 64 hex chars (run ComputeSourceHash), got %q", s.SourceHash)
	}
	if len(s.Inputs) > 0 && !json.Valid(s.Inputs) {
		return fmt.Errorf("component source: inputs is not valid JSON")
	}
	return nil
}

// ComponentVariant is source × style × viewport × fps compiled into an
// immutable artifact. Identity = VariantHash =
// sha256(sourceHash + style.Hash() + viewport + fps + consumerProfile); the
// artifact may be a NodePackage v9 bundle (node-bundle) or a canonical go-ir
// snapshot (go-ir). Status gates publication (draft until review passes).
type ComponentVariant struct {
	ID                string                     `json:"id"`
	SourceID          string                     `json:"sourceId"`
	SourceHash        string                     `json:"sourceHash"`
	WorkspaceID       string                     `json:"workspaceId"`
	Style             StyleProfile               `json:"style"`
	Viewport          Viewport                   `json:"viewport"`
	FPS               int                        `json:"fps"`
	ConsumerProfile   string                     `json:"consumerProfile"`
	ArtifactKind      string                     `json:"artifactKind"` // node-bundle|go-ir
	IRSnapshot        json.RawMessage            `json:"irSnapshot,omitempty"`
	VariantHash       string                     `json:"variantHash"`
	ManifestKey       string                     `json:"manifestKey"`
	BundleKey         string                     `json:"bundleKey"`
	BundleHash        string                     `json:"bundleHash"`
	BundleBytesSHA256 string                     `json:"bundleBytesSha256"`
	Events            map[string]NodeEventWindow `json:"events"`
	Degraded          []string                   `json:"degraded,omitempty"`
	// P1-03: the tenant bindings this variant's artifact needs. Assets maps
	// artifact assetIds to workspace storage keys + raw-byte SHA-256 (the
	// NodeAssetBinding contract); Fonts maps artifact font families to
	// registered font objects (NodeFontBinding). omitempty: a zero-binding
	// variant serializes without the fields (pre-1014 rows read back empty).
	// Bindings are DATA, never identity — variantHash does not cover them.
	Assets               []NodeAssetBinding `json:"assets,omitempty"`
	Fonts                []NodeFontBinding  `json:"fonts,omitempty"`
	Status               string             `json:"status"` // draft|published|rejected
	Review               json.RawMessage    `json:"review,omitempty"`
	ReviewOverrideReason string             `json:"reviewOverrideReason,omitempty"`
}

// ComputeVariantHash fills VariantHash with
// sha256(sourceHash + style.Hash() + viewport + fps + consumerProfile) — the
// plan's literal concatenation, in that fixed order. viewport contributes
// its canonical JSON {"height":H,"width":W} (Node canonical rules), fps its
// decimal digits, consumerProfile its raw text; the two 64-char hex hashes
// make the concatenation unambiguous. Errors when the source hash is not a
// computed 64-hex value or the style is unhashable (fail closed).
func (v *ComponentVariant) ComputeVariantHash() error {
	if !isHexSHA256(v.SourceHash) {
		return fmt.Errorf("variant hash needs a computed 64-hex sourceHash, got %q", v.SourceHash)
	}
	styleHash := v.Style.Hash()
	if styleHash == "" {
		return fmt.Errorf("variant hash: style profile is not hashable (non-finite token values?)")
	}
	if v.FPS <= 0 {
		return fmt.Errorf("variant hash: fps must be positive, got %d", v.FPS)
	}
	viewportJSON, err := json.Marshal(v.Viewport)
	if err != nil {
		return fmt.Errorf("variant hash viewport: %w", err)
	}
	viewportCanonical, err := CanonicalBundleJSON(viewportJSON)
	if err != nil {
		return fmt.Errorf("variant hash viewport canonicalization: %w", err)
	}
	text := v.SourceHash + styleHash + viewportCanonical + strconv.Itoa(v.FPS) + v.ConsumerProfile
	sum := sha256.Sum256([]byte(text))
	v.VariantHash = hex.EncodeToString(sum[:])
	return nil
}

// ArtifactKindFor maps a component kind to its artifact lane: native → go-ir
// snapshot; node / free-scene → NodePackage v9 bundle.
func ArtifactKindFor(kind ComponentKind) string {
	switch kind {
	case ComponentNative:
		return ArtifactKindGoIR
	case ComponentNode, ComponentFreeScene:
		return ArtifactKindNodeBundle
	}
	return ""
}

// GoIRVariantKeys returns the storage keys of a go-ir variant (plan Task 4
// Step 2): the IR snapshot at video/<ws>/variants/<variantHash>.ir.json and
// its manifest at video/<ws>/variants/<variantHash>.variant.json. Task 4
// only stores these strings as field values — the storagex write path lands
// with the compiler adapter (Task 5); keys belong to the variant's workspace
// (cross-workspace keys are a security boundary violation).
func GoIRVariantKeys(workspaceID, variantHash string) (irKey, manifestKey string) {
	base := "video/" + workspaceID + "/variants/" + variantHash
	return base + ".ir.json", base + ".variant.json"
}

// NodeBundleKeys documents the node-bundle lane's key shape: the SAME nodes
// key the NodePackage v9 ingest already enforces —
// video/<ws>/nodes/<bundleHash>.{manifest,bundle}.json (node_ingest.go
// derives and verifies these). Keys are assigned at compile time from the
// produced bundle hash, which is why DeriveVariant leaves them empty for
// node-bundle variants.
func NodeBundleKeys(workspaceID, bundleHash string) (manifestKey, bundleKey string) {
	return "video/" + workspaceID + "/nodes/" + bundleHash + ".manifest.json",
		"video/" + workspaceID + "/nodes/" + bundleHash + ".bundle.json"
}

// VariantAssetKey returns the tenant storage key of one compiled artifact's
// asset copy (delivery audit P1-03): the compile lane materializes the
// asset's bytes under video/<ws>/nodes/<bundleHash>/assets/<assetId>.<ext> so
// a variant's bindings are content-stable, tenant-scoped and replay-idempotent
// (the same compile produces the same keys). ext comes from the asset's
// declared MIME type; an unknown type falls back to .bin.
func VariantAssetKey(workspaceID, bundleHash, assetID, ext string) string {
	if ext == "" {
		ext = "bin"
	}
	return "video/" + workspaceID + "/nodes/" + bundleHash + "/assets/" + assetID + "." + ext
}

// VariantFontKey returns the tenant storage key of one compiled artifact's
// font copy (P1-03): video/<ws>/nodes/<bundleHash>/fonts/<artifactFamily>.woff2.
// artifactFamily is sanitized the same way the adapter sanitizes materialized
// file names (charset-safe); an empty result after sanitizing falls back to
// "font".
func VariantFontKey(workspaceID, bundleHash, artifactFamily string) string {
	safe := sanitizeFontFileName(artifactFamily)
	return "video/" + workspaceID + "/nodes/" + bundleHash + "/fonts/" + safe + ".woff2"
}

// sanitizeFontFileName reduces an artifact font family (a CSS family stack
// that may carry quotes/commas/CJK) to a filesystem-safe single segment:
// unsafe runes become '_', and control characters too.
func sanitizeFontFileName(family string) string {
	var b strings.Builder
	for _, r := range family {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "font"
	}
	return b.String()
}

// DeriveVariant builds the draft variant identity of source under
// style/viewport/fps: it computes the source hash when not yet present,
// picks the artifact lane and consumer profile from the component kind,
// computes the variant hash and (for go-ir) the derived storage keys. It
// does NOT set ID — the repository assigns identities on first write, and it
// does not compile anything (the artifact fields are filled by the compile
// lane, Task 5 / Task 9).
func DeriveVariant(source ComponentSource, style StyleProfile, viewport Viewport, fps int) (ComponentVariant, error) {
	if !source.Kind.Valid() {
		return ComponentVariant{}, fmt.Errorf("derive variant: unknown component kind %q", source.Kind)
	}
	if !viewport.Valid() {
		return ComponentVariant{}, fmt.Errorf("derive variant: viewport must be positive and finite")
	}
	if fps <= 0 {
		return ComponentVariant{}, fmt.Errorf("derive variant: fps must be positive, got %d", fps)
	}
	src := source
	if src.SourceHash == "" {
		if err := src.ComputeSourceHash(); err != nil {
			return ComponentVariant{}, err
		}
	}
	v := ComponentVariant{
		WorkspaceID:  source.WorkspaceID,
		SourceID:     source.ID,
		SourceHash:   src.SourceHash,
		Style:        style,
		Viewport:     viewport,
		FPS:          fps,
		ArtifactKind: ArtifactKindFor(source.Kind),
		Status:       VariantStatusDraft,
	}
	if v.ArtifactKind == "" {
		return ComponentVariant{}, fmt.Errorf("derive variant: kind %q has no artifact lane", source.Kind)
	}
	if v.ArtifactKind == ArtifactKindGoIR {
		v.ConsumerProfile = GoIRConsumerProfile
	} else {
		v.ConsumerProfile = NodeConsumerProfileV9
	}
	if err := v.ComputeVariantHash(); err != nil {
		return ComponentVariant{}, err
	}
	if v.ArtifactKind == ArtifactKindGoIR {
		v.BundleKey, v.ManifestKey = GoIRVariantKeys(v.WorkspaceID, v.VariantHash)
	}
	return v, nil
}

// Validate enforces the storage invariants for a variant row. The repository
// defaults Status to draft before storing; the artifact hashes may be empty
// for not-yet-compiled variants (draft before the compile lane ran), but the
// identity hashes must be present.
func (v *ComponentVariant) Validate() error {
	if v.WorkspaceID == "" {
		return fmt.Errorf("component variant: workspaceId is required")
	}
	if v.SourceID == "" {
		return fmt.Errorf("component variant: sourceId is required")
	}
	if v.ArtifactKind != ArtifactKindGoIR && v.ArtifactKind != ArtifactKindNodeBundle {
		return fmt.Errorf("component variant: unknown artifactKind %q (want node-bundle|go-ir)", v.ArtifactKind)
	}
	switch v.Status {
	case VariantStatusDraft, VariantStatusPublished, VariantStatusRejected:
	default:
		return fmt.Errorf("component variant: unknown status %q (want draft|published|rejected)", v.Status)
	}
	if v.FPS <= 0 {
		return fmt.Errorf("component variant: fps must be positive, got %d", v.FPS)
	}
	if !v.Viewport.Valid() {
		return fmt.Errorf("component variant: viewport must be positive and finite")
	}
	if !isHexSHA256(v.SourceHash) || !isHexSHA256(v.VariantHash) {
		return fmt.Errorf("component variant: sourceHash/variantHash must be 64 hex chars")
	}
	for event, window := range v.Events {
		if window.Start < 0 || window.End < window.Start {
			return fmt.Errorf("component variant: event %q window [%d,%d) is not a valid half-open window", event, window.Start, window.End)
		}
	}
	// P1-03: the binding lists must satisfy the same shape gates the NodeRef
	// write path enforces (storage-key prefix, sha256 hex, unique ids) — a
	// malformed binding in the row would poison every Replace/lowering that
	// copies it into a NodeRef, so it is refused at the row boundary. The
	// tenant prefix is the VARIANT's own workspace (bindings are tenant data).
	assetIDs := map[string]bool{}
	for i, binding := range v.Assets {
		if binding.AssetID == "" {
			return fmt.Errorf("component variant: assets[%d].assetId is required", i)
		}
		if assetIDs[binding.AssetID] {
			return fmt.Errorf("component variant: assets[%d].assetId %q is bound more than once", i, binding.AssetID)
		}
		assetIDs[binding.AssetID] = true
		if !isHexSHA256(binding.SHA256) {
			return fmt.Errorf("component variant: assets[%d] (%s) sha256 must be a 64-character lowercase hex string", i, binding.AssetID)
		}
		if err := isStorageKey(binding.Key, fmt.Sprintf("assets[%d].key", i)); err != nil {
			return fmt.Errorf("component variant: asset %q binding: %v", binding.AssetID, err)
		}
		if !strings.HasPrefix(binding.Key, "video/"+v.WorkspaceID+"/") {
			return fmt.Errorf("component variant: asset %q key %s escapes workspace %s (tenant boundary)", binding.AssetID, binding.Key, v.WorkspaceID)
		}
	}
	fontFamilies := map[string]bool{}
	for i, binding := range v.Fonts {
		if binding.ArtifactFamily == "" {
			return fmt.Errorf("component variant: fonts[%d].artifactFamily is required", i)
		}
		if fontFamilies[binding.ArtifactFamily] {
			return fmt.Errorf("component variant: fonts[%d].artifactFamily %q is bound more than once", i, binding.ArtifactFamily)
		}
		fontFamilies[binding.ArtifactFamily] = true
		if !validArtifactFontFamily(binding.ArtifactFamily) {
			return fmt.Errorf("component variant: fonts[%d].artifactFamily must be 1-200 characters with no control characters or backslashes", i)
		}
		if binding.Family == "" {
			return fmt.Errorf("component variant: fonts[%d] (%s).family is required", i, binding.ArtifactFamily)
		}
		if !validFontFamilyRe.MatchString(binding.Family) {
			return fmt.Errorf("component variant: fonts[%d] (%s).family must match ^[A-Za-z0-9 _-]+$", i, binding.ArtifactFamily)
		}
		if binding.Weight != "" && !validFontFamilyRe.MatchString(binding.Weight) {
			return fmt.Errorf("component variant: fonts[%d] (%s).weight must look like \"800\" or \"400 900\"", i, binding.ArtifactFamily)
		}
		if !isHexSHA256(binding.SHA256) {
			return fmt.Errorf("component variant: fonts[%d] (%s) sha256 must be a 64-character lowercase hex string", i, binding.ArtifactFamily)
		}
		if err := isStorageKey(binding.Key, fmt.Sprintf("fonts[%d].key", i)); err != nil {
			return fmt.Errorf("component variant: font %q binding: %v", binding.ArtifactFamily, err)
		}
		if !strings.HasPrefix(binding.Key, "video/"+v.WorkspaceID+"/") {
			return fmt.Errorf("component variant: font %q key %s escapes workspace %s (tenant boundary)", binding.ArtifactFamily, binding.Key, v.WorkspaceID)
		}
	}
	return nil
}

// ComponentVariantManifest is the sidecar manifest of a compiled variant
// (plan Task 4): it names the artifact kind, the identity hashes and the
// host-relevant facts a consumer needs BEFORE opening the artifact. For
// go-ir it is stored at the .variant.json key next to the .ir.json snapshot.
type ComponentVariantManifest struct {
	ManifestVersion   string                     `json:"manifestVersion"` // 1
	ArtifactKind      string                     `json:"artifactKind"`    // go-ir
	SourceHash        string                     `json:"sourceHash"`
	VariantHash       string                     `json:"variantHash"`
	BundleHash        string                     `json:"bundleHash"`
	BundleBytesSHA256 string                     `json:"bundleBytesSha256"`
	Viewport          Viewport                   `json:"viewport"`
	FPS               int                        `json:"fps"`
	Events            map[string]NodeEventWindow `json:"events,omitempty"`
	// Theme (delivery audit P1-02, go-ir lane): the native theme key the
	// snapshot was rendered under — the explicit StyleProfile.Name mapping
	// (Task 9: style names travel, never guessed). Lowering reads it from the
	// manifest (storage truth) when it must re-derive template geometry;
	// empty for node-bundle variants (their styles live in the bundle).
	Theme string `json:"theme,omitempty"`
}

// mustMarshalVariantManifest serializes one variant row into its
// .variant.json sidecar (the shape the go-ir persist lane stores when a
// compiler lane did not supply its own manifest document). Marshal of this
// struct cannot fail (no channels/funcs); a failure would be a
// struct-contract bug and panics loudly instead of persisting silence.
func mustMarshalVariantManifest(v ComponentVariant) []byte {
	manifest := ComponentVariantManifest{
		ManifestVersion:   ManifestVersionV1,
		ArtifactKind:      v.ArtifactKind,
		SourceHash:        v.SourceHash,
		VariantHash:       v.VariantHash,
		BundleHash:        v.BundleHash,
		BundleBytesSHA256: v.BundleBytesSHA256,
		Viewport:          v.Viewport,
		FPS:               v.FPS,
		Events:            v.Events,
	}
	if v.ArtifactKind == ArtifactKindGoIR {
		// Same theme key the compiler adapter records (StyleProfile.Name is
		// the native theme key); node-bundle styles live in the bundle.
		manifest.Theme = v.Style.Name
	}
	b, err := json.Marshal(manifest)
	if err != nil {
		panic(fmt.Sprintf("variant manifest marshal: %v", err))
	}
	return b
}
