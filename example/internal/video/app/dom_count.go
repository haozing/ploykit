package videoapp

import (
	"encoding/json"
	"unicode"
	"unicode/utf8"
)

// The DOM element count of a projected document (delivery audit R-10).
//
// The budget's element axis used to be charged "10 + FrameCount/10" per node
// element — a duration proxy with no relation to what the browser builds.
// These counters follow the two scripts that DO build the DOM, branch for
// branch: timeline-builder.js buildClipDOM (one node per IR element, its clip
// wrapper, the word/char spans of a text reveal, the effect hosts) and
// node-consumer.js renderArtifact (an <svg> per package, a <g> per scene
// element or instance, what drawElement/drawRelation append, recursing into
// composed children). Text nodes are not counted (they are not elements).
// A change to either script's DOM shape must be mirrored here —
// TestDocumentDOMCount_Fixtures pins the model against hand-counted fixtures.

// documentChromeDOM is the player template's fixed skeleton
// (projector.go playerTemplate): html, head, meta, title, style, body,
// #stage, #canvas, the IR data block and the inline script.
const documentChromeDOM = 10

// irElementsDOM counts the elements buildClipDOM creates for every IR
// element on its own — the node itself, its clip wrapper and the spans a
// text reveal splits into — plus the hosts effects append to #canvas. A node
// element's package interior is NOT part of this: it is only knowable once
// the package is loaded (nodeBundleDOM).
func irElementsDOM(ir *IR) int {
	n := 0
	for i := range ir.Elements {
		n += elementDOM(&ir.Elements[i])
	}
	return n + effectsDOM(ir)
}

// elementDOM is buildClipDOM for one element.
func elementDOM(el *Element) int {
	n := 1
	if el.Type == ElementText && el.TextReveal != nil {
		n += revealSpanCount(el.Text, el.TextReveal.Split == "chars")
	}
	if el.Clip != nil {
		n++ // the .el-clipwrap the element mounts inside
	}
	return n
}

// revealSpanCount mirrors `text.split(/\s+/).filter(w => w.length > 0)`:
// one inline-block span per word, plus one per code point (Array.from) when
// the reveal splits by chars.
func revealSpanCount(text string, byChar bool) int {
	spans := 0
	for _, word := range splitOnJSSpace(text) {
		spans++
		if byChar {
			spans += utf8.RuneCountInString(word)
		}
	}
	return spans
}

// splitOnJSSpace splits on JavaScript's \s (the ECMAScript WhiteSpace and
// LineTerminator sets), which is not identical to Go's strings.Fields: it
// has U+FEFF, U+2028 and U+2029, and lacks U+0085.
func splitOnJSSpace(s string) []string {
	isSpace := func(r rune) bool {
		return unicode.Is(unicode.Zs, r) || r == '\t' || r == '\n' || r == '\v' || r == '\f' || r == '\r' ||
			r == '\uFEFF' || r == '\u2028' || r == '\u2029'
	}
	var out []string
	start := -1
	for i, r := range s {
		if isSpace(r) {
			if start >= 0 {
				out = append(out, s[start:i])
				start = -1
			}
			continue
		}
		if start < 0 {
			start = i
		}
	}
	if start >= 0 {
		out = append(out, s[start:])
	}
	return out
}

// effectsDOM counts the elements the effect loop appends to #canvas: a
// counter hosts itself unless its target is a text element (it then writes
// textContent on the target); a target-less highlight or fade takes a
// full-canvas overlay. One per effect id — the builder reuses the node by id.
// Effects the builder skips (an unresolved word anchor and no atFrame) build
// nothing.
func effectsDOM(ir *IR) int {
	n := 0
	for i := range ir.Effects {
		fx := &ir.Effects[i]
		if fx.AtFrame == nil && fx.ResolvedFrom != nil && fx.ResolvedFrom.Reason == "missing" {
			continue
		}
		switch fx.Type {
		case "counter":
			if elementKind(ir, fx.TargetElementID) != ElementText {
				n++
			}
		case "highlight", "fade":
			if elementKind(ir, fx.TargetElementID) == "" {
				n++
			}
		}
	}
	return n
}

