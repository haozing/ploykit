package videoapp

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

// Delivery audit R-14: composites inherit their window, components take part
// in slot/layout, and a component swap on a spec-authored project edits the
// spec (the synced-row test lives in the DB lane).

func sealedTwoColumn(t *testing.T) (*ElementRegistry, *LayoutRegistry) {
	t.Helper()
	elements := NewElementRegistry()
	layouts := NewLayoutRegistry()
	require.NoError(t, elements.Register(TwoLineBadgeDefinition{}))
	require.NoError(t, layouts.Register(TwoColumnLayoutDefinition{}))
	elements.Seal()
	layouts.Seal()
	return elements, layouts
}

// rawComponent is a legacy-embed instance (no variant row needed) whose
// native viewport is w×h.
func rawComponent(id string, w, h float64) ComponentInstance {
	return ComponentInstance{
		ID: id, Z: 2, AtFrame: intp(0),
		Raw: &NodeRef{
			ManifestKey:       "video/ws-remediation/nodes/fixture/manifest.json",
			BundleKey:         "video/ws-remediation/nodes/fixture/bundle.json",
			BundleHash:        remediationNodeHash,
			BundleBytesSHA256: remediationNodeHash,
			AtFrame:           intp(0),
			FrameCount:        remediationNodeFrames,
			FPS:               30,
			ViewportW:         w,
			ViewportH:         h,
		},
	}
}

func elementByID(ir *IR, id string) *Element {
	for i := range ir.Elements {
		if ir.Elements[i].ID == id {
			return &ir.Elements[i]
		}
	}
	return nil
}

// TestCompositeInheritsWindow: a badge shown [30, 90) shows both its lines
// there — the window used to be dropped at expansion, so the parts were
// visible for the whole film.
func TestCompositeInheritsWindow(t *testing.T) {
	elements, layouts := sealedTwoColumn(t)
	spec := validSceneSpecWithBadge("two-line-badge", "two-column")
	spec.Elements[0].StartFrame = intp(30)
	spec.Elements[0].EndFrame = intp(90)
	spec.Elements[0].Motion = []ElementAnimation{{ID: "rise", Type: "fadeIn", DurationFrames: 12, AtFrame: intp(30)}}

	ir, err := LowerScene(context.Background(), spec, elements, layouts, nil, "ws", nil)
	require.NoError(t, err)
	require.Len(t, ir.Elements, 2)
	for i := range ir.Elements {
		require.NotNil(t, ir.Elements[i].StartFrame, ir.Elements[i].ID)
		require.NotNil(t, ir.Elements[i].EndFrame, ir.Elements[i].ID)
		require.Equal(t, 30, *ir.Elements[i].StartFrame, ir.Elements[i].ID)
		require.Equal(t, 90, *ir.Elements[i].EndFrame, ir.Elements[i].ID)
		require.Len(t, ir.Elements[i].Animations, 1, "the composite's motion reaches every part")
	}
}

// TestComponentJoinsSlotLayout: an instance with placement.mode joins the
// layout's group. two-column alternates, so the component takes the right
// column: its NATIVE viewport (never re-fitted) is centred on the column
// center and on the instance's Y.
func TestComponentJoinsSlotLayout(t *testing.T) {
	elements, layouts := sealedTwoColumn(t)
	spec := SceneSpec{
		SchemaVersion: SceneSpecSchemaVersion,
		Meta:          Meta{FPS: 30, Width: 1080, Height: 1920, DurationSec: 3},
		Elements: []SceneElement{{
			ID: "title", Type: "text", Role: "title",
			Content:   json.RawMessage(`{"text":"语义标题","fontSize":72}`),
			Placement: PlacementSpec{Mode: "two-column", Y: 200, W: 200, H: 120, Z: 5},
		}},
		Components: []ComponentInstance{{
			ID: "hero", Y: 960,
			Placement: &PlacementSpec{Mode: "two-column"},
			Raw:       rawComponent("hero", 480, 270).Raw,
			AtFrame:   intp(0),
		}},
	}
	ir, err := LowerScene(context.Background(), spec, elements, layouts, nil, "ws", nil)
	require.NoError(t, err)

	title := elementByID(ir, "title")
	require.NotNil(t, title)
	require.Equal(t, 540/2.0-100, title.X, "the first item still takes the left column")

	hero := elementByID(ir, "hero")
	require.NotNil(t, hero, "the layout must not lose the component")
	require.Equal(t, ElementNode, hero.Type)
	require.Equal(t, 810-480/2.0, hero.X, "second item → right column, native width centred on the column center")
	require.Equal(t, 960-270/2.0, hero.Y, "centred on the instance's Y")
	require.Equal(t, 480.0, hero.W, "a layout positions a node, it never re-fits it")
	require.Equal(t, 270.0, hero.H)
}

// cardLikeLayout stands for the builtin card layouts: it renders a whole
// card and returns none of its inputs.
type cardLikeLayout struct{}

func (cardLikeLayout) Ref() string { return "cover-like" }
func (cardLikeLayout) Apply(_ []SceneElement, _ Meta, _ *StyleProfile) ([]SceneElement, error) {
	return []SceneElement{{ID: "tpl_card_title", Type: "text",
		Content: json.RawMessage(`{"text":"card"}`), Placement: PlacementSpec{Mode: "absolute", X: 96, Y: 96, W: 400, H: 100}}}, nil
}

// TestCardLayoutRefusesComponents: a layout with no slots must say so, never
// silently drop the component.
func TestCardLayoutRefusesComponents(t *testing.T) {
	elements := NewElementRegistry()
	layouts := NewLayoutRegistry()
	require.NoError(t, layouts.Register(cardLikeLayout{}))
	elements.Seal()
	layouts.Seal()
	spec := SceneSpec{
		SchemaVersion: SceneSpecSchemaVersion,
		Meta:          Meta{FPS: 30, Width: 1080, Height: 1920, DurationSec: 3},
		Components: []ComponentInstance{{
			ID: "hero", X: 60, Y: 700,
			Placement: &PlacementSpec{Mode: "cover-like"},
			Raw:       rawComponent("hero", 480, 270).Raw,
			AtFrame:   intp(0),
		}},
	}
	_, err := LowerScene(context.Background(), spec, elements, layouts, nil, "ws", nil)
	require.Error(t, err)
	require.Contains(t, err.Error(), "does not place component instances")
	require.Contains(t, err.Error(), "components[0].placement.mode")
}

// TestComponentMustFitItsSlot: a sized slot that cannot hold the variant's
// native viewport is refused by name.
func TestComponentMustFitItsSlot(t *testing.T) {
	elements, layouts := sealedTwoColumn(t)
	spec := SceneSpec{
		SchemaVersion: SceneSpecSchemaVersion,
		Meta:          Meta{FPS: 30, Width: 1080, Height: 1920, DurationSec: 3},
		Components: []ComponentInstance{{
			ID: "hero", X: 100, Y: 700,
			// The author sized the slot explicitly — too small for a 480×270 node.
			Placement: &PlacementSpec{Mode: "two-column", X: 100, Y: 700, W: 200, H: 100},
			Raw:       rawComponent("hero", 480, 270).Raw,
			AtFrame:   intp(0),
		}},
	}
	_, err := LowerScene(context.Background(), spec, elements, layouts, nil, "ws", nil)
	require.Error(t, err)
	require.Contains(t, err.Error(), "does not fit")
	require.Contains(t, err.Error(), "480x270")
}
