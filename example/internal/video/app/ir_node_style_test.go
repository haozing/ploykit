package videoapp

// Task 0.4 (stage 0, gap 1): node elements must pass the SAME element-level
// gates as every other kind. validateElement used to `return
// validateNodeRef(...)` early for type=node, so transformOrigin /
// mixBlendMode / opacity / clip were rejected on a shape and silently
// accepted on a node (probe_host_invariant_gaps_test: 3/3 accepted before the
// fix). These tests pin the parity and the still-node-specific rejections.

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// styleParityCase is one invalid shared-style value applied identically to a
// node and a shape element.
type styleParityCase struct {
	name  string
	field string // substring expected in the error
	apply func(*Element)
}

func styleParityCases() []styleParityCase {
	return []styleParityCase{
		{
			name:  "transformOrigin free text",
			field: "transformOrigin",
			apply: func(el *Element) { el.TransformOrigin = "not a percentage!!" },
		},
		{
			name:  "mixBlendMode unknown keyword",
			field: "mixBlendMode",
			apply: func(el *Element) { el.MixBlendMode = "screen-and-more" },
		},
		{
			name:  "opacity out of range",
			field: "opacity",
			apply: func(el *Element) { el.Opacity = 7 },
		},
		{
			name:  "clip radius past min(w,h)/2",
			field: "clip.radius",
			apply: func(el *Element) { el.Clip = &Clip{X: 0, Y: 0, W: 100, H: 100, Radius: 60} },
		},
		{
			name:  "strokeColor without strokeWidth",
			field: "strokeColor",
			apply: func(el *Element) { el.StrokeColor = "#ffffff" },
		},
		{
			name:  "textGradient on a non-text element",
			field: "textGradient",
			apply: func(el *Element) {
				el.TextGradient = &Gradient{Type: "linear", Stops: []GradientStop{
					{Offset: 0, Color: "#ffffff"},
					{Offset: 1, Color: "#000000"},
				}}
			},
		},
	}
}

func TestValidate_NodeElementSharesStyleGates(t *testing.T) {
	for _, tc := range styleParityCases() {
		t.Run(tc.name, func(t *testing.T) {
			// Node element: native viewport 960x540 (validNodeElement).
			nodeIR := nodeTestIR()
			nodeEl := validNodeElement(0)
			tc.apply(&nodeEl)
			nodeIR.Elements = []Element{nodeEl}
			nodeErr := Validate(nodeIR)

			// Shape element with the same geometry and the same invalid value.
			shapeIR := nodeTestIR()
			shapeEl := Element{ID: "target", Type: ElementShape, X: 0, Y: 0, W: 960, H: 540}
			tc.apply(&shapeEl)
			shapeIR.Elements = []Element{shapeEl}
			shapeErr := Validate(shapeIR)

			require.Error(t, shapeErr, "shape must reject the invalid value")
			require.Error(t, nodeErr, "node must reject the same invalid value (no node exemption)")
			assert.Contains(t, shapeErr.Error(), tc.field)
			assert.Contains(t, nodeErr.Error(), tc.field)
			t.Logf("node: REJECTED (%v) | shape: REJECTED (%v)", nodeErr, shapeErr)
		})
	}
}

func TestValidate_NodeElementAcceptsValidSharedStyle(t *testing.T) {
	ir := nodeTestIR()
	el := validNodeElement(0)
	el.TransformOrigin = "top left"
	el.MixBlendMode = "screen"
	el.Opacity = 0.5
	el.Clip = &Clip{X: 10, Y: 10, W: 320, H: 180, Radius: 20}
	ir.Elements = []Element{el}
	require.NoError(t, Validate(ir), "legal public style values stay legal on a node")
}

// The node-specific gates must still fire (the fallthrough must not have
// widened node's surface): host time windows and host animations remain
// rejected, and the node FPS must still match the effective render FPS.
func TestValidate_NodeElementStillRejectsHostTimeAndMotion(t *testing.T) {
	withNode := func(mutate func(*Element)) error {
		ir := nodeTestIR()
		el := validNodeElement(0)
		mutate(&el)
		ir.Elements = []Element{el}
		return Validate(ir)
	}

	err := withNode(func(el *Element) { el.StartFrame = intp(1); el.EndFrame = intp(2) })
	require.Error(t, err)
	assert.Contains(t, err.Error(), "must not set startFrame/endFrame")

	err = withNode(func(el *Element) {
		el.Animations = []ElementAnimation{{ID: "a", Type: "fadeIn", DurationFrames: 10}}
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no host animations")

	err = withNode(func(el *Element) { el.W, el.H = 480, 270 })
	require.Error(t, err)
	assert.Contains(t, err.Error(), "native viewport")

	err = withNode(func(el *Element) { el.Node.FPS = 24 })
	require.Error(t, err)
	assert.Contains(t, err.Error(), "effective render FPS")
}
