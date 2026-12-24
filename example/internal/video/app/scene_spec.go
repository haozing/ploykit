package videoapp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"

	"github.com/haozing/ploykit/platform/ids"
	"github.com/haozing/ploykit/platform/storagex"
	"github.com/haozing/ploykit/platform/webx"
	"github.com/jackc/pgx/v5"
)

// SceneSpec authoring layer (remediation plan Task 10): the versioned
// semantic truth a project is edited against. The IR stays the RENDER truth
// (unchanged contract); the spec is what RecomposeScene lowers into a fresh
// IR, so re-skins and ratio changes recompile instead of being faked on the
// old document. Three-state source machine (migration 1013):
//
//	legacy  — IR-only truth (all pre-existing projects); raw edits legal,
//	          AdoptIR may promote once.
//	synced  — the stored IR was lowered from the stored spec; ANY raw IR
//	          mutation (Mutate) flips the row to custom, because the spec no
//	          longer describes the document.
//	custom  — raw edits diverged: RecomposeScene refuses until AdoptIR
//	          re-captures the author truth (never overwrite a hand edit).
type SourceStatus string

const (
	SourceLegacy SourceStatus = "legacy"
	SourceSynced SourceStatus = "synced"
	SourceCustom SourceStatus = "custom"
)

// SceneSpecSchemaVersion stamps the spec's own evolution (independent of the
// IR schema version).
const SceneSpecSchemaVersion = 1

// ErrSceneSourceConflict is the 409 the audit demanded: a raw-IR custom
// project cannot be silently overwritten by a Recompose — the caller must
// AdoptIR first (re-capture the author truth) or keep editing raw.
var ErrSceneSourceConflict = webx.NewError(409, "E_SCENE_SOURCE_CONFLICT",
	"project IR was modified outside the scene spec (source_status=custom); adopt the current IR as the new scene spec before recomposing")

// SceneSpec is the author truth. Beats stays *BeatGrid in this task (Task 14
// upgrades it to *TempoMap); Style is the Task 9 profile that lowering
// applies through Element roles.
type SceneSpec struct {
	SchemaVersion int  `json:"schemaVersion"`
	Meta          Meta `json:"meta"`
	// Script/Words (extension beyond the plan's struct sketch, justified by
	// the lossless-adopt constraint): an adopted project's narration script
	// and resolved word list live here so a Recompose never loses subtitles —
	// the audit's "换肤不丢稿" rule. Empty for native-only specs.
	Script string        `json:"script,omitempty"`
	Words  []Word        `json:"words,omitempty"`
	Style  *StyleProfile `json:"style,omitempty"`
	// Beats (Task 14): the multi-segment tempo document (upgraded from
	// *BeatGrid). Legacy grid JSON lowered through FromLegacyBeatGrid keeps
	// old specs readable — the conversion is lossless (single segment,
	// moments carried).
	Beats      *TempoMap           `json:"beats,omitempty"`
	Audio      *Audio              `json:"audio,omitempty"`
	Elements   []SceneElement      `json:"elements"`
	Components []ComponentInstance `json:"components,omitempty"`
	SourceHash string              `json:"sourceHash,omitempty"`
}

// SceneElement is one native (image/text/shape) author unit. Content is the
// presentation bag (text/src/color/typography/… — every field except
// identity/geometry/window/motion, adopted verbatim from the IR element), so
// new presentation fields ride along without spec-schema churn.
type SceneElement struct {
	ID        string          `json:"id"`
	Type      string          `json:"type"`
	Role      string          `json:"role,omitempty"`
	Content   json.RawMessage `json:"content"`
	Placement PlacementSpec   `json:"placement"`
	// StartFrame/EndFrame (extension, same lossless-adopt justification as
	// Script/Words): builtin template layouts emit the card window so the
	// lowered elements keep the template's visibility semantics. Nil =
	// whole-duration (v1 behavior).
	StartFrame *int               `json:"startFrame,omitempty"`
	EndFrame   *int               `json:"endFrame,omitempty"`
	Motion     []ElementAnimation `json:"motion,omitempty"`
}

// ComponentInstance is one embedded component. VariantID names the
// workspace-scoped variant row (published); Raw carries a legacy
// (pre-remediation) NodeRef embed that has no variant lineage — AdoptIR
// keeps those embeds lossless and lowering replays them verbatim.
//
// Segment (delivery audit P1-05): names the TempoMap segment this component
// was compiled against. It is the loop-variant IDENTITY rule — a variant's
// variantHash carries its MotionTokens.Tempo (DeriveVariant), so a 120BPM
// loop must never silently play under a 150BPM segment. Lowering filters the
// candidate variants by segment tempo (resolveComponentSegment); no matching
// variant is a structured error pointing at recompilation (full auto-
// recompile is a later batch — this task lands the identity + selection
// semantics).
type ComponentInstance struct {
	ID        string `json:"id"`
	VariantID string `json:"variantId,omitempty"`
	// DefinitionRef names the component definition this instance embeds
	// (delivery audit R-04). With variantId it is cross-checked (an instance
	// naming one definition while pointing at another's variant is an
	// authoring error); without variantId it SCOPES the automatic lookup —
	// which never guesses across definitions.
	DefinitionRef string `json:"definitionRef,omitempty"`
	// SourceID pins the inputs (one compiled source) when several sources of
	// the same definition could match; without it the lookup refuses when
	// more than one source of the definition fits.
	SourceID string         `json:"sourceId,omitempty"`
	Segment  string         `json:"segment,omitempty"`
	Raw      *NodeRef       `json:"raw,omitempty"`
	X        float64        `json:"x"`
	Y        float64        `json:"y"`
	Z        int            `json:"z"`
	AtFrame  *int           `json:"atFrame,omitempty"`
	AtBeat   *BeatRef       `json:"atBeat,omitempty"`
	Host     *HostTransform `json:"host,omitempty"`
	// Placement joins the instance to a registered layout (Mode/Slot), so a
	// scene's components are placed by the same slot/layout machinery as its
	// elements — the author names a slot, never an X (delivery audit R-14).
	// Nil, or mode ""/"absolute", uses X/Y/Z above. A layout never re-fits a
	// node: it computes a slot box, the instance's NATIVE viewport is centred
	// in it, and a viewport the slot cannot hold is a validation error.
	Placement *PlacementSpec `json:"placement,omitempty"`
}

// PlacementSpec is the author-layer geometry (Mode/Slot are Task 11's
// registry hooks: slot/mode layouts compute X/Y/W/H; absolute mode uses the
// numbers directly).
type PlacementSpec struct {
	Mode        string          `json:"mode,omitempty"` // "" | "absolute" → absolute; others = Task 11 layouts
	Slot        string          `json:"slot,omitempty"`
	X           float64         `json:"x"`
	Y           float64         `json:"y"`
	W           float64         `json:"w"`
	H           float64         `json:"h"`
	Z           int             `json:"z"`
	Constraints json.RawMessage `json:"constraints,omitempty"`
}

// sceneContentExclude is the JSON key set stripped from an IR element when
// it is adopted into a SceneElement content bag (identity/geometry/window/
// motion live in dedicated spec fields).
var sceneContentExclude = map[string]bool{
	"id": true, "type": true, "role": true,
	"x": true, "y": true, "w": true, "h": true, "z": true,
	"startFrame": true, "endFrame": true, "animations": true,
	"node": true, "clip": true,
}

