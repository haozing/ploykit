package videoapp

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/webx"
)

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