// elementKind is elementKindOf: the IR type of the element with that id, ""
// when no element carries it.
func elementKind(ir *IR, id string) string {
	if id == "" {
		return ""
	}
	for i := range ir.Elements {
		if ir.Elements[i].ID == id {
			return ir.Elements[i].Type
		}
	}
	return ""
}

// --- the node consumer's tree -----------------------------------------------
//
// The artifact envelope keeps scene elements and relations as raw JSON (the
// deeper schema belongs to the browser consumer). The counting DTOs below
// read exactly the fields drawElement / drawRelation branch on; unknown
// fields are ignored.

type nodeCountPoint struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

type nodeCountContent struct {
	Type    string `json:"type"`
	AssetID string `json:"assetId"`
	// Lines nil (absent or null) means drawText's one fallback line; an
	// empty array is truthy in JavaScript and draws nothing.
	Lines  []json.RawMessage `json:"lines"`
	Points []nodeCountPoint  `json:"points"`
	Paths  []struct {
		Points []nodeCountPoint `json:"points"`
	} `json:"paths"`
}

type nodeCountElement struct {
	Kind    string            `json:"kind"`
	Content *nodeCountContent `json:"content"`
}

type nodeCountRelation struct {
	Path struct {
		Points []nodeCountPoint `json:"points"`
	} `json:"path"`
	MarkerEnd string `json:"markerEnd"`
}

// nodeBundleDOM counts the elements renderArtifact creates for one package:
// its <svg>, the page background only a page-owning root may paint, a <g>
// per scene element with what drawElement draws into it, a <g> per scene
// instance plus the composed child rendered inside it, and what
// drawRelation appends. bound is the set of asset ids the host resolved for
// this element (an image with no binding draws nothing). Children are all
// counted: a child joins the DOM once its frameOffset has been reached and
// the count is the document's worst frame.
func nodeBundleDOM(bundle *nodeBundleV9, bound map[string]bool, root bool, background string) (int, error) {
	scene := &bundle.Artifact.Scene
	n := 1 // the <svg>
	if root && background == NodeBackgroundPage && nodeSceneHasBackground(scene.Style.Background) {
		n++
	}
	for _, raw := range scene.Elements {
		var el nodeCountElement
		if err := json.Unmarshal(raw, &el); err != nil {
			return 0, err
		}
		n += sceneElementDOM(&el, bound)
	}
	for i := range scene.Instances {
		n++ // the instance <g>
		if i < len(bundle.Children) {
			child, err := nodeBundleDOM(&bundle.Children[i], bound, false, "")
			if err != nil {
				return 0, err
			}
			n += child
		}
	}
	for _, raw := range scene.Relations {
		var rel nodeCountRelation
		if err := json.Unmarshal(raw, &rel); err != nil {
			return 0, err
		}
		// drawRelation: a path needs two points; the arrow marker is a
		// second path drawn once anything of the line is visible.
		if len(rel.Path.Points) >= 2 {
			n++
			if rel.MarkerEnd == "arrow" {
				n++
			}
		}
	}
	return n, nil
}

// sceneElementDOM is drawElement inside the element's <g>.
func sceneElementDOM(el *nodeCountElement, bound map[string]bool) int {
	n := 1 // the <g>
	c := el.Content
	if c == nil {
		return n + 1 // ellipse or rect
	}
	switch c.Type {
	case "text":
		if c.Lines != nil {
			return n + len(c.Lines)
		}
		return n + 1
	case "image":
		if bound[c.AssetID] {
			return n + 1
		}
		return n
	case "path":
		return n + drawnPaths(c.Points)
	case "shape":
		for _, p := range c.Paths {
			n += drawnPaths(p.Points)
		}
		return n
	}
	return n + 1 // ellipse or rect
}

// drawnPaths is drawPoints: one <path> for a point list that is not empty.
func drawnPaths(points []nodeCountPoint) int {
	if len(points) < 1 {
		return 0
	}
	return 1
}

// nodeSceneHasBackground is the truthiness of artifact.scene.style.background.
func nodeSceneHasBackground(raw json.RawMessage) bool {
	var s string
	if len(raw) == 0 || json.Unmarshal(raw, &s) != nil {
		return false
	}
	return s != ""
}
