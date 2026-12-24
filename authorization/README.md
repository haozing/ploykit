# authorization — strong authorization profile

A YAML operation catalog (closed-set validation + deterministic hash) plus a
staged pure-function evaluator (authentication → scope → membership → role →
policy → input, with denies carrying the stage and reason code), a three-valued
decision (allow / deny / **challenge**), a rule registry (two built-in generic
step-up rules — assurance and recent-auth — with product-injected rules and
fact keys), and a transactional Facts Provider.

This package is self-contained: it does not import any other package in this
module (including `authz`).

## authorization ↔ authz concept mapping (the answer to risk F3)

`authz/` (simple profile) and this package (strong profile) **coexist side by
side and do not depend on each other**: the simple profile checks single-layer
RBAC permissions; the strong profile is closed-set evaluation driven by an
operation catalog. There is no migration pressure — one product can use only
the simple profile, or switch to the strong profile operation by operation.

### Which profile for which scenario

| Scenario | Profile |
|---|---|
| "Role → permission" is enough (single-layer workspace, owner/admin/member style role mapping) | **authz**: `Authorizer.Can(principal, "tasks:write")`; one `Require` middleware protects routes |
| Step-up required (AAL2 / recent-auth / sudo mode) | **authorization**: challenge is a first-class decision carrying the target operation, required assurance and max-age |
| Credentials bound to a scope (fine-grained PAT / machine credentials, GitHub FG-PAT shape) | **authorization**: `ScopedTokenPrincipal` / `MachineCredentialPrincipal`, exact scope matching cannot be substituted |
| Denies must be explainable (which stage, what reason code) for audit/anti-enumeration policy | **authorization**: structured denial via `Decision{Stage, ReasonCode}` |
| Operation set must be hashable and reconcilable (catalog ↔ routes ↔ contract) | **authorization**: deterministic hash via `Catalog.Hash()` (the reconciliation companion package contractx was removed per ADR 0012 — the role-config UI was decided to be a write-boundary check, not a reconciliation) |
| Nested scope (workspace → project two layers) | Both profiles keep the shape; the strong profile's scope input types (`WorkspaceScope` / `ProjectScope`) support two layers natively |

### Vocabulary mapping

| authz (simple profile) | authorization (strong profile) | Relationship |
|---|---|---|
| `Permission` (`domain:action`, e.g. `tasks:write`) | `Operation.OperationID` (product-defined, e.g. `op.task.update`) | Permission ↔ catalog operation entry; the strong profile declares each operation explicitly |
| `domain:*` wildcard and `*_own` suffix | **Not supported** (wildcards are forbidden in the catalog; resource ownership is determined by product rules or caller facts) | The strong profile prefers closed-set determinism; the two are mutually exclusive (redesign §1.7) |
| `RoleOwner/Admin/Member` + explicit `RoleSet` | `roles.workspace` / `roles.project` vocabularies (product data) + operation `allowed_*_roles` | Neither profile has role inheritance: owner ⊇ admin is an explicit set in authz and an "intersection non-empty" test in the strong profile |
| `Catalog` (permissions registered in Go code) | `Catalog` (YAML file + strict schema validation + hash) | Simple-profile vocabulary lives in code; strong-profile vocabulary is a reconcilable data file |
| `Authorizer.Can/CanIn(ctx, p, perm) bool` | `Evaluate(Request) Decision` / `Evaluator.Authorize(ctx, opID, ...)` | Boolean ↔ three-valued decision (including challenge) |
| `authz.Require(a, perm)` middleware | **No middleware entry point** (deliberate) | F3 mitigation: do not duplicate a middleware entry point. Strong-profile consumers call the evaluator directly; transport-layer route resolution (method+path → operation) is the product's responsibility |
| `Provider.PermsFor` + **30s TTL cache** | `FactsProvider.Facts(ctx, principal, scope)`, **no cache** | Consistency trade-off: the strong profile reads facts inside the caller's transaction (revocation is immediately consistent); products that accept stale reads may wrap their provider explicitly |
| Platform-admin bypass `IsPlatformAdmin → true` | No bypass (each operation is declared explicitly; anonymous operations use `auth_method: unauthenticated`) | Closed-set philosophy: no implicit superuser |

## Quick start

```go
// 1. Write operations.yaml (closed set: role vocabulary + operation declarations, no wildcards)
// 2. Assemble at startup
registry := authorization.NewRegistry()          // built-in assurance/recent-auth
registry.Register(myLifecycleRule{})             // product rule (optional)
registry.RegisterFact("project_lifecycle")       // product fact key (optional)
catalog, err := authorization.ParseCatalog(raw, registry)
evaluator, err := authorization.NewEvaluator(catalog, registry, myTxProvider)

// 3. On the request path (ctx carries the caller's transaction)
decision, err := evaluator.Authorize(ctx, "op.task.update", principal,
    authorization.ProjectScope{WorkspaceID: "ws", ProjectID: "pj"}, time.Now())
switch decision.Outcome {
case authorization.OutcomeAllow:     // allow
case authorization.OutcomeChallenge: // step-up: surface decision.Challenge (target operation/assurance/max-age)
    return decision.Err()            // errors.Is(err, ErrReauthenticationRequired)
default:                             // deny: stage + reason code are auditable
    return decision.Err()            // errors.Is(err, ErrDenied)
}
```

