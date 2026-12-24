# ADR 0021 · Agent-facing quota projection, MCP task protocol and observation, 24h budget/lease scope, first-touch attribution, and GEO page checks

**Status:** Accepted (2026-12-17), implemented.

**Scope:** `quota.Status` available/exhausted projection and `Remaining`, the `platform/mcpx` `Observer` port and observed tool registration, `mcpx.TaskView` / `mcpx.ToolError` and transport-level error mapping, the example-first 24h sliding budget and DB concurrency leases, `platform/attribution` + `analytics` first-touch persistence and identity hook convergence, and `platform/renderx` dynamic `PageChecks`. Design source: docs/superpowers/plans/2026-12-17-geo-agent-commerce-loop.md §3 (D5–D8), §4.3, §4.4, §4.5, §6.

## Context

Agents can already discover tools over MCP and spend monthly quota through reservations, but several contracts are underspecified for a commercial agent loop: `quota.Status` has no single availability projection and the video preflight reports `quota: unknown`; MCP has no call-level observation and no structured retry/next-action error contract; progress polling fields are ad hoc; first-touch attribution does not exist and `AfterRegister` is a post-commit hook that can be replayed when provisioning is pending; and the build-time SEO audit can only check static structure, not per-page factual body content derived from live catalog data.

## Decisions

### 1. `quota.Status` gets an explicit availability projection; legacy `Exceeded()` is unchanged

`quota.Status` keeps its existing fields (`Key`, `Limit`, `Used`, `Granted`, `Reserved`, `Reservations`, `Period`) and gains:

```go
type Status struct {
    // existing fields ...
    Available    int64      // finite: max(0, Limit + Granted - Used - Reserved)
    Unlimited    bool       // Limit < 0
    Mode         string     // "hard" | "soft" (from plan limits limit_mode)
    OverLimit    bool       // actual usage reached/crossed capacity under Mode
    Exhausted    bool       // cannot accept new work right now
    ResetsAt     *time.Time // next period boundary for finite quotas
    Reservations []ReservationBrief
}
```

Semantics are exact and must remain compatible with existing tests:

- **`Status.Exceeded()` is unchanged**: `Limit >= 0 && Used >= Limit+Granted`. It is pinned by existing quota tests, does not subtract `Reserved`, and is not redefined to carry the new projection.
- **`Available`** is `max(0, Limit + Granted - Used - Reserved)` for finite limits and never negative. For an unlimited quota (`Limit < 0`) it returns `0` and `Unlimited = true` signals "no cap".
- **`Mode`** is `hard` or `soft` as configured in plan limits (`limit_mode`), defaulting to `hard`.
- **`OverLimit`** reports whether actual usage has reached or crossed capacity under the mode: finite `hard` mode is true when `Used >= Limit+Granted` (capacity is filled/exceeded); finite `soft` mode is true when `Used > Limit+Granted` (usage actually went past capacity); unlimited is false.
- **`Exhausted`** distinguishes whether new work can be accepted: finite `hard` mode is `Used + Reserved >= Limit + Granted`; `soft` mode is always false (over-limit is allowed); unlimited is always false.
- **`ResetsAt`** is the start of the next UTC period for finite quotas; nil for unlimited quotas.
- **`Remaining(ctx, wsID, key, now)`** is the convenience query returning `Available`, `Unlimited`, `Mode`, `Exhausted`, and `ResetsAt`. `example/internal/video`'s `QuotaPort` exposes `Remaining` and `video_validate` reports the real remaining allowance instead of `quota: unknown`. The quota HTTP usage API and `@ploykit/client` types are updated additively; existing `Exceeded()` fixtures remain green.

### 2. `platform/mcpx` owns an `Observer` port; the composition layer adapts it

`platform/mcpx` defines the port without importing analytics or any business domain:

```go
type ToolCall struct {
    Tool            string
    Outcome         string // bounded: ok | error | timeout | cancelled
    Duration        time.Duration
    PrincipalSource string
    UserID          string
    WorkspaceID     string
    RequestID       string
    ErrorCode       string
}

type Observer interface {
    ToolCalled(ctx context.Context, call ToolCall)
}
```

