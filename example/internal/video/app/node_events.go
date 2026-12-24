package videoapp

import "fmt"

// Node public events wired into the host beat timeline (remediation plan
// Task 7, F-03). A compiled variant declares PUBLIC events — half-open host
// frame windows [Start, End) inside the node's own timeline (NodeEventWindow,
// component_models.go). The host may anchor beat moments on those windows; a
// moment resolved through NodeEventRef yields S + window.Start or S +
// window.End (S = the node's host window start, resolveNodeWindow), so native
// animations, effects, other nodes, subtitles and audio moments can all ride
// one node's declared choreography.
//
// Fail-closed contract: only PUBLIC windows recorded on the NodeRef are
// addressable — an undeclared (private/internal) name, a missing or non-node
// instance, an invalid boundary, or a window outside the node's own frame
// window is a field-level error, never a silent fallback. Events reach the
// NodeRef only from verified artifact manifests (DescriptorFromManifest) or
// published variant rows (Replace/Restore); hand-written maps are rejected at
// load time (NodePackageLoader.Load) and at replace time (ComponentService).
type EventBoundary string

const (
	EventStart EventBoundary = "start"
	EventEnd   EventBoundary = "end"
)

// Valid reports whether b is one of the two legal boundaries.
func (b EventBoundary) Valid() bool { return b == EventStart || b == EventEnd }

// NodeEventRef points at one public event boundary of one embedded node
// element on THIS composition's timeline (ElementID is an ir.Elements id, not
// a node-internal id — node-internal ids are not host-addressable).
type NodeEventRef struct {
	ElementID string        `json:"elementId"`
	Name      string        `json:"name"` // enter, complete, step.one, reveal.answer...
	Boundary  EventBoundary `json:"boundary"`
}

// maxNodeEventChainDepth bounds how many node windows one resolution may hop
// through: node A's event moment can anchor node B, whose own event moment can
// anchor node C... A cycle (or an absurd chain) must fail closed, not loop.
const maxNodeEventChainDepth = 8

// ResolveNodeEvent resolves one event reference to an absolute host frame:
// S (the node's window start) + window.Start (EventStart) or window.End
// (EventEnd). It is the SINGLE source of node-event frame math — BeatFrame's
// moment leg, Validate's write gate and every consumer read through it.
func ResolveNodeEvent(ir *IR, ref NodeEventRef) (int, error) {
	return resolveNodeEvent(ir, ref, 0)
}

// resolveNodeEvent carries the chain depth (see maxNodeEventChainDepth).
func resolveNodeEvent(ir *IR, ref NodeEventRef, depth int) (int, error) {
	if ref.ElementID == "" {
		return 0, fmt.Errorf("nodeEvent.elementId is required")
	}
	if ref.Name == "" {
		return 0, fmt.Errorf("nodeEvent.name is required")
	}
	if !ref.Boundary.Valid() {
		return 0, fmt.Errorf("nodeEvent.boundary %q must be %q or %q",
			ref.Boundary, EventStart, EventEnd)
	}
	if depth > maxNodeEventChainDepth {
		return 0, fmt.Errorf("node event chain through %q exceeds %d hops (event moments must not cycle)",
			ref.ElementID, maxNodeEventChainDepth)
	}
	if ir == nil {
		return 0, fmt.Errorf("node event %q used without an IR", ref.Name)
	}
	var el *Element
	for i := range ir.Elements {
		if ir.Elements[i].ID == ref.ElementID {
			el = &ir.Elements[i]
			break
		}
	}
	if el == nil {
		return 0, fmt.Errorf("nodeEvent.elementId %q: no element with this id on the timeline", ref.ElementID)
	}
	if el.Type != ElementNode || el.Node == nil {
		return 0, fmt.Errorf("element %q is not a node element; public events only exist on embedded node components", ref.ElementID)
	}
	window, err := resolveNodeWindowAt(ir, *el, depth+1)
	if err != nil {
		return 0, err
	}
	w, ok := el.Node.Events[ref.Name]
	if !ok {
		return 0, fmt.Errorf("node element %q does not declare public event %q (undeclared/private internal events are not addressable)",
			ref.ElementID, ref.Name)
	}
	if w.Start < 0 || w.End < w.Start || w.End > window.FrameCount {
		return 0, fmt.Errorf("event %q window [%d,%d) exceeds the node frame window [0,%d)",
			ref.Name, w.Start, w.End, window.FrameCount)
	}
	if ref.Boundary == EventStart {
		return window.StartFrame + w.Start, nil
	}
	return window.StartFrame + w.End, nil
}

// nodeEventsFromManifest converts a v9 manifest's public event windows into
// the host NodeEventWindow shape (the single conversion between the two
// representations — no arithmetic, plain field copy).
func nodeEventsFromManifest(events map[string]nodeWindowV9) map[string]NodeEventWindow {
	out := make(map[string]NodeEventWindow, len(events))
	for name, w := range events {
		out[name] = NodeEventWindow{Start: w.Start, End: w.End}
	}
	return out
}

// nodeEventsMatchManifest reports whether a NodeRef's recorded event snapshot
// equals the manifest's public events (nil and empty both mean "none"). This
// is the anti-forgery check: events reach a NodeRef only as a whole snapshot
// derived from verified artifact truth, so a hand-edited document that names
// windows the artifact does not declare is rejected at load/replace time.
func nodeEventsMatchManifest(events map[string]NodeEventWindow, manifest map[string]nodeWindowV9) bool {
	if len(events) != len(manifest) {
		return false
	}
	for name, w := range events {
		mw, ok := manifest[name]
		if !ok || mw.Start != w.Start || mw.End != w.End {
			return false
		}
	}
	return true
}
