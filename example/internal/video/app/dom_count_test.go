package videoapp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"strings"
	"testing"

	"github.com/haozing/ploykit/platform/storagex"
	"github.com/haozing/ploykit/platform/webx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Delivery audit R-10 (2026-12-05): the element budget is the DOM the two
// scripts really build, counted branch for branch — not "10 + FrameCount/10"
// per node. These tests pin the model against hand-counted fixtures and, for
// the word/char split, against the JavaScript engine itself.

// --- the builder's own DOM ---------------------------------------------------

func TestRevealSpanCount_HandCounted(t *testing.T) {
	cases := []struct {
		text   string
		byChar bool
		want   int
	}{
		{"", false, 0},
		{"   ", false, 0},
		{"one two three", false, 3},
		{"one two three", true, 3 + 3 + 3 + 5},
		{"你好 世界", false, 2},
		{"你好　世界", false, 2},       // U+3000 IDEOGRAPHIC SPACE is JavaScript \s
		{"a\u0085b", false, 1},    // U+0085 NEL is NOT JavaScript \s (Go's strings.Fields would split here)
		{"a\uFEFFb", false, 2},    // U+FEFF is JavaScript \s
		{"a\u2028b", false, 2},    // LINE SEPARATOR is JavaScript \s
		{"😀 ok", true, 2 + 1 + 2}, // Array.from counts code points
	}
	for _, c := range cases {
		assert.Equal(t, c.want, revealSpanCount(c.text, c.byChar), "text=%q byChar=%v", c.text, c.byChar)
	}
}

// TestRevealSpanCount_MatchesJavaScript runs the builder's own expression in
// the real engine for the table above, so the Go count is pinned to
// timeline-builder.js's split — not to a reading of the ECMAScript spec.
func TestRevealSpanCount_MatchesJavaScript(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node binary not available")
	}
	script := `
const cases = JSON.parse(require('fs').readFileSync(0, 'utf8'));
const out = cases.map(([text, byChar]) => {
  const words = String(text || '').split(/\s+/).filter((w) => w.length > 0);
  let spans = 0;
  words.forEach((w) => { spans += 1; if (byChar) spans += Array.from(w).length; });
  return spans;
});
process.stdout.write(JSON.stringify(out));`
	table := [][2]any{
		{"", false}, {"   ", false}, {"one two three", false}, {"one two three", true},
		{"你好 世界", false}, {"你好\u3000世界", false}, {"a\u0085b", false},
		{"a\ufeffb", false}, {"a\u2028b", false}, {"😀 ok", true},
	}
	want := []int{0, 0, 3, 3 + 3 + 3 + 5, 2, 2, 1, 2, 2, 2 + 1 + 2}
	raw, err := json.Marshal(table)
	require.NoError(t, err)
	cmd := exec.Command(node, "-e", script)
	cmd.Stdin = strings.NewReader(string(raw))
	out, err := cmd.Output()
	require.NoError(t, err, "javascript split harness failed")
	var got []int
	require.NoError(t, json.Unmarshal(out, &got))
	require.Len(t, got, len(want))
	for i := range want {
		require.Equal(t, want[i], got[i], "javascript disagrees with the hand count for %q (byChar=%v)", table[i][0], table[i][1])
		assert.Equal(t, want[i], revealSpanCount(table[i][0].(string), table[i][1].(bool)), "go count for %q", table[i][0])
	}
}

func TestIRElementsDOM_HandCounted(t *testing.T) {
	ir := validIR()
	ir.Elements = []Element{
		// 1
		{ID: "a", Type: ElementText, Text: "one two"},
		// 1 + 2 word spans
		{ID: "b", Type: ElementText, Text: "one two", TextReveal: &TextReveal{Style: "rise"}},
		// 1 + the clip wrapper
		{ID: "c", Type: ElementShape, Clip: &Clip{X: 1, Y: 1, W: 10, H: 10}},
		// 1
		{ID: "d", Type: ElementImage, Src: "video/ws-1/assets/a.png"},
		// the node element's own mount div; its package interior is the projector's to count
		{ID: "e", Type: ElementNode, Node: &NodeRef{}},
	}
	ir.Effects = []Effect{
		{ID: "fx1", Type: "counter", AtFrame: intp(0)},                                 // self-hosted div
		{ID: "fx2", Type: "counter", AtFrame: intp(0), TargetElementID: "a"},           // text target hosts it: nothing
		{ID: "fx3", Type: "counter", AtFrame: intp(0), TargetElementID: "d"},           // non-text target: self-hosted div
		{ID: "fx4", Type: "highlight", AtFrame: intp(0)},                               // canvas overlay
		{ID: "fx5", Type: "highlight", AtFrame: intp(0), TargetElementID: "d"},         // element target: nothing
		{ID: "fx6", Type: "fade", AtFrame: intp(0)},                                    // canvas overlay
		{ID: "fx7", Type: "pulse", AtFrame: intp(0)},                                   // #canvas scope: nothing
		{ID: "fx8", Type: "highlight", ResolvedFrom: &ResolvedFrom{Reason: "missing"}}, // skipped by the builder
		{ID: "fx9", Type: "counter", TargetElementID: "ghost"},                         // target not on canvas: self-hosted div
	}
	// elements 1 + 3 + 2 + 1 + 1 = 8; effects 1 + 0 + 1 + 1 + 0 + 1 + 0 + 0 + 1 = 5
	require.Equal(t, 8+5, irElementsDOM(ir))
	require.Equal(t, documentChromeDOM+8+5, documentChromeDOM+irElementsDOM(ir))
}