- The mount accepts an optional `Config.Observer`; nil disables observation with zero overhead beyond the registration check. Tool registration goes through the observed twin of the SDK registration (`mcpx.AddTool`), which extracts principal/request-id/workspace from the request context, measures duration, classifies outcome and error code, and emits one `ToolCall`. It never reads tool argument or result bodies. Unwrapped `mcp.AddTool` registrations are detectable in tests.
- `platform/*` must not import `analytics` or business domains. The `app` composition layer implements an `Observer` adapter that writes a low-cardinality, whitelist-only analytics event (new event type) using the field list above (`tool`, `outcome`, `duration_ms`, `principal_source`, `user_id`, `workspace_id`, `request_id`, `error_code`). Tool names and outcomes are bounded dimensions; arguments, results, raw user content, and free-form labels never enter the event payload.
- Structured logs are a separate channel through the logger for troubleshooting. Logs do not define funnel metrics, and analytics events do not carry argument/result bodies. Tests assert that event payloads and logs contain no sensitive argument/result samples.
- Existing registrations are migrated to the observed helper: `content/adapters/mcp`, `platform/devx/tools.go`, and `example/internal/video/adapters/mcp`. Success, failure, timeout, and scope-denied calls must all produce the correct observation (scope denial is represented by the bounded error outcome plus the stable error code).

### 3. Unified `TaskView` and independent `mcpx.ToolError` mapping

Async tools return a uniform task view:

```go
type TaskView struct {
    ID               string
    Status           string // queued | running | succeeded | failed | interrupted | cancelled
    Stage            string
    Current          int
    Total            int
    ProgressPercent  int // optional, derived
    UpdatedAt        time.Time
    PollAfterSeconds int
    Retryable        bool
    Result           any
    Error            *TaskError
    ResultReuseHint  string // e.g. identical params/idempotency key may reuse a completed result
}
```

- `platform/webx.Error` has only `Status / Code / Message / RetryAfter`; it deliberately has no generic `Details` or `Retryable` fields. `platform/mcpx` therefore defines an independent `ToolError` (`Code`, `Message`, `Retryable`, `RetryAfterSeconds`, `Details`, `NextAction`) and an adapter `ToolErrorFrom(err)`.
- Error classification:
  - `429` rate-limit and `503` transient errors map to `Retryable = true`, a stable `Code`, and `RetryAfterSeconds` derived from `webx.Error.RetryAfter` (whole seconds, rounded up; present when the source carries a hint; retryability does not depend on the hint).
  - Quota exhausted / billing-required errors map to `Retryable = false` with a `NextAction` pointing to purchasing a credit pack or upgrading the plan. Agents are not encouraged to retry infinitely.
  - Parameter, authentication, scope, and unknown errors get stable codes and redacted messages; Go stack traces and SQL text never appear in MCP tool results.
- Example video `video_get_render` returns `TaskView` fields (`stage`, `current`, `total`, `poll_after_seconds`, `retryable`, `result_reuse` hint) while preserving old fields for a compatibility window; workers write stage/progress.
- **Real transport contract test:** the mapping is asserted through the real MCP transport/serialization path (stdio/HTTP or SDK serialization), not only against Go structs. The serialized `structuredContent` / error payload must expose `retryable` and `retry_after_seconds`; tests cover retryable 429/503, non-retryable quota exhaustion with `next_action`, and reuse hints for already-succeeded results.
- Task admission order in the example is: validate input -> cheap precheck (`quota.Available` + wallet `CreditBalance`) -> single-idempotency-key combined admission (plan + wallet, see ADR 0020 §4.3) -> DB concurrency lease -> create task/business row and enqueue work (same transaction or explicit recoverable compensation) -> post-commit delivery. Any failure releases reservations, returns wallet credits to their original lots, and cleans up leases/orphans; work is not created before quota is secured.

### 4. 24h sliding budget and DB leases are example-first

