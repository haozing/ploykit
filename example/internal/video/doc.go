// Package video is the example product implementation of the agent video
// studio (docs/plan-agent-video-studio-architecture-2026-11-14.md §4). It is
// an example domain, not a framework domain: it imports only platform/*
// packages plus stdlib and adapts quota/identity/notify/audit through the
// app.Ports interfaces injected at wiring time (main.go), preserving
// promotability (zero import rewrites if it graduates into the framework).
//
// Domain layout mirrors the task domain:
//
//	app/       IR contract + validation + anchor resolution + multi-segment
//	           tempo maps (pure functions), ProjectService façade delegating
//	           to the split services (asset/render/catalog/word — Task 17),
//	           SceneSpec authoring layer (Task 10: author truth + lowering
//	           through the element/layout registries, Task 11), the component
//	           three-object model (Definition/Source/Variant — Task 4) with
//	           author-time compilation (Task 5), the unified catalog +
//	           single-package distribution (Task 12), the visual review gate
//	           (Task 15), node budgets (Task 16) and the temporal contracts
//	           (Tasks 1-3).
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