// AdoptIR converts the current IR into the author truth (SceneSpec). It is
// the ONLY sanctioned path out of source_status=custom/legacy into synced.
// Native elements become SceneElements (content = the presentation bag),
// node embeds become ComponentInstances (variant lineage when present, Raw
// otherwise). The returned spec carries no SourceHash yet — the caller
// stamps it on persist.
func AdoptIR(ir *IR) (SceneSpec, error) {
	spec := SceneSpec{
		SchemaVersion: SceneSpecSchemaVersion,
		Meta:          ir.Meta,
		Script:        ir.Script,
		Words:         ir.Words,
		Style:         ir.Style,
		Beats:         ResolveTempo(ir),
		Audio:         ir.Audio,
	}
	for i := range ir.Elements {
		el := &ir.Elements[i]
		if el.Type == ElementNode {
			if el.Node == nil {
				return SceneSpec{}, &ValidationError{Field: fmt.Sprintf("elements[%d].node", i), Msg: "node element without a node payload cannot be adopted"}
			}
			inst := ComponentInstance{
				ID:        el.ID,
				VariantID: el.Node.VariantID,
				X:         el.X, Y: el.Y, Z: el.Z,
				AtFrame: el.Node.AtFrame,
				AtBeat:  el.Node.AtBeat,
				Host:    el.Node.Host,
			}
			if inst.VariantID == "" {
				cp := *el.Node
				inst.Raw = &cp
			}
			spec.Components = append(spec.Components, inst)
			continue
		}
		bag, err := elementContentBag(el)
		if err != nil {
			return SceneSpec{}, &ValidationError{Field: fmt.Sprintf("elements[%d]", i), Msg: err.Error()}
		}
		spec.Elements = append(spec.Elements, SceneElement{
			ID:         el.ID,
			Type:       el.Type,
			Role:       el.Role,
			Content:    bag,
			Placement:  PlacementSpec{Mode: "absolute", X: el.X, Y: el.Y, W: el.W, H: el.H, Z: el.Z},
			StartFrame: el.StartFrame,
			EndFrame:   el.EndFrame,
			Motion:     el.Animations,
		})
	}
	return spec, nil
}

// ElementContentBag is the exported form of elementContentBag (the template
// package's builtin layout wrappers and the registry expansion need it; app
// cannot import template, so the helper lives here).
func ElementContentBag(el *Element) (json.RawMessage, error) { return elementContentBag(el) }

// DurationFramesOf is the meta-only duration formula (same snap semantics as
// DurationFrames) for callers that hold no IR — the template package's
// builtin layouts derive the card window from it.
func DurationFramesOf(meta Meta) int {
	n := int(snapAndCeil(meta.DurationSec * float64(meta.FPS)))
	if n < 1 {
		n = 1
	}
	return n
}