// --- the node consumer's tree ------------------------------------------------

// countBundle decodes one artifact JSON document into a bundle (the fields
// the counter reads; everything else is irrelevant here).
func countBundle(t *testing.T, artifact string, children ...*nodeBundleV9) *nodeBundleV9 {
	t.Helper()
	var b nodeBundleV9
	// The envelope is {"artifact": …, "children": […]}; the fixture text is the artifact.
	require.NoError(t, json.Unmarshal([]byte(`{"artifact":`+artifact+`}`), &b))
	for _, c := range children {
		cb := *c
		b.Children = append(b.Children, cb)
	}
	return &b
}

const countChildArtifact = `{"scene":{"viewport":{"width":50,"height":50},"style":{"background":"#333"},
	"elements":[{"id":"c1","kind":"rect"},{"id":"c2","content":{"type":"image","assetId":"logo"}}]}}`

func TestNodeBundleDOM_HandCounted(t *testing.T) {
	root := countBundle(t, `{"scene":{"viewport":{"width":100,"height":100},"style":{"background":"#111"},
		"elements":[
			{"id":"e1","content":{"type":"text"}},
			{"id":"e2","content":{"type":"text","lines":[{"text":"a"},{"text":"b"},{"text":"c"}]}},
			{"id":"e3","content":{"type":"text","lines":[]}},
			{"id":"e4","content":{"type":"text","lines":null}},
			{"id":"e5","content":{"type":"image","assetId":"logo"}},
			{"id":"e6","content":{"type":"path","points":[]}},
			{"id":"e7","content":{"type":"path","points":[{"x":0,"y":0}]}},
			{"id":"e8","content":{"type":"shape","paths":[{"points":[{"x":0,"y":0}]},{"points":[]},{"points":[{"x":0,"y":0}]}]}},
			{"id":"e9","kind":"ellipse"},
			{"id":"e10","kind":"ellipse","content":{"type":"something-new"}},
			{"id":"e11"}
		],
		"relations":[
			{"id":"r1","path":{"points":[{"x":0,"y":0}]}},
			{"id":"r2","path":{"points":[{"x":0,"y":0},{"x":1,"y":1}]}},
			{"id":"r3","path":{"points":[{"x":0,"y":0},{"x":1,"y":1}]},"markerEnd":"arrow"}
		],
		"instances":[
			{"id":"i1","frame":{"x":0,"y":0,"width":10,"height":10},"frameOffset":0},
			{"id":"i2","frame":{"x":0,"y":0,"width":10,"height":10},"frameOffset":10}
		]}}`,
		countBundle(t, countChildArtifact))

	bound := map[string]bool{"logo": true}
	// svg 1 + page background 1 (a page-owning root with a background)
	// elements: 2 + 4 + 1 + 2 + 2 + 1 + 2 + 3 + 2 + 2 + 2 = 23
	// relations: 0 + 1 + 2 = 3
	// instances: (g 1 + child) + g 1 — the child is svg 1 + (g+rect 2) + (g+image 2) = 5 and never paints a page background
	n, err := nodeBundleDOM(root, bound, true, NodeBackgroundPage)
	require.NoError(t, err)
	require.Equal(t, 1+1+23+3+1+5+1, n)

	// An image nobody bound draws nothing.
	n, err = nodeBundleDOM(root, map[string]bool{}, true, NodeBackgroundPage)
	require.NoError(t, err)
	require.Equal(t, 1+1+22+3+1+4+1, n, "the bound child image and the root's bound image each drop one node")

	// The page background is painted only by a page-owning root.
	n, err = nodeBundleDOM(root, bound, true, NodeBackgroundTransparent)
	require.NoError(t, err)
	require.Equal(t, 1+23+3+1+5+1, n)
	n, err = nodeBundleDOM(root, bound, false, NodeBackgroundPage)
	require.NoError(t, err)
	require.Equal(t, 1+23+3+1+5+1, n, "a nested package is a layer and never owns the page")
}

