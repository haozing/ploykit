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
	MaxElements         int   // DOM elements in the projected document (what the builder and the node consumer create)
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
	instances   int
	elements    int
	htmlBytes   int64
	inlineBytes int64
}

// errNodeBudgetExceeded is the plan Task 20 error code (E_VIDEO_NODE_BUDGET_
// EXCEEDED) with the offending axis in details.field.
func errNodeBudgetExceeded(field, msg string) error {
	return webx.NewError(400, "E_VIDEO_NODE_BUDGET_EXCEEDED", msg+": "+field)
}

// errElementsExceeded is the element axis of the budget family.
func errElementsExceeded(elements int, b NodeBudgets) error {
	return errNodeBudgetExceeded("elements",
		fmt.Sprintf("the document builds %d DOM elements beyond the %d budget", elements, b.MaxElements))
}

// inlineVerdict is nil while the running inline total fits both byte axes,
// else the axis it outgrew first (the document axis before the inline one:
// a document can never hold more inline bytes than its own budget).
func inlineVerdict(inline int64, b NodeBudgets) error {
	if inline <= b.MaxProjectedHTML && inline <= b.MaxInlineAssetBytes {
		return nil
	}
	if inline > b.MaxProjectedHTML {
		return errNodeBudgetExceeded("projected_html",
			fmt.Sprintf("projected document is at least %d bytes beyond the %d budget", inline, b.MaxProjectedHTML))
	}
	return errNodeBudgetExceeded("inline_assets",
		fmt.Sprintf("inline assets total %d bytes beyond the %d budget", inline, b.MaxInlineAssetBytes))
}

// verdict returns the budget-exceeded error or nil.
func (s *nodeBudgetStats) verdict(b NodeBudgets) error {
	if s.instances > b.MaxInstances {
		return errNodeBudgetExceeded("instances",
			fmt.Sprintf("ir embeds %d node instances beyond the %d budget", s.instances, b.MaxInstances))
	}
	if s.elements > b.MaxElements {
		return errElementsExceeded(s.elements, b)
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

// CheckNodeBudget validates one IR against the budgets at write time.
//
// The element axis is a LOWER BOUND here, and an honest one: document
// chrome, every IR element's own DOM and the effect hosts are exact
// (irElementsDOM), while a node element's package interior is not knowable
// before the package is loaded and contributes nothing. It used to be
// charged "10 + FrameCount/10" — a duration proxy that neither measured
// elements nor bounded them (delivery audit R-10). The authoritative count
// is the projector's (EnforceProjectedBudget), which adds the loaded
// packages' scenes before the HTML reaches a renderer.
func CheckNodeBudget(ir *IR, b NodeBudgets) error {
	var s nodeBudgetStats
	s.elements = documentChromeDOM + irElementsDOM(ir)
	for i := range ir.Elements {
		if ir.Elements[i].Type == ElementNode {
			s.instances++
		}
	}
	s.htmlBytes = int64(len(irBytes(ir)))
	return s.verdict(b)
}

// EnforceProjectedBudget is the projector's AUTHORITATIVE hard gate (delivery
// audit P1-07, R-10): it runs on the exact document bytes, the exact inline
// data-URI bytes and the exact DOM element count of the document the two
// scripts build (irElementsDOM + nodeBundleDOM over the loaded packages). A
// document that slipped through every write-time lower bound is still
// rejected here, before the HTML reaches a renderer. The byte axes are also
// checked WHILE the document is assembled (Projector.inlineURL stops reading
// the moment a budget is outgrown); this is the final word.
func EnforceProjectedBudget(htmlBytes int, inlineAssetBytes int64, domElements int, b NodeBudgets) error {
	var s nodeBudgetStats
	s.htmlBytes = int64(htmlBytes)
	s.inlineBytes = inlineAssetBytes
	s.elements = domElements
	return s.verdict(b)
}
