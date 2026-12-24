# ploykit Platform API Index (consult before writing code)

> The index only points the way; it does not duplicate full content — signature essentials and one-line purposes live here, while complete signatures, semantic details, and evidence live in each package's godoc.
> This is the "**check before write**" anti-corruption anchor: before writing any middleware, helper, port adapter, or contract endpoint, first check whether the platform already offers the capability;
> it pairs with the internal/arch example anti-reinvention test (`example_reinvention_test.go`) — hand-written equivalents on the product side will be flagged red by tests.
> **Maintenance obligation**: the same batch that adds/changes an exported API must add/update entries in this table in lockstep (discipline on par with tools/check_api.py guarding openapi.yaml).

## platform/webx (HTTP fundamentals)

### Route registration and introspection

| Symbol | Signature essentials | Purpose |
|---|---|---|
| Router | `Router` interface: `Handle(pattern, h)` / `HandleFunc(pattern, f)` | The route-registration surface every framework `Mount` function accepts; `*http.ServeMux` satisfies it, so std-mux wiring keeps compiling unchanged |
| Mux | `NewMux() *Mux`; `Handle` / `HandleFunc` (record + delegate), `Routes() []RouteInfo`, `ServeHTTP` | Recording mux wrapping `*http.ServeMux` — the route introspection the std mux lacks (the chi.Walk equivalent): serving behavior is the delegated std mux unchanged, while every registered pattern is recorded |
| RouteInfo | `RouteInfo{Method, Path, Pattern}` | One registered route: `Method` is the pattern's leading HTTP method (`""` for method-less mounts/catch-alls — not endpoints, skip them); `Path` is the pattern minus the method prefix, wildcards kept literal |

### Cross-cutting guards over framework routes (F14 pattern)

`Mount(mux webx.Router, ...)` also solves "my product guard cannot reach framework
routes": wrap the router you pass in, and every framework registration flows
through your guard — no per-domain hook needed:

```go
// guardRouter stacks a product middleware onto everything the framework
// mounts through it (defense-in-depth; membership/authz still apply inside).
type guardRouter struct {
    webx.Router
    guard func(http.Handler) http.Handler
}

func (g guardRouter) Handle(pattern string, h http.Handler) {
    g.Router.Handle(pattern, g.guard(h))
}
func (g guardRouter) HandleFunc(pattern string, f func(http.ResponseWriter, *http.Request)) {
    g.Router.HandleFunc(pattern, f)
}

mux := webx.NewMux()
workspacehttp.Mount(guardRouter{mux, myWriteGuard}, deps) // guard reaches every mounted route
```

Field report (orkome P4): a runtime agent-write fence that could not hook the
webhooks Mount lost its defense-in-depth layer — this pattern restores it.

Runtime contract-test pattern for products: build the production mux as `webx.NewMux()`, mount through the real `Mount` functions, take `mux.Routes()`, skip entries with `Method == ""` (mounts are not endpoints), and diff the remaining `Method + Path` set against the parsed `paths:` object of the OpenAPI spec — fail on any route present on only one side, and pin the total count to the number `tools/check_api.py` reports (the static twin guard). Reference implementation: `example/cmd/app/routes_contract_test.go`. Domains that mount an internal sub-mux under a StripPrefix expose their absolute sub-route infos separately (workspace: `SubrouteInfos()`) — include those in the runtime side.

### Middleware