// TestNodeBundleDOM_RealFixture: the counter runs on the shipped fixture
// package and accounts for every element its scene declares.
func TestNodeBundleDOM_RealFixture(t *testing.T) {
	pkg := loadNodeFixturePackage(t)
	n, err := nodeBundleDOM(&pkg.Bundle, map[string]bool{}, true, pkg.Manifest.Background)
	require.NoError(t, err)
	scene := &pkg.Bundle.Artifact.Scene
	// Never below what the scene declares: the svg and one <g> per scene
	// element and per instance (what is drawn into a <g> depends on content).
	require.GreaterOrEqual(t, n, 1+len(scene.Elements)+len(scene.Instances))
}

// --- the projector's authoritative gate --------------------------------------

// heavyNodePackage is a verified-package double whose scene alone outgrows the
// element budget.
func heavyNodePackage(elements int) *LoadedNodePackage {
	pkg := &LoadedNodePackage{}
	pkg.Manifest.Background = NodeBackgroundTransparent
	pkg.Bundle.Artifact.Scene.Viewport.Width = 1080
	pkg.Bundle.Artifact.Scene.Viewport.Height = 1920
	for i := 0; i < elements; i++ {
		pkg.Bundle.Artifact.Scene.Elements = append(pkg.Bundle.Artifact.Scene.Elements,
			json.RawMessage(`{"id":"e","kind":"rect"}`)) // <g> + <rect> = 2 each
	}
	return pkg
}

type countingResolver struct{ calls int }

func (r *countingResolver) URL(_ context.Context, _ string) (string, error) {
	r.calls++
	return "data:application/octet-stream;base64,AAAA", nil
}

// TestProjector_RejectsHeavyNodePackage: a package whose scene outgrows the
// element budget fails projection with the element axis — and the projection
// stops right there: the node's assets are never resolved.
func TestProjector_RejectsHeavyNodePackage(t *testing.T) {
	ir := validIRWithNode(1080, 1920, 30)
	ir.Elements[0].Node.Assets = []NodeAssetBinding{{AssetID: "logo", Key: "video/ws-remediation/nodes/fixture/logo.png"}}
	resolver := &countingResolver{}
	p := NewProjector(resolver).WithNodes(staticNodeProvider{pkg: heavyNodePackage(DefaultNodeBudgets.MaxElements)})
	_, err := p.HTML(t.Context(), ir, "")
	assertBudgetCode(t, err, "elements")
	require.Zero(t, resolver.calls, "no asset may be read once the element budget is outgrown")
}

// TestProjector_AcceptsPackageAtTheElementBudget: the verdict is a strict >.
func TestProjector_AcceptsPackageAtTheElementBudget(t *testing.T) {
	ir := validIRWithNode(1080, 1920, 30)
	// chrome 10 + the node's mount div 1 + svg 1 + 2 per scene element.
	fitting := (DefaultNodeBudgets.MaxElements - documentChromeDOM - 1 - 1) / 2
	html, err := NewProjector(PreviewResolver{}).WithNodes(staticNodeProvider{pkg: heavyNodePackage(fitting)}).HTML(t.Context(), ir, "")
	require.NoError(t, err)
	require.Contains(t, string(html), `<div id="stage">`)
	_, err = NewProjector(PreviewResolver{}).WithNodes(staticNodeProvider{pkg: heavyNodePackage(fitting + 1)}).HTML(t.Context(), ir, "")
	assertBudgetCode(t, err, "elements")
}

func TestEnforceProjectedBudget_ElementsAxis(t *testing.T) {
	require.NoError(t, EnforceProjectedBudget(0, 0, DefaultNodeBudgets.MaxElements, DefaultNodeBudgets))
	assertBudgetCode(t, EnforceProjectedBudget(0, 0, DefaultNodeBudgets.MaxElements+1, DefaultNodeBudgets), "elements")
}

// --- the streaming resolver --------------------------------------------------

// endlessReader yields zero bytes forever and counts how many were pulled.
type endlessReader struct{ n int64 }

func (r *endlessReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 0
	}
	r.n += int64(len(p))
	return len(p), nil
}

// TestDataURIResolver_StreamsAgainstTheAllowance: an object of unknown size
// is cut off at the allowance while it streams — an endless object costs one
// byte past the allowance, never "its whole size" (the old resolver read the
// object whole before any budget ran).
func TestDataURIResolver_StreamsAgainstTheAllowance(t *testing.T) {
	body := &endlessReader{}
	r := DataURIResolver{Loader: func(_ context.Context, _ string) (io.ReadCloser, storagex.Object, error) {
		return io.NopCloser(body), storagex.Object{ContentType: "image/png"}, nil // Size 0: unknown
	}}
	const allowance = 1 << 20
	ctx := withInlineAllowance(t.Context(), inlineAllowance{remaining: allowance, axis: "projected_html"})
	_, err := r.URL(ctx, "video/ws-1/assets/endless.bin")
	assertBudgetCode(t, err, "projected_html")
	require.Equal(t, int64(allowance+1), body.n, "exactly the allowance plus the one overflow byte is pulled from the store")
}

