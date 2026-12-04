//go:build !capx

package render

// WiringCapx on the default build: everything zero (the stub pipeline stays
// compiled-in via pickPipeline and the MCP Deps keep nil bridges — every
// consumer degrades to its documented E_NOT_CONFIGURED signal). Mirrors the
// capx build's wiring_capx.go so main.go has one tag-portable call site.
type WiringCapx struct {
	Pipeline  WorkerOption
	Snapshot  Snapshotter
	Extractor FrameExtractor
}

// NewWiring is a no-op assembler on the default build (rt is the typed-nil
// RenderRuntimeOf produced; there is nothing to wire). staticCache mirrors
// the capx build's signature (P1-08) — nothing consumes it here because the
// stub pipeline never projects a document.
func NewWiring(_ any, _ bool) WiringCapx { return WiringCapx{} }
