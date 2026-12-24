//go:build !capx

package render

import (
	"context"

	videoapp "myproduct/internal/video/app"
)

// stubPipeline is the default build: the capx pipeline is compiled out, so
// every render attempt fails with ErrNotConfigured. The worker state machine
// (running → failed → quota release → audit → WS) still executes, which keeps
// the failure observable instead of silent.
type stubPipeline struct{}

func (stubPipeline) Run(_ context.Context, _ *Worker, _ renderRow, _ *videoapp.IR, _ videoapp.RenderParams, _ func(int)) (string, string, error) {
	return "", "", ErrNotConfigured
}

func pickPipeline(deps WorkerDeps) pipeline { return stubPipeline{} }

// Task 17: the composition root no longer calls tag-portable setters on the
// default build. The runtime is injected via NewCapxPipeline /
// NewCapxSnapshotter / NewRuntimeFrameExtractor — symbols that only exist
// under the capx tag — so on this build nothing injects anything: the worker
// keeps the stub pipeline and the MCP Deps keep nil bridges. Every consumer
// degrades to the structured E_NOT_CONFIGURED signals.

// RenderRuntimeOf is the default build's narrowing of the composition
// root's `any` runtime variable: always nil (the capx build's
// render_runtime.go asserts *capx.Runtime). main wires
// videoRenderRuntime := videorender.RenderRuntimeOf(capxRuntime) — a
// call site that compiles on both tags; here the nil result means the
// injected pipeline/bridges never materialize (constructors are capx-only
// symbols anyway).
func RenderRuntimeOf(rt any) any {
	return nil
}