// elementContentBag marshals the element and strips the keys owned by
// dedicated spec fields. Marooned on errors: unmarshalable elements are an
// IR-contract bug, surfaced as a field-level validation error.
func elementContentBag(el *Element) (json.RawMessage, error) {
	raw, err := json.Marshal(el)
	if err != nil {
		return nil, err
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	for k := range sceneContentExclude {
		delete(m, k)
	}
	out, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	return out, nil
}

// Clone deep-copies the spec through canonical JSON (plan Task 10: "先对
// next 做 canonical JSON deep clone，再应用修改" — lowering never mutates the
// caller's spec, and canonicalisation is the SAME rule the source hash uses,
// so a cloned spec re-hashes identically).
func (s SceneSpec) Clone() (SceneSpec, error) {
	raw, err := json.Marshal(s)
	if err != nil {
		return SceneSpec{}, err
	}
	canonical, err := CanonicalBundleJSON(raw)
	if err != nil {
		return SceneSpec{}, err
	}
	var clone SceneSpec
	if err := json.Unmarshal([]byte(canonical), &clone); err != nil {
		return SceneSpec{}, err
	}
	return clone, nil
}

// Hash returns sha256(canonicalJSON(spec)) with the stored SourceHash zeroed
// — the identity of the AUTHOR INTENT, so equal intents hash equal across
// storage round-trips. Empty string = unhashable (fail-closed upstream).
func (s SceneSpec) Hash() string {
	clone, err := s.Clone()
	if err != nil {
		return ""
	}
	clone.SourceHash = ""
	raw, err := json.Marshal(clone)
	if err != nil {
		return ""
	}
	canonical, err := CanonicalBundleJSON(raw)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256([]byte(canonical))
	return hex.EncodeToString(sum[:])
}

// lowerSceneDefault lowers a spec into an IR (plan Task 10's default
// lowering; Task 11 replaces the call site with the registry-driven
// LowerScene while keeping this output contract). Components resolve through
// the workspace-scoped variant repository + the artifact manifest (frame
// count/fps are artifact truth, never invented).
func lowerSceneDefault(ctx context.Context, spec SceneSpec, variants SourceRepository, ws string, store storagex.Store) (*IR, error) {
	return lowerScene(ctx, spec, variants, ws, store, lowerOptions{})
}

// lowerOptions carries the lowering's injected dependencies.
type lowerOptions struct {
	// motion is the trusted motion registry (nil = only the lowering's own
	// fade recipes are legal; see MotionRecipes).
	motion MotionRecipes
}

func lowerScene(ctx context.Context, spec SceneSpec, variants SourceRepository, ws string, store storagex.Store, opts lowerOptions) (*IR, error) {
	ir := &IR{
		SchemaVersion: IRSchemaVersion,
		Meta:          spec.Meta,
		Script:        spec.Script,
		Words:         spec.Words,
		Tempo:         spec.Beats,
		Audio:         spec.Audio,
		Style:         spec.Style,
	}
	// The composition's frame count: an element without an explicit window
	// spans the whole film (motion recipes pin to the window's edges).
	total := DurationFrames(ir, ir.Meta.FPS)
	seen := map[string]bool{}
	for i := range spec.Elements {
		se := &spec.Elements[i]
		if se.ID == "" {
			return nil, &ValidationError{Field: fmt.Sprintf("elements[%d].id", i), Msg: "id is required"}
		}
		if seen[se.ID] {
			return nil, &ValidationError{Field: fmt.Sprintf("elements[%d].id", i), Msg: "duplicate element id " + se.ID}
		}
		seen[se.ID] = true
		if !validElementTypes[se.Type] {
			return nil, &ValidationError{Field: fmt.Sprintf("elements[%d].type", i), Msg: fmt.Sprintf("type must be image|text|shape|node (got %q)", se.Type)}
		}
		var el Element
		if len(se.Content) > 0 {
			if err := json.Unmarshal(se.Content, &el); err != nil {
				return nil, &ValidationError{Field: fmt.Sprintf("elements[%d].content", i), Msg: err.Error()}
			}
		}
		// Spec-owned fields re-asserted AFTER the content bag so a hand-tuned
		// bag cannot smuggle identity/geometry past the spec.
		el.ID = se.ID
		el.Type = se.Type
		el.Role = se.Role
		el.X, el.Y, el.W, el.H, el.Z = se.Placement.X, se.Placement.Y, se.Placement.W, se.Placement.H, se.Placement.Z
		el.StartFrame, el.EndFrame = se.StartFrame, se.EndFrame
		el.Animations = se.Motion
		// Style lowering (Task 9): tokens fill UNSET fields; explicit fields
		// in the content bag always win. A token-less profile (e.g. the
		// builtin layouts' native-theme-key carrier, Style.Name only) has
		// nothing to apply — skipping it is not a fallback, the capability
		// error still fires for profiles that DO carry tokens.
		if spec.Style != nil && spec.Style.profileHasTokens() {
			if err := ApplyNativeStyle(*spec.Style, &el); err != nil {
				return nil, &ValidationError{Field: fmt.Sprintf("elements[%d]", i), Msg: err.Error()}
			}
			// Motion lowering (delivery audit P1-06): MotionTokens.Enter/Exit/
			// Easing/DurationFrames become concrete ElementAnimation atoms —
			// changing Motion must change the VIDEO, not just the spec hash.
			// Recipe-name→recipe expansion happens where the effects registry
			// lives (scriptgen compose); the lowering side writes validated
			// fade atoms directly so the IR is executable here.
			if RequiresMotionRecompute(*spec.Style) {
				motion, merr := lowerMotionTokens(*spec.Style, se, &el, total, opts.motion)
				if merr != nil {
					return nil, &ValidationError{Field: fmt.Sprintf("elements[%d].motion", i), Msg: merr.Error()}
				}
				el.Animations = append(el.Animations, motion...)
			}
		}
		ir.Elements = append(ir.Elements, el)
	}
	for i := range spec.Components {
		ci := &spec.Components[i]
		if ci.ID == "" {
			return nil, &ValidationError{Field: fmt.Sprintf("components[%d].id", i), Msg: "id is required"}
		}
		if seen[ci.ID] {
			return nil, &ValidationError{Field: fmt.Sprintf("components[%d].id", i), Msg: "duplicate element id " + ci.ID}
		}
		seen[ci.ID] = true
		els, err := lowerComponentInstance(ctx, ci, variants, ws, store, i, &spec)
		if err != nil {
			return nil, err
		}
		ir.Elements = append(ir.Elements, els...)
	}
	if err := Validate(ir); err != nil {
		return nil, err
	}
	return ir, nil
}

// lowerComponentInstance turns one ComponentInstance into IR elements.
// Variant path: identity/keys/events from the verified variant row,
// frameCount/fps from the artifact manifest (storage truth). Raw path
// (legacy embeds): the stored NodeRef replays verbatim.
//
// Artifact lanes (delivery audit P1-02): a node-bundle variant embeds as a
// NodeRef (the browser consumer's contract); a go-ir variant restores its
// NATIVE elements straight from the IR snapshot — never a NodeRef, never the
// NodePackage manifest read (see restoreGoIRVariant).
//
// Variant selection (delivery audit P1-05 #3 / P1-06):
//   - Segment identity — when the spec carries a TempoMap and the instance
//     names (or defaults to) a segment, the candidate variant's Motion.
//     Tempo must MATCH the segment (BPM + beatsPerBar + start frame): a
//     120BPM loop variant never plays under a 150BPM segment. A mismatch or
//     a missing variant is a STRUCTURED error that names the recompile
//     remedy — full automatic recompilation is a later batch; this task
//     lands the identity + selection semantics.
//   - Auto-lookup — when VariantID is empty, the workspace's published
//     variants are searched for one matching the spec's Style/Viewport/FPS
//     (and the segment rule above); the first match by variantHash wins
//     (deterministic: hash-sorted). No match is the same structured error.
func lowerComponentInstance(ctx context.Context, ci *ComponentInstance, variants SourceRepository, ws string, store storagex.Store, idx int, spec *SceneSpec) ([]Element, error) {
	field := fmt.Sprintf("components[%d]", idx)
	if ci.Raw != nil {
		raw := *ci.Raw
		// The mount box is the node's NATIVE viewport (validateNodeRef's
		// rule): the host element never re-fits a node.
		x, y, z, oerr := componentOrigin(ci, field, raw.ViewportW, raw.ViewportH)
		if oerr != nil {
			return nil, oerr
		}
		return []Element{{ID: ci.ID, Type: ElementNode, X: x, Y: y,
			W: raw.ViewportW, H: raw.ViewportH, Z: z, Node: &raw}}, nil
	}
	if variants == nil {
		return nil, webx.NewError(503, "E_NOT_CONFIGURED", "scene components: variant repository not wired")
	}
	if store == nil {
		return nil, webx.NewError(503, "E_NOT_CONFIGURED", "scene components: storage port not wired")
	}
	// The segment this instance binds to ("" = unset). Segment identity only
	// bites on specs that actually carry a tempo document — the resolved
	// segment (with its tempo) is what the variant must have been compiled
	// against.
	seg, segErr := resolveComponentSegment(spec, ci.Segment)
	if segErr != nil {
		return nil, &ValidationError{Field: field + ".segment", Msg: segErr.Error()}
	}

	var v *ComponentVariant
	if ci.VariantID != "" {
		var err error
		v, err = variants.Variant(ctx, ws, ci.VariantID)
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				return nil, &ValidationError{Field: field + ".variantId", Msg: "variant not found in this workspace: " + ci.VariantID}
			}
			return nil, fmt.Errorf("load variant: %w", err)
		}
		if v.Status != VariantStatusPublished {
			return nil, &ValidationError{Field: field + ".variantId", Msg: fmt.Sprintf("variant %s is %s; only published variants embed", ci.VariantID, v.Status)}
		}
		// Visual gate (delivery audit R-02): published is not enough — the
		// row must carry a passing visual review bound to its evidence.
		if !v.VisuallyVerified() {
			return nil, &ValidationError{Field: field + ".variantId",
				Msg: fmt.Sprintf("variant %s was published without a visual review; submit one before embedding it", ci.VariantID)}
		}
	} else {
		// Auto-lookup: find the published variant of the NAMED definition
		// matching Style/Viewport/FPS (+ segment tempo). Requires the
		// optional listing capability.
		var err error
		v, err = autoFindVariant(ctx, variants, store, ws, field, ci, spec, seg)
		if err != nil {
			return nil, err
		}
	}
	if ci.VariantID != "" && ci.DefinitionRef != "" {
		// The instance names its definition AND a variant: the variant must
		// be a compile of that definition (delivery audit R-04 — never embed
		// another component's artifact under this instance). The automatic
		// lookup is already scoped by the listing's definition column.
		if err := checkInstanceDefinition(ctx, variants, ws, field, ci, v); err != nil {
			return nil, err
		}
	}
	// go-ir lane (delivery audit P1-02 #3): the variant's artifact is a
	// native IR snapshot — restore its elements directly. No NodeRef, and no
	// NodePackage manifest read: a go-ir variant's keys are the
	// GoIRVariantKeys shapes (.ir.json snapshot + .variant.json sidecar),
	// which loadManifestKey's strict v9 decode refuses by design. A native
	// template is never a beat-locked loop, so no tempo identity is asked of
	// it (delivery audit R-05).
	if v.ArtifactKind == ArtifactKindGoIR {
		x, y, z, oerr := componentOrigin(ci, field, v.Viewport.Width, v.Viewport.Height)
		if oerr != nil {
			return nil, oerr
		}
		placed := *ci
		placed.X, placed.Y, placed.Z = x, y, z
		return restoreGoIRVariant(ctx, &placed, v, field, store)
	}
	manifest, err := loadManifestKey(ctx, store, v.ManifestKey)
	if err != nil {
		return nil, &ValidationError{Field: field + ".variantId", Msg: fmt.Sprintf("variant %s manifest unreadable: %v", v.ID, err)}
	}
	// Tempo identity is demanded only of an artifact that DECLARES itself a
	// beat-locked loop (the manifest is the artifact-boundary truth).
	if err := checkVariantSegment(field, ci, v, seg, manifest.BeatLocked); err != nil {
		return nil, err
	}
	fps := manifest.FrameRate.Numerator
	ref := &NodeRef{
		ManifestKey:       v.ManifestKey,
		BundleKey:         v.BundleKey,
		BundleHash:        v.BundleHash,
		BundleBytesSHA256: v.BundleBytesSHA256,
		SourceID:          v.SourceID,
		VariantID:         v.ID,
		Events:            v.Events,
		AtFrame:           ci.AtFrame,
		AtBeat:            ci.AtBeat,
		FrameCount:        manifest.FrameCount,
		FPS:               fps,
		ViewportW:         v.Viewport.Width,
		ViewportH:         v.Viewport.Height,
		Host:              ci.Host,
	}
	// P1-03: the variant row's tenant bindings ride the lowered NodeRef —
	// the same lists Replace rebinds, so a spec embed and a swap carry the
	// identical asset/font surface. The row was validated at the store
	// boundary (shape + tenant prefix); Mutate's full Validate re-checks the
	// NodeRef shape and the asset-reference existence gate probes the keys.
	if len(v.Assets) > 0 {
		ref.Assets = append([]NodeAssetBinding(nil), v.Assets...)
	}
	if len(v.Fonts) > 0 {
		ref.Fonts = append([]NodeFontBinding(nil), v.Fonts...)
	}
	x, y, z, oerr := componentOrigin(ci, field, ref.ViewportW, ref.ViewportH)
	if oerr != nil {
		return nil, oerr
	}
	return []Element{{ID: ci.ID, Type: ElementNode, X: x, Y: y,
		W: ref.ViewportW, H: ref.ViewportH, Z: z, Node: ref}}, nil
}

