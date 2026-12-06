package videoapp

import (
	"context"
	"encoding/json"
	"errors"
)

// SourceRepository is the persistence port for component sources and
// variants (remediation plan Task 4). Everything downstream (services,
// replace/restore, SceneSpec recompiles, review lineage) addresses stored
// data through THIS interface — no other component persistence model may be
// introduced (plan Task 4 Interfaces: "不得另起同义模型").
//
// Addressing:
//   - PutSource upserts by content: (workspace_id, source_hash) is unique;
//     an existing row with the same hash is kept (first write wins — the
//     identity hashes are immutable once persisted).
//   - Source(ctx, workspaceID, sourceHash) reads one source by its content
//     identity inside a workspace.
//   - PutVariant upserts by (workspace_id, variant_hash); source_id is a
//     cascade FK (deleting the source deletes its variants). Identity replays
//     keep the first row — PutVariant never updates status/review (artifacts
//     are immutable); the review outcome moves through ReviewAndPublish.
//   - ReviewAndPublish applies one review verdict to the stored row behind a
//     status precondition: draft → published/rejected only. It returns the
//     full DB row after the transition — including the idempotent replay case
//     (the verdict is already recorded), where the persisted state is read
//     back, never reconstructed from memory.
//   - Variant(ctx, workspaceID, id) reads by row ID; VariantByHash(ctx,
//     workspaceID, variantHash) reads by identity.
//
// Tenant isolation is part of the contract: every read takes a workspaceID
// and the SQL carries the workspace predicate — a hash that exists in
// another workspace reads back ErrNotFound, never the foreign row.
//
// Returned values are defensive copies: mutating a returned struct (maps,
// slices, RawMessage bytes included) must never change stored data, and the
// same holds for the pointers passed to Put* (the store clones before
// persisting). Errors: ErrNotFound for misses; Put* Validate failures and
// identity mismatches surface as descriptive errors.
type SourceRepository interface {
	PutSource(context.Context, *ComponentSource) error
	Source(context.Context, string, string) (*ComponentSource, error)
	PutVariant(context.Context, *ComponentVariant) error
	// ReviewAndPublish transitions one stored variant (by workspace +
	// variantHash) out of draft per the review verdict: status published with
	// the report (and the override reason when WARN was accepted) on PASS /
	// accepted WARN; status rejected with the report on FAIL. The transition
	// is guarded: only a row still in draft changes state; a replay whose
	// row already carries the same verdict is a no-op that returns the DB
	// row as stored. "Same verdict" is ReviewVerdictEqual — timestamps never
	// break a replay (R-01). The draft status with a non-empty report
	// refreshes the report of a row that is not finally reviewed — a draft,
	// or a published row that predates the visual gate (no conclusion on its
	// report) — and leaves reviewed rows untouched. A transition to
	// published additionally requires ReviewAllowsPublish: evidence AND a
	// passing human/Agent conclusion bound to it (delivery audit R-02). A
	// published row without a conclusion may take that first conclusion
	// (annotated in place on the same automated verdict) or fail it and
	// become rejected. Anything else (missing row, published/rejected under
	// a different verdict) is ErrNotFound / an error — never a silent
	// overwrite.
	//
	// Every transition is ONE conditional statement — the database is the
	// only arbiter, because two service instances (two processes, two
	// connections) share none of the in-process identity locks (delivery
	// audit r3, T3-02). The condition is the state the caller read: a row
	// still in draft, or a published row that still has no conclusion; and a
	// transition that carries a visual conclusion additionally requires the
	// row's evidence digest to still be the one the conclusion was drawn on
	// (an evidence refresh that raced the conclusion makes it stale, never
	// the new report's verdict). When the condition no longer holds the
	// store re-reads and classifies instead of writing: the row carries this
	// very verdict → the stored row, no error (idempotent replay); it
	// carries another final verdict, or another status → an error wrapping
	// ErrReviewVerdictConflict; it is still unreviewed but its report moved
	// → an error wrapping ErrReviewReportChanged.
	//
	// Callers must only ask for `published` AFTER the variant's artifacts and
	// bindings are written and verified (delivery audit R-01: the row used to
	// be published before its objects existed).
	ReviewAndPublish(ctx context.Context, workspaceID, variantHash string,
		status string, review json.RawMessage, overrideReason string) (*ComponentVariant, error)
	Variant(context.Context, string, string) (*ComponentVariant, error)
	VariantByHash(context.Context, string, string) (*ComponentVariant, error)
}

// ErrNotFound is the miss sentinel for SourceRepository reads: unknown IDs,
// unknown hashes AND cross-workspace reads all surface as errors wrapping
// this (services map it to 404-class webx errors; a foreign tenant's data is
// indistinguishable from a miss — that is the point).
var ErrNotFound = errors.New("video component: not found")

// ErrReviewVerdictConflict is the ReviewAndPublish refusal for a row that
// already carries a final verdict other than the one being applied (another
// reviewer's conclusion won the race, or the row is in another terminal
// state). The stored verdict is never overwritten.
var ErrReviewVerdictConflict = errors.New("video component variant: the stored review verdict is immutable")

// ErrReviewReportChanged is the ReviewAndPublish refusal for a transition
// that carried a visual conclusion while the row's report moved underneath
// it (an evidence refresh landed first): the conclusion describes images
// that are no longer the row's.
var ErrReviewReportChanged = errors.New("video component variant: the report changed while its review was recorded")

// ReviewTransitionRepository is the optional strength a repository adds to
// ReviewAndPublish: it states whether THIS call's statement moved the row.
// The returned row cannot carry that fact — an idempotent replay answers the
// very same row — and nothing else can: two service instances released
// together read the same wall clock, so a timestamp in the report is not a
// token (delivery audit r3, T3-02). The service audits a transition exactly
// once through it; a repository without it is audited on every successful
// call, as before.
type ReviewTransitionRepository interface {
	SourceRepository
	ReviewAndPublishApplied(ctx context.Context, workspaceID, variantHash string,
		status string, review json.RawMessage, overrideReason string) (*ComponentVariant, bool, error)
}
