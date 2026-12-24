package videoapp

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/haozing/ploykit/platform/storagex"
)

// Element/Layout registries (remediation plan Task 11): the extension points
// that make adding a native element kind or a layout a REGISTRATION instead
// of a core-switch edit. Content / Placement / Style / Motion stay four
// orthogonal inputs; LowerScene is the only place they synthesize into the
// flat IR, in the pinned order:
//
//	content validation → layout → style → motion → component variants → IR Validate
//
// The registries are constructed at the composition root and SEALED — no
// runtime implicit discovery (the audit's governance rule). Go native
// elements remain image|text|shape|node; "advanced" elements are registered
// ElementDefinitions that LOWER into compositions of those four.
//
// Package boundary: app cannot import template/scriptgen (they depend on app
// for types), so the builtin layout definitions live in the template package
// and the composition root registers them.

// ElementDefinition is one registered composite element kind. Ref doubles as
// the SceneElement.Type for specs authored against it; Lower expands the
// content into native (image|text|shape) elements.
type ElementDefinition interface {
	Ref() string
	Validate(content json.RawMessage) error
	Lower(content json.RawMessage, placement PlacementSpec) ([]Element, error)
}

// LayoutDefinition positions a group of same-mode scene elements. Mode is
// PlacementSpec.Mode; "" / "absolute" bypasses layouts entirely (T10
// behavior). The style parameter carries the author style so definitions can
// resolve native tokens (the builtin six read Style.Name as the native theme
// key — plan §Task 9's explicit-mapping philosophy applied to layouts).
type LayoutDefinition interface {
	Ref() string
	Apply(elements []SceneElement, canvas Meta, style *StyleProfile) ([]SceneElement, error)
}

// ElementRegistry is the ordered, sealed element-definition set.
type ElementRegistry struct {
	defs   map[string]ElementDefinition
	order  []string
	sealed bool
}

func NewElementRegistry() *ElementRegistry {
	return &ElementRegistry{defs: map[string]ElementDefinition{}}
}

func (r *ElementRegistry) Register(def ElementDefinition) error {
	if r.sealed {
		return fmt.Errorf("element registry sealed; %q cannot register", def.Ref())
	}
	if _, dup := r.defs[def.Ref()]; dup {
		return fmt.Errorf("element definition %q registered twice", def.Ref())
	}
	r.defs[def.Ref()] = def
	r.order = append(r.order, def.Ref())
	return nil
}

func (r *ElementRegistry) Seal() { r.sealed = true }

func (r *ElementRegistry) Get(ref string) (ElementDefinition, bool) {
	def, ok := r.defs[ref]
	return def, ok
}

func (r *ElementRegistry) Refs() []string {
	out := append([]string(nil), r.order...)
	sort.Strings(out)
	return out
}

// LayoutRegistry is the ordered, sealed layout-definition set.
type LayoutRegistry struct {
	defs   map[string]LayoutDefinition
	order  []string
	sealed bool
}

func NewLayoutRegistry() *LayoutRegistry {
	return &LayoutRegistry{defs: map[string]LayoutDefinition{}}
}

func (r *LayoutRegistry) Register(def LayoutDefinition) error {
	if r.sealed {
		return fmt.Errorf("layout registry sealed; %q cannot register", def.Ref())
	}
	if _, dup := r.defs[def.Ref()]; dup {
		return fmt.Errorf("layout definition %q registered twice", def.Ref())
	}
	r.defs[def.Ref()] = def
	r.order = append(r.order, def.Ref())
	return nil
}

func (r *LayoutRegistry) Seal() { r.sealed = true }

func (r *LayoutRegistry) Get(ref string) (LayoutDefinition, bool) {
	def, ok := r.defs[ref]
	return def, ok
}

func (r *LayoutRegistry) Refs() []string {
	out := append([]string(nil), r.order...)
	sort.Strings(out)
	return out
}

// LowerScene is the registry-driven lowering (Task 11): it replaces T10's
// lowerSceneDefault as RecomposeScene's lowering entry while keeping the
// output contract (scene_spec_test.go's recompose tests are the regression
// guard). Absolute/native-only specs lower exactly as before.
func LowerScene(ctx context.Context, spec SceneSpec, elements *ElementRegistry,
	layouts *LayoutRegistry, variants SourceRepository, ws string, store storagex.Store) (*IR, error) {
	return LowerSceneOpts(ctx, spec, elements, layouts, variants, ws, store, lowerOptions{})
}