// componentOrigin resolves where an instance's native viewport mounts.
// Absolute instances mount at their X/Y/Z. A layout-placed instance centres
// its NATIVE viewport on the slot box the layout computed — a layout
// positions a node, it never re-fits it — and a viewport the sized slot
// cannot hold is refused by name (delivery audit R-14).
func componentOrigin(ci *ComponentInstance, field string, vw, vh float64) (x, y float64, z int, err error) {
	x, y, z = ci.X, ci.Y, ci.Z
	if ci.Placement == nil || ci.Placement.Mode == "" || ci.Placement.Mode == "absolute" {
		return x, y, z, nil
	}
	box := *ci.Placement
	if (box.W > 0 && vw > box.W) || (box.H > 0 && vh > box.H) {
		return 0, 0, 0, &ValidationError{Field: field + ".placement",
			Msg: fmt.Sprintf("component is %vx%v (its variant's native viewport) and does not fit the %vx%v slot layout %q gave it", vw, vh, box.W, box.H, box.Mode)}
	}
	// A slot the layout left unsized (W/H 0) is a point: centre on it.
	x = math.Round((box.X+box.W/2-vw/2)*2) / 2
	y = math.Round((box.Y+box.H/2-vh/2)*2) / 2
	if box.Z != 0 {
		z = box.Z
	}
	return x, y, z, nil
}

// goIRSnapshotCap mirrors the import lane's per-document cap for artifact
// documents (16MiB): a snapshot past it is unreadable, not restorable.
const goIRSnapshotCap = 16 << 20

// restoreGoIRVariant lowers one published go-ir variant back into NATIVE
// scene elements (delivery audit P1-02 #3/#4: the
// native ComponentSource → go-ir Variant → SceneElement loop closes here).
//
// Artifact truth: the snapshot is read from storage (the .ir.json key the
// compile lane wrote), with the row's inline IRSnapshot as fallback (a row
// whose storage objects are missing until the next replay — the same
// repairability posture the create path documents). BOTH the semantic
// canonical-JSON hash and the raw-byte sha256 are re-verified against the
// row before anything restores — a tampered snapshot fails closed, the same
// twin verifyVariantArtifact enforces on import.
//
// Placement mapping: the snapshot's element geometry is template truth in
// the variant's own canvas; the instance placement re-anchors it — X/Y
// translate by (ci.X, ci.Y), Z offsets by ci.Z (relative template layers
// 0/10/20 ride above the instance's base), AtFrame shifts every element
// window by that many frames (AtBeat is refused: beat anchoring needs the
// tempo map's frame resolution and silently dropping author intent is not
// an option). Element IDs gain the instance-id prefix so two embeds of the
// same template never collide on IR-unique ids.
func restoreGoIRVariant(ctx context.Context, ci *ComponentInstance, v *ComponentVariant, field string, store storagex.Store) ([]Element, error) {
	if ci.AtBeat != nil {
		return nil, &ValidationError{Field: field + ".atBeat",
			Msg: fmt.Sprintf("variant %s is a go-ir native restore; beat anchoring is not resolvable here — anchor with atFrame", v.ID)}
	}
	snapshot, err := loadGoIRSnapshot(ctx, store, v)
	if err != nil {
		return nil, &ValidationError{Field: field + ".variantId",
			Msg: fmt.Sprintf("variant %s IR snapshot unreadable: %v", v.ID, err)}
	}
	// Integrity twin first: never restore bytes the row does not vouch for.
	if msg, terr := goIRSnapshotTwinDisagrees(v, snapshot); terr {
		return nil, &ValidationError{Field: field + ".variantId", Msg: msg}
	}
	var doc struct {
		Elements []Element `json:"elements"`
	}
	if err := json.Unmarshal(snapshot, &doc); err != nil {
		return nil, &ValidationError{Field: field + ".variantId",
			Msg: fmt.Sprintf("variant %s IR snapshot is not a restorable IR document: %v", v.ID, err)}
	}
	if len(doc.Elements) == 0 {
		return nil, &ValidationError{Field: field + ".variantId",
			Msg: fmt.Sprintf("variant %s IR snapshot carries no elements", v.ID)}
	}
	at := 0
	if ci.AtFrame != nil {
		at = *ci.AtFrame
	}
	out := make([]Element, 0, len(doc.Elements))
	for i := range doc.Elements {
		el := doc.Elements[i]
		if el.Type == ElementNode || el.Node != nil {
			return nil, &ValidationError{Field: field + ".variantId",
				Msg: fmt.Sprintf("variant %s snapshot element %d is a node embed — go-ir snapshots are native-only (node variants take the node-bundle lane)", v.ID, i)}
		}
		// Placement re-anchor (the audit's "geometry from ComponentInstance
		// placement"): translate, offset the layer base, namespace the id.
		el.ID = ci.ID + "_" + el.ID
		el.X += ci.X
		el.Y += ci.Y
		el.Z += ci.Z
		if at > 0 {
			if el.StartFrame != nil {
				*el.StartFrame += at
			}
			if el.EndFrame != nil {
				*el.EndFrame += at
			}
		}
		out = append(out, el)
	}
	return out, nil
}

