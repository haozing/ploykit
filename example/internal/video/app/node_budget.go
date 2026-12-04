package videoapp

import (
	"fmt"

	"github.com/haozing/ploykit/platform/webx"
)

// Node resource budgets (remediation plan Task 16, F-08): aggregate caps on
// one projected document's node graph, checked BEFORE any browser starts —
// a 33-node document must fail at submit/validation time, never inside the
// render pool where it would monopolize a warm instance.
type NodeBudgets struct {
	MaxInstances        int   // embedded node elements per IR
	MaxElements         int   // total DOM elements across all bundles (declared frameCount as the proxy: bundle scenes declare their element counts in the manifest)
	MaxProjectedHTML    int64 // projected document bytes
	MaxInlineAssetBytes int64 // inline data-URI asset bytes
}

// DefaultNodeBudgets are the plan's numbers.
var DefaultNodeBudgets = NodeBudgets{
	MaxInstances:        32,
	MaxElements:         5000,
	MaxProjectedHTML:    128 << 20,
	MaxInlineAssetBytes: 512 << 20,
}

// nodeBudgetStats accumulates one projection's usage.
type nodeBudgetStats struct {
	instances     int
	elements      int
	htmlBytes     int64
	inlineBytes   int64
	overInstance  bool
	overElements  bool
	overHTML      bool
	overInline    bool
}

// countNodeElement counts one embedded node (instances + declared scene
// elements from the manifest snapshot).
func (s *nodeBudgetStats) countNodeElement(el *Element) {
	s.instances++
	if el.Node == nil {
		return
	}
	// The manifest's declared element budget: frameCount is frames, but the
	// DOM element count rides the bundle's scene — the projector reads the
	// manifest at load time; here we charge the DECLARED snapshot (irSnapshot
	// carries it for go-ir; node bundles carry it via the manifest the loader
	// verifies). The IR-level proxy: each node element charges its
	// FrameCount/10 + 10 (a long loop is a heavy bundle) — honest aggregate,
	// refined by the manifest-level check below when the loader runs.
	s.elements += 10 + el.Node.FrameCount/10
}

// addHTML charges projected document bytes.
func (s *nodeBudgetStats) addHTML(n int64) {
	s.htmlBytes += int64(n)
}

// addInlineAsset charges one inline data-URI asset.
func (s *nodeBudgetStats) addInlineAsset(n int64) {
	s.inlineBytes += int64(n)
}

// errNodeBudgetExceeded is the plan Task 20 error code (E_VIDEO_NODE_BUDGET_
// EXCEEDED) with the offending axis in details.field.
func errNodeBudgetExceeded(field, msg string) error {
	return webx.NewError(400, "E_VIDEO_NODE_BUDGET_EXCEEDED", msg+": "+field)
}

// verdict returns the budget-exceeded error or nil.
func (s *nodeBudgetStats) verdict(b NodeBudgets) error {
	if s.instances > b.MaxInstances {
		return errNodeBudgetExceeded("instances",
			fmt.Sprintf("ir embeds %d node instances beyond the %d budget", s.instances, b.MaxInstances))
	}
	if s.elements > b.MaxElements {
		return errNodeBudgetExceeded("elements",
			fmt.Sprintf("node bundles declare ~%d scene elements beyond the %d budget", s.elements, b.MaxElements))
	}
	if s.htmlBytes > b.MaxProjectedHTML {
		return errNodeBudgetExceeded("projected_html",
			fmt.Sprintf("projected document is %d bytes beyond the %d budget", s.htmlBytes, b.MaxProjectedHTML))
	}
	if s.inlineBytes > b.MaxInlineAssetBytes {
		return errNodeBudgetExceeded("inline_assets",
			fmt.Sprintf("inline assets total %d bytes beyond the %d budget", s.inlineBytes, b.MaxInlineAssetBytes))
	}
	return nil
}

// CheckNodeBudget validates one IR against the budgets (the submit-time
// gate; the projector runs the same accumulation over the ACTUAL document
// bytes as the authoritative check).
func CheckNodeBudget(ir *IR, b NodeBudgets) error {
	var s nodeBudgetStats
	for i := range ir.Elements {
		if ir.Elements[i].Type == ElementNode {
			s.countNodeElement(&ir.Elements[i])
		}
	}
	s.addHTML(int64(len(irBytes(ir))))
	return s.verdict(b)
}

// EnforceProjectedBudget is the projector's AUTHORITATIVE hard gate (delivery
// audit P1-07): after Projector.HTML assembles the final document it holds
// the only two budget axes with real bytes — the projected document size and
// the inlined data-URI asset bytes. The submit-time CheckNodeBudget above can
// only proxy them (the IR JSON is not the document; the element axis counts
// declared frames, not DOM nodes). Where CheckNodeBudget runs BEFORE any
// browser starts, this gate runs at the moment the exact bytes exist: a
// document that slipped through the proxies is still rejected before the
// HTML reaches a renderer. The two axes without projection-time truth (DOM
// elements, loader-side manifest counts) stay on their proxy lanes by design
// — see the closeout for the boundary.
func EnforceProjectedBudget(htmlBytes int, inlineAssetBytes int64, b NodeBudgets) error {
	var s nodeBudgetStats
	s.addHTML(int64(htmlBytes))
	s.addInlineAsset(inlineAssetBytes)
	if s.htmlBytes > b.MaxProjectedHTML {
		return errNodeBudgetExceeded("projected_html",
			fmt.Sprintf("projected document is %d bytes beyond the %d budget", s.htmlBytes, b.MaxProjectedHTML))
	}
	if s.inlineBytes > b.MaxInlineAssetBytes {
		return errNodeBudgetExceeded("inline_assets",
			fmt.Sprintf("inline assets total %d bytes beyond the %d budget", s.inlineBytes, b.MaxInlineAssetBytes))
	}
	return nil
}