// LowerSceneOpts is LowerScene with the lowering's injected dependencies
// (the motion registry the service wires).
func LowerSceneOpts(ctx context.Context, spec SceneSpec, elements *ElementRegistry,
	layouts *LayoutRegistry, variants SourceRepository, ws string, store storagex.Store, opts lowerOptions) (*IR, error) {
	clone, err := spec.Clone()
	if err != nil {
		return nil, irInvalid(&ValidationError{Field: "scene", Msg: err.Error()})
	}
	clone.SourceHash = spec.SourceHash

	// 1) content validation — registered composite kinds validate through
	// their definitions; builtin kinds through the shared bag decode.
	// 2) layout — same-mode groups go through their LayoutDefinition, which
	// computes geometry (the mode/slot author inputs are honored here).
	if err := validateSceneContents(&clone, elements); err != nil {
		return nil, err
	}
	laid, err := applySceneLayouts(&clone, layouts)
	if err != nil {
		return nil, err
	}
	clone.Elements = laid

	// 3-6) style → motion (passthrough fields already on the elements) →
	// component variants → IR Validate: the T10 lowering does these; the
	// registry path shares it so both entry points stay behaviorally equal.
	// Registered composite kinds expand here (stage 1.5): their definitions
	// lower into native elements, each rebagged as an absolute SceneElement
	// (lowerSceneDefault consumes author-level elements).
	expanded := make([]SceneElement, 0, len(clone.Elements))
	for i := range clone.Elements {
		se := clone.Elements[i]
		if isBuiltinElementType(se.Type) {
			expanded = append(expanded, se)
			continue
		}
		def, _ := elements.Get(se.Type)
		els, lerr := def.Lower(se.Content, se.Placement)
		if lerr != nil {
			return nil, &ValidationError{Field: fmt.Sprintf("elements[%d]", i), Msg: lerr.Error()}
		}
		for j := range els {
			el := &els[j]
			id := se.ID
			if j > 0 {
				id = fmt.Sprintf("%s-%d", se.ID, j+1)
			}
			bag, berr := elementContentBag(el)
			if berr != nil {
				return nil, &ValidationError{Field: fmt.Sprintf("elements[%d]", i), Msg: berr.Error()}
			}
			// Every part of a composite inherits the composite's window and
			// motion: a badge that shows [30, 90) shows both its lines there
			// (delivery audit R-14 — the window used to be dropped, so the
			// parts were visible for the whole film).
			expanded = append(expanded, SceneElement{
				ID:         id,
				Type:       el.Type,
				Role:       el.Role,
				Content:    bag,
				Placement:  PlacementSpec{Mode: "absolute", X: el.X, Y: el.Y, W: el.W, H: el.H, Z: el.Z},
				StartFrame: se.StartFrame,
				EndFrame:   se.EndFrame,
				Motion:     se.Motion,
			})
		}
	}
	clone.Elements = expanded
	return lowerScene(ctx, clone, variants, ws, store, opts)
}

// isBuiltinElementType reports whether the kind lowers through the native
// bag path (vs a registered ElementDefinition).
func isBuiltinElementType(t string) bool { return validElementTypes[t] }

// validateSceneContents runs the content-validation stage. Registered
// composite kinds (not in the builtin set) must have a definition; builtin
// kinds pass (their validation is IR Validate's, at the end of the chain).
func validateSceneContents(spec *SceneSpec, elements *ElementRegistry) error {
	for i := range spec.Elements {
		se := &spec.Elements[i]
		if isBuiltinElementType(se.Type) {
			continue
		}
		if elements == nil {
			return &ValidationError{Field: fmt.Sprintf("elements[%d].type", i),
				Msg: fmt.Sprintf("element kind %q is not registered (no element registry wired)", se.Type)}
		}
		def, ok := elements.Get(se.Type)
		if !ok {
			return &ValidationError{Field: fmt.Sprintf("elements[%d].type", i),
				Msg: fmt.Sprintf("element kind %q is not registered (registered: %v)", se.Type, elements.Refs())}
		}
		if err := def.Validate(se.Content); err != nil {
			return &ValidationError{Field: fmt.Sprintf("elements[%d].content", i), Msg: err.Error()}
		}
	}
	return nil
}

