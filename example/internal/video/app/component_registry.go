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
	// row as stored. Anything else (missing row, published/rejected under a
	// different report) is ErrNotFound / an error — never a silent overwrite.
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
