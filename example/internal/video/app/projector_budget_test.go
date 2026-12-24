package videoapp

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/haozing/ploykit/platform/storagex"
	"github.com/haozing/ploykit/platform/webx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type budgetCountingResolver struct {
	calls map[string]int
	url   string
}

func (r *budgetCountingResolver) URL(_ context.Context, key string) (string, error) {
	if r.calls == nil {
		r.calls = map[string]int{}
	}
	r.calls[key]++
	return r.url, nil
}

func TestBudgetedResolver_MemoAndBudget(t *testing.T) {
	base := &budgetCountingResolver{url: "data:image/png;base64,AAAA"} // 26 bytes
	r := newBudgetedResolver(base)
	r.budget = 80

	u1, err := r.URL(context.Background(), "video/ws/a/one.png")
	require.NoError(t, err)
	u2, err := r.URL(context.Background(), "video/ws/a/one.png")
	require.NoError(t, err)
	assert.Equal(t, u1, u2)
	assert.Equal(t, 1, base.calls["video/ws/a/one.png"], "same key is opened/encoded once (memo)")
	// Cache hits still charge the budget: the JSON payload embeds a copy per element.
	assert.Equal(t, int64(2*len(u1)), r.used)
	_, err = r.URL(context.Background(), "video/ws/a/one.png")
	require.NoError(t, err, "third occurrence fits in 80 bytes")

	// Fourth occurrence exceeds the budget (4*26 = 104 > 80).
	_, err = r.URL(context.Background(), "video/ws/a/one.png")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "budget")
}

func TestProjector_RepeatedImageSrcOpensOnce(t *testing.T) {
	payload := []byte("PNGDATA")
	opens := 0
	p := NewProjector(DataURIResolver{
		Loader: func(_ context.Context, key string) (io.ReadCloser, storagex.Object, error) {
			opens++
			return io.NopCloser(bytes.NewReader(payload)), storagex.Object{ContentType: "image/png", Size: int64(len(payload))}, nil
		},
	})
	ir := validIR()
	ir.Elements = []Element{
		{ID: "a", Type: ElementImage, Src: "video/ws/assets/p/x.png", X: 0, Y: 0, W: 10, H: 10},
		{ID: "b", Type: ElementImage, Src: "video/ws/assets/p/x.png", X: 20, Y: 0, W: 10, H: 10},
	}
	html, err := p.HTML(context.Background(), ir, "")
	require.NoError(t, err)
	assert.Equal(t, 1, opens, "shared src is loaded and base64-encoded once per projection")
	dataURI := "data:image/png;base64,UE5HREFUQQ=="
	assert.Equal(t, 2, strings.Count(string(html), dataURI), "both elements still embed the URL in the payload")
}

func TestDataURIResolver_ObjectLimit(t *testing.T) {
	loader := func(_ context.Context, key string) (io.ReadCloser, storagex.Object, error) {
		return io.NopCloser(bytes.NewReader(bytes.Repeat([]byte{'x'}, 64))), storagex.Object{ContentType: "image/png"}, nil
	}
	// Declared size above the limit rejects before reading.
	_, err := (DataURIResolver{
		Loader: func(_ context.Context, key string) (io.ReadCloser, storagex.Object, error) {
			return io.NopCloser(bytes.NewReader([]byte("tiny"))), storagex.Object{Size: 100}, nil
		},
		MaxObjectBytes: 10,
	}).URL(context.Background(), "video/ws/a.png")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "exceeds inline limit")

	// Understated/zero object size is caught by the bounded read.
	_, err = (DataURIResolver{Loader: loader, MaxObjectBytes: 10}).URL(context.Background(), "video/ws/a.png")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "exceeds inline limit")
}

type countingNodeProvider struct{ loads int }

func (p *countingNodeProvider) LoadNodePackage(_ context.Context, _ *NodeRef) (*LoadedNodePackage, error) {
	p.loads++
	return &LoadedNodePackage{}, nil
}