// applySceneLayouts groups elements AND component instances by
// Placement.Mode and hands each non-absolute group to its LayoutDefinition.
// Group order follows first appearance (deterministic output ordering);
// within a group the elements keep their spec order and the component
// instances follow in theirs.
//
// Components take part as proxies (delivery audit R-14: they used to be
// invisible to layouts, so an author still had to hand-place every embed).
// A layout that returns a proxy places that instance: the returned placement
// is the SLOT BOX, stored back on the instance; the lowering then centres the
// variant's native viewport in it (a layout never re-fits a node). A layout
// that drops a proxy — the builtin card layouts render whole cards and have
// no slots — is refused by name instead of silently losing the component.
func applySceneLayouts(spec *SceneSpec, layouts *LayoutRegistry) ([]SceneElement, error) {
	modeOrder := []string{}
	groups := map[string][]SceneElement{}
	proxies := map[string]int{} // proxy id → index into spec.Components
	kept := []SceneElement{}
	for i := range spec.Elements {
		se := spec.Elements[i]
		mode := se.Placement.Mode
		if mode == "" || mode == "absolute" {
			kept = append(kept, se)
			continue
		}
		if _, seen := groups[mode]; !seen {
			modeOrder = append(modeOrder, mode)
		}
		groups[mode] = append(groups[mode], se)
	}
	for i := range spec.Components {
		ci := spec.Components[i]
		if ci.Placement == nil || ci.Placement.Mode == "" || ci.Placement.Mode == "absolute" {
			continue
		}
		mode := ci.Placement.Mode
		if _, seen := groups[mode]; !seen {
			modeOrder = append(modeOrder, mode)
		}
		// The instance's own X/Y anchor the slot: a layout that only picks a
		// column centres the native viewport on them; one that sizes the slot
		// replaces them (the lowering centres in what came back).
		slot := *ci.Placement
		if slot.X == 0 && slot.Y == 0 {
			slot.X, slot.Y = ci.X, ci.Y
		}
		if slot.Z == 0 {
			slot.Z = ci.Z
		}
		groups[mode] = append(groups[mode], SceneElement{ID: ci.ID, Type: ElementNode, Placement: slot})
		proxies[ci.ID] = i
	}
	out := kept
	for _, mode := range modeOrder {
		group := groups[mode]
		if layouts == nil {
			return nil, &ValidationError{Field: "elements.placement.mode",
				Msg: fmt.Sprintf("layout %q requested but no layout registry is wired", mode)}
		}
		def, ok := layouts.Get(mode)
		if !ok {
			return nil, &ValidationError{Field: "elements.placement.mode",
				Msg: fmt.Sprintf("layout %q is not registered (registered: %v)", mode, layouts.Refs())}
		}
		laid, err := def.Apply(group, spec.Meta, spec.Style)
		if err != nil {
			return nil, &ValidationError{Field: "elements.placement.mode", Msg: fmt.Sprintf("layout %q: %v", mode, err)}
		}
		laidByID := make(map[string]PlacementSpec, len(laid))
		for _, l := range laid {
			laidByID[l.ID] = l.Placement
		}
		placed := make([]SceneElement, 0, len(laid))
		for _, l := range laid {
			idx, isProxy := proxies[l.ID]
			if !isProxy {
				placed = append(placed, l)
				continue
			}
			*spec.Components[idx].Placement = l.Placement
		}
		for _, g := range group {
			if idx, isProxy := proxies[g.ID]; isProxy {
				if _, cameBack := laidByID[g.ID]; !cameBack {
					return nil, &ValidationError{Field: fmt.Sprintf("components[%d].placement.mode", idx),
						Msg: fmt.Sprintf("layout %q does not place component instances (it renders a whole card with no slots); give the component an absolute placement or a slot layout", mode)}
				}
			}
		}
		laid = placed
		// Layout tokens as the generic layout input (delivery audit P1-06):
		// StyleProfile.Layout.SafeMargin constrains the LAYOUT-COMPUTED
		// geometry — machine-derived placement must honor the author's safe
		// band. Author-explicit absolute placement (mode "" / "absolute") is
		// not gated here: explicit author coordinates win, the same override
		// rule ApplyNativeStyle pins for style tokens.
		if err := checkSafeMarginConstraint(&spec.Meta, spec.Style, mode, laid); err != nil {
			return nil, err
		}
		out = append(out, laid...)
	}
	spec.Elements = out
	return spec.Elements, nil
}