## Reference consumer (ADR 0005 restart, ADR 0013)

The "switch to the strong profile operation by operation" example lives in
`example/internal/authorization` (ADR 0013 batch 1-3):

- `catalog.yaml` — product operation catalog (`workspace.delete` /
  `workspace.transfer_ownership` / `token.create`), closed set with an explicit
  recent-auth window per operation;
- `resolver.go` — method+path → operationID (composition-root responsibility,
  arch A6; promotion to a framework package waits for a second consumer
  (runlynk) to confirm the shape), with startup bidirectional `Bind` between
  routes and catalog to catch drift;
- `facts.go` — transactional FactsProvider reference implementation (reads the
  caller's own `pgx.Tx`; TOCTOU regression pinned: revoking membership in the
  same transaction flips the decision to deny);
- `middleware.go` — decision projection: allow passes; deny → 403
  `PERMISSION_DENIED` (stage+reason); challenge → 403 `E_REAUTH_REQUIRED`
  (details carry target_operation / required_assurance / max_age_seconds /
  factor), wired into the webx reauthentication flow (`POST
  /auth/confirm-password` or `POST /auth/verify-mfa`) and retried.

## Four steps to wire the strong profile (copy the example's shape)

1. **Resolve**: route shape → operation ID; unregistered shapes are rejected
   (fail-closed). At startup `Bind`: every catalog operation needs a route and
   every route must point at a catalog operation, so drift fails at boot;
2. **Transport matching**: classify once (`webx.AuthConfig.ClassifyTransport`,
   same source as Authenticate) against the operation's declared `auth_method`
   (the mapping is five lines in the composition root); **mixed (cookie +
   bearer present at once) → 401 `E_AUTH_TRANSPORT_CONFLICT`**, never pick one
   by priority (GitLab #22435 lesson);
3. **Evaluate**: the FactsProvider reads facts inside the caller's transaction;
   the challenge path first runs a terminal re-evaluation (forced-fresh
   evaluation — if membership/role still deny, the final answer is deny, the
   computed form of the ADR 0011 composition order);
4. **Project**: see above; 403 always carries stage+reason (auditable),
   challenge always carries the target hint (recoverable).

## Guard rails (explicitly out of scope)

- No `domain:*` wildcards in the catalog (mutually exclusive with the simple profile);
- No role-inheritance magic (explicit sets / non-empty intersection);
- Only two-layer scope shapes (workspace → project), no arbitrary depth;
- No ReBAC / policy engine; no built-in TTL cache;
- Approval orchestration, Phase0 and named approvals stay in the product.

## Relationship to webx step-up (ADR 0011 / 0013)

There are two step-up roads; pick one according to the policy shape and
**never mount both on the same operation** (double challenge: the second
challenge fires immediately after the first is cleared and the user can never
get through). The prohibition covers three axes — static vs computed, password
vs MFA, and this package vs `webx.RequireRecentMFA`:

- **Static, route-level** ("deleting a workspace requires the password within
  the last 15 minutes") → `webx.RequireRecentAuth(maxAge)` /
  `webx.RequireRecentMFA(maxAge)` (second-factor twin, ADR 0013 batch 2) +
  `POST /auth/confirm-password` / `POST /auth/verify-mfa`; the mechanism lives
  in the auth layer and mirrors industry practice (Laravel password.confirm /
  GitHub sudo / Clerk Reverification); this package is not needed.
- **Computed, catalog/rule-driven** ("only for production resources", "only
  when modifying someone else's data") → this package's Challenge decision: the
  built-in assurance / recent-auth rules read the session's
  `password_confirmed_at` / `mfa_confirmed_at` through the FactsProvider (the
  same two columns webx stamps, ADR 0011 data-source rule), are projected to
  `ErrReauthenticationRequired`, and the product wires the result into the webx
  reauthentication flow and retries.

Window length is product policy (GitHub 2h / Laravel 3h / example 15min): webx
passes `maxAge` explicitly per mount site; this package declares
`recent_auth_window_seconds` per operation (required, no package default — the
old hardcoded 600s package constant was removed in ADR 0013 batch 1).

Composition order (shared by both roads, pinned by tests): permission checks
are outermost (a role denial is terminal), step-up challenges are inner
(recoverable) — a member without permission must never be coaxed into
reauthenticating. The computed form guarantees this via the terminal
re-evaluation on the challenge path (`forcedFreshFacts` re-evaluation in
example/middleware.go).

## Machine principal semantics

PATs and machine credentials always receive a **plain 403**, never a
challenge: machines cannot reauthenticate interactively, and scoped
credentials must not reach operations reserved for a present human (webx
middleware and strong-profile projection agree; both sides are pinned by
tests in example and webx).

## Golden baseline

`evaluator_golden_test.go` locks the evaluator's deterministic semantics
(stage order / reason codes / challenge projection) across 13 cases: G-1..G-7
boolean and CH-1..CH-6 challenge cases, with CH-6 pinning the per-operation
window parameterization from ADR 0013 batch 1. All pass under an empty product
registry + only built-in rules — passing with an empty registry means the
semantics are generic.