// goIRSnapshotTwinDisagrees verifies a go-ir snapshot against the row's
// recorded hash twin (the semantic canonical-JSON hash AND the raw-byte
// sha256). It returns a human-readable reason when the bytes are not the
// ones the variant compiled — a tampered or substituted snapshot fails
// closed. Shared by SceneSpec lowering and the standalone preview.
func goIRSnapshotTwinDisagrees(v *ComponentVariant, snapshot []byte) (string, bool) {
	if !isHexSHA256(v.BundleHash) || !isHexSHA256(v.BundleBytesSHA256) {
		return fmt.Sprintf("variant %s carries no snapshot hash twin (bundleHash/bundleBytesSha256); recompile it", v.ID), true
	}
	semantic, herr := SemanticBundleHash(snapshot)
	if herr != nil || semantic != v.BundleHash {
		return fmt.Sprintf("variant %s IR snapshot semantic hash disagrees with the row (%v); the artifact is not the one this variant compiled", v.ID, herr), true
	}
	if got := sha256Hex(snapshot); got != v.BundleBytesSHA256 {
		return fmt.Sprintf("variant %s IR snapshot raw sha256 disagrees with the row; the stored bytes were replaced", v.ID), true
	}
	return "", false
}

// loadGoIRSnapshot reads one variant's IR snapshot: storage truth first
// (the .ir.json key), the row's inline copy as the replay-repair fallback.
func loadGoIRSnapshot(ctx context.Context, store storagex.Store, v *ComponentVariant) ([]byte, error) {
	if v.BundleKey != "" {
		reader, obj, err := store.Open(ctx, v.BundleKey)
		if err == nil {
			data, rerr := io.ReadAll(io.LimitReader(reader, int64(goIRSnapshotCap)+1))
			cerr := reader.Close()
			if rerr == nil && cerr == nil && len(data) > 0 && len(data) <= goIRSnapshotCap && obj.Size <= goIRSnapshotCap {
				return data, nil
			}
		}
	}
	// Fallback: the row's inline snapshot (compile wrote both; a replay of
	// the same content repairs a missing storage object without forking
	// identity).
	if len(v.IRSnapshot) > 0 {
		return v.IRSnapshot, nil
	}
	if v.BundleKey != "" {
		return nil, fmt.Errorf("storage object %s missing and the row carries no inline snapshot", v.BundleKey)
	}
	return nil, fmt.Errorf("variant carries no IR snapshot")
}

// resolveComponentSegment resolves the instance's bound tempo segment from
// the spec's beat document. "" (unset) binds to the FIRST segment (the
// plan's beat-locked-loop default: a component compiled before a tempo map
// exists lives in segment one). A spec without a tempo document ignores the
// name (nothing to bind to — the legacy single-grid world). An explicit name
// that the map does not carry is an error (a typo must not silently re-bind
// to another tempo).
func resolveComponentSegment(spec *SceneSpec, name string) (*TempoSegment, error) {
	if spec == nil || spec.Beats == nil {
		return nil, nil
	}
	if name == "" {
		if len(spec.Beats.Segments) == 0 {
			return nil, fmt.Errorf("tempo map carries no segments; cannot bind the component")
		}
		return &spec.Beats.Segments[0], nil
	}
	for i := range spec.Beats.Segments {
		if spec.Beats.Segments[i].ID == name {
			return &spec.Beats.Segments[i], nil
		}
	}
	return nil, fmt.Errorf("unknown tempo segment %q (this component must be compiled against a segment the scene's tempo map declares)", name)
}

// variantTempo is the Motion.Tempo segment a variant was compiled against
// (nil = the variant carries no tempo identity).
func variantTempo(v *ComponentVariant) *TempoSegment { return v.Style.Motion.Tempo }

// segmentMatchesTempo reports whether a variant's compiled tempo matches the
// scene segment it is being placed into: same BPM, same beats-per-bar and the
// same start frame — the three numbers that make a loop play in sync.
func segmentMatchesTempo(seg *TempoSegment, t *TempoSegment) bool {
	if seg == nil {
		return true // no scene segment to satisfy
	}
	if t == nil {
		return false // the scene binds a segment; a tempo-less variant does not match
	}
	return t.BPM == seg.BPM && t.BeatsPerBar == seg.BeatsPerBar && t.StartFrame == seg.StartFrame
}

// checkVariantSegment enforces the loop-variant identity rule on an
// explicitly-named variant: when the artifact is a beat-locked loop, its
// compiled Motion.Tempo must match the bound scene segment. An ordinary
// component is reusable under any segment (delivery audit R-05: the rule
// used to fire for every variant, excluding plain titles and charts from
// every tempo-mapped scene). The structured error points at the recompile
// remedy (the auto-recompile execution is a later batch).
func checkVariantSegment(field string, ci *ComponentInstance, v *ComponentVariant, seg *TempoSegment, beatLocked bool) error {
	if !beatLocked {
		return nil
	}
	if !segmentMatchesTempo(seg, variantTempo(v)) {
		want := "none"
		if seg != nil {
			want = fmt.Sprintf("segment %q (bpm %v, beatsPerBar %d, startFrame %d)",
				seg.ID, seg.BPM, seg.BeatsPerBar, seg.StartFrame)
		}
		have := "no tempo identity"
		if t := variantTempo(v); t != nil {
			have = fmt.Sprintf("segment %q (bpm %v, beatsPerBar %d, startFrame %d)",
				t.ID, t.BPM, t.BeatsPerBar, t.StartFrame)
		}
		return &ValidationError{Field: field + ".segment",
			Msg: fmt.Sprintf("variant %s was compiled against %s but the scene binds %s — a beat-locked loop must not play at another tempo; recompile the component against this segment (or drop .segment) before embedding",
				ci.VariantID, have, want)}
	}
	return nil
}