// ---- builtin extension examples (Task 11 Step 2) ---------------------------

// TwoLineBadgeDefinition is the element-extension example: a two-line pill
// badge that lowers into one shape + two text elements — NO core switch
// change anywhere (this file is the only place it exists).
type TwoLineBadgeDefinition struct{}

func (TwoLineBadgeDefinition) Ref() string { return "two-line-badge" }

type twoLineBadgeContent struct {
	Line1 string `json:"line1"`
	Line2 string `json:"line2"`
	Color string `json:"color,omitempty"`
}

func (TwoLineBadgeDefinition) Validate(content json.RawMessage) error {
	var c twoLineBadgeContent
	if err := json.Unmarshal(content, &c); err != nil {
		return err
	}
	if c.Line1 == "" || c.Line2 == "" {
		return fmt.Errorf("line1 and line2 are required")
	}
	return nil
}

func (TwoLineBadgeDefinition) Lower(content json.RawMessage, placement PlacementSpec) ([]Element, error) {
	var c twoLineBadgeContent
	if err := json.Unmarshal(content, &c); err != nil {
		return nil, err
	}
	color := c.Color
	if color == "" {
		color = "#FFFFFF"
	}
	// Two native text lines (plan Task 11's parity expectation: two elements,
	// the first carrying the title role). The pill chrome is the AUTHOR's
	// separate background element — composition, not inheritance.
	return []Element{
		{Type: "text", Text: c.Line1, Color: color, FontSize: 44,
			X: placement.X, Y: placement.Y, W: placement.W, H: placement.H / 2, Z: placement.Z, Role: "title"},
		{Type: "text", Text: c.Line2, Color: color, FontSize: 30,
			X: placement.X, Y: placement.Y + placement.H/2, W: placement.W, H: placement.H / 2, Z: placement.Z, Role: "label"},
	}, nil
}

// TwoColumnLayoutDefinition is the layout-extension example: alternate the
// group's elements into left/right column halves (background-role elements
// keep their own geometry). It CONSUMES the Layout tokens (delivery audit
// P1-06): a SafeMargin token widens the columns' inner gutter so computed
// column centers keep the safe band, and Gap inserts between the halves —
// machine-derived placement honoring the author's spatial tokens, the same
// channel the placement constraint below enforces. Again: zero core-switch
// edits.
type TwoColumnLayoutDefinition struct{}

func (TwoColumnLayoutDefinition) Ref() string { return "two-column" }

func (TwoColumnLayoutDefinition) Apply(elements []SceneElement, canvas Meta, style *StyleProfile) ([]SceneElement, error) {
	safe := 0.0
	gap := 0.0
	if style != nil {
		safe = style.Layout.SafeMargin
		gap = style.Layout.Gap
	}
	clamp := func(v, quarter float64) float64 {
		if quarter > 0 && v > quarter {
			return quarter
		}
		return v
	}
	safe = clamp(safe, float64(canvas.Width)/4)
	gap = clamp(gap, float64(canvas.Width)/4)
	out := make([]SceneElement, len(elements))
	column := 0
	for i := range elements {
		se := elements[i]
		if se.Role == "background" {
			out[i] = se
			continue
		}
		halfW := float64(canvas.Width) / 2
		if column%2 == 0 {
			// Left column: centered in [safe, halfW-gap]; wide elements clamp
			// inside so a full-width element still keeps the safe band.
			lo, hi := safe, halfW-gap
			x := (lo+hi)/2 - se.Placement.W/2
			if x < lo {
				x = lo
			}
			se.Placement.X = x
		} else {
			lo, hi := halfW+gap, float64(canvas.Width)-safe
			x := (lo+hi)/2 - se.Placement.W/2
			if x+se.Placement.W > hi {
				x = hi - se.Placement.W
			}
			se.Placement.X = x
		}
		out[i] = se
		column++
	}
	return out, nil
}