- **24h sliding budget is not monthly quota.** The first implementation lives in `example` (`internal/video` / `cmd/app`): an hourly-bucket or event-table rolling window with transactional check/deduct, explicit timezone and window boundaries, configurable free/paid budgets, and failure/cancel refunds that do not consume budget. `quota.Period`'s monthly semantics are not bent into a mixed daily/24h period. The framework extraction trigger is a second product reusing the primitive or the rule stabilizing enough to extract into `quota` (recorded in ROADMAP when reached).
- **Concurrency limits use DB lease/occupancy records, not an in-process semaphore.** A lease carries id, workspace, kind, expiry, and a uniqueness constraint; an expiry-reclaim worker recovers abandoned leases. Leases are acquired in the same transaction as task creation (or with explicit recoverable compensation) and are released/cleaned on success, failure, cancellation, or crashed workers. The first version remains in example; extraction to `quota`/`mcpx` follows the same second-consumer trigger.

### 5. First-touch attribution: platform parsing, analytics persistence, hook convergence

- **`platform/attribution` has zero business dependencies.** It parses whitelisted `utm_source / utm_medium / utm_campaign / utm_term / utm_content`, `gclid`, and Referer (hostname/origin only), validates length and character whitelists, and builds a `FirstTouch` carrying `first_seen_at`. It provides cookie-name/read/write helpers and capture middleware. It never stores raw query strings or IP addresses.
- **First-touch cookie contract:** `HttpOnly`, `SameSite=Lax`, `Secure` according to HTTPS/`SecureCookie` configuration, configurable TTL, and `first_seen_at` stored with the touch. The first landing with no cookie writes it; an existing cookie is never overwritten. `utm_source=chatgpt.com` with no Referer is explicitly supported. Only whitelisted fields are kept; no raw query or IP is written to the cookie.
- **Cache safety:** document responses that set a first-touch cookie must be marked `Cache-Control: private` (and, where a shared cache still keys on request headers, `Vary: Cookie` or an equivalent per-cookie cache key strategy) so a shared cache cannot serve one user's `Set-Cookie` response to another user. `Vary: Cookie` alone is not a substitute for `Cache-Control: private` on user-specific HTML. Public/CDN-cacheable HTML is not unconditionally given a user cookie. Tests assert that a cached response does not leak a first-touch cookie across users.
- **OAuth preservation:** the cookie uses `SameSite=Lax` with correct path/domain configuration so it survives OAuth state/callback redirects; an integration test proves the first-touch cookie survives the OAuth flow and is readable at callback registration.
- **Persistence:** the `analytics` domain adds a framework migration for `user_attribution` with a unique `user_id` and fields `source`, `medium`, `campaign`, `landing_path`, `referrer_host`, `first_seen_at` (plus whitelisted optional fields). It exposes `RecordFirstTouch`, `GetFirstTouch`, and aggregate read queries. Writes use `INSERT ... ON CONFLICT (user_id) DO NOTHING`; subsequent visits and later UTM parameters never overwrite the first touch, and existing users are not retroactively attributed.
- **Registration/login convergence uses `ChainHooks` in the composition layer** without replacing provisioning/legal hooks:
  - `AfterRegister` reads the first-touch from the request context/cookie and performs an idempotent upsert. No attribution and admin-create paths skip. **A write failure is logged/counted and returns nil**: it must not surface through `ChainHooks`, must not mark `ProvisioningPending`, and must not fail registration. The first-touch cookie remains for retry.
  - `AfterLogin` is a no-op when attribution exists. If attribution is missing and the request still carries the first-touch cookie whose `first_seen_at <= user.created_at` (the app supplies user creation time when needed), it performs the same idempotent upsert, converging the "registration write failed, same browser logs in later" case. Existing users without proof that the cookie predates registration are not backfilled or overwritten. Write failures are logged only and never block login.
  - Tests cover all registration paths (password, verification-code JIT, OAuth JIT persist when a first touch is present; admin create/no attribution skips), repeated triggers are idempotent and produce one row, later UTM does not overwrite, a fake storage failure during registration followed by `AfterLogin` in the same browser yields exactly one row, existing users are not retroactively attributed, and cookie flags/cache/OAuth behavior is verified.
