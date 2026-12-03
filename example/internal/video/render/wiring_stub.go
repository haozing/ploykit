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
// RenderRuntimeOf produced; there is nothing to wire).
func NewWiring(_ any) WiringCapx { return WiringCapx{} }