func TestProjector_RepeatedNodeRefLoadsOnce(t *testing.T) {
	at := 0
	ref := &NodeRef{
		ManifestKey: "video/ws/nodes/x.manifest.json", BundleKey: "video/ws/nodes/x.bundle.json",
		BundleHash: strings.Repeat("a", 64), BundleBytesSHA256: strings.Repeat("b", 64),
		AtFrame: &at, FrameCount: 10, FPS: 30, ViewportW: 100, ViewportH: 100,
	}
	provider := &countingNodeProvider{}
	p := NewProjector(PreviewResolver{}).WithNodes(provider)
	ir := validIR()
	ir.Elements = []Element{
		{ID: "n1", Type: ElementNode, Node: ref, X: 0, Y: 0, W: 100, H: 100},
		{ID: "n2", Type: ElementNode, Node: ref, X: 0, Y: 0, W: 100, H: 100},
	}
	_, err := p.HTML(context.Background(), ir, "")
	require.NoError(t, err)
	assert.Equal(t, 1, provider.loads, fmt.Sprintf("identical node ref loaded %d times, want 1", provider.loads))
}

// Delivery audit P1-07 / P1-08 (2026-12-04, ploykit-c-render worktree).
//
// P1-07: the projector now runs the AUTHORITATIVE hard gate on the two axes
// with projection-time truth — the final document bytes and the inlined
// data-URI asset bytes. The submit-time CheckNodeBudget can only proxy them
// (it hashes the IR JSON, not the document). These tests force the real
// values past the limits with fake assets and pin the structured
// E_VIDEO_NODE_BUDGET_EXCEEDED 400 surface at the projector layer.
//
// P1-08: the static-cache flag is a Projector INSTANCE field (the package
// var staticCacheDefault and the "WithStaticCache" the old comment promised
// are gone). WithStaticCache(false) must flip the boot script the document
// actually carries — that is the production channel the main.go env read
// feeds, and the honest on/off lane the capx parity test renders against.

// padResolver is a fake AssetResolver that inlines `pad` base64 bytes for
// every video/ key (the render-path DataURIResolver shape, minus real
// storage). The data URI is what HTML() counts toward the inline axis.
type padResolver struct{ pad string }

func (r padResolver) URL(_ context.Context, key string) (string, error) {
	if !strings.HasPrefix(key, "video/") {
		return "", nil
	}
	return "data:application/octet-stream;base64," + r.pad, nil
}

func budgetImageIR(count int, src string) *IR {
	ir := validIR()
	ir.Elements = nil
	for i := 0; i < count; i++ {
		ir.Elements = append(ir.Elements, Element{
			ID: "img-" + string(rune('a'+i)), Type: ElementImage,
			X: 0, Y: float64(i * 100), W: 100, H: 100, Src: src,
		})
	}
	return ir
}

// assertBudgetCode asserts the structured 400 family: webx.Error carries the
// code in its Code FIELD (Error() is only the message), and the HTTP face
// serializes that field as the error body's `error` key — asserting the
// field here is asserting the 400 response path exactly.
func assertBudgetCode(t *testing.T, err error, field string) {
	t.Helper()
	require.Error(t, err)
	var we *webx.Error
	require.ErrorAs(t, err, &we, "the budget gate must surface the structured webx error")
	require.Equal(t, 400, we.Status, "budget rejection must be a 400")
	require.Equal(t, "E_VIDEO_NODE_BUDGET_EXCEEDED", we.Code)
	assert.Contains(t, we.Message, field)
}

func TestEnforceProjectedBudget_HTMLAxis(t *testing.T) {
	// At the 128MiB document budget: passes (the verdict is a strict >).
	require.NoError(t, EnforceProjectedBudget(int(DefaultNodeBudgets.MaxProjectedHTML),
		0, 0, DefaultNodeBudgets))
	// One byte over: the structured 400 family.
	assertBudgetCode(t, EnforceProjectedBudget(int(DefaultNodeBudgets.MaxProjectedHTML)+1,
		0, 0, DefaultNodeBudgets), "projected_html")
}

