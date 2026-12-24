package pg

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	gucWorkspaceID = "app.workspace_id"
	gucUserID      = "app.user_id"
)

type Identity struct {
	WorkspaceID uuid.UUID
	UserID      uuid.UUID
}

// serviceIdentityNS is the frozen UUIDv5 namespace behind ServiceIdentity.
// The value itself is arbitrary; its immutability is the contract — changing
// it re-derives every service identity and silently detaches existing audit
// rows from their actor.
var serviceIdentityNS = uuid.MustParse("8d1f3b6a-52c7-4e94-9b0d-6a3f2c1e5d47")

// ServiceIdentity derives the canonical service (machine) identity for one
// workspace: the same UUID for the same workspace on every host and every
// restart. Machine-initiated tenant-scoped calls (job runners, enclave →
// control callbacks, anything with no human behind it) previously had to
// invent a synthetic UUID to satisfy WithTenant's UserID — every product
// its own convention, none of them distinguishable from a real user in the
// audit trail (veilgateai issue 2).
//
// Audit interplay: when such a call writes audit rows, pass the identity as
// a *webx.Principal with NO Source set (neither webx.SourceSession nor
// webx.SourcePAT) — the audit recorder then records actor_type "system"
// with the service UUID as actor_id instead of masquerading as a user.
func ServiceIdentity(workspaceID uuid.UUID) Identity {
	return Identity{
		WorkspaceID: workspaceID,
		UserID:      uuid.NewSHA1(serviceIdentityNS, workspaceID[:]),
	}
}

// IsService reports whether id is a ServiceIdentity derivation — verified by
// recomputing it, so no extra bookkeeping is needed anywhere the identity
// travels.
func (id Identity) IsService() bool {
	return id.UserID == uuid.NewSHA1(serviceIdentityNS, id.WorkspaceID[:])
}

type Beginner interface {
	Begin(ctx context.Context) (pgx.Tx, error)
}

// Begin starts a transaction on d. When ctx carries an ambient transaction
// owned by this DB (Within/WithTenant/WithService), Begin opens a pgx
// pseudo-nested transaction (SAVEPOINT) on the same connection instead of
// checking out a second connection, so inner work stays inside the outer unit
// of work and cannot self-deadlock or commit independently. Use DB.Tx(ctx) to
// access the ambient transaction without starting another scope.
func (d *DB) Begin(ctx context.Context) (pgx.Tx, error) {
	if tx, ok := d.txInContext(ctx); ok {
		return tx.Begin(ctx)
	}
	return d.primary.Begin(ctx)
}

type tenantKey struct{}

// tenantScope binds the tenant identity to the DB (or pool) whose transaction
// set the GUCs, so only a same-DB nested call is rejected as widening row
// visibility; a call on a different physical DB is an independent transaction.
type tenantScope struct {
	owner any
	id    Identity
}

func tenantScopeFromContext(ctx context.Context) (*tenantScope, bool) {
	scope, ok := ctx.Value(tenantKey{}).(*tenantScope)
	return scope, ok && scope != nil
}

func withTenantScope(ctx context.Context, owner any, id Identity) context.Context {
	return context.WithValue(ctx, tenantKey{}, &tenantScope{owner: owner, id: id})
}

// rejectNestedTenantScope enforces that the tenant channel owns its
// transaction boundary: a nested call on the same DB would either widen row
// visibility (WithTenant inside WithTenant) or silently scope a *different*
// transaction than the ambient one (inside Within/WithService), leaving the
// caller's actual transaction unscoped.
func rejectNestedTenantScope(ctx context.Context, db Beginner, kind string) error {
	if outer, ok := tenantScopeFromContext(ctx); ok && ownerMatchesBeginner(outer.owner, db) {
		return fmt.Errorf("pg: %s nested inside WithTenant (outer workspace %s): nesting rejected, inner scope would widen row visibility; start a separate top-level transaction instead", kind, outer.id.WorkspaceID)
	}
	if scope, ok := txScopeFromContext(ctx); ok && ownerMatchesBeginner(scope.owner, db) {
		return fmt.Errorf("pg: %s called inside an existing transaction (Within scope): the tenant channel must own its transaction boundary; move the whole unit of work into WithTenant instead of nesting", kind)
	}
	return nil
}

// beginTenantTx opens a transaction and sets the tenant GUCs as
// transaction-scoped config (set_config ... is_local => true): they live and
// die with this transaction, so a pooled connection never carries tenant
// context between checkouts. Shared by WithTenant, TenantExec and TenantScan.
func beginTenantTx(ctx context.Context, db Beginner, id Identity) (pgx.Tx, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("pg: begin: %w", err)
	}
	if _, err := tx.Exec(ctx,
		`SELECT set_config('`+gucWorkspaceID+`', $1, true), set_config('`+gucUserID+`', $2, true)`,
		id.WorkspaceID.String(), id.UserID.String()); err != nil {
		_ = tx.Rollback(context.WithoutCancel(ctx))
		return nil, fmt.Errorf("pg: set tenant context: %w", err)
	}
	return tx, nil
}

