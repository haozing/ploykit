package videoapp

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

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
	SchemaVersion int                `json:"schemaVersion"`
	Meta          Meta               `json:"meta"`
	// Script/Words (extension beyond the plan's struct sketch, justified by
	// the lossless-adopt constraint): an adopted project's narration script
	// and resolved word list live here so a Recompose never loses subtitles —
	// the audit's "换肤不丢稿" rule. Empty for native-only specs.
	Script        string             `json:"script,omitempty"`
	Words         []Word             `json:"words,omitempty"`
	Style         *StyleProfile      `json:"style,omitempty"`
	// Beats (Task 14): the multi-segment tempo document (upgraded from
	// *BeatGrid). Legacy grid JSON lowered through FromLegacyBeatGrid keeps
	// old specs readable — the conversion is lossless (single segment,
	// moments carried).
	Beats         *TempoMap          `json:"beats,omitempty"`
	Audio         *Audio             `json:"audio,omitempty"`
	Elements      []SceneElement     `json:"elements"`
	Components    []ComponentInstance `json:"components,omitempty"`
	SourceHash    string             `json:"sourceHash,omitempty"`
}

// SceneElement is one native (image/text/shape) author unit. Content is the
// presentation bag (text/src/color/typography/… — every field except
// identity/geometry/window/motion, adopted verbatim from the IR element), so
// new presentation fields ride along without spec-schema churn.
type SceneElement struct {
	ID        string             `json:"id"`
	Type      string             `json:"type"`
	Role      string             `json:"role,omitempty"`
	Content   json.RawMessage    `json:"content"`
	Placement PlacementSpec      `json:"placement"`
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
type ComponentInstance struct {
	ID        string         `json:"id"`
	VariantID string         `json:"variantId"`
	Raw       *NodeRef       `json:"raw,omitempty"`
	X         float64        `json:"x"`
	Y         float64        `json:"y"`
	Z         int            `json:"z"`
	AtFrame   *int           `json:"atFrame,omitempty"`
	AtBeat    *BeatRef       `json:"atBeat,omitempty"`
	Host      *HostTransform `json:"host,omitempty"`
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
	ir := &IR{
		SchemaVersion: IRSchemaVersion,
		Meta:          spec.Meta,
		Script:        spec.Script,
		Words:         spec.Words,
		Tempo:         spec.Beats,
		Audio:         spec.Audio,
		Style:         spec.Style,
	}
	seen := map[string]bool{}
	for i := range spec.Elements {
		se := &spec.Elements[i]
		if se.ID == "" {
			return nil, &ValidationError{Field: fmt.Sprintf("elements[%d].id", i), Msg: "id is required"}
		}
		if seen[se.ID] {
			return nil, &ValidationError{Field: fmt.Sprintf("elements[%d].id", i), Msg: "duplicate element id "+se.ID}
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
		}
		ir.Elements = append(ir.Elements, el)
	}
	for i := range spec.Components {
		ci := &spec.Components[i]
		if ci.ID == "" {
			return nil, &ValidationError{Field: fmt.Sprintf("components[%d].id", i), Msg: "id is required"}
		}
		if seen[ci.ID] {
			return nil, &ValidationError{Field: fmt.Sprintf("components[%d].id", i), Msg: "duplicate element id "+ci.ID}
		}
		seen[ci.ID] = true
		el, err := lowerComponentInstance(ctx, ci, variants, ws, store, i)
		if err != nil {
			return nil, err
		}
		ir.Elements = append(ir.Elements, *el)
	}
	if err := Validate(ir); err != nil {
		return nil, err
	}
	return ir, nil
}

// lowerComponentInstance turns one ComponentInstance into a node element.
// Variant path: identity/keys/events from the verified variant row,
// frameCount/fps from the artifact manifest (storage truth). Raw path
// (legacy embeds): the stored NodeRef replays verbatim.
func lowerComponentInstance(ctx context.Context, ci *ComponentInstance, variants SourceRepository, ws string, store storagex.Store, idx int) (*Element, error) {
	field := fmt.Sprintf("components[%d]", idx)
	if ci.Raw != nil {
		raw := *ci.Raw
		// The mount box is the node's NATIVE viewport (validateNodeRef's
		// rule): the host element never re-fits a node.
		return &Element{ID: ci.ID, Type: ElementNode, X: ci.X, Y: ci.Y,
			W: raw.ViewportW, H: raw.ViewportH, Z: ci.Z, Node: &raw}, nil
	}
	if ci.VariantID == "" {
		return nil, &ValidationError{Field: field + ".variantId", Msg: "variantId is required (or a raw legacy embed)"}
	}
	if variants == nil {
		return nil, webx.NewError(503, "E_NOT_CONFIGURED", "scene components: variant repository not wired")
	}
	v, err := variants.Variant(ctx, ws, ci.VariantID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, &ValidationError{Field: field + ".variantId", Msg: "variant not found in this workspace: " + ci.VariantID}
		}
		return nil, fmt.Errorf("load variant: %w", err)
	}
	if v.Status != VariantStatusPublished {
		return nil, &ValidationError{Field: field + ".variantId", Msg: fmt.Sprintf("variant %s is %s; only published variants embed", ci.VariantID, v.Status)}
	}
	if store == nil {
		return nil, webx.NewError(503, "E_NOT_CONFIGURED", "scene components: storage port not wired")
	}
	manifest, err := loadManifestKey(ctx, store, v.ManifestKey)
	if err != nil {
		return nil, &ValidationError{Field: field + ".variantId", Msg: fmt.Sprintf("variant %s manifest unreadable: %v", ci.VariantID, err)}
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
	return &Element{ID: ci.ID, Type: ElementNode, X: ci.X, Y: ci.Y,
		W: ref.ViewportW, H: ref.ViewportH, Z: ci.Z, Node: ref}, nil
}

// ---- ProjectService scene authoring (Task 10) ------------------------------

// UseComponents attaches the component surface (variant repository + storage
// the lowering needs). Nil = specs may not carry component instances.
func (s *ProjectService) UseComponents(cs *ComponentService) {
	if cs != nil {
		s.components = cs
	}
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
	if s.sceneElements != nil || s.sceneLayouts != nil {
		// Registry-driven lowering (Task 11): composite element kinds +
		// layout modes lower through the sealed definitions; absolute/
		// native-only specs take the same path with identical output.
		ir, err = LowerScene(ctx, clone, s.sceneElements, s.sceneLayouts, s.sceneVariantRepo(), p.WorkspaceID, s.sceneStore())
	} else {
		ir, err = lowerSceneDefault(ctx, clone, s.sceneVariantRepo(), p.WorkspaceID, s.sceneStore())
	}
	if err != nil {
		return nil, err
	}
	if rerr := s.validateAssetRefs(ctx, p.WorkspaceID, ir); rerr != nil {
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