func TestEnforceProjectedBudget_InlineAssetAxis(t *testing.T) {
	require.NoError(t, EnforceProjectedBudget(0, DefaultNodeBudgets.MaxInlineAssetBytes, 0, DefaultNodeBudgets))
	assertBudgetCode(t, EnforceProjectedBudget(0, DefaultNodeBudgets.MaxInlineAssetBytes+1, 0, DefaultNodeBudgets),
		"inline_assets")
}

// TestProjector_EnforcesProjectedHTMLBudget drives the gate through the real
// HTML() assembly: fake image assets inline enough data-URI bytes that the
// final document exceeds the 128MiB projected_html budget, so HTML must FAIL
// with the structured error and return no document. This is the projector-
// layer rejection the HTTP face translates to a 400 response. (R-10: the
// rejection now arrives through the cumulative early gate — the third asset
// crosses the line and nothing further is inlined; the final
// EnforceProjectedBudget stays as the last word.)
func TestProjector_EnforcesProjectedHTMLBudget(t *testing.T) {
	// ~45MiB of base64 text per asset, three assets ⇒ >128MiB document.
	chunk := strings.Repeat("A", 45<<20)
	p := NewProjector(padResolver{pad: chunk})
	_, err := p.HTML(t.Context(), budgetImageIR(3, "video/ws-1/assets/pad.bin"), "")
	assertBudgetCode(t, err, "projected_html")
}

// TestProjector_InlineAssetAxisPrecision pins the axis precedence: html under
// budget + inline over budget ⇒ only the inline_assets axis fires (the
// detail names the axis, so an operator sees which knob is exceeded).
func TestProjector_InlineAssetAxisPrecision(t *testing.T) {
	assertBudgetCode(t, EnforceProjectedBudget(1024, DefaultNodeBudgets.MaxInlineAssetBytes+1024, 0, DefaultNodeBudgets),
		"inline_assets")
	err := EnforceProjectedBudget(1024, DefaultNodeBudgets.MaxInlineAssetBytes+1024, 0, DefaultNodeBudgets)
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "projected_html", "html axis is under budget; only the inline axis fires")
}

// TestProjector_PreviewResolverStaysUnderBudget: the PREVIEW path inlines no
// asset bytes (its URLs are same-origin references) — the same oversized
// assets that kill the render path must pass projection on the preview path.
// This pins the resolver-difference semantics of dataURIPayloadBytes.
func TestProjector_PreviewResolverStaysUnderBudget(t *testing.T) {
	_, err := NewProjector(PreviewResolver{}).HTML(t.Context(),
		budgetImageIR(3, "video/ws-1/assets/pad.bin"), "")
	require.NoError(t, err, "preview references contribute zero inline bytes")
}

// TestProjector_WithStaticCache_FlipsBootScript pins the P1-08 channel: the
// flag is per-instance, lands in the boot script the document carries, and
// does not leak across instances. The capx parity test renders exactly these
// two document lanes.
func TestProjector_WithStaticCache_FlipsBootScript(t *testing.T) {
	on, err := NewProjector(nil).HTML(t.Context(), validIR(), "")
	require.NoError(t, err)
	assert.Contains(t, string(on), "window.__nodeStaticCache = true;",
		"default projector must embed the enabled flag")

	off, err := NewProjector(nil).WithStaticCache(false).HTML(t.Context(), validIR(), "")
	require.NoError(t, err)
	assert.Contains(t, string(off), "window.__nodeStaticCache = false;",
		"WithStaticCache(false) must flip the boot script the document carries")
	assert.NotContains(t, string(off), "window.__nodeStaticCache = true;")

	// The two documents differ (the boot script bytes differ): the off lane
	// is a genuinely different document, not the same one rendered twice.
	require.NotEqual(t, on, off, "cache on/off must produce different boot scripts")
	// And the flag is instance state: a fresh projector is back to on.
	fresh, err := NewProjector(nil).HTML(t.Context(), validIR(), "")
	require.NoError(t, err)
	require.Equal(t, on, fresh, "the flag must not leak across projector instances")
}