// autoFindVariant searches the workspace's PUBLISHED variants of ONE component
// definition for the variant whose style/viewport/fps (and, for a beat-locked
// loop, its Motion.Tempo) match the spec's author inputs (delivery audit
// R-04). The instance must name the definition (ComponentInstance.DefinitionRef)
// — the lookup never guesses across definitions, which used to return an
// unrelated component whenever its variantHash sorted first. Several sources
// (distinct inputs) of the definition fitting the same author inputs are an
// ambiguity that is REFUSED, not resolved by hash order: name sourceId (or
// variantId) to pick one. Missing listing capability and no match are
// structured, field-level errors that name the remedy.
func autoFindVariant(ctx context.Context, variants SourceRepository, store storagex.Store, ws, field string,
	ci *ComponentInstance, spec *SceneSpec, seg *TempoSegment) (*ComponentVariant, error) {
	if ci.DefinitionRef == "" {
		return nil, &ValidationError{Field: field + ".variantId",
			Msg: "variantId or definitionRef is required: automatic lookup is scoped to one component definition and never guesses across definitions"}
	}
	lister, ok := variants.(SourceRepositoryList)
	if !ok {
		return nil, &ValidationError{Field: field + ".variantId",
			Msg: "variantId is required (the variant repository does not support automatic lookup — pass the variantId explicitly)"}
	}
	rows, err := lister.ListVariants(ctx, ws)
	if err != nil {
		return nil, fmt.Errorf("component variant lookup: %w", err)
	}
	var style StyleProfile
	if spec != nil && spec.Style != nil {
		style = *spec.Style
	}
	var viewport Viewport
	var fps int
	if spec != nil {
		viewport = Viewport{Width: float64(spec.Meta.Width), Height: float64(spec.Meta.Height)}
		fps = spec.Meta.FPS
	}
	var best *ComponentVariant
	sources := map[string]bool{}
	for i := range rows {
		cand := &rows[i].Variant
		// The definition is the scope, never a tie-breaker.
		if rows[i].DefinitionRef != ci.DefinitionRef {
			continue
		}
		// Published AND visually reviewed (delivery audit R-02): an
		// unreviewed published row is never auto-selected into a scene.
		if !cand.VisuallyVerified() {
			continue
		}
		if cand.WorkspaceID != ws {
			continue
		}
		if ci.SourceID != "" && cand.SourceID != ci.SourceID {
			continue
		}
		if viewport.Width > 0 && (cand.Viewport.Width != viewport.Width || cand.Viewport.Height != viewport.Height) {
			continue
		}
		if fps > 0 && cand.FPS != fps {
			continue
		}
		// By value, never by address: the profile carries a *TempoSegment, and
		// a spec cloned / posted / read back never shares the pointer its
		// variants were compiled with (delivery audit r3, T3-03).
		if style.Constrains() && !cand.Style.Equal(style) {
			continue
		}
		// Tempo identity only for a declared beat-locked loop (R-05); the
		// manifest is read only for the few candidates left standing.
		if cand.ArtifactKind == ArtifactKindNodeBundle && store != nil {
			manifest, merr := loadManifestKey(ctx, store, cand.ManifestKey)
			if merr != nil {
				continue // an unreadable artifact is not a candidate
			}
			if manifest.BeatLocked && !segmentMatchesTempo(seg, variantTempo(cand)) {
				continue
			}
		}
		sources[cand.SourceHash] = true
		if best == nil || cand.VariantHash < best.VariantHash {
			best = cand
		}
	}
	if best == nil {
		return nil, &ValidationError{Field: field + ".variantId",
			Msg: fmt.Sprintf("no published, visually reviewed variant of definition %s matches this scene's style/viewport/fps (and segment tempo) — compile the component with this style profile first (video_compile_component), then embed it", ci.DefinitionRef)}
	}
	if len(sources) > 1 {
		return nil, &ValidationError{Field: field + ".sourceId",
			Msg: fmt.Sprintf("ambiguous automatic lookup: %d compiled sources of definition %s match this scene's style/viewport/fps — name sourceId (or variantId) to choose one; automatic lookup never guesses", len(sources), ci.DefinitionRef)}
	}
	return best, nil
}

// checkInstanceDefinition refuses an instance that names one definition but
// points at a variant compiled from another (the variant's source row is the
// truth; a variant whose source cannot be read is broken lineage).
func checkInstanceDefinition(ctx context.Context, variants SourceRepository, ws, field string, ci *ComponentInstance, v *ComponentVariant) error {
	if variants == nil {
		return nil
	}
	src, err := variants.Source(ctx, ws, v.SourceHash)
	if err != nil {
		return &ValidationError{Field: field + ".definitionRef",
			Msg: fmt.Sprintf("variant %s was compiled from source %s, which is not readable in this workspace", v.ID, v.SourceHash)}
	}
	if src.DefinitionRef != ci.DefinitionRef {
		return &ValidationError{Field: field + ".definitionRef",
			Msg: fmt.Sprintf("variant %s is a compile of definition %s, not %s — embed a variant of the named definition (or fix definitionRef)", v.ID, src.DefinitionRef, ci.DefinitionRef)}
	}
	if ci.SourceID != "" && v.SourceID != ci.SourceID {
		return &ValidationError{Field: field + ".sourceId",
			Msg: fmt.Sprintf("variant %s was compiled from source %s, not %s", v.ID, v.SourceID, ci.SourceID)}
	}
	return nil
}

// lowerMotionTokens lowers the profile's Motion tokens onto one native
// element as concrete ElementAnimation atoms (delivery audit P1-06: Motion
// was hash-only — RequiresMotionRecompute marked the need but nothing drove
// the recompute; R-08: every recipe used to lower to a fade).
//
// Recipe names expand through the injected MotionRecipes port (the trusted
// registry). Without a registry only fadeIn/fadeOut — the two recipes whose
// atoms this lowering writes itself — are legal, and anything else is a
// capability error. Style tokens: DurationFrames overrides the recipe's
// duration (when it has one), Easing is applied to every expanded atom
// (both are validated against the IR whitelist first). Explicit element
// Motion always wins per atom type: an atom is only appended when the
// element carries no animation of that type.
func lowerMotionTokens(p StyleProfile, se *SceneElement, el *Element, total int, recipes MotionRecipes) ([]ElementAnimation, error) {
	// Legal easing whitelist = the IR whitelist (closed set; the same table
	// ApplyNativeStyle's easing gate reads at Validate time).
	if p.Motion.Easing != "" && !validEasings[p.Motion.Easing] {
		return nil, &ValidationError{Field: "style.motion.easing",
			Msg: fmt.Sprintf("easing %q is not in the IR whitelist", p.Motion.Easing)}
	}
	if p.Motion.DurationFrames < 0 {
		return nil, &ValidationError{Field: "style.motion.durationFrames",
			Msg: fmt.Sprintf("%d must be >= 0", p.Motion.DurationFrames)}
	}
	duration := p.Motion.DurationFrames
	easing := p.Motion.Easing

	// The element's inclusive window (frames); a window of ≤1 frame has no
	// room to animate.
	start, end := 0, total-1
	if se.StartFrame != nil {
		start = *se.StartFrame
	}
	if se.EndFrame != nil {
		end = *se.EndFrame
	}
	expand := func(phase, field, name string) ([]ElementAnimation, error) {
		if !validMotionRecipeName(name) {
			return nil, &ValidationError{Field: field,
				Msg: fmt.Sprintf("%q is not a legal motion recipe name (lowerCamel identifier, e.g. fadeIn|popIn|dissolveOut)", name)}
		}
		var atoms []ElementAnimation
		if recipes == nil {
			// No registry: the lowering's own two recipes.
			if name != "fadeIn" && name != "fadeOut" {
				return nil, &ValidationError{Field: field,
					Msg: fmt.Sprintf("recipe %q needs the motion registry, which is not wired here (lowerable without it: fadeIn, fadeOut)", name)}
			}
			atoms = append(atoms, nativeFadeAtom(phase, name, duration, easing, start, end, se))
		} else {
			expanded, err := recipes.ExpandMotion(name, phase,
				MotionPlacement{ID: el.ID, Type: el.Type, X: el.X, Y: el.Y, Start: start, End: end}, duration)
			if err != nil {
				return nil, &ValidationError{Field: field, Msg: err.Error()}
			}
			if len(expanded) == 0 {
				return nil, &ValidationError{Field: field,
					Msg: fmt.Sprintf("recipe %q expanded to no animation", name)}
			}
			for _, an := range expanded {
				if easing != "" {
					an.Easing = easing
				}
				an.ID = "style_" + phase + "_" + el.ID + "_" + an.ID
				atoms = append(atoms, an)
			}
		}
		// Explicit element motion wins per atom type.
		out := make([]ElementAnimation, 0, len(atoms))
		for _, an := range atoms {
			if !hasAnimationOfType(el, an.Type) {
				out = append(out, an)
			}
		}
		return out, nil
	}
	var out []ElementAnimation
	if end-start > 1 {
		if p.Motion.Enter != "" {
			atoms, err := expand(MotionPhaseEnter, "style.motion.enter", p.Motion.Enter)
			if err != nil {
				return nil, err
			}
			out = append(out, atoms...)
		}
		if p.Motion.Exit != "" {
			atoms, err := expand(MotionPhaseExit, "style.motion.exit", p.Motion.Exit)
			if err != nil {
				return nil, err
			}
			out = append(out, atoms...)
		}
	}
	return out, nil
}

