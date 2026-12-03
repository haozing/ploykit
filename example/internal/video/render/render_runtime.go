//go:build capx

package render

import (
	"github.com/haozing/ploykit/platform/capx"
)

// RenderRuntimeOf narrows *capx.Runtime to the package's RenderRuntime
// interface (the interface itself is declared in render_pipeline.go — also
// capx-tagged, per the plan's "RenderRuntime 仅存在于 capx build tag 文件中").
// The composition root holds its runtime as `any` precisely so the variable
// and its call sites stay tag-portable; this build asserts the concrete
// type. nil in / nil out — the nil result keeps every consumer on its
// documented E_NOT_CONFIGURED degradation path.
func RenderRuntimeOf(rt any) RenderRuntime {
	cr, _ := rt.(*capx.Runtime)
	if cr == nil {
		return nil
	}
	return cr
}
