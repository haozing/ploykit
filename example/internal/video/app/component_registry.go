package videoapp

import (
	"context"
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
//     cascade FK (deleting the source deletes its variants).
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
	Variant(context.Context, string, string) (*ComponentVariant, error)
	VariantByHash(context.Context, string, string) (*ComponentVariant, error)
}

// ErrNotFound is the miss sentinel for SourceRepository reads: unknown IDs,
// unknown hashes AND cross-workspace reads all surface as errors wrapping
// this (services map it to 404-class webx errors; a foreign tenant's data is
// indistinguishable from a miss — that is the point).
var ErrNotFound = errors.New("video component: not found")