// nativeFadeAtom is the fade recipe the lowering writes without a registry:
// enter pins to the window's opening frame (the builder's window-scoped fade
// anchoring), exit pins to the closing frame; a window-less exit keeps the
// builder's fade anchoring (atFrame unset — a hand-pinned frame would fight
// the window when layout changes).
func nativeFadeAtom(phase, name string, duration int, easing string, start, end int, se *SceneElement) ElementAnimation {
	if duration <= 0 {
		duration = 12 // the fade recipes' default
	}
	if easing == "" {
		easing = "power2.out"
	}
	an := ElementAnimation{ID: "style_" + phase + "_" + name, Type: name, DurationFrames: duration, Easing: easing}
	switch {
	case phase == MotionPhaseEnter:
		at := start
		an.AtFrame = &at
	case se.EndFrame != nil:
		at := end - duration
		if at < 0 {
			at = 0
		}
		an.AtFrame = &at
	}
	return an
}

// hasAnimationOfType reports whether the element already carries an
// animation of that type.
func hasAnimationOfType(el *Element, typ string) bool {
	for i := range el.Animations {
		if el.Animations[i].Type == typ {
			return true
		}
	}
	return false
}

// validMotionRecipeName format-checks one motion recipe reference:
// lowerCamel identifier (letters/digits, must start with a letter), no
// whitespace, control characters or separators — the shape every registry
// recipe name (popIn, riseIn, dissolveOut, fadeIn…) shares.
func validMotionRecipeName(name string) bool {
	if name == "" || len(name) > 64 {
		return false
	}
	for i, r := range name {
		switch {
		case r >= 'a' && r <= 'z':
		case r >= 'A' && r <= 'Z':
			if i == 0 {
				return false // must start lowerCamel
			}
		case r >= '0' && r <= '9':
			if i == 0 {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// checkSafeMarginConstraint is the Layout-token placement gate (delivery
// audit P1-06): StyleProfile.Layout.SafeMargin becomes a REAL constraint the
// LAYOUT-COMPUTED composition must satisfy, not a token that only moves the
// spec hash (the builtin six-pack layouts keep their template geometry —
// their SafeMargin lives in the template — so the profile token lands here,
// where machine-derived placement is checked). Absolute author placement
// (mode "" / "absolute") never reaches this gate: explicit author
// coordinates win, the same override rule ApplyNativeStyle pins. Fail-closed
// for content roles; background/decoration/role-less elements are exempt
// (the same full-canvas exception template.Apply's insideSafe documents).
// The margin is clamped to a quarter of the smaller canvas edge so an absurd
// token degrades to a wide-but-checkable band instead of rejecting every
// layout.
func checkSafeMarginConstraint(meta *Meta, style *StyleProfile, mode string, laid []SceneElement) error {
	if style == nil || style.Layout.SafeMargin <= 0 {
		return nil
	}
	if mode == "" || mode == "absolute" {
		return nil // author-explicit placement is never re-gated
	}
	m := style.Layout.SafeMargin
	halfW := float64(meta.Width) / 4
	halfH := float64(meta.Height) / 4
	if halfW > 0 && m > halfW {
		m = halfW
	}
	if halfH > 0 && m > halfH {
		m = halfH
	}
	for i := range laid {
		se := &laid[i]
		if se.Role == "background" || se.Role == "decoration" || se.Role == "" {
			continue // chrome and un-roled elements are exempt (template contract)
		}
		field := fmt.Sprintf("elements[%d].placement", i)
		var over []string
		if se.Placement.X < m {
			over = append(over, fmt.Sprintf("x %.0f < safeMargin %.0f", se.Placement.X, m))
		}
		if se.Placement.Y < m {
			over = append(over, fmt.Sprintf("y %.0f < safeMargin %.0f", se.Placement.Y, m))
		}
		if se.Placement.X+se.Placement.W > float64(meta.Width)-m {
			over = append(over, fmt.Sprintf("x+w %.0f exceeds %.0f (canvas - safeMargin)", se.Placement.X+se.Placement.W, float64(meta.Width)-m))
		}
		if se.Placement.Y+se.Placement.H > float64(meta.Height)-m {
			over = append(over, fmt.Sprintf("y+h %.0f exceeds %.0f (canvas - safeMargin)", se.Placement.Y+se.Placement.H, float64(meta.Height)-m))
		}
		if len(over) > 0 {
			return &ValidationError{Field: field,
				Msg: fmt.Sprintf("layout %q placed element %q outside the style safe margin (%.0fpx): %s", mode, se.ID, m, strings.Join(over, "; "))}
		}
	}
	return nil
}

// ---- ProjectService scene authoring (Task 10) ------------------------------

// UseComponents attaches the component surface (variant repository + storage
// the lowering needs). Nil = specs may not carry component instances.
func (s *ProjectService) UseComponents(cs *ComponentService) {
	if cs != nil {
		s.components = cs
	}
}

// WithMotionRecipes injects the trusted motion registry the SceneSpec
// lowering expands Enter/Exit recipe names through (delivery audit R-08).
// Without it only fadeIn/fadeOut lower and every other recipe name is a
// capability error — nothing is silently lowered to a fade.
func (s *ProjectService) WithMotionRecipes(r MotionRecipes) *ProjectService {
	s.motionRecipes = r
	return s
}

// WithComponentsV2 wires the rollout gate (plan §23.1 VIDEO_COMPONENTS_V2:
// default off until the acceptance run flips it). The HTTP/MCP faces gate
// their scene entry points on it; the service methods stay callable for
// tests.
func (s *ProjectService) WithComponentsV2(fn func() bool) *ProjectService {
	s.componentsV2 = fn
	return s
}

// ComponentsV2On reports the gate state (nil port = off).
func (s *ProjectService) ComponentsV2On() bool {
	return s.componentsV2 != nil && s.componentsV2()
}

func (s *ProjectService) sceneVariantRepo() SourceRepository {
	if s.components == nil {
		return nil
	}
	return s.components.repo
}

func (s *ProjectService) sceneStore() storagex.Store {
	if s.components != nil && s.components.store != nil {
		return s.components.store
	}
	return s.ports.Store
}

// RecomposeScene lowers `next` into a fresh IR and persists spec+IR in ONE
// transaction (plan Task 10): row lock, ownership, optimistic version check,
// custom-state refusal (adopt first), canonical deep-clone of the caller's
// spec (lowering never mutates caller state), full Validate + asset-ref
// checks, version bump, in-tx audit, WS publish after commit.
func (s *ProjectService) RecomposeScene(ctx context.Context, p *webx.Principal,
	projectID string, next SceneSpec, expectedVersion *int) (*IR, error) {
	if p == nil || p.WorkspaceID == "" {
		return nil, ErrForbidden
	}
	ok, aerr := s.canAccess(ctx, p.WorkspaceID, p.UserID, p.IsPlatformAdmin)
	if aerr != nil {
		return nil, aerr
	}
	if !ok {
		return nil, ErrForbidden
	}
	if !uuidShape(projectID) {
		return nil, ErrProjectNotFound
	}
	sourceHash := next.Hash()
	if sourceHash == "" {
		return nil, irInvalid(&ValidationError{Field: "scene",
			Msg: "scene spec is unhashable (non-finite token values cannot take part in a source identity)"})
	}

	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	var irJSON []byte
	var version int
	var status string
	err = tx.QueryRow(ctx,
		`SELECT ir, version, source_status FROM video_project WHERE id=$1 AND workspace_id=$2 FOR UPDATE`,
		projectID, p.WorkspaceID).Scan(&irJSON, &version, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrProjectNotFound
	}
	if err != nil {
		return nil, err
	}
	if expectedVersion != nil && *expectedVersion != version {
		return nil, conflict(version)
	}
	if SourceStatus(status) == SourceCustom {
		return nil, ErrSceneSourceConflict
	}

	// Canonical deep clone first (plan: lowering never mutates the caller's
	// spec; the clone also re-canonicalises hand-built structs so the stored
	// document is canonical-normalised).
	clone, err := next.Clone()
	if err != nil {
		return nil, irInvalid(&ValidationError{Field: "scene", Msg: err.Error()})
	}
	clone.SourceHash = sourceHash
	var ir *IR
	opts := lowerOptions{motion: s.motionRecipes}
	if s.sceneElements != nil || s.sceneLayouts != nil {
		// Registry-driven lowering (Task 11): composite element kinds +
		// layout modes lower through the sealed definitions; absolute/
		// native-only specs take the same path with identical output.
		ir, err = LowerSceneOpts(ctx, clone, s.sceneElements, s.sceneLayouts, s.sceneVariantRepo(), p.WorkspaceID, s.sceneStore(), opts)
	} else {
		ir, err = lowerScene(ctx, clone, s.sceneVariantRepo(), p.WorkspaceID, s.sceneStore(), opts)
	}
	if err != nil {
		// Lowering refusals are author-input errors (an unknown variant, a
		// draft or unreviewed one, a tempo mismatch): they answer 400 with the
		// offending field, never a 500 "internal error" (found by the real-HTTP
		// visual-gate acceptance: a draft variant in a scene surfaced as
		// E_INTERNAL).
		var verr *ValidationError
		if errors.As(err, &verr) {
			return nil, irInvalid(verr)
		}
		return nil, err
	}
	if rerr := s.validateAssetRefs(ctx, p.WorkspaceID, projectID, ir); rerr != nil {
		return nil, rerr
	}
	ResolveAll(ir, PrevWordIndexes(ir))

	specJSON, err := json.Marshal(clone)
	if err != nil {
		return nil, err
	}
	updated := irBytes(ir)
	var newVersion int
	err = tx.QueryRow(ctx,
		`UPDATE video_project
		 SET ir=$3, scene_spec=$4, source_hash=$5, source_status='synced',
		     version=version+1, updated_by=$6, updated_at=$7
		 WHERE id=$1 AND workspace_id=$2 RETURNING version`,
		projectID, p.WorkspaceID, updated, specJSON, sourceHash, p.UserID, s.now()).Scan(&newVersion)
	if err != nil {
		return nil, err
	}

	if s.ports.Audit != nil {
		meta := map[string]any{"version": newVersion, "sourceHash": sourceHash, "origin": originOf(ctx)}
		if aerr := s.ports.Audit.RecordTx(ctx, tx, &p.WorkspaceID, p.UserID,
			"video.project.recomposed", "video_project", projectID, meta); aerr != nil {
			return nil, aerr
		}
	}

	payload, _ := json.Marshal(map[string]any{
		"project_id": projectID, "version": newVersion,
		"source_status": string(SourceSynced), "origin": originOf(ctx),
	})
	commitPublish := func(ctx context.Context) {
		if s.ports.Publish == nil {
			return
		}
		if perr := s.ports.Publish.BroadcastEvent(ctx, EventIRUpdated, payload, ids.NewV7().String()); perr != nil {
			s.log.Warn("scene recompose push failed", "project_id", projectID, "err", perr)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	commitPublish(context.WithoutCancel(ctx))
	return ir, nil
}

// AdoptScene captures the CURRENT IR as the author truth (the only sanctioned
// way out of legacy/custom into synced). The IR itself is untouched — the
// row gains scene_spec + source_hash + source_status='synced' in one tx.
func (s *ProjectService) AdoptScene(ctx context.Context, p *webx.Principal,
	projectID string, expectedVersion *int) (SceneSpec, error) {
	if p == nil || p.WorkspaceID == "" {
		return SceneSpec{}, ErrForbidden
	}
	ok, aerr := s.canAccess(ctx, p.WorkspaceID, p.UserID, p.IsPlatformAdmin)
	if aerr != nil {
		return SceneSpec{}, aerr
	}
	if !ok {
		return SceneSpec{}, ErrForbidden
	}
	if !uuidShape(projectID) {
		return SceneSpec{}, ErrProjectNotFound
	}

	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return SceneSpec{}, err
	}
	defer tx.Rollback(ctx)

	var irJSON []byte
	var version int
	err = tx.QueryRow(ctx,
		`SELECT ir, version FROM video_project WHERE id=$1 AND workspace_id=$2 FOR UPDATE`,
		projectID, p.WorkspaceID).Scan(&irJSON, &version)
	if errors.Is(err, pgx.ErrNoRows) {
		return SceneSpec{}, ErrProjectNotFound
	}
	if err != nil {
		return SceneSpec{}, err
	}
	if expectedVersion != nil && *expectedVersion != version {
		return SceneSpec{}, conflict(version)
	}
	ir := &IR{}
	if len(irJSON) > 0 {
		if uerr := json.Unmarshal(irJSON, ir); uerr != nil {
			return SceneSpec{}, fmt.Errorf("stored ir unreadable: %w", uerr)
		}
	}
	spec, err := AdoptIR(ir)
	if err != nil {
		return SceneSpec{}, irInvalid(err)
	}
	sourceHash := spec.Hash()
	if sourceHash == "" {
		return SceneSpec{}, irInvalid(&ValidationError{Field: "scene",
			Msg: "adopted scene spec is unhashable (non-finite element values)"})
	}
	spec.SourceHash = sourceHash
	specJSON, err := json.Marshal(spec)
	if err != nil {
		return SceneSpec{}, err
	}
	// The IR is untouched, so the version (the IR's optimistic clock) stays.
	_, err = tx.Exec(ctx,
		`UPDATE video_project SET scene_spec=$3, source_hash=$4, source_status='synced', updated_by=$5, updated_at=$6
		 WHERE id=$1 AND workspace_id=$2`,
		projectID, p.WorkspaceID, specJSON, sourceHash, p.UserID, s.now())
	if err != nil {
		return SceneSpec{}, err
	}
	if s.ports.Audit != nil {
		if aerr := s.ports.Audit.RecordTx(ctx, tx, &p.WorkspaceID, p.UserID,
			"video.project.adopted", "video_project", projectID,
			map[string]any{"sourceHash": sourceHash, "origin": originOf(ctx)}); aerr != nil {
			return SceneSpec{}, aerr
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return SceneSpec{}, err
	}
	return spec, nil
}

// ParseSceneSpec decodes one posted SceneSpec document (the HTTP/MCP faces
// share this entry; schema stamping defaults to the current version).
func ParseSceneSpec(raw json.RawMessage) (SceneSpec, error) {
	var spec SceneSpec
	if err := json.Unmarshal(raw, &spec); err != nil {
		return SceneSpec{}, irInvalid(&ValidationError{Field: "scene", Msg: err.Error()})
	}
	if spec.SchemaVersion == 0 {
		spec.SchemaVersion = SceneSpecSchemaVersion
	}
	return spec, nil
}