- **Funnel query first version:** an example/app-composition read-only admin query/card joins `user_attribution`, users/PATs, MCP observation events, and orders/payment events. It does not add lateral imports between business domains.

### 6. GEO dynamic `PageChecks` audit rendered visible facts

`renderx.AuditRoutesDeps` gains configurable dynamic checks:

```go
type PageCheck struct {
    Pattern       string // route pattern
    MinBodyChars  int    // optional per-check threshold; zero disables
    Level         string // warn | fail
    RequiredTexts func(props json.RawMessage) []string
}
```

- **Expected texts are derived from loader props / public catalog**, not hard-coded static strings. The function receives the route's loader props JSON and returns the facts that must be visible (for example, the example pricing page derives plan names, prices, currency, and limits from `PublicPlanCatalog` props; site-template checks derive their configured fact set).
- **Only the rendered visible body root is inspected.** Extraction excludes `<head>`, `<script>`, `<style>`, `<noscript>`, JSON-LD blocks, and the `__PLOYKIT_PROPS__` data script. Text present in props or JSON-LD but not rendered into visible DOM counts as missing (a props-only test must fail with `missing_required_text`).
- **New issue kinds** `thin_body` and `missing_required_text` are reported with the configured `Level` (`warn` or `fail`). `--strict-seo` treats fail-level issues as failures and warn-level issues as warnings; the policy is documented and tested.
- **No global hard character threshold** such as "800 chars" is imposed on all pages. `MinBodyChars` is explicit per route/check and disabled when zero. The example pricing page and site-template checks are configured explicitly; routes without checks are not judged by a default body-length rule.

## Consequences

Positive:

- Agents get an exact machine-readable quota projection without breaking the pinned legacy `Exceeded()` behavior; `video_validate` and account tools return real numbers.
- MCP tool calls become observable for funnels and troubleshooting through a platform port with no analytics dependency; tool argument/result bodies never leak into analytics.
- Retry/next-action semantics are transport-visible and machine-actionable, reducing blind retry storms and guiding agents to purchase or upgrade when quota is exhausted.
- First-touch attribution is privacy-bounded, cache-safe, OAuth-safe, and convergent even when the first registration attempt cannot write.
- GEO audits catch the "fact exists in props/JSON-LD but is not visible to the reader" failure mode with per-route warn/fail policy.

Negative / boundaries:

- `user_attribution` is a new framework table and migration; the first funnel query lives in example/app composition, not in a generic reporting domain.
- The 24h sliding budget and DB leases stay in example until a second product justifies framework extraction; `quota.Period` remains monthly.
- Dynamic `PageChecks` require app/product configuration; pages without checks are not globally length-audited.

## Non-goals

- No built-in visitor analytics dashboard beyond the documented boundary; funnel reporting starts as a product-side read query.
- No framework-level 24h quota period or in-process semaphore for concurrency limits.
- No raw UA/query/IP storage for attribution or crawler metrics; no universal body-length rule.
- No change to `webx.Error` to grow generic `Details`/`Retryable` fields; MCP error mapping stays in `platform/mcpx.ToolError`.

## References

- docs/superpowers/plans/2026-12-17-geo-agent-commerce-loop.md — §3 D5–D8, §4.3, §4.4, §4.5, §6
- `quota/quota.go`, `quota/reservation.go`, `example/internal/video/app/ports.go`
- `platform/mcpx/mcpx.go`, `platform/mcpx/observer.go`, `platform/webx/apperr.go`
- `identity/hooks.go`, `identity/chain.go`, `analytics/app/service.go`, `app/feature_provisioning.go`
- `platform/renderx/audit_routes.go`, `platform/metrics/traffic.go`
- docs/api-index.md, docs/api-conventions.md, docs/visitor-analytics.md
- docs/adr/0020-public-plan-catalog-order-purpose-credit-wallet.md — combined plan+wallet admission and order transaction contract
