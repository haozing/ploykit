// Package video is the example product's agent video studio, installed as an
// app.SaaSFeature by Feature (feature.go) on app.SaaSRuntime. It is a product
// domain, not a framework domain: it depends on platform/*, app/authz/quota/
// workspace seams and its own internal packages, and adapts quota, membership,
// audit, publishing and the capx runtime through the feature's wiring.
//
// Domain layout:
//
//	feature.go IR-independent wiring: runtime construction (capx behind the
//	           "capx" build tag — capx_runtime.go / capx_runtime_stub.go),
//	           REST/MCP mounts, river worker + reconciler, WS scope.
//	app/       IR contract + validation + anchor resolution + multi-segment
//	           tempo maps (pure functions), ProjectService façade delegating
//	           to the split services (asset/render/catalog/word — Task 17),
//	           SceneSpec authoring layer (Task 10: author truth + lowering
//	           through the element/layout registries, Task 11), the component
//	           three-object model (Definition/Source/Variant — Task 4) with
//	           author-time compilation (Task 5), the unified catalog +
//	           single-package distribution (Task 12), the visual review gate
//	           (Task 15), node budgets (Task 16) and the temporal contracts
//	           (Tasks 1-3). The projector turns IR → self-contained HTML, the
//	           subtitle builder emits words → SRT, and scriptgen/template/
//	           effects handle 剧本→卡片→版式 alongside node packages.
//	adapters/  HTTP routes (REST + preview.html + Range file serving + scene
//	           authoring + component catalog/bundle), MCP tools (the video_*
//	           family plus the semantic authoring channel: video_plan_scene,
//	           video_compile_component, video_freeze_scene,
//	           video_list_components, video_replace_component), TTS/Aligner/
//	           beat-analysis adapters, the component PG store, the tovideo
//	           compiler adapter, the review evidence adapter.
//	render/    river worker driving the render pipeline (capx isolated behind
//	           the "capx" build tag; default build returns ErrNotConfigured;
//	           every runtime/cancel dependency is constructor-injected — no
//	           package-level service-locator state since Task 17).
//
// Structured error codes specific to this domain (plan Task 20):
//   - E_COMPONENT_COMPILER_UNAVAILABLE: authoring compiler not wired;
//   - E_SCENE_SOURCE_CONFLICT: raw IR diverged — adopt before recompose;
//   - E_BEAT_ANALYSIS_UNAVAILABLE: optional beat provider offline (the
//     manual TempoMap keeps working);
//   - E_VIDEO_NODE_BUDGET_EXCEEDED: aggregate node-graph caps.
//
// FPS on RenderParams is the OUTPUT SAMPLING RATE — the IR's internal clock
// never retimes (Task 3 contract; SamplingPlan in sampling_plan.go).
//
// Invariants:
//   - every SQL statement carries a workspace_id predicate (tenant isolation);
//   - element/audio srcs must be video/<wsID>/ storage keys (SSRF narrowing);
//   - renders are quota-gated (fail-closed) and audited end to end;
//   - preview HTML ships with hash-based CSP and no-store.
package video