// WithTenant runs fn inside one transaction whose tenant GUCs
// (app.workspace_id / app.user_id) are set as transaction-local config, so
// RLS policies keyed on them see the tenant and a pooled connection never
// carries tenant context between checkouts.
//
// ROW LEVEL SECURITY — write the policies the framework's way, not the
// naive way. The full working reference lives in
// example/cmd/app/migrations/1007_rls_demo.up.sql (app.workspace_id() SQL
// function + NULLIF + FORCE ROW LEVEL SECURITY). Two traps that reference
// exists to defuse:
//
//   - EMPTY-STRING GUC, not NULL: after a tenant transaction rolls back or
//     commits, the GUC on that pooled connection reads as "" —
//     current_setting('app.workspace_id', true) returns ” (empty string),
//     NOT NULL. A policy written as
//     `USING (workspace_id = current_setting('app.workspace_id', true)::uuid)`
//     is not fail-closed: bare ”::uuid raises
//     `invalid input syntax for type uuid: ""` at query time, so any
//     context-free query (WithService, cross-tenant reads) on a connection
//     that previously ran WithTenant fails randomly. Write instead:
//     `USING (workspace_id = nullif(current_setting('app.workspace_id', true), ”)::uuid)`
//     (or the packaged app.workspace_id() function from 1007).
//   - OWNER BYPASS: superusers and table owners skip policy expressions
//     entirely — local testing on a superuser DSN proves nothing. Production
//     with a separate migration/runtime role needs `ALTER TABLE ... FORCE
//     ROW LEVEL SECURITY` or the policies are decorative.
func WithTenant(ctx context.Context, db Beginner, id Identity, fn func(ctx context.Context, tx pgx.Tx) error) error {
	if err := rejectNestedTenantScope(ctx, db, "WithTenant"); err != nil {
		return err
	}
	tx, err := beginTenantTx(ctx, db, id)
	if err != nil {
		return err
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback(context.WithoutCancel(ctx))
		}
	}()

	owner := beginnerOwner(db)
	tctx := withTenantScope(withTxScope(ctx, owner, tx), owner, id)
	if err := fn(tctx, tx); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("pg: commit: %w", err)
	}
	committed = true
	return nil
}

// WithService is the escape hatch: a top-level transaction with NO tenant
// GUCs — for cross-tenant reads, maintenance sweeps, and bootstrap paths.
// It is NOT the tool for "tenant-scoped work with no human": that is
// WithTenant + ServiceIdentity (WithService sets no workspace GUC, so RLS
// policies see no tenant at all — rows either filter to nothing or, with a
// permissive policy, leak across tenants).
//
// On RLS-enabled tables, WithService queries rely on the policy expression
// reducing to NULL when the GUC is empty — use the NULLIF shape (see the
// WithTenant doc and example 1007_rls_demo) or cross-tenant queries on
// pooled connections fail with invalid-uuid syntax errors.
func WithService(ctx context.Context, db Beginner, fn func(ctx context.Context, tx pgx.Tx) error) error {
	if outer, ok := tenantScopeFromContext(ctx); ok && ownerMatchesBeginner(outer.owner, db) {
		return fmt.Errorf("pg: WithService called inside WithTenant: the service escape hatch must be a separate top-level transaction, not nested in a tenant scope")
	}
	if scope, ok := txScopeFromContext(ctx); ok && ownerMatchesBeginner(scope.owner, db) {
		return fmt.Errorf("pg: WithService called inside an existing transaction (Within/Tenant scope): the service escape hatch must be a separate top-level transaction, not nested")
	}
	tx, err := db.Begin(ctx)
	if err != nil {
		return fmt.Errorf("pg: begin: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback(context.WithoutCancel(ctx))
		}
	}()
	if err := fn(withTxScope(ctx, beginnerOwner(db), tx), tx); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("pg: commit: %w", err)
	}
	committed = true
	return nil
}

// TenantExec runs ONE statement inside a transaction that carries the tenant
// GUCs, committing immediately. Multi-statement units of work belong in
// WithTenant. Each call costs one BEGIN/COMMIT round trip — that is the price
// of correct tenant scoping; do not be tempted to set session-level GUCs on a
// pooled connection instead (cross-tenant leak).
func TenantExec(ctx context.Context, db Beginner, id Identity, sql string, args ...any) (pgconn.CommandTag, error) {
	if err := rejectNestedTenantScope(ctx, db, "TenantExec"); err != nil {
		return pgconn.CommandTag{}, err
	}
	tx, err := beginTenantTx(ctx, db, id)
	if err != nil {
		return pgconn.CommandTag{}, err
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback(context.WithoutCancel(ctx))
		}
	}()
	tag, err := tx.Exec(ctx, sql, args...)
	if err != nil {
		return pgconn.CommandTag{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return pgconn.CommandTag{}, fmt.Errorf("pg: commit: %w", err)
	}
	committed = true
	return tag, nil
}

// TenantScan runs ONE query inside the same scoped transaction and scans a
// SINGLE row into dest (pgx QueryRow semantics). Deliberately NOT a
// rows-returning helper: streaming rows would force the transaction (and the
// tenant scope) to outlive the call.
func TenantScan(ctx context.Context, db Beginner, id Identity, sql string, args []any, dest ...any) error {
	if err := rejectNestedTenantScope(ctx, db, "TenantScan"); err != nil {
		return err
	}
	tx, err := beginTenantTx(ctx, db, id)
	if err != nil {
		return err
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback(context.WithoutCancel(ctx))
		}
	}()
	if err := tx.QueryRow(ctx, sql, args...).Scan(dest...); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("pg: commit: %w", err)
	}
	committed = true
	return nil
}