// TestDataURIResolver_RefusesDeclaredSizeBeforeReading: when the store
// declares the size, an object that cannot fit is refused unread.
func TestDataURIResolver_RefusesDeclaredSizeBeforeReading(t *testing.T) {
	body := &endlessReader{}
	r := DataURIResolver{Loader: func(_ context.Context, _ string) (io.ReadCloser, storagex.Object, error) {
		return io.NopCloser(body), storagex.Object{ContentType: "image/png", Size: 1 << 40}, nil
	}}
	ctx := withInlineAllowance(t.Context(), inlineAllowance{remaining: 64, axis: "inline_assets"})
	_, err := r.URL(ctx, "video/ws-1/assets/declared-huge.bin")
	assertBudgetCode(t, err, "inline_assets")
	require.Zero(t, body.n, "a declared size over the allowance is refused before a byte is read")
}

// TestDataURIResolver_OutputUnchanged: under the allowance the data URI is
// exactly what the whole-read implementation produced.
func TestDataURIResolver_OutputUnchanged(t *testing.T) {
	payload := []byte("PNGDATA\x00\x01\xfe\xff")
	r := DataURIResolver{Loader: func(_ context.Context, key string) (io.ReadCloser, storagex.Object, error) {
		return io.NopCloser(strings.NewReader(string(payload))), storagex.Object{ContentType: "image/png", Size: int64(len(payload))}, nil
	}}
	ctx := withInlineAllowance(t.Context(), inlineAllowance{remaining: int64(len(payload)), axis: "inline_assets"})
	uri, err := r.URL(ctx, "video/ws-1/assets/a.png")
	require.NoError(t, err)
	require.Equal(t, "data:image/png;base64,"+base64.StdEncoding.EncodeToString(payload), uri)

	// One byte short of the object: refused, and the byte count is exact.
	r2 := DataURIResolver{Loader: func(_ context.Context, key string) (io.ReadCloser, storagex.Object, error) {
		return io.NopCloser(strings.NewReader(string(payload))), storagex.Object{ContentType: "image/png"}, nil
	}}
	_, err = r2.URL(withInlineAllowance(t.Context(), inlineAllowance{remaining: int64(len(payload) - 1), axis: "inline_assets"}), "video/ws-1/assets/a.png")
	assertBudgetCode(t, err, "inline_assets")

	// Standalone (no projector allowance on the context): bounded by the
	// whole inline budget; a loader failure still surfaces as a preload error.
	got := inlineAllowanceOf(context.Background())
	require.Equal(t, inlineAllowance{remaining: DefaultNodeBudgets.MaxInlineAssetBytes, axis: "inline_assets"}, got)
	_, err = DataURIResolver{}.URL(t.Context(), "video/ws-1/assets/a.png")
	require.ErrorContains(t, err, "loader not wired")
	var we *webx.Error
	require.False(t, errors.As(err, &we))
}

// countingPadResolver is the render-path shape over a shared pad string.
type countingPadResolver struct {
	pad   string
	calls *int
}

func (r countingPadResolver) URL(_ context.Context, _ string) (string, error) {
	*r.calls++
	return "data:application/octet-stream;base64," + r.pad, nil
}

// TestProjector_StopsInliningOnceTheDocumentIsFull: the cumulative early
// gate. Four ~45MiB assets cannot share a 128MiB document; the projection
// must stop after the third — the fourth object is never inlined, and no
// document is assembled from 180MiB of inline bytes.
func TestProjector_StopsInliningOnceTheDocumentIsFull(t *testing.T) {
	chunk := strings.Repeat("A", 45<<20)
	calls := 0
	p := NewProjector(countingPadResolver{pad: chunk, calls: &calls})
	_, err := p.HTML(t.Context(), budgetImageIR(4, "video/ws-1/assets/pad.bin"), "")
	assertBudgetCode(t, err, "projected_html")
	require.Equal(t, 3, calls, "the fourth object must never be inlined")
}

// TestSplitOnJSSpace_IsNotGoFields pins the one divergence that matters for
// counting: Go's strings.Fields splits on U+0085, JavaScript's \s does not.
func TestSplitOnJSSpace_IsNotGoFields(t *testing.T) {
	require.Equal(t, []string{"a\u0085b"}, splitOnJSSpace("a\u0085b"))
	require.Equal(t, []string{"a", "b"}, strings.Fields("a\u0085b"))
	require.Equal(t, []string{"a", "b"}, splitOnJSSpace("a\u3000b"))
}