| Symbol | Signature essentials | Purpose |
|---|---|---|
| CORS | `CORS(allowedOrigins []string, allowCredentials bool)` | Admits cross-origin requests via an Origin allowlist; with credentials, `*` is forbidden in favor of exact echo. **Never hand-write Access-Control-Allow-Origin** |
| Timeout | `Timeout(d time.Duration)` | Falls back to 504 E_TIMEOUT when the deadline arrives with no write started; the handler finishes in its own goroutine and late writes are dropped; must not wrap /ws upgrades or SSE |
| TimeoutExcept | `TimeoutExcept(d, exemptPrefixes ...string)` | Same as Timeout but exempts by path prefix — the passthrough for long-lived routes (/ws, SSE); products previously hand-wrote these exemptions. A matching prefix is FULLY exempt (no context deadline at all) |
| Timeouts | `Timeouts(base time.Duration, overrides map[string]time.Duration)` | The multi-tier form: longest matching prefix wins, a 0 override fully exempts that prefix (handler owns its own deadline), unmatched paths get base. Panics at wiring time on base <= 0 or a negative override. Replaces the nest-two-TimeoutExcept workaround whose outer cap killed handlers managing their own internal deadlines (shuijing: a negotiate route with a 35s self-budget 504'd at the outer 30s cap) |
| BodyLimit | `BodyLimit(n int64)` | Only wraps MaxBytesReader, no pre-reading; 413 semantics are translated uniformly by DecodeJSON |
| BodyLimitByPrefix | `BodyLimitByPrefix(defaultLimit int64, overrides map[string]int64)` | One MaxBytesReader per request whose cap is chosen by the longest matching path prefix (default fallback); the safe replacement for stacking a second BodyLimit (nested MaxBytesReaders keep the tighter cap) or exempting a prefix outright. Wired by the `app` shell (`WithBodyLimit` / `WithBodyLimitPrefixLimits`) for `/api/`, `/auth/`, `/dev/`, `/mcp` |
| BodyLimitExcept | `BodyLimitExcept(n int64, exemptPrefixes ...string)` | Legacy prefix-exemption form: listed prefixes bypass the limit reader entirely (no transport-level byte ceiling), everything else gets `n`; empty prefixes are ignored. **Deprecated in favor of BodyLimitByPrefix.** Pair any raised cap with its own `Timeouts` tier — reading a large body consumes the request-timeout budget |
| Gzip | `Gzip(next http.Handler) http.Handler` | The runtime lane of the compression design (brotli is build-time: `Precompressed`). Compresses text responses (text/*, json, javascript, svg, wasm) for gzip-accepting clients; level-5 cost is microseconds per KB. Parses Accept-Encoding properly (`gzip;q=0` is a refusal, `x-gzip` is not gzip — a substring check gets both wrong). Passes through: Range requests (byte offsets would desync), HEAD, already-encoded bodies (`Precompressed` answered those), non-compressible types. A preset `Content-Length` is NOT a skip (http.FileServer sets one on every small file — honoring it would gut the middleware); it is replaced by the compressed length Stamps `Vary: Accept-Encoding` on every path (deduped via the shared token helper). Wraps everything — it is the outermost response-shaping layer |
| AssetCacheManifest | `AssetCacheManifest(next, files)` / `AssetCacheManifestWithTTL(next, files, ttl)` | **Preferred over AssetCache.** `files` is the build's own asset list (`renderx.ViteManifestFiles(manifest.json)`), so a path is immutable iff the build listed it — no inference, no false positives. Use this whenever the manifest is reachable: the heuristic below cannot distinguish a hand-written `Some-Page-Banner.png` from a real hash, and a false positive pins a replaceable file for a year |
| AssetCache | `AssetCache(next)` / `AssetCacheWithTTL(next, ttl)` | Fallback when no manifest is available. Adds `Cache-Control: public, max-age=31536000, immutable` + a URL-derived `ETag` (with 304 handling) to **content-addressed** asset paths only — a base64url run at the end of the stem, 8–16 chars, carrying a digit or an uppercase letter. **Known false positives** (the reason to prefer AssetCacheManifest): any mixed-case or shouting filename — `Some-Page-Banner.png`, `Hero-Image-Large.jpg`, `DOWNLOAD.png` — is treated as immutable. Headers are attached only to 2xx (never to a 404 — otherwise a stale-build request pins the error for a year). Everything else passes through untouched: HTML must revalidate or a release strands users on an old document, and unhashed files (`/favicon.png`, `/brand/logo.png`) can be replaced in place. **Why it exists**: `http.FileServer` emits no cache headers at all, so every in-site navigation re-downloaded the entry chunk (measured: the same 178KB gzip file fetched twice across one `/login` → `/register` navigation) — undoing the whole first-load budget on every click. Safe because a content hash in the URL means the bytes behind that URL never change |
| CachePrefix | `CachePrefix(rules map[string]string) func(http.Handler) http.Handler` | Cache-Control per path **prefix** for non-hashed public assets (`/shots/`, `/crystals/` …) — the class AssetCache deliberately leaves to the product (they can be replaced in place). Longest-prefix match (deterministic; `/shots/thumbs/` beats `/shots/`), GET/HEAD only, decorates 2xx only (never pin a 404 for the TTL — the mirror image of AssetCache's ruling), and never overwrites a `Cache-Control` the inner handler already set. Unlisted prefixes pass through untouched |
| CachePrefixTTL | `CachePrefixTTL(paths []string, ttl time.Duration)` | The convenience form — `public, max-age=<ttl seconds>`, deliberately WITHOUT `immutable` (in-place-replaceable is exactly why these paths are excluded from AssetCache). `ttl <= 0` clamps to `max-age=0`, never silently falls back to a longer TTL. Recommended with `CachePrefixDefault` wrapped OUTSIDE it: declared directories keep their own TTL, the extension default fills everything the list forgot |
| CachePrefixDefault | `CachePrefixDefault(exts []string, ttl time.Duration)` | Extension-based **fallback** policy for unhashed static files — the backstop against a hand-written prefix list that forgot a directory (field report, stickerscenemaker: `/brand/` and `/assets/works/` unlisted → 358 KiB logo re-downloaded on every navigation). Matches `path.Ext` case-insensitively, entries accept `"png"` and `".PNG"`, emits `public, max-age=<ttl seconds>` (NO `immutable` — an extension says nothing about content addressing). Same discipline as CachePrefix: GET/HEAD only, 2xx only (206 excluded), never decorates an error response, never overwrites an inner Cache-Control. Wire it OUTSIDE the prefix layer — `CachePrefixDefault(exts, fallback)(CachePrefixTTL(paths, dirTTL)(next))` — so specific declarations win and the default only fills gaps. Example wires it around `/brand/`, `/favicon.png` and font files under `frontendHandler` |
| HTMLNoCache | `HTMLNoCache(next)` | Enforces the "HTML must revalidate" ruling AssetCache states but never enforces: every 2xx `text/html` response that carries **no** Cache-Control of its own gets `Cache-Control: no-cache` appended (an inner policy — renderx embed tiers' `max-age=60, stale-while-revalidate=300`, a product's own header — always wins). Why: a release rotates hashed asset URLs and deletes the old chunks; a heuristically cached pre-deploy shell references assets that no longer exist and dies on the first dynamic route import ("Failed to fetch dynamically imported module") until a hard refresh (field report: stickerscenemaker 2026-11-11). GET/HEAD only, 2xx only (206 excluded), non-HTML untouched — same discipline as CachePrefix. Wrap the product's frontend handler itself so the direct mux mount and the renderx `SPA` delegation point inherit one policy (example wires it inside `frontendHandler`; products should mirror that instead of hand-writing the header) |
| Precompressed | `Precompressed(fsys fs.FS) func(http.Handler) http.Handler` | Serves a build-time `.br` sidecar (`app.js.br`) when the client accepts brotli, identity otherwise; always stamps `Vary: Accept-Encoding` (deduped against the outer gzip layer). Answers **before** the file server, so it sets `Content-Type` itself — with `nosniff`, a missing type silently blocks module execution. Passes through non-GET/HEAD and `Range` requests (it can only answer with the whole encoded entity), and refuses cleaned-away or backslash paths. Must sit outside `http.FileServer` but inside the outer gzip layer, which skips bodies that already carry a `Content-Encoding`. Sidecars are produced by `tools/precompress.mjs <dist>` |
| RateLimit | `RateLimit(l Limiter, dimension string, perMinute int, keyFn)` | Rate-limits by the keyFn dimension; over-limit returns 429 E_RATE_LIMITED + Retry-After; inject redisx.GCRALimiter as the backend FailOpenLimiter (no Redis) means limiting is OFF — for single-binary deployments use `webx.NewMemoryLimiter()` (in-process sliding window; per-replica, move to redisx.GCRALimiter when you scale out) |
| Turnstile | `Turnstile(cfg func() TurnstileConfig, hc *http.Client, log *slog.Logger)`; `TurnstileConfig{SiteKey, SecretKey}`, both non-empty = enabled, provider re-read every 30s | Human verification (Cloudflare Turnstile) for bot-facing routes; the browser sends the widget token on the `X-Turnstile-Token` header (HeaderTurnstileToken). Missing token or siteverify success=false → 400 `E_TURNSTILE` (CodeTurnstile); transport-class failure (dial/timeout/non-200/unparseable) → **fail-open + log.Error** — fail-closed would turn a CF outage window into site-wide register/password-reset downtime while the fail-open exposure is bounded to send-cost on routes that are already rate-limited per IP. remoteip prefers the ClientMetadata ctx IP (`ClientIPFrom`), falls back to bare `ClientIP(r)`. Mount through `identityhttp.Deps.BotGuard` (wraps register / send-code / forgot-password / send-verification, outermost on send-verification) and, for a password-only product, `identityhttp.Deps.LoginGuard` (wraps only POST /auth/login — BotGuard deliberately leaves the password door alone, so a product that already configured BotGuard sees no change there; pair it with `SignInForm` / `AdminSignInPage` `turnstileOnPassword`, which makes the password form send the token — both or neither). Boundary: example does not wire either (no Turnstile keys in dev; the nil seam is the disabled state). `identityhttp.Deps.PasswordOnly` (bool, zero = all routes mounted) skips the email/third-party auth route family entirely (register / send-code / verify-code / forgot-password / reset-password / send-verification / verify-email / OAuth / fed) so an admin-provisioned no-SMTP deployment needs no hand-written blocker; pair with the `passwordOnly` LoginPage; boundary: example does not wire it |
| Recover | `Recover(log *slog.Logger)` | Catches handler panics → logs + 500, so connections are never dropped raw |
| AccessLog | `AccessLog(log, trustedProxies ...*net.IPNet)` | Logs method/path/status/ms/ip/user_id/request_id/client_* with severity leveled by status code; must sit inside RequestIDMiddleware |
| SecurityHeaders | `SecurityHeaders(next)` | nosniff / X-Frame-Options DENY / Referrer-Policy / CSP default-src 'none' |
| RequestIDMiddleware | `RequestIDMiddleware(next)` | Generates/passes through X-Request-Id (uuid v7), writes it back to the response header and injects it into ctx |
| ClientMetadata | `ClientMetadata(trustedProxies ...)(next)` | Extracts X-Client-Platform/Version/OS and, with the same trusted-proxy semantics as AccessLog, resolves the client IP; both are injected into the request context (legal acceptance rows read them as evidence) |
| Authenticate | `Authenticate(cfg *AuthConfig, sessions SessionStore, pats PATLookup)` | Dual-channel global authentication (Bearer tk_ → PAT; Cookie → DB validation + sliding renewal); anonymous requests pass through, protected routes additionally mount RequireAuth/P |
| RequireAuth / RequireHuman | `RequireAuth(next)` / `RequireHuman(next)` | Rejects anonymous requests with 401; RequireHuman restricts to browser sessions (PAT/system → 403), dedicated to sensitive operations |
| RequireRecentAuth | `RequireRecentAuth(maxAge)` (mounted after Authenticate) | Step-up (sudo mode): only browser sessions with a fresh `PasswordConfirmedAt` pass; stale or never-confirmed → 403 `E_REAUTH_REQUIRED` + `details.max_age_seconds`, the client stamps via `POST /auth/confirm-password` and retries; PAT/system always 403. No default window — pick explicitly per mount site (ADR 0011; protocol in docs/api-conventions.md) |
| RequireRecentMFA | `RequireRecentMFA(maxAge)` (mounted after Authenticate) | Second-factor twin of RequireRecentAuth: only browser sessions with a fresh `MFAConfirmedAt` pass (TOTP / backup code via `POST /auth/verify-mfa`); stale or never-confirmed → 403 `E_REAUTH_REQUIRED` + `details.max_age_seconds` + `details.factor="mfa"`; PAT/system get a plain 403. Sessions born from a login that completed MFA start confirmed. Boundary: example consumes MFA freshness through the `authorization` catalog (`recent_auth: password_and_mfa`) rather than mounting this middleware directly |
| TransportKind family | `TransportKind` (`TransportNone` / `TransportSessionCookie` / `TransportBearer` / `TransportMixed`); `(*AuthConfig).ClassifyTransport(r)`; `RequireTransportKind(cfg *AuthConfig, kinds ...TransportKind)` | Per-operation transport contract (ADR 0013 batch 3): classifies the wire credential (duplicate cookie/Authorization or cookie+bearer → mixed), rejects mixed transport with 401 `E_AUTH_TRANSPORT_CONFLICT`, missing credential with 401 `E_UNAUTHENTICATED`, unlisted kind with 403 `E_FORBIDDEN`. Mount it before handler logic; `Authorize` classification shares the same classifier. Boundary: example uses `ClassifyTransport` in its strong-profile middleware; `RequireTransportKind` itself is not mounted in example |
| ParseOrigins / ParseTrustedProxies / ClientIP | Parses comma-separated Origin / CIDR lists; ClientIP only trusts X-Forwarded-For from trusted proxies (skipping trusted segments right-to-left) | Input-parsing companions for CORS and AccessLog |

### Authentication and Principal

| Symbol | Signature essentials | Purpose |
|---|---|---|
| Principal | `Principal{UserID, Name, Email, Source, SessionID, PATID, WorkspaceID, Role, Project, Scope, AgentID, IsPlatformAdmin, ImpersonatedBy, PasswordConfirmedAt, MFAConfirmedAt}` | Unified carrier of identity + workspace context; the core of decoupling business domains from identity (arch rule). `PasswordConfirmedAt` (zero = never): the password-proof timestamp, the freshness fact behind RequireRecentAuth (`.PasswordConfirmedWithin(maxAge, now)` predicate); `MFAConfirmedAt` (zero = never): the second-factor proof timestamp behind RequireRecentMFA (`.MFAConfirmedWithin(maxAge, now)` predicate) |
| WithPrincipal / PrincipalFrom / PrincipalFromRequest | ctx injection / retrieval (nil = anonymous) | The Principal context channel |
| Source | `session` / `pat` / `system` constants | Authentication provenance |
| ProjectScope | `ProjectScope{ID, Role}` | Optional second-level scope beneath workspace (the entity is owned by the product) |
| CredentialScope | `.AllowsWorkspace(id)` / `.AllowsPermission(perm)`; three states: nil = unconstrained, empty set = reject all; permission points support "domain:*" wildcards | PAT credential scope narrowing |
| SessionStore / PATLookup | `CreateSession(ctx, in SessionCreate)` (SessionCreate{UserID, IPHash, UserAgent, PasswordConfirmed, Now}) + Verify/Renew/Revoke / `ResolvePAT` | Authentication ports implemented by pgrepo; `PasswordConfirmed=true` births the session already confirmed (password login / registration / password-change paths) |
| PrincipalHolder | The `PrincipalHolder()` middleware (outermost → AccessLog → … → Authenticate) | Allocates a per-request PrincipalCell injected into ctx: Authenticate fills it upon successful auth, and the outer AccessLog reads user_id through the cell (the fix for ctx-derived values not flowing back out); when the cell is absent, AccessLog falls back to reading ctx — behavior unchanged |
| AuthConfig | Cookie name/domain, SessionTTL / AbsoluteTTL, Secure, IPHashSecret (required in production; a first call with an empty salt logs a one-time warning), PATPrefix (empty = DefaultPATPrefix "tk_"); `DefaultAuthConfig()`, `.SetSessionCookie` / `.ClearSessionCookie` | Session cookie configuration and issuance/clearing; the PAT prefix is injected from the same source as the identity side |
| DefaultPATPrefix | The `"tk_"` constant — **the canonical default PAT token prefix** | Default PAT token prefix and the single canonical constant of the PAT chain: wsx.DefaultPATPrefix aliases it, identity/domain.DefaultPATPrefix mirrors it (domain purity — pure stdlib, no framework import), and the internal/arch parity test pins the three default constants to the same `"tk_"` anchor. NOTE: the parity test covers defaults only — a product customizing the prefix must inject the same value into all five runtime sites: `identity/app TokenService.WithPATPrefix`, `identity/adapters/pgrepo Config.PATPrefix`, `webx.AuthConfig.PATPrefix`, `webx.CSRFConfig.PATPrefix`, and `wsx.Hub.PATPrefix` |
| MintToken / HashToken / HashIP | 32-byte random hex / sha256 digest for storage / salted IP fingerprint | Session and PAT token infrastructure |
| Limiter / FailOpenLimiter | The `Allow(ctx, key, perMinute)` abstraction; FailOpen always allows | Rate-limit backend interface and the no-backend fallback |
| P | `P(fn func(w, r, p *Principal)) http.HandlerFunc` | Standard business handler signature: authenticated + Principal injected |

### CSRF and /config

| Symbol | Signature essentials | Purpose |
|---|---|---|
| CSRFConditional | `CSRFConditional(cfg *CSRFConfig, secure bool)` | Enforces CSRF on session requests (JSON envelope errors), exempts PATs; secure=false for local http development |
| CSRFConfig | `Key`, `TrustedOrigins` (host[:port] cross-origin submissions, exact match), `TrustLocalhostAnyPort` (dev convenience: trust `localhost` / `127.0.0.1` / `[::1]` on any port), **`ExemptPrefixes` (exempts all methods under a prefix, for server-to-server callbacks such as /webhooks/billing/)**, `PATPrefix` | The CSRF configuration |
| DeriveCSRFKey | `DeriveCSRFKey(signingSecret []byte)` | Derives an independent CSRF key from the session signing secret, preventing key reuse |
| CSRFMaskedToken | `CSRFMaskedToken(r)` | Returns the masked token for the current request (used by /config and template injection) |
| RequireScope | `RequireScope(required ...string)` | **The default PAT-scope enforcement gate** for machine-facing endpoints (shapes that bypass authz): a PAT missing any required permission domain -> 403; sessions and anonymous requests pass. Mount right after Authenticate. Skipping it while building your own actor = every PAT passes with full power (risk-engine #12) |
| RequireWorkspaceScope | `RequireWorkspaceScope()` | PAT workspace bounding for fixed single-workspace contexts (outside the declared list -> 403); request-derived workspaces still go through authz.CanIn in the handler. Boundary: example does not mount it (its workspace routes use authz.CanIn) |
| ConfigHandler | `ConfigHandler(d ConfigDeps) http.HandlerFunc` | The GET /config handler: always outputs `{csrf_token, oauth_providers, billing_channels}` — the hard contract behind @ploykit/client CSRF bootstrap |
| ConfigDeps | `OAuthProviders` / `BillingChannels` function injection (nil → empty arrays); `Extra func() map[string]any` — returned key-value pairs are merged verbatim into the response body (Extra wins on conflicts; nil-safe) | Optional extension surface of /config; platform does not import business domains; public settings-domain configuration such as announcements/maintenance mode is delivered through `Extra` |

### Inbound webhook signatures (Svix)

`SvixVerify` / `SvixHeaders` verify **Svix-signed** inbound webhooks (Resend, Clerk and much of the SaaS ecosystem). For ploykit's own outbound webhook signature format (`X-Signature` / `X-Signature-Old`), use `platform/whsign` (next section). Boundary: example does not call the Svix helpers (ploykit's own webhook receiver path uses `whsign`); they are for products receiving third-party Svix webhooks.

| Symbol | Signature essentials | Purpose |
|---|---|---|
| SvixVerify | `SvixVerify(secret, msgID, timestamp, signature string, body []byte) bool` | Verifies a Svix-signed inbound webhook (the scheme behind Resend, Clerk and much of the SaaS ecosystem) against the RAW request body. Secret is the usual `whsec_<base64>` form (raw base64 accepted); the signature header carries space-separated `v1,<sig>` candidates, any constant-time match passes; timestamps outside ±SvixTolerance (5 minutes) are rejected as replays. Read the body once (webx.DecodeJSON consumes it — capture the raw bytes first or re-read via r.GetBody) |
| SvixHeaders | `SvixHeaders(r *http.Request) (msgID, timestamp, signature string)` | Extracts the `svix-id` / `svix-timestamp` / `svix-signature` triple; missing headers come back empty and SvixVerify then fails |
| SvixTolerance | `const SvixTolerance = 5 * time.Minute` | The allowed clock skew (the Svix standard); the anti-replay window |

### Health and connection pool

| Symbol | Signature essentials | Purpose |
|---|---|---|
| NewHealth | `NewHealth() *Health`; `.AddCheck(name, CheckFunc)` chainable | Health check aggregator |
| Health.Liveness / Readiness | Liveness always returns 200; readiness runs all checks concurrently with a 2s per-item timeout and on failure returns 503 listing the failed items | Probes for /healthz and /readyz |
| PoolStats | `PoolStats(pool *pgxpool.Pool) (acquired, idle, total int32)` | Connection pool counters, surfaced by `/debug/pool` (authenticated; platform admin or `DevDebugPool`) — not `/readyz`, which runs the DB ping + worker checks only |

### Responses and the apperr constructor family

| Symbol | Signature essentials | Purpose |
|---|---|---|
| WriteJSON / WriteError | `WriteJSON(w, status, v)` / `WriteError(w, status, code, message, details)` | Unified JSON egress |
| ErrorBody | `{error, message, details?}` | The framework-wide error body contract (docs/openapi.yaml) |
| DecodeJSON | `DecodeJSON(w, r, &dst) bool` | Strict decoding: unknown fields are errors; BodyLimit exceeded → 413 E_PAYLOAD_TOO_LARGE |
| DecodeJSONKnown | `DecodeJSONKnown(w, r, &dst) (unknown []string, ok bool)` | Evolution-friendly counterpart: valid JSON decodes into `dst` (type mismatches still 400) while unknown field names are returned instead of rejected — lets a handler tolerate a newer client while observing what it ignored. Decode failures map to JSON terms (never raw transport/Go error text) |
| WriteErr | `WriteErr(w, err)` | Maps webx.Error by its status code; everything else becomes 500 and logs the original error. When the error carries `Error.RetryAfter` it also sets the `Retry-After` header (whole seconds, rounded up) and mirrors the value into `details.retry_after_seconds` — the body copy exists because browser JS cannot read headers cross-origin without CORS exposure |
| Error / NewError | `Error{Status, Code, Message}` | Structured business errors at the service layer |
| NewValidation / NewUnauthenticated / NewForbidden / NewNotFound / NewConflict / NewRateLimited / NewQuotaExceeded | 400 / 401 / 403 / 404 / 409 / 429 / 402 + fixed codes | The apperr constructor family (returned by the service layer, materialized by handlers via WriteErr) |
| NewRateLimitedRetry | `NewRateLimitedRetry(msg, after time.Duration) *Error` | NewRateLimited plus the wait hint: emits Retry-After + details.retry_after_seconds. Use it whenever the code can compute when the limit lifts (identity's sliding-window login limiter does: time until the oldest failed attempt ages out); a bare 429 leaves clients guessing |
| ParsePagination | `ParsePagination(r, defaultSize, maxSize) Pagination` (`PageNum, PageSize`, `.Offset()`) | Reads `?pageNum=&pageSize=` and clamps: pageNum<1 or non-numeric → 1; pageSize<1 or non-numeric → defaultSize; pageSize>maxSize → maxSize. Clamping (not rejecting) is deliberate — pagination is never a reason a read should fail, and per-handler invented rules are how "pageSize=999 honored here, clamped there, ignored elsewhere" happens. Pass 0/0 for `DefaultPageSize`(20)/`MaxPageSize`(100). Boundary: example does not call it (its list handlers clamp their own fixed sizes) |
| ErrUnauthenticated / ErrForbidden / ErrNotFound / ErrValidation / ErrConflict / ErrInternal / ErrTimeout / ErrPayloadTooLarge / ErrUnavailable | Common code + status pairings written straight to the response | Handler-side error shorthand family |
| Code* constants | `E_UNAUTHENTICATED`…`E_UNAVAILABLE` (11), plus `E_REAUTH_REQUIRED` / `E_AUTH_TRANSPORT_CONFLICT` / `E_TURNSTILE` — 14 in total | The cross-stack shared error-code vocabulary (the product-facing contract; `docs/openapi.yaml` `Error` schema mirrors it) |

### Request identification and client metadata

| Symbol | Signature essentials | Purpose |
|---|---|---|
| HeaderRequestID / RequestIDFromCtx / RequestID | The `"X-Request-Id"` constant / ctx retrieval ("" before the middleware) / direct request-header read | Request identification readers (for audit and log correlation) |
| HeaderClientPlatform / HeaderClientVersion / HeaderClientOS, ClientUnknown, ClientMetadataFrom | X-Client-* header constants and ctx reads (default "unknown") | Readers for client self-reported metadata |
| WithClientIP / ClientIPFrom | `WithClientIP(ctx, ip)` / `ClientIPFrom(ctx) string` ("" before the ClientMetadata middleware) | Client-IP ctx carrier pair — acceptance evidence and any downstream consumer read the resolved IP off the context |

## platform/whsign (ploykit webhook delivery signatures)

Zero-dependency leaf (stdlib only) implementing the ploykit outbound webhook signature protocol so receivers can verify deliveries without importing the webhooks domain. `X-Signature` = `sha256=` + hex(HMAC-SHA256(secret, "<unixSeconds>." + rawBody)); `X-Signature-Old` carries the previous secret's signature during the 24h rotation window; deliveries also send `X-Timestamp`, `X-Event-Id` (dedupe key), `X-Event-Type`, `X-Delivery-Id`. `webhooks/app` delegates to this package, so sender and receivers share one protocol definition. Wired: example's webhooks delivery signing.

| Symbol | Signature essentials | Purpose |
|---|---|---|
| Sign / VerifySign | `Sign(secret string, timestamp time.Time, body []byte) string` / `VerifySign(secret string, timestamp time.Time, body []byte, signature string) bool` | Compute / constant-time check `X-Signature` over the RAW request body (before any decoding) |
| VerifySignWithWindow | `VerifySignWithWindow(secret string, ts time.Time, body []byte, signature string, maxAge time.Duration, now time.Time) bool` | VerifySign plus the replay check (timestamp must be within maxAge of now in either direction) — receivers should prefer this over bare VerifySign |
| VerifySignAny | `VerifySignAny(secrets []string, timestamp time.Time, body []byte, signature string) bool` | Tries each candidate secret in order (current first, then the rotated-out one) — the receiver counterpart of the `X-Signature` / `X-Signature-Old` dual header |
| RecommendedReplayWindow / OldSecretTTL | `5 * time.Minute` / `24 * time.Hour` | ploykit's own receiver replay window and the secret-rotation overlap window |

## platform/wsx (WebSocket realtime layer)

| Symbol | Signature essentials | Purpose |
|---|---|---|
| NewHub | `NewHub(log *slog.Logger) *Hub` | Room registry + gorilla upgrader; the single entry point for hub construction |
| Hub.BroadcastEvent | `BroadcastEvent(ctx, scope, event string, payload []byte, eventID string) error` | The public broadcast entry for products (the payload rides a public wswire.Frame — products import platform/wswire directly for the type); an empty eventID auto-generates a UUIDv7 |
| Hub.Broadcast / SendToUser / DeliverRemote | Delivers by scope (also publishes outward when a Relay is attached) / unicast to a user room / remote messages are dispatched locally only (the second gate of loop suppression) | Frame-level operations (most products only need BroadcastEvent) |
| Hub.ServeWS / Rooms / RoomSize | Upgrade entry (Origin validation: same-origin is always allowed, allowlist next) / room count / room size | Route mounting and monitoring observability |
| WorkspaceScope / UserScope | `WorkspaceScope(workspaceID)` / `UserScope(userID)` → `"workspace:<id>"` / `"user:<id>"` | Scope key construction. **Never hand-assemble the "workspace:" prefix** (guarded by arch tests) |
| MemberGate | `MemberGate(lookup func(ctx, workspaceID, userID) (bool, error)) WorkspaceMember` | Workspace room membership gate: p==nil / lookup error → false (fail-closed); platform admins exempt |
| WorkspaceMember / PATResolve / Authorize types | Three closure-injection ports | The injection surface decoupling the hub from business domains (composed at the root with the workspace repository / identity token service) |
| RegisterScope / RegisterCapability / Capabilities | Lexical validation ([a-z0-9_], ≤32), errors on reserved names and duplicate registration, not concurrency-safe; `Capabilities()` = framework built-ins + product registrations (lexicographic) | Product-defined room scopes and capability words |
| Hub assembly fields | `Log` `Metrics` `Authorize` `WorkspaceMember` `PATResolve` `PATPrefix` `OnSubscribe` `OnUnsubscribe` `AllowedOrigins` `Capabilities` `Relay` | The composition-root assembly surface; Relay is an inline interface (`PublishOut(ctx, scope, frame)`, wired to relayx); PATPrefix must be injected from the same source as the identity side |
| DefaultPATPrefix | Aliases `webx.DefaultPATPrefix` (`"tk_"`) | The fallback for the Hub.PATPrefix option when empty (option semantics unchanged); the internal/arch parity test pins mint (identity/domain), parse (webx) and this WS auth gate to the same anchor |
| Broadcaster / Metrics interfaces | `Broadcast + SendToUser` / `Incr + Gauge` | The minimal dependency surface for event-bridge and metrics injection |

## platform/wswire (WebSocket wire vocabulary)

The WS wire protocol vocabulary is a public platform package so that products building typed WS clients share one source of truth with the framework instead of vendoring drift-prone copies. Products register their own scope/capability names via RegisterScope/RegisterCapability; the framework reserves the scope names workspace/user and the capability names batch/notification/workspace. wsx re-exports RegisterScope/RegisterCapability for convenience.

| Symbol | Signature essentials | Purpose |
|---|---|---|
| Frame | `Frame{Type, Payload json.RawMessage, EventID}` (JSON: `type` / `payload` / `event_id`) | The wire frame every WS peer sends and receives — shared by the wsx Hub, the relayx envelope, and product-side typed WS clients |
| Ctrl* constants / ConnectedFrameType | `CtrlAuth` / `CtrlSubscribe` / `CtrlUnsub` / `ConnectedFrameType` = `"connected"`; `ConfirmPrefix` = `"confirmed:"` / `RejectedPrefix` = `"rejected:"` | Control-frame type vocabulary plus the server hello and subscribe ack/nack prefixes |
| Scope* / Cap* constants | `ScopeWorkspace` = workspace / `ScopeUser` = user; `CapBatch` / `CapNotification` / `CapWorkspace` | Framework-reserved scope and capability names — rejected by the registration functions |
| RegisterScope / RegisterCapability / IsRegisteredScope | Lexical validation ([a-z0-9_], ≤32, leading lowercase letter), errors on reserved names and duplicate registration, not concurrency-safe; `IsRegisteredScope` probes product registrations (built-ins do not count) | Product-defined room scopes and capability words; register at assembly time |
| Capabilities | `Capabilities() []string` | Framework built-ins (batch, notification, workspace) plus product registrations, lexicographic |
| ScopeKey | `ScopeKey(prefix, id)` → `"<prefix>:<id>"` | Scope-key assembly; wsx.WorkspaceScope / UserScope build on it — never hand-assemble the "workspace:" prefix |
| WSName | `WSName(dotEvent)` → `"a.b"` becomes `"a:b"` | Dot-form event name → WS frame-type name mapping |

## platform/renderx (Rendering: SSR / prerender / SEO)

### Build and assets

| Symbol | Signature essentials | Purpose |
|---|---|---|
| BuildSSRBundle | `BuildSSRBundle(opts BuildOptions) ([]byte, error)` | esbuild Go API producing a single-file IIFE bundle (parameters such as neutral/iife/jsx automatic are hard-coded and non-configurable, §5.3) |
| BuildOptions | `EntryPoints` / `AbsWorkingDir` / `NodePaths` / `Alias` | The only mutable surface of the build chain |
| DefaultSSRAliases | `DefaultSSRAliases(webDir, packagesDir string) map[string]string` | Pins the react family / react-query / @ploykit/* to a single physical copy — guards against duplicate react (hook crashes, Contexts not interoperating) |
| ParseViteManifest | `ParseViteManifest(data []byte, entryKey string) (ViteAssets, error)` | Parses vite manifest.json for hydration assets (empty entryKey = "index.html") |
| ParseShellHead / ShellHead | `ParseShellHead(shellHTML string) ShellHead`; `ShellHead{HeadTags []HeadEntry, HTMLAttrs, BodyAttrs map[string]string}` | Pure, never-failing extraction of the Vite shell's inheritable head (link/meta minus stylesheet/charset/viewport; modulepreload/icon/theme-color kept) plus html/body open-tag attrs (lang stripped — Document.Lang owns it). Attach to `ViteAssets.Shell` once per process; RenderDocument emits inherited entries after the viewport fallback and before the page's own head/CSS, page entries winning (tag, rel/name/property) collisions (rendering.md §5.6.2) |
| UnknownPathPolicy | `UnknownPathSPAShell` (default) / `UnknownPathNotFound` | What a GET matching no route/embed/cache layer gets: the SPA shell with 200, or the shell DOCUMENT downgraded to 404 (recommended — a 200 shell on garbage URLs is an indexable soft-404; field report: GSC exposure on shell URLs). Under not-found, static files the SPA handler serves for real (assets, favicon) keep their genuine statuses; only the HTML shell response becomes 404. Registering a path as ModeCSR in the route table does NOT exempt it from this policy (ModeCSR is projection metadata) — mount real-200 CSR paths ahead of renderx |
| ViteBuildID / OutputVersion | `ViteBuildID(data []byte) string`; `OutputVersion` const | Build identifier = sha256 of (`OutputVersion` + manifest): a frontend rebuild or a renderer-output change both rotate the ID, so caches never survive either |
| MethodPolicy | `MethodsToSPA` (default) / `MethodsNotAllowed` | What a POST/PUT/PATCH/DELETE/OPTIONS matching no registered route gets. Mounted as the "/" catch-all the handler receives every request no route claimed; the zero value hands those to the SPA handler, which answers with the shell and 200 — a success to any client that checks only the status. `MethodsNotAllowed` answers 405 + `Allow: GET, HEAD` without running the SPA handler (the answer a static host gives; tier header `error`). Keep the default only while something behind the SPA handler chain serves writes of its own; registered API routes are unaffected either way |
| ViteAssets | `{CSS []string, JS []string, Shell ShellHead, BaseURL string}` | The data source for the template injection slots {{CSS_LINKS}}/{{HYDRATE_SCRIPT}}, plus the shell-inheritance and URL-absolutization options that travel with the assets into every assembled document: `Shell` (from ParseShellHead) makes documents inherit the Vite shell's favicon/theme-color/modulepreload and html/body attrs; `BaseURL` (absolute http(s) origin, empty/malformed = no-op) absolutizes relative og:image/twitter:image/og:url. Attach both once after ParseViteManifest — RenderOnce, the Handler, Service refresh and Prerender all read them from the same assets value |
| RenderOnce | `RenderOnce(ctx, r Renderer, pageID, location string, props json.RawMessage, lang string, assets ViteAssets, hydrate Hydrate) (CacheEntry, error)` | **One-shot render entry**: single page -> complete HTML (no cache/HTTP layer); the same assembly prerender / handler misses / cache backfill share. Draft previews, email rendering and debugging call it directly - semantics identical to the prerender pipeline (props normalization, empty-output and <title> checks). `hydrate=HydrateNone` omits the props script and the client entry (zero-JS page); the route's `hydrate` field is the caller-supplied source (rendering.md §2.1). `assets.Shell`/`assets.BaseURL` apply here too, so direct preview callers get shell inheritance and og absolutization for free |
| Hydrate | `type Hydrate string`; `HydrateLoad` / `HydrateNone` | Second axis of the route projection, orthogonal to `Mode`: whether the produced HTML needs any browser JS afterwards. Empty string normalizes to `load`, so a legacy route table upgrades in place. `none` on a `csr` route is rejected at startup reconciliation (a CSR page that never mounts renders nothing) |

### Engine and runtime

| Symbol | Signature essentials | Purpose |
|---|---|---|
| NewEnginePool | `NewEnginePool(bundle []byte, opts PoolOptions) (*EnginePool, error)` | Pre-warms the QuickJS sandbox instance pool; any instance failing fails the whole pool (explodes at startup) |
| PoolOptions / DefaultPoolSize | `Size` / `MemoryLimit` / `RenderTimeout` / `AcquireTimeout` / `Prelude`, zero values take defaults (min(NumCPU,4) / 512MB / 3s / 5s / DefaultPrelude). `AcquireTimeout` bounds how long a render waits for a free instance when the pool is saturated (waiting is not part of `RenderTimeout`); past it `Render` returns `ErrPoolBusy` and the Handler answers 503 + `Retry-After` unless a stale copy exists (the page is not poisoned) | Pool tuning |
| EnginePool.Render / Routes / Close | Renders one page (directives are collected with per-render isolation) / queries the bundle's route table / drains | The Renderer interface implementation, shared by runtime and build time |
| Handler | `Handler(deps HandlerDeps) http.Handler` | Four-layer runtime matching: embed exact → static cache GetOrLoad → poison-page blacklist/stale fallback → SPA fallback (the delegation point for product handlers; may include its own asset serving). **The HTML ETag is a composite BuildID fingerprint** `sha256(buildID+NUL+page fingerprint)` — a pure props fingerprint is invariant across builds, and after a redeploy a 304 would hold stale HTML referencing deleted assets, hence the BuildID must be composited. When `ExtraHead` injects a non-empty string, the fingerprint chains `NUL + "extra:" + sha256(injected)` first, so changing the dynamic head setting invalidates old If-None-Match values (200 with the new head); nil/empty ExtraHead keeps the ETag byte-identical to the previous behavior |
| HandlerDeps | `PrerenderFS` `SPA` `Cache` `Renderer` `Routes` `BuildID` `CacheControl` `ErrorPage` `Warn` `Assets` `Lang` `LangFor` `Registry` `PoisonTTL` `ShellMeta` `ExtraHead` `NotFoundHTML` `UnknownPath` `Methods` | The mounting dependency surface (panics when Cache/Renderer/BuildID is missing, or on an unknown `UnknownPath` / `Methods` value). SPA product-side discipline: missing assets (last segment contains a dot) must 404, never fake success with a 200 shell page. `UnknownPath: UnknownPathNotFound` (recommended for new deployments) downgrades only the SPA fallback shell document to an honest 404 — humans still get the shell bytes (client-side routing boots from them) and real static files keep their statuses; `UnknownPathSPAShell` (zero-value default) keeps the v0.15.0 200 shell. `Methods: MethodsNotAllowed` (recommended once the SPA handler chain serves no writes) turns an unmatched write into 405 instead of a 200 shell. `ShellMeta` injects prepared meta (e.g. noindex) into every shell response (validated at construction; malformed entries panic). `ExtraHead` optionally injects dynamic per-response head entries into every HTML document served (embed/cache/render/stale full documents, SPA shell, 404 shell); see the ExtraHead row below. `NotFoundHTML` optionally replaces an SPA-shell 404 response with a pre-rendered document (status 404, `text/html; charset=utf-8`, `Cache-Control: no-cache`, `X-Robots-Tag: noindex`, `X-Renderx-Tier: spa`, HEAD no body, ExtraHead applied); the SPA handler still runs first so real static files (assets, `robots.txt`, favicon, icons) and redirects pass through unchanged, and nil keeps the shell fallback, which also always carries `X-Robots-Tag: noindex`. GET/HEAD trailing-slash paths 301 to the slash-less form when they match a static route or embed snapshot (including dotted params such as `/sites/example.com/`), while unrouted asset-shaped dotted paths remain exempt; non-GET/HEAD requests are unchanged |
| ExtraHead | `HandlerDeps.ExtraHead func(ctx context.Context, path string) []HeadEntry` (optional; also passed through `DevHandlerDeps.ExtraHead`; nil = zero behavior change) | Dynamic response-time head injection for site-wide settings such as search-engine verification metas. Entries are evaluated per request path at serve time and inserted before `</head>` (full documents: after existing head entries; SPA/404 shells: after `ShellMeta`). They pass the same `renderHeadEntry` fence as page directives (tag/attr allowlist, executable script/iframe/object/embed/frame/applet/base and `http-equiv` denied; JSON-LD only via the existing narrow exception); a malformed dynamic entry never panics a request — it is skipped and reported through `Warn`. A page's own head entry with the same identity key (`headKey`'s tag + rel/name/property rule, plus `meta charset` and `title`) wins over ExtraHead; on SPA shells ShellMeta wins same-key collisions. Injection never changes cached HTML bytes or cache keys. Full-document ETags include a digest of the injected string (old If-None-Match gets 200 when the setting changes); for SPA shells whose ShellMeta+ExtraHead injection string is non-empty, `If-None-Match`/`If-Modified-Since` are stripped before delegating to the SPA handler so an HTML shell cannot answer 304 with a stale head (asset-shaped paths keep their normal conditional behavior) |
| HeaderTier / Tier* | `HeaderTier = "X-Renderx-Tier"`; values `TierEmbed` `TierCache` `TierRender` `TierStale` `TierSPA` `TierAsset` `TierError` `TierRobots` `TierSitemap` `TierIndexNowKey` | The serving-layer response header every Handler/SEO-companion response carries (which layer answered: embed / cache / on-the-spot render / stale / SPA shell / asset / error page / robots / sitemap / indexnow-key). `TierStale` covers both stale forms: the `no-cache` fallback when a render fails, and — with `CacheConfig.MaxStale` — an expired copy served at once while a background rebuild runs. Consumed by `metrics.Mount.Traffic`; a CDN caching the HTML replays the origin response's header |
| NewDevHandler | `NewDevHandler(deps DevHandlerDeps) (*DevHandler, error)` | Dev mode: mtime-polling rebuild of bundle sources + memory-only cache; what you refresh is what you see |
| Invalidate / Refresh (incl. Service) | `Invalidate(ctx, pattern, params)` walks the invalidation-graph closure clearing memory + disk; `Refresh` = invalidate + async re-render writing the cache | Post-release invalidation and warming; `RegisterService(s *Service)` registers the global service (later registrations override) |

### Data-plane registry

| Symbol | Signature essentials | Purpose |
|---|---|---|
| RegisterPaths / RegisterLoader / RegisterDep | `RegisterPaths(pattern, PathsFn)` / `RegisterLoader(pattern, LoaderFn)` / `RegisterDep(pagePattern, dependsOnPattern)` (convenience entries on the default registry; `NewRegistry()` for instance isolation) | The data-plane trio (§5.7): Paths enumeration, Loader data fetching, invalidation graph edges |
| Reconcile | `Reconcile(routes []RouteSpec) error` | Reconciles registered keys against the route table character by character — drift explodes at startup, not at render time |
| ReconcileEngine | `ReconcileEngine(ctx, r Renderer) error` | The reconciliation entry on the bundle route-table projection side |
| RouteSpec / Params / PagePath / Match / ExpandPath / ValidParamValue / ValidateParams | `RouteSpec{Path, PageID, Render Mode}`; :param matching/backfill/allowlist validation (prevents path traversal and cache poisoning) | Parameterized routing infrastructure |
| Mode | The two values `ModeStatic` / `ModeCSR` | The render field of the route table (in v1 the configuration surface equals the capability surface) |

### Cache

| Symbol | Signature essentials | Purpose |
|---|---|---|
| NewLayeredCache | `NewLayeredCache(cfg CacheConfig) (*LayeredCache, error)` | In-memory LRU (default 1024 pages) layered over disk; buildId versioning + singleflight against miss storms |
| CacheConfig / CacheEntry | `BuildID` (required) / `MemPages` / `TTL` / `Disk *storagex.LocalBackend`; opt-in stale-while-revalidate: `MaxStale` (an entry expired for at most this long is served at once while one background rebuild runs; a rebuild that finds the page gone evicts it; an invalidation discards a rebuild still in flight) / `RefreshTimeout` (30s); disk upkeep: `DiskMaxAge` (0 = TTL + MaxStale, negative = off) / `DiskSweepInterval` (0 = 5m) / `Warn func(error)` for asynchronous failures; entry = HTML + PropsSHA256 + BuiltAt + BuildID | Layered configuration and entry shape (ETag / reconciliation material) |
| LayeredCache methods | `Get` / `GetOrLoad` / `GetOrLoadHit` / `GetStale` / `Put` / `Delete` / `EvictMatching` / `Keys` / `PurgeForeign` / `Fresh` / `SetWarn` | The cache operation surface (GetStale feeds the Handler stale fallback; GetOrLoadHit = GetOrLoad + a hit report for serving-layer observation — with MaxStale on, Fresh tells a fresh hit from an expired copy handed out while refreshing; SetWarn routes disk-write and background-rebuild failures to a log sink) |
| PropsSHA256 | `PropsSHA256(propsJSON []byte) string` | The props fingerprint |

### Directives and SEO

| Symbol | Signature essentials | Purpose |
|---|---|---|
| NewSink / Directive / HeadEntries | `NewSink() *DirectiveSink` appends with per-render isolation; `Directive{Kind, Payload, Seq}` (head/status); `HeadEntries(dirs)` parses | The directive channel (§5.5); override/dedup policy belongs to @ploykit/ui. Head serialization denies executable `script`/`iframe`/`object`/`embed`/`frame`/`applet`/`base` tags and `http-equiv`; the single exception is `script[type="application/ld+json"]` (type only, valid JSON body, `<` escaped to `\u003c`) — emitted by `@ploykit/hooks` `useJsonLd` and upserted as a singleton by `@ploykit/runtime` |
| Prerender | `Prerender(ctx, deps PrerenderDeps) (PrerenderManifest, error)` | Build-time pipeline: full rendering of static pages without Loaders + Warm preheating + built-in consistency assertions + render-manifest.json |
| NewSitemapHandlers | `NewSitemapHandlers(routes, baseURL, SitemapOptions) (primary, shard http.Handler)` | Primary `/sitemap.xml` + shard handler over ONE shared `sitemapService`: the base URL snapshot (and, with `CacheTTL` > 0, the base and per-shard materialized caches) is shared instead of every handler enumerating the Paths registry independently. Prefer this in product wiring; `SitemapHandler` / `SitemapShardHandler` remain for compatibility (each builds its own service) |
| SitemapHandler | `SitemapHandler(routes, baseURL, SitemapOptions) http.Handler` | /sitemap.xml: all static routes plus parameterized routes enumerated via Paths; baseURL must be an absolute http(s) origin (malformed ⇒ construction-time panic); mount only when you have one. Generation is split into base enumeration (route, location, params — Filter/Paths only, sorted by loc) and range materialization (lastmod/alternates). With `ShardSize` > 0 and more entries than `ShardSize`, the primary route serves a `<sitemapindex>` computed from the base count ONLY — it never invokes `Lastmod`/`LastmodBatch`/`Alternates`/`AlternatesBatch`; with entries ≤ `ShardSize` (or `ShardSize` = 0) it materializes the whole set and serves the plain `<urlset>` byte-identical to the pre-sharding output. `Alternates(location)` adds `<xhtml:link rel="alternate" hreflang="..." href="..."/>` per URL (relative hrefs absolutized against baseURL; `xmlns:xhtml` declared only when at least one alternate is emitted). `CacheTTL` > 0 caches the base snapshot and materialized entries; 0 = per-request generation |
| SitemapOptions | `Filter` / `Lastmod` / `LastmodBatch` / `Registry` / `ShardSize` / `ShardPathPrefix` / `Alternates` / `AlternatesBatch` / `CacheTTL` / `Warn` | Sitemap generation surface. `LastmodBatch(ctx, []SitemapQuery) (map[Location]time.Time, error)` and `AlternatesBatch(ctx, []SitemapQuery) (map[Location][]SitemapAlternate, error)` run ONCE per materialized range (whole set in single-file mode, the shard slice [start,end) in sharded mode); locations present in the batch map are final (nil alternate slice = handled, no alternates), misses fall back to the per-URL `Lastmod`/`Alternates`, and a batch error warns via `Warn` and degrades to the per-URL fallbacks (or omits lastmod/alternates when none are configured). `CacheTTL` > 0 caches the base snapshot once per TTL (shared across primary+shards via `NewSitemapHandlers`) and materialized slices per shard index; 0 = no cache, but a shard still materializes only its own slice (base enumeration without lastmod/alternates runs per request). `ShardSize` < 0 or a malformed `ShardPathPrefix` panics at construction; `ShardPathPrefix` defaults to `/sitemaps` and must start with `/` and not end with `/` |
| SitemapShardHandler | `SitemapShardHandler(routes, baseURL, SitemapOptions) http.Handler` | Serves `/sitemap-<n>.xml` shard files; mount it under `ShardPathPrefix`. Reads the shard number from the request path's last segment, which must match `^sitemap-([1-9][0-9]*)\.xml$`; anything else, an out-of-range shard, or a configuration with no sharding (`ShardSize` = 0 or entries ≤ `ShardSize`) answers 404. Materializes ONLY its own slice `[start,end)` of the base list (Filter/Lastmod/Alternates/Registry), so shard content matches the index without per-shard full-set lastmod/alternates work. GET/HEAD only (405 otherwise); carries `X-Renderx-Tier: sitemap` and `Content-Type: application/xml; charset=utf-8` |
| SitemapQuery | `SitemapQuery{Route RouteSpec, Location string, Params Params}` | One base sitemap URL handed to the batch callbacks; `Location` is the root-relative path (`/blog/hello`, same value Filter/Lastmod receive) and is the map key for batch results |
| RobotsHandler | `RobotsHandler(RobotsOptions{SitemapURL, Disallow, Extra}) http.Handler` | /robots.txt: one `User-agent: *` group + verbatim Extra lines + the Sitemap pointer. Malformed options panic at wiring time (newlines anywhere, `#` in Disallow, non-absolute SitemapURL). `SitemapURL` normally points at your SitemapHandler route — use them as a pair |
| AuditSEO | `AuditSEO(doc []byte) SEOSignals{Title, Description, Canonical, CanonicalCount}` | Extracts the head SEO signals from a rendered document (understands this package's own serialization, HTML-unescapes values; CanonicalCount >1 = duplicate canonicals, the SSR path does not dedupe). Build chains audit prerendered artifacts with it — `example/cmd/render` fails the build on a missing title, warns on missing/duplicate description·canonical |
| AuditRoutes | `AuditRoutes(ctx, AuditRoutesDeps) (RouteAuditReport, error)`; `AuditRoutesDeps{Renderer, Routes, Registry, BuildID, Assets, Lang, LangFor, PageChecks []PageCheck, Warn}`; `RouteAuditReport{Pages, Issues []RouteAuditIssue{Path, Kind, Detail, Level}}` | In-memory runtime SEO audit over every static route: parameterless routes plus parameterized instances enumerated from Paths (Loader-backed, e.g. published content, always included — no warm list), rendered via the same Loader → `RenderOnce` → `RenderDocument` path as runtime misses. Never writes to disk/PrerenderFS and never mutates caches. Reuses `AuditSEO` and adds JSON-LD validity/uniqueness (`invalid_jsonld` / `duplicate_jsonld`), `og:title`/`og:image` presence (`missing_og_title` / `missing_og_image`), robots `noindex` markers (`noindex`), missing title/description/canonical (`missing_title` / `missing_description` / `missing_canonical`), duplicate canonical (`duplicate_canonical`), site-wide duplicate titles/descriptions (`duplicate_title` / `duplicate_description`, one issue per affected path), per-page render/Loader failures as `render_error` issues, and optional per-route `PageChecks` (`thin_body` / `missing_required_text` with explicit `warn`/`fail` levels). `PageCheck.RequiredTexts func(props json.RawMessage) []string` derives expected facts from Loader props/catalog; checks inspect only the visible body root (excluding head, script/style/noscript/template, JSON-LD, `__PLOYKIT_PROPS__`, hidden elements). Setup errors (nil Renderer, missing Paths, invalid PageCheck config) return an error; Issues are sorted by Path, Kind, Detail. Issue kinds are exported as `AuditKind*` constants |
| IndexNow | `IndexNow(ctx, deps IndexNowDeps, urls []string) error` | Publish hook that pushes URLs to search engines (DefaultIndexNowEndpoint). The url list is chunked into batches of 10,000 URLs per POST (the protocol's per-request limit); a non-2xx error carries the first 200 bytes of the response body (IndexNow explains rejections as JSON). The default client deliberately bypasses egressx (ADR 0007 injection-seam semantics) — inject an egressx-built `IndexNowDeps.Client` for the outbound posture |
| IndexNowKeyHandler | `IndexNowKeyHandler(key string) http.Handler` | Serves the IndexNow key-verification file (`https://host/{key}.txt` returns the key verbatim). Construction validates the key (8–128 characters of `[a-zA-Z0-9-]`; a bad value panics — the RobotsHandler contract) and the response carries `X-Renderx-Tier: indexnow-key`, so traffic counting sees engines fetching the key. Product wiring: `mux.Handle("/"+key+".txt", renderx.IndexNowKeyHandler(key))`, key env-driven (`INDEXNOW_KEY` — rotating it needs no rebuild) |
| Error sentinels | `ErrPageNotFound` `ErrPatternNotFound` `ErrPatternMismatch` `ErrMissingPaths` `ErrInvalidParam` `ErrInvalidDirective` `ErrInvalidHeadTag` `ErrInvalidCacheKey` `ErrBuildIDMismatch` `ErrPropsTooLarge` `ErrRenderTimeout` `ErrPoolClosed` `ErrEmptyRenderOutput` `ErrMissingTitle` | Judge with errors.Is; never match error text. `ErrPageNotFound` = the Loader determined the content does not exist (missing page) → 404 + SPA fallback. `AuditKind*` constants name the `AuditRoutes` issue kinds (`missing_title`, `missing_description`, `missing_canonical`, `duplicate_canonical`, `invalid_jsonld`, `duplicate_jsonld`, `missing_og_title`, `missing_og_image`, `noindex`, `duplicate_title`, `duplicate_description`, `render_error`, `thin_body`, `missing_required_text`) |

## platform/capx (Frame-accurate capture + encode for video rendering)

Headless-Chrome frame-accurate capture + ffmpeg encode: seek a paused GSAP timeline frame by frame, screenshot each frame to a PNG stream, and pipe it through ffmpeg (encode / AV muxing / subtitle burning / thumbnail). Zero business dependencies (arch tests cover it like every platform package).

Gating: **default off**. `Config.Enabled` nil/false → `New` returns an inert runtime and `RenderFrames` returns `ErrNotConfigured` — diagnosable, never silent. Discovery at boot: `CAPX_CHROME_PATH` → `exec.LookPath("chrome"/"google-chrome"/"chromium"/"msedge")` plus platform default install paths (Windows `%ProgramFiles%`, macOS `/Applications`), then `CAPX_FFMPEG_PATH` → `exec.LookPath("ffmpeg")`; either missing → `Available() == false`. Readiness probes must NOT check Chrome/ffmpeg — an optional capability must not drag a video-less product's health red.

| Symbol | Signature essentials | Purpose |
|---|---|---|
| New | `New(cfg Config) (*Runtime, error)`; `Config{Enabled *bool, ChromePath, FFMpegPath, PoolSize, LaunchTimeout}` | Runtime constructor (disabled = inert; PoolSize default 1; LaunchTimeout default 20s) |
| Available / Close | `(*Runtime) Available() bool` / `Close() error` | Capability probe (call before accepting render submissions — the video domain answers E_NOT_CONFIGURED when false) and pool teardown. **Close convention**: idempotent and nil-safe, but it closes the warm browser instances immediately — call it only **after the render worker drain completes** (`Workers.Drain` for the video queue), otherwise instances still checked out by in-flight renders are torn down mid-capture. example currently drains and then exits without calling Close (process exit reclaims the subprocesses); a product that keeps the process alive after drain, or runs multiple runtimes, should call `Close` explicitly at the end of shutdown. |
| Renderer | `interface { RenderFrames(ctx, doc Doc, spec FrameSpec, onFrame FrameFunc) error }` | The single capture contract: `Doc{HTML, TimelineID}` is a self-contained document (caller-generated; player registers a paused GSAP timeline under `window.__timelines[TimelineID]`); `FrameSpec{Width, Height, FPS, DurationFrames}`; `FrameFunc` receives `Frame{Index, Time, PNG []byte}` per frame — stream straight into the encoder, no disk staging |
| EncodePNGStream | `(r *Runtime) EncodePNGStream(ctx, w io.Writer, spec FrameSpec, opts EncodeOptions) error` | ffmpeg `-f image2pipe` encode of the frame stream (caller pumps PNGs via onFrame); timeouts owned by the caller's ctx |
| MuxAV | Mux video + voice + bgm into one track (ffmpeg `filter_complex` amix; `-c:v copy`) | Audio mixing helper (render worker step 6) |
| BurnSubtitles | Burn an SRT into the video (`-vf subtitles=...:force_style=...`) | Requires an ffmpeg build with libass; without libass degrade to soft subs (`-c:s mov_text`) and note it in the render error |
| SoftSubtitles | `(r *Runtime) SoftSubtitles(ctx, videoPath, srtPath string, w io.Writer) error` | Package the SRT as an embedded `mov_text` track (`-c:v copy -c:s mov_text`) — no re-encode, no libass requirement. This is the degradation target of `BurnSubtitles` and the `subtitle_mode=soft` path in the render worker |
| ExtractFrameAt | `(r *Runtime) ExtractFrameAt(ctx, videoPath string, sec float64, w io.Writer) error` | **The live frame-extraction API**: lossless PNG of the frame at any `sec` (fractional; input seeking before `-i`, frame-accurate). Nothing touches disk; a `sec` past end-of-stream yields zero frames and an empty write ("no frame at that time"). Consumers: the render worker's `thumb.png` (first frame at t=0) and `video_render_frames` / snapshot passes on encoded MP4s |
| ExtractThumbnail | `(r *Runtime) ExtractThumbnail(ctx, videoPath string, w io.Writer) error` | **Legacy — no production caller.** Fixed `-ss 00:00:01` JPEG, kept only for ABI/behavior stability. The pipeline switched to `ExtractFrameAt` + `thumb.png` (deterministic content type, arbitrary timestamp); do not wire new code to this |

**Boundary declaration (AGENTS.md boundary clause)**: the `remote.go` `RemoteHTTP` renderer (a `Renderer` implementation targeting an external render server) **is not consumed by example** — example wires only the LocalChrome path. When to use it: when single-node render throughput becomes the bottleneck (1080p30 capture runs at ~4–8 fps), implement/point the `Renderer` slot at an external render server and swap the implementation at the assembly layer — the video domain changes zero code (the interface is the engine slot; see ADR 0017 when it lands).

## platform/events (Transactional events, ADR 0003)

| Symbol | Signature essentials | Purpose |
|---|---|---|
| Event | `Event{Kind, WorkspaceID, Payload, IDempotencyKey}` | One business event pending delivery (at-least-once) |
| New | `New(pool, wks *workers.Workers, opts ...Option) (*Emitter, error)`; wks=nil = emit-only, no consuming | Assembles the River client and optionally attaches it to the workers registry |
| Migrate | `Migrate(ctx, pool *pgxpool.Pool) error` | **River schema bootstrap** (river_job and friends; idempotent): call once at product boot after events.New and before workers.Start; deliberately NOT part of ploykit migrations (river schema follows the river library version sequence). Skipping it makes the first transactional event fail with relation "river_job" does not exist |
| Emitter.Emit | `Emit(ctx, tx pgx.Tx, ev Event, opts ...river.InsertOpts) error` | **Enqueues inside the caller's transaction** (outbox semantics: commit guarantees delivery, rollback dies together); a returned error must roll back the entire transaction |
| Emitter.EmitAt | `EmitAt(ctx, tx pgx.Tx, ev Event, at time.Time) error` | One-shot scheduled delivery (typed sugar over river ScheduledAt): use for "do X once at time T"; recurring plans still go through the schedule domain |
| Subscribe | `Subscribe(kind string, h Handler)` | Registers subscriptions at assembly time; panics on registration after worker start / duplicate registration of the same kind; **idempotency is the subscriber's contract** |
| Handler / Option | `func(ctx, Event) error` (error → exponential backoff retry; **a failed final attempt escalates to Error-level logging** — discarded dead-letters remain visible in the logs; same-kind events may run concurrently (MaxWorkers=10), so handlers must be thread-safe); `Option func(*river.Config)` as the escape hatch | Subscription signature and River configuration customization |
| QueueEvents | The `"events"` constant | The dedicated event queue, isolated from the default queue of product-built River clients |
| Emitter.Client | `Client() *river.Client[pgx.Tx]` | Inspection/operation access to the underlying River client (job list/retry/cancel, queue pause — consumed by platform/devx); emission keeps going through Emit; nil when the Emitter was not built via New |

## platform/cronx (cron expressions)

| Symbol | Signature essentials | Purpose |
|---|---|---|
| Next | `Next(expr, tz string, after time.Time) (time.Time, error)` | Five-field cron expression + IANA time zone; computes the next trigger time (shared by the schedule domain and product scheduling) |

## platform/workers (Background worker registry)

| Symbol | Signature essentials | Purpose |
|---|---|---|
| NewWorkers | `NewWorkers(log *slog.Logger) *Workers` | Worker registry constructor |
| Workers.Add / AddFunc | `Add(w Worker)` / `AddFunc(name, run)`, chainable | Registers at assembly time; panics on registration after Start / duplicate names (registration races are strangled at startup) |
| Workers.Start / Drain / AllHealthy / AnyCrashed | `Start(ctx)` runs each worker in its own goroutine; `Drain(timeout)` waits for wind-down (gives up on timeout); `AllHealthy()` = all workers still running (a normal exit also removes the green; used by /readyz); `AnyCrashed()` = whether anyone panicked (for post-shutdown forensics) | The four lifecycle ports (AllHealthy is probe semantics, always false after Drain). Drain timeout alignment: pick `timeout` >= the events soft-stop window (`SoftStopTimeout` 30s + 15s margin = 45s default) — a shorter Drain force-kills in-flight event handlers mid-work (aiblog A2/D4) |
| Worker interface | `Name() string` + `Run(ctx) error` (blocks until ctx is cancelled) | The minimal worker contract |

## platform/logx (Structured logging)

| Symbol | Signature essentials | Purpose |
|---|---|---|
| New | `New(Options{Level, Format, Writer, ReplaceAttr, WrapHandler}) *slog.Logger` | Format: `""` (auto: TTY → tint, otherwise text; honors NO_COLOR/TERM=dumb) / `auto` / `tint` / `text` / `json` (lenient about case/whitespace); timestamps are uniformly UTC RFC3339Nano; ReplaceAttr is a pre-write hook shared by the three forms (the redactx redaction wiring point; composing it does not override time normalization); WrapHandler receives the fully built format handler and returns the handler to actually use (the logring capture insertion point — stdout format/level semantics stay with the wrapped handler); panics on invalid configuration |
| Component | `Component(l, name) *slog.Logger` | A sub-logger with the `component=name` attribute added |

## platform/logring (In-memory log capture, ADR 0014)

| Symbol | Signature essentials | Purpose |
|---|---|---|
| New / Handler | `New(next slog.Handler, Options{Capacity, PerRequestCapacity, MaxRequests, Redact}) *Handler` (`.Ring()` reaches the store) | The capture slog.Handler: forwards to `next` unchanged (Enabled follows it) and mirrors every emitted record into a ring indexed per request id (read from ctx via `webx.RequestIDFromCtx`, LRU eviction on distinct ids) plus a global tail window; string values are scrubbed through redactx by default (`Redact:*bool` opts out) |
| Wrap | `Wrap(out **Ring, Options) func(slog.Handler) slog.Handler` | The `logx.Options.WrapHandler` adapter — one line wires capture into the boot logger and hands the Ring back |
| Ring queries | `ByRequestID(rid, Query{MinLevel, Limit})` / `Tail(Query)` / `Stats()` | "One artifact per failure": fetch all records behind one request id; or the recent global tail; entries are oldest-first, JSON-serializable |
| Options defaults | Capacity 4096 / PerRequest 256 / MaxRequests 512 | Process-local and bounded by design — a development-observability surface, not a production log sink |

## platform/devx (Agent dev surface: logs / jobs / doctor, ADR 0014)

| Symbol | Signature essentials | Purpose |
|---|---|---|
| Mount | `Mount(mux webx.Router, Deps{Logs, Jobs, Doctor, Audit, Log})` | Registers GET /dev/logs, GET /dev/jobs, GET /dev/jobs/{id}, POST /dev/jobs/{id}/retry, POST /dev/jobs/{id}/cancel, GET /dev/doctor. Auth is NOT applied here — mount behind the global Authenticate; PATs are scope-bounded by `webx.RequireScope`: `devx.ScopeObserve` (`dev:observe`) for reads, `devx.ScopeOperate` (`dev:operate`) for retry/cancel. Mutations reach audit via the injected `AuditHook` (platform cannot import the audit domain) |
| Deps degradation | nil Logs/Jobs/Doctor → the endpoint answers 404 with an explicit "not enabled / not wired" body | Diagnosable degradation, never silent-empty |
| LogService / JobService | `NewLogService(*logring.Ring)` / `NewJobService(emitter.Client())` (`.Available()` gates) | The service layer shared by the HTTP surface and the MCP tools — both surfaces stay behaviorally identical |
| Doctor | `NewDoctor()` + `Register(Check{Name, Summary, Run})` (duplicate names panic) + `RunDoctor(ctx, perCheckTimeout)` | The check registry: concurrent execution, per-check timeout, panic containment, results sorted by name; failures carry Detail + FixHint — the agent-readable diagnostic format |
| Built-in checks | `RiverSchemaCheck(*sql.DB)` / `SealKeyCheck(env)` / `CookieSecureCheck(secure, production)` / `DrainWindowCheck(drain, softStop)` / `HealthProbesCheck(n)` / `RLSCheck(*sql.DB)` | Executable versions of the AGENTS.md operational gotchas (river migrate timing, seal key, cookie/shape consistency, drain ≥ soft-stop + margin, readiness probes, RLS actually rejecting tenant-less reads); opt-in per product wiring; products register their own checks alongside |
| Auth-posture checks | `AuthSecretCheck(secret, devDefault, production)` / `IPHashSaltCheck(salt, production)` / `DevCodeCheck(devCode, production)` | The identity-wiring siblings of CookieSecureCheck: each flags a security setting that silently holds its development value in an otherwise-healthy deployment — a public session pepper (forges sessions, predicts CSRF keys), an empty IP fingerprint salt (enumerable throttling keys), a universal dev login code accepted because PRODUCTION was never set. Pass the resolved values, not env names |
| Deployment-posture checks | `TrustedProxyCheck(trusted []*net.IPNet, production)` / `MetricsExposureCheck(enabled, token, production)` | The edge-wiring pair: a production deployment that trusts no reverse proxy collapses every client onto the proxy's IP (the login limiter — keyed per IP + account — then lets anyone lock a known account out with ten bad passwords, and per-IP rate limits throttle all users as one), and an enabled metrics endpoint with an empty token is open to anyone. Skip the first for L4 passthrough (real client addresses on the socket) and the second when metrics are deliberately public |
| Shared config rules | `ConfigInput{Production, AuthSecret, DevSecretDefault, DevCode, SecureCookie, IPHashSalt, SealKey, MasterSecret, BaseURL, MetricsEnabled, MetricsToken, TrustedProxyCount}` / `ConfigIssue{Key, Detail, Fix}` / `CheckConfig(in) []ConfigIssue` + per-rule `CheckAuthSecret` / `CheckIPHashSalt` / `CheckDevCode` / `CheckSecureCookie` / `CheckBaseURL` / `CheckSealKey` / `CheckMetricsExposure` / `CheckTrustedProxies` | The single pure predicate layer behind both the doctor posture checks and `app.ValidateConfig`: rules, thresholds and operator-facing Detail/Fix text live in `platform/devx/configcheck.go`; `CheckConfig` returns every failure in gate order for `Production=true` (nil outside production) and the check constructors derive their pass/fail/summary/fix from the same evaluators |
| RegisterTools | `RegisterTools(*mcp.Server, *Deps)` | The six built-in MCP tools (tail_request_logs / list_failed_jobs / get_job / retry_job / cancel_job / run_doctor) over the same service layer; each tool re-checks the PAT scope from ctx (stateless transport carries the Authenticate-installed Principal into tool handlers) |

## platform/mcpx (Mountable MCP control plane, ADR 0014)

| Symbol | Signature essentials | Purpose |
|---|---|---|
| NewMount | `NewMount(Config{Enabled *bool, Path, ServerName, ServerVersion, Observer}, register func(*mcp.Server)) *Mount` | The mountable assembly surface (same shape as metrics): Enabled=false is an inert 404 mount (env-gated silent degradation); `register` installs tools before the first session — framework packages (devx.RegisterTools) and product code both hook in here. Optional `Observer` receives one bounded `ToolCall` per `mcpx.AddTool` invocation |
| Mount.Handler / Path | `.Handler() http.Handler` (streamable-HTTP, **stateless mode**) / `.Path()` | Stateless is load-bearing: every POST is self-contained and passes through the product's middleware chain (Authenticate), so ctx values (Principal, request id) reach tool handlers; also the right deployment shape for an embedded control plane (no session affinity). Mount at `.Path()` (default "/mcp"), gate with auth before serving; timeout-exempt the path (pitfall #1 of non-browser mounts) |
| Mount.Server | `Server() *mcp.Server` (panics on a disabled mount — a wiring bug) | Late tool registration for the product |
| RawArgs / ToolResultText | `RawArgs(req, &into)` / `ToolResultText(s)` | Small helpers for hand-written-schema tools and plain-text results |
| Observer / ToolCall / AddTool | `Observer.ToolCalled(ctx, ToolCall{Tool, Outcome, Duration, PrincipalSource, UserID, WorkspaceID, RequestID, ErrorCode})`; `AddTool[In, Out](s, tool, handler)` | Observed twin of `mcp.AddTool`: extracts principal/request-id from ctx, classifies bounded outcome (`ok`/`error`/`timeout`/`cancelled`) and error code, never reads argument/result bodies. `platform/mcpx` does not import analytics; the app composition layer adapts Observer to analytics events and separate structured logs |
| TaskView | `TaskView{ID, Status, Stage, Current, Total, ProgressPercent, UpdatedAt, PollAfterSeconds, Retryable, Result, Error *TaskError, ResultReuseHint}` | Uniform polling contract for agent-triggered long-running work |
| ToolError / ToolErrorFrom / ToolErrorResult | `ToolError{Code, Message, Retryable, RetryAfterSeconds, Details, NextAction}`; `ToolErrorFrom(err)`; `ToolErrorResult(err)` | Independent MCP error contract (webx.Error has no generic details/retryable): 429/503 retryable with retry-after, quota exhausted non-retryable with `next_action`, unknown errors sanitized, transport-testable structured payload |

## platform/attribution (First-touch attribution parsing, cookie, middleware, hooks)

Zero business dependencies. Parses whitelisted `utm_*`/`gclid`/Referer host + landing path into `FirstTouch` (no raw query strings, IPs or UAs stored), manages the `HttpOnly`/`SameSite=Lax`/`Secure`-aware first-touch cookie (`first_seen_at` preserved; existing cookie never overwritten), and provides `Capture` document middleware with private cache safety (`Cache-Control: private, no-store` + `Vary: Cookie` when Set-Cookie is emitted) plus `RequestContext` for `/auth/` reads. `Hook` adapts `AfterRegister`/`AfterLogin` to the `Store` interface with first-write-wins idempotency, error isolation (always returns nil, never pollutes `ProvisioningPending`), and `AfterLogin` backfill only when `first_seen_at <= user.created_at`; `analytics` implements the store via `user_attribution`.

| Symbol | Signature essentials | Purpose |
|---|---|---|
| FirstTouch | `FirstTouch{Source, Medium, Campaign, Term, Content, GCLID, LandingPath, ReferrerHost, FirstSeenAt}`; `.IsEmpty()` / `.Validate()` | The minimal whitelisted first-touch record; `Validate` checks length/character bounds and a non-zero `FirstSeenAt` |
| ParseRequest / Parse / ParseValues | `ParseRequest(r, now) (FirstTouch, bool)` / `Parse(r, now)` / `ParseValues(q url.Values, referer, path, requestHost string, now) (FirstTouch, bool)` | Extract whitelisted `utm_*`/`gclid` + referer host + landing path; no raw query, IP or UA retained |
| Config / DefaultConfig | `Config{CookieName, Path, Domain, TTL, Secure, SameSite, Now, PrivateCacheControl, SignKey}`; `DefaultConfig()` | Cookie/middleware configuration; zero value normalizes to defaults except `SignKey` (required — empty/blank fails closed: no cookie written or accepted) |
| DeriveKey | `DeriveKey(authSecret string) []byte` | Domain-separated HMAC-SHA256 signing key derived from the server auth secret (never the raw secret); blank secret returns nil (fail closed) |
| EncodeCookie / DecodeCookie | `EncodeCookie(t FirstTouch, cfg Config) (string, error)` / `DecodeCookie(value string, cfg Config) (FirstTouch, error)` | Signed versioned cookie codec (`v1.<payload>.<hmac>`); rejects unsigned/legacy/tampered/foreign-key cookies. `Encode` / `Decode` are aliases |
| ReadCookie / ReadCookieWithConfig / WriteCookie / ClearCookie | Cookie request/response helpers | Read the verified cookie off a request, write/clear it with configured attributes |
| Capture / RequestContext | `Capture(cfg Config)` document middleware / `RequestContext(cfg Config, prefixes ...string)` request middleware | `Capture` writes the first-touch cookie and marks responses `private, no-store` + `Vary: Cookie` whenever it emits Set-Cookie; `RequestContext` exposes the cookie to `/auth/` handlers (default prefix `/auth/`) |
| WithFirstTouch / FirstTouchFrom | ctx carrier pair | Hand the parsed first touch to downstream code (e.g. the hooks) |
| Hook / NewHook / HookConfig / Store / UserCreatedAtFunc | `NewHook(HookConfig{Store, UserCreatedAt, Logger, OnError})`; `Store` = `RecordFirstTouch` + `GetFirstTouch`; `UserCreatedAtFunc(ctx, userID) (time.Time, error)` | Adapts attribution to `identity` hooks without importing the identity domain: idempotent first-write-wins on `AfterRegister`, timestamp-proof backfill on `AfterLogin`, failures only reach `OnError`/log |
| Errors | `ErrInvalidCookie` / `ErrMissingSignKey` / `ErrInvalidFirstTouch` | Sentinel errors for the codec and parsing paths |

Boundary: example wires this package through `app` (`app.AttributionHooks`, `app.AttributionDocumentMiddleware`, `app.AttributionRequestMiddleware`, `app.AttributionCookieConfig`) in the **Full** profile; `app.Site` does not assemble attribution (see docs/visitor-analytics.md).

## platform/pg (Connection pool + transactions + RLS channel)

| Symbol | Signature essentials | Purpose |
|---|---|---|
| Connect | `Connect(ctx, dsn string, opt Options) (*DB, error)` | Retry dialing (3min startup budget) + the three-piece pool keep-alive set + a self-healing watchdog (on by default; ExitOnWedge configurable); optional ReplicaDSN |
| DB methods | `Pool` / `Ping` / `Reset` / `Close` / `Acquire` / `Begin` / `Within(ctx, fn)` (idempotent transaction) / `Tx(ctx)` (reuses the transaction in ctx) / `Read(ctx, fn)` (replica reads + circuit-breaks back to primary) | The transaction and connection operation surface |
| WrapPool | `WrapPool(pool *pgxpool.Pool) *DB` | Wraps a bare pool into a DB (for tests / external assembly) |
| WithTenant | `WithTenant(ctx, db Beginner, id Identity, fn) error` | The RLS tenant transaction channel: Begin → set_config(SET LOCAL) → fn → Commit; GUCs apply only within this transaction; nesting is rejected |
| WithService | `WithService(ctx, db, fn) error` | The explicit tenant-less escape hatch (background jobs / data repair); mutually exclusive with WithTenant, and it does not bypass RLS by itself |
| Identity / Beginner / DBTX | `{WorkspaceID, UserID uuid.UUID}` / the minimal Begin dependency / Exec+Query+QueryRow | The channel type surface (both *DB and a bare pool satisfy Beginner) |
| AsNotFound | `AsNotFound(err, msg) error` | Foreign key 23503 → a NotFound semantic error |
| IsUniqueViolation | `IsUniqueViolation(err, constraint) bool` | Unique-violation 23505 detection (errors.As semantics, wrapped errors work); when constraint is non-empty it requires an exact constraint/index name match — distinguishing same-code different-origin cases (idempotency-key conflict vs number race). **Never hand-write "23505" checks** (guarded by arch tests) |
| AsDuplicate | `AsDuplicate(err, dup) error` | 23505 → the caller's semantic error (e.g., each domain's ErrDuplicate, 409); everything else passes through — the 23505 sibling of AsNotFound |
| IsStringTooLong | `IsStringTooLong(err) bool` | SQLSTATE 22001 (varchar/char overflow). The class behind "client sent a long name, server answered 500": service-layer maxLength validation is the primary fix, this is the backstop for columns nobody bounded |
| IsInvalidTextRepresentation | `IsInvalidTextRepresentation(err) bool` | SQLSTATE 22P02 (malformed UUID / non-numeric text into a typed column) — typically a path parameter used verbatim |
| IsNumericOutOfRange | `IsNumericOutOfRange(err) bool` | SQLSTATE 22003 (numeric overflow) |
| IsForeignKeyViolation | `IsForeignKeyViolation(err) bool` | SQLSTATE 23503 without assuming a direction — insert (referenced row missing) vs delete (still referenced) read differently, so callers choose |
| AsValidation | `AsValidation(err, msg) error` | 22001 / 22P02 / 22003 → 400 E_VALIDATION carrying msg; everything else passes through untouched. 23503 is deliberately NOT folded in (see AsConflict / AsNotFound) |
| AsConflict | `AsConflict(err, msg) error` | 23503 → 409 with msg (the "still referenced, cannot delete" reading). Use AsNotFound for the opposite direction |
| EscapeLike | `EscapeLike(s string) string` | Makes a user-supplied search term match literally inside a LIKE / ILIKE pattern: prefixes `%`, `_` and the backslash itself with a backslash (PostgreSQL's default LIKE escape — the query needs no ESCAPE clause). Splice the result between the wildcards the query adds (`'%' || $1 || '%'`), never around them. Without it a search box is a pattern box — `%` matches everything, `_` matches any character, and a term strung out of wildcards turns every scanned row into a far costlier match (zhanoo.com walkthrough, 2026-12-13: unescaped on a public, unthrottled endpoint). The framework's own admin search (users / workspaces / audit email-prefix) uses it. Length-capping the term stays with the caller |

## platform/pgmigrate (fs.FS SQL migrations)

| Symbol | Signature essentials | Purpose |
|---|---|---|
| New | `New(pool, fsys fs.FS, subdir) *Migrator` | Migrator over any fs.FS migration source (embed.FS remains the canonical wiring; os.DirFS / fstest.MapFS work for tests, tools and external migration dirs) |
| Migrator.Up / Down / Status | `Up(ctx, limit) ([]string, error)` / `Down(ctx, limit) ([]string, error)` / `Status(ctx) ([]StatusRow, error)` | Bounded migrate / rollback / status reconciliation (serialized by advisory lock) |
| RegisterPreHook / Hook | `RegisterPreHook(version, Hook)`; `Hook func(ctx, conn *pgxpool.Conn) error` | Pre-execution hook for a given version (seeding / warm-up) |
| Up (top-level) | `Up(ctx, pool, fsys, subdir) error` | The one-line migration entry (migrate:all); `fsys` is an `fs.FS`, so an `embed.FS` passes straight through |
| StatusRow | `{Version, Applied, AppliedAt, Orphan}` | The reconciliation row; a `-- migrate:no-transaction` first-line marker opts out of transactional execution |

## platform/pgpart (Rolling monthly partition maintenance, ADR 0009 companion)

| Symbol | Signature essentials | Purpose |
|---|---|---|
| Table | `Table{Pool, Parent, RetentionMonths}` (Parent must be the partitioned parent table created by migrations; partitions are named `<parent>_YYYY_MM`; RetentionMonths ≤0 takes the default 12) | Description of the monthly RANGE-partitioned table to maintain |
| Table.Maintain | `Maintain(ctx, now) (Round, error)` | One maintenance round: grabs the advisory lock (yields with Round.Skipped when another instance is running) → EnsureForward pre-creates → DropExpired retires |
| Table.EnsureForward / DropExpired | `EnsureForward(ctx, now) ([]string, error)` (current month + EnsureAhead=2 future months, CREATE TABLE IF NOT EXISTS) / `DropExpired(ctx, now) ([]string, error)` (DETACH+DROP expired partitions) | Partition roll-forward and retirement by retention window |
| MonthStart | `MonthStart(now) time.Time` | Start of the UTC calendar month (the partition-boundary convention) |
| Round | `Round{Skipped, Created, Dropped}` | The result of one maintenance round (for worker log observability) |

## platform/sealx (Credential sealing)

| Symbol | Signature essentials | Purpose |
|---|---|---|
| New / Sealer | `New(key []byte) (*Sealer, error)` (32-byte AES-256-GCM); `.Encrypt` / `.Decrypt` | Raw AEAD sealing (the envelope scheme is unchanged: a single 32-byte master key supplied directly from env remains the direct path) |
| DeriveKey | `DeriveKey(base, domain string) []byte` | HMAC-SHA256 domain-separated derivation of a 32-byte key (length satisfies New/NewSecrets) — the standard helper for products that keep ONE master secret and derive per-purpose keys (credential sealing, IP-hash salt) from it |
| NewSecrets / NewSecretsFromEnv | `NewSecrets(key)` / `NewSecretsFromEnv()` (reads PLOYKIT_SEAL_KEY, base64; missing key → nil,nil None form) | **The mandatory path for persisting tenant credentials** (AGENTS.md hard constraint) |
| Secrets.Seal / Unseal | `Seal(plain)` adds the `sealed:v1:` prefix (no key → ErrNoKey rejects new ciphertext writes); `Unseal(stored)` on a plaintext row → ErrPlaintext (plaintext-row reads have been removed; reconfiguring credentials is the only way forward) | The persist / read pair for ciphertext strings |
| SealedPrefix / EnvKey / ErrNoKey / ErrPlaintext | `"sealed:v1:"` / `"PLOYKIT_SEAL_KEY"` / sentinel for an unset key / sentinel for plaintext rows | Contract constants |

## platform/ids (UUID)

| Symbol | Signature essentials | Purpose |
|---|---|---|
| NewV7 / NewV4 | `uuid.UUID` (Must semantics, panics on failure) | Time-ordered / random UUID shortcuts (RequestID and the rest of the framework share this source) |

## platform/metrics (Process metrics)

| Symbol | Signature essentials | Purpose |
|---|---|---|
| New | `New(opts ...Option) *Registry` | The OTel collection surface + a private prometheus registry (never touches globals); dual-track counters/gauges (atomic mirrors support synchronous Snapshot) |
| Registry methods | `Counter` / `Incr` / `Add` / `IncrAttrs` / `Observe` / `ObserveAttrs` / `Gauge` / `Snapshot` / `Handler` / `HandlerWithToken` / `InstallGlobal` | The instrumentation surface (satisfies the Metrics interface declared by wsx) and the /metrics egress |
| WithHistogramBuckets | The `WithHistogramBuckets(name, buckets)` Option | Histogram bucket customization |
| NewMount | `NewMount(Config{Enabled *bool, Path, Token}, opts ...) *Mount` | The mountable assembly surface: Enabled=false is a zero-overhead no-op (env-gated silent degradation); a failed Token gate answers 404 |
| Mount methods | `.Handler()` / `.Path()` / `.Registry()` / `.Middleware(next)` (request latency/counters with controlled route-label cardinality) / `.Traffic(TrafficConfig)` | The mounting ports; `WithRegistry(r)` reuses an existing Registry. `.Traffic` is the anonymous public-surface counter (see below) |
| DefaultDurationBuckets | Second-scale default buckets | Defaults for request-latency histograms |
| Traffic / TrafficConfig | `.Traffic(TrafficConfig{Header, Classify})` wraps the render handler: one `ploykit_traffic_requests{bot,tier,status}` increment per request (`MetricTrafficRequests`) and one `ploykit_traffic_crawlers{crawler,tier,status}` increment (`MetricTrafficCrawlers`); `Header` defaults to renderx's X-Renderx-Tier. Counts crawlers vs humans × serving layer × status class — the server-side SEO observation a script beacon cannot provide. Bounded labels only (no path/UA/cookie/PII, no per-request storage); disabled mount = pass-through |
| ClassifyUA / Bot* | `ClassifyUA(ua string) string` → `BotHuman` / `BotGoogle` / `BotSearch` / `BotAI` / `BotSocial` / `BotTool`; `TrafficConfig.Classify` overrides it | The curated UA token table (Googlebot family / search engines / AI crawlers / link-preview fetchers / tools-scanners; UA-less = tool). **A heuristic, not a security control** — UA is spoofable; use it for observation only |
| ClassifyCrawler / Crawler* | `ClassifyCrawler(ua string) string` → bounded whitelist (`oai_search`, `chatgpt_user`, `gptbot`, `perplexity_search`, `perplexity_user`, `claude_search`, `claude_user`, `claudebot`, `bingbot`, `googlebot`, ...) with unknown folded to `other` | Per-crawler dimension emitted alongside the legacy `BotAI` counter; raw UA never enters labels |

## platform/relayx (WS cross-instance relay)

| Symbol | Signature essentials | Purpose |
|---|---|---|
| NewRelay | `NewRelay(self string, tp Transport, log) *Relay` | Relay constructor (self is used for origin filtering and loop suppression; an empty self auto-generates a uuid v7 and logs a warning, preventing two empty-origin instances from dropping each other's frames) |
| Relay.PublishOut / Run | `PublishOut(ctx, scope, frame)` publishes wrapped in an Envelope; `Run(ctx, deliver)` subscribes and consumes (delivers only messages not originating from this instance) | The implementation side of wsx.Hub.Relay |
| Transport / Envelope | The `Publish + Subscribe` interfaces; `Envelope{Origin, Scope, Frame}` (the v1 wire format) | The transport abstraction and envelope |
| NewRedisTransport / Channel | `NewRedisTransport(cli redis.UniversalClient) Transport`; Channel = `"ploykit:relay:v1"` | Production cross-instance transport (re-subscribes with unlimited backoff on disconnect + a Warn log each attempt; exits only on ctx cancellation) |
| NewMemoryTransport | `NewMemoryTransport() *MemoryTransport` | Single-instance / testing transport |

## platform/redisx (Redis client and rate limiting)

| Symbol | Signature essentials | Purpose |
|---|---|---|
| New | `New(ctx, url) (redis.UniversalClient, bool)` | Missing URL / failed Ping → (nil, false) silent degradation (the env-missing form of the wiring discipline) |
| ParseUniversalOptions | `ParseUniversalOptions(raw) (*redis.UniversalOptions, error)` | Parses redis:// and sentinel-style URLs (for rediss+cluster/sentinel, an empty TLS ServerName is derived per node) |
| NewGCRALimiter | `NewGCRALimiter(cli) *GCRALimiter`; `.Allow(ctx, key, perMinute)` | The GCRA rate limiter, **implements webx.Limiter**, feeds RateLimit directly |

## platform/storagex (Object storage)

| Symbol | Signature essentials | Purpose |
|---|---|---|
| Store interface | `Put / Open / Delete / DeleteMulti / URL / Presign` | The backend-agnostic storage contract |
| Object | `{Key, ContentType, Size, SHA256}` | Object metadata |
| NewLocal | `NewLocal(root) (*LocalBackend, error)` | Local disk backend (URL = /uploads/<key>, Presign passthrough) |
| NewS3 | `NewS3(ctx, S3Options) (*S3Backend, error)` | S3-compatible backend (with Presign) |
| ValidKey | `ValidKey(key) bool` | Key allowlist (no `..`, backslashes, colons, leading/trailing slashes, or >512) — the shared line of defense across backends |
| ServeUploads | `ServeUploads(store Store) http.Handler` | Read-only GET/HEAD handler for the `/uploads/{key}` URL space `LocalBackend.URL()` produces: `ValidKey` check, stored Content-Type/metadata, immutable `Cache-Control`, `nosniff`, scriptable types forced to attachment; no Range support. Mount under `GET /uploads/` (`http.StripPrefix("", storagex.ServeUploads(store))`); authentication and upload policy stay product-side. Wired in example and the `app.Site` content mount |
| ParseUpload | `ParseUpload(r *http.Request, limit int64) (Uploaded, error)` | Streaming multipart single-file parser bounded by the caller's cap (maps oversize to `ErrUploadTooLarge`); used by product upload endpoints (e.g. video assets) |

## platform/redactx (Log redaction)

| Symbol | Signature essentials | Purpose |
|---|---|---|
| String | `String(s) string` | 16 classes of credential regexes (AWS/GitHub/OpenAI/Stripe/JWT/connection strings…) → `[REDACTED:kind]` |
| Any | `Any(v any) any` | Deep redaction (≤32 levels) over `map[string]any` / `[]any` values (strings, errors, fmt.Stringer) — typed maps/slices and structs pass through unchanged and map keys are NOT redacted, so flatten or pre-redact those shapes before logging |
| Sanitize / SanitizeDeep | `Sanitize(s)` / `SanitizeDeep(v)` | Character hygiene only: strips NUL and repairs invalid UTF-8 sequences (cleans characters Postgres rejects). Does **not** redact secrets — use `String` / `Any` for redaction. Boundary: example does not call `SanitizeDeep` directly; audit's metadata sanitizer layers `redactx.String` over `Sanitize` |

## platform/egressx (Outbound SSRF protection)

| Symbol | Signature essentials | Purpose |
|---|---|---|
| NewGuard / DefaultGuard | `NewGuard(extraAllowCIDRs []string) (*Guard, error)` / `DefaultGuard()` | Built-in denial of private/loopback/link-local ranges (15 ranges each for IPv4/IPv6 plus the NAT64 local range; see BlockedCIDRs for the full set); AllowCIDRs explicitly allows ranges back in |
| Guard.ValidateURL | `ValidateURL(ctx, raw) error` | Outbound URL pre-check (resolves the domain and then checks each IP, guarding against DNS rebinding; any http/https parse failure is fail-closed) |
| NewHTTPClient | `NewHTTPClient(Opts{Timeout, AllowCIDRs, DisableEnvProxy, Resolver}) (*http.Client, error)` | Controlled outbound client: the Control hook (dial layer) + RoundTrip (every hop; redirects are re-checked hop by hop) for two-layer SSRF defense; Timeout defaults to 30s; DisableEnvProxy turns off HTTP(S)_PROXY environment proxies (honored by default; security-sensitive deployments should disable it explicitly) |
| GuardOf | `GuardOf(c *http.Client) *Guard` | Retrieves the guard from a client (reusing validation for webhook delivery retries and the like) |
| BlockedCIDRs / PrivateAllowCIDRs | `BlockedCIDRs() []string` / `PrivateAllowCIDRs() []string` (both return copies) | The full set of built-in denied ranges and its mirrored allow list — the assembly inputs (NewGuard's extraAllowCIDRs) for local-dev private-network escape hatches (WEBHOOK_ALLOW_PRIVATE_TARGET and friends); consumed by webhooks/oidcfed, which no longer keep manually-synced copies |

---

Semantics quick reference: platform packages always follow the one-way "product → framework" dependency (platform/* has zero business dependencies, enforced by arch tests); external-service capabilities (redisx/metrics/relayx/sealx…) follow "silent degradation when env is missing". If this table has no entry before you write code and platform truly lacks the capability, grow the capability on the framework side first (wiring it into example in the same batch), then consume it from the product side — never hand-write an equivalent in example.
