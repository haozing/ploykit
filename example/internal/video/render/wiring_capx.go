//go:build capx

package render

// WiringCapx carries the capx-build injections the composition root applies
// when the runtime is usable (Task 17): the real pipeline for the worker and
// the two bridge instances for the MCP Deps. The default build's wiring_stub
// .go returns zero values, so main.go compiles on both tags with ONE call
// site and never references capx-only constructors directly.
type WiringCapx struct {
	Pipeline  WorkerOption
	Snapshot  Snapshotter
	Extractor FrameExtractor
}

// NewWiring builds the injections from the narrowed runtime (nil-safe: a nil
// runtime yields zero values — no pipeline override, no bridges). staticCache
// carries the composition root's VIDEO_NODE_STATIC_CACHE decision (P1-08) —
// the pipeline's projector embeds it in every rendered document's boot script.
func NewWiring(rt RenderRuntime, staticCache bool) WiringCapx {
	if rt == nil {
		return WiringCapx{}
	}
	return WiringCapx{
		Pipeline:  WithPipeline(NewCapxPipeline(rt, staticCache)),
		Snapshot:  NewCapxSnapshotter(rt),
		Extractor: NewRuntimeFrameExtractor(rt),
	}
}
