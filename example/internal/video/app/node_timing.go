package videoapp

import "fmt"

// resolveNodeWindow derives the single host window for one node element.
//
// Semantics:
//
//	S = atFrame (explicit) or BeatFrame(atBeat)
//	N = node.frameCount
//	E = S + N
//	visible host frames: S <= frame < E  (half-open, unlike ordinary elements)
//
// The node's own start frame is therefore visible; ordinary Element windows
// are `[StartFrame+1, EndFrame]` inclusive and must never be used for nodes.
// Since remediation Task 7, BeatFrame may resolve a moment through another
// node's public event (NodeEventRef) — so S itself can be event-anchored;
// resolveNodeWindowAt threads the chain depth so a cycle fails closed instead
// of looping (maxNodeEventChainDepth).
func resolveNodeWindow(ir *IR, el Element) (NodeWindow, error) {
	return resolveNodeWindowAt(ir, el, 0)
}

func resolveNodeWindowAt(ir *IR, el Element, depth int) (NodeWindow, error) {
	if el.Type != ElementNode {
		return NodeWindow{}, fmt.Errorf("not a node element")
	}
	ref := el.Node
	if ref == nil {
		return NodeWindow{}, fmt.Errorf("node payload is required")
	}
	if ref.FrameCount <= 0 {
		return NodeWindow{}, fmt.Errorf("node.frameCount must be positive")
	}
	if ref.AtFrame != nil && ref.AtBeat != nil {
		return NodeWindow{}, fmt.Errorf("node atFrame and atBeat are mutually exclusive")
	}
	start := 0
	switch {
	case ref.AtFrame != nil:
		start = *ref.AtFrame
	case ref.AtBeat != nil:
		// Delivery audit P1-05: a Tempo-only IR is a legal beat document —
		// resolution goes through beatFrame, which prefers IR.Tempo. The old
		// "ir.Beats == nil" gate rejected Tempo-only node anchors.
		if ir == nil || (ir.Beats == nil && ir.Tempo == nil) {
			return NodeWindow{}, fmt.Errorf("beat anchor used without a beats grid or tempo map")
		}
		frame, err := beatFrame(ir, ref.AtBeat, depth)
		if err != nil {
			return NodeWindow{}, err
		}
		start = frame
	default:
		return NodeWindow{}, fmt.Errorf("exactly one of node atFrame/atBeat is required")
	}
	if start < 0 {
		return NodeWindow{}, fmt.Errorf("node start must be >= 0")
	}
	if start > int(^uint(0)>>1)-ref.FrameCount {
		return NodeWindow{}, fmt.Errorf("node window overflows: start %d + frameCount %d", start, ref.FrameCount)
	}
	return NodeWindow{
		StartFrame:        start,
		EndFrameExclusive: start + ref.FrameCount,
		FrameCount:        ref.FrameCount,
	}, nil
}
