# API Conventions & Integration Pitfalls (read before integrating)

> Written conventions for API consumers (scripts, integrations, frontends), sourced from real
> integration field reports (risk-engine-server W1-W8, aiblog). Framework internals live in
> docs/architecture.md and docs/platform-api-index.md.

## CSRF lifecycle (the #1 integration pitfall)

The CSRF token is **bound to the session and rotates on session establishment**:

```
GET  /config                     -> csrf_token = T0 (anonymous token)
POST /auth/send-code    (T0)     -> 200
POST /auth/verify-code  (T0)     -> 200 -- session established here; token rotates to T1
POST /api/anything      (T0)     -> 403 E_FORBIDDEN "CSRF token missing or invalid"
POST /api/anything      (T1)     -> 200
```

**After a session-establishing response (verify-code / login / register), the old token
is dead — and the response body already carries the new one.** All three
session-establishing handlers return the rotated, masked token as `csrf_token`
(`writeSessionEstablished` in `identity/adapters/http/handlers.go`; `LoginResponse.csrf_token`
in openapi.yaml): send that value on subsequent writes. Clients that do not read the response
body must `GET /config` for the new token; `@ploykit/client` reads `csrf_token` out of any
response body and updates its cached token automatically. The rotation exists to prevent
token fixation (sensible), but forgetting to switch tokens produces the symptom "login
succeeded yet every write is 403" - easily misread as a permission or middleware-ordering
problem. Remember this line before debugging.

- The token travels in the `X-CSRF-Token` request header; `/config` always returns the
  currently valid (masked) token.
- **Local HTTP note**: the session cookie defaults to `Secure=false` so local/intranet
  logins work out of the box; production MUST opt in explicitly with `cfg.Secure = true`
  (example wires it to `SECURE_COOKIE`). The reverse default once made plain-HTTP
  deployments fail login with an opaque CSRF error whose root cause was two layers away
  (the cookie is never sent back over plain HTTP).
- **Origin drift note**: `TrustedOrigins` matches `host[:port]` exactly. A dev server that
  drifts off its port (vite 5173 -> 5176 when 5173 is taken) fails the origin check while
  login and reads keep working - the signature is "every write 403s", easily misread as a
  permission problem. In development set `TrustLocalhostAnyPort: true` (the example derives
  it from `PRODUCTION`): the loopback family (`localhost`, `127.0.0.1`, `[::1]`) is then
  trusted on any port. Production must enumerate exact origins. A failed origin check now
  self-describes - the 403 details carry `request_origin` next to an
  "origin check failed" message, instead of hiding behind "token missing or invalid". The
  allowlist itself is logged, not returned: that 403 reaches the cross-origin caller
  (anonymous probes included), so `trusted_origins` appears only in the server's
  `webx: CSRF origin check failed` warn line, matched to the response by `X-Request-Id`.
- **PAT (Bearer) requests are exempt from CSRF by design** - server-to-server integrations
  need no CSRF handling at all.
- For product-exposed **server-to-server APIs** (no browser session, own auth such as an
  API key), exempt the prefix in the CSRF middleware config:

```go
csrfMW := webx.CSRFConditional(&webx.CSRFConfig{
    Key: ..., TrustedOrigins: ...,
    ExemptPrefixes: []string{"/open/"}, // server-to-server API (own auth, no session)
}, authCfg.Secure)
```

- **Public-page cacheability (CDN)**: the middleware sets `ploykit_csrf` on the first GET
  and `Vary: Cookie` on every response it processes, so shared caches cannot serve anything
  behind it. For a public, read-only GET tree (feeds, published articles, marketing pages)
  exempt the prefix the same way — GET-only public content has no CSRF surface to protect,
  and exempted responses carry neither the cookie nor the Vary header:

```go
ExemptPrefixes: []string{"/open/", "/feed.xml", "/archives/"}, // server-to-server APIs + public GET tree
```

  Exemption is all-methods under the prefix: never exempt a prefix that also serves
  browser-session writes. Cached responses additionally need an explicit `Cache-Control`
  from the product — the framework does not set one.

**Anonymous write endpoints** (storage-walk #13): a POST that is not bound to
the caller's session — view counters, public telemetry, anonymous votes — has
no session cookie for an attacker to ride, so CSRF protection is a semantic
mismatch there (the framework 403s it: no cookie means a fresh token, and the
request carries none). Decision rule for `ExemptPrefixes`: does the write bind
to the submitter's identity? Not bound (public counter) → exempt the prefix,
CSRF adds nothing. Bound → keep CSRF, no exceptions.

**Token lifetime vs page lifetime** (orkome field report): the token cached
inside an already-loaded SPA page dies when the `ploykit_csrf` cookie expires
(`MaxAge`, 12h default) or when a restart rotates the signing key — every
write then 403s until the page reloads on older clients. `@ploykit/client`
≥0.7.4 self-heals: the 403 carries a machine-readable `details.csrf_rejected`
marker, the client clears its cached token, re-pulls `/config`, and retries
the request once — no user action, and no server-side grace window needed.
Keep the signing secret stable across restarts to avoid the rotation
entirely.

## The two registration paths

| Path | Flow | Use when |
|---|---|---|
| **Code-as-login** (the quickstart path) | `POST /auth/send-code` -> `POST /auth/verify-code` (email+code) - verification creates the account if absent and establishes the session | The default human-facing flow, no passwords |
| **Email+password registration** | `POST /auth/register` (email+password+display_name; **does not accept a `code` field** - sending one yields E_BAD_JSON) -> login via password | Products that want a password system |

Common misconception: sending `code` to register. openapi.yaml is the field-contract source of truth.

## Error response semantics

```json
{ "error": "E_VALIDATION", "message": "invalid email" }
```

- The `error` field carries the **business code** (`E_*` enum; full list in the ErrorBody
  schema of openapi.yaml), not the human message.
- `message` is the human-readable description.
- The HTTP status / business code mapping is stable (400=E_VALIDATION/E_BAD_JSON,
  401=E_UNAUTHENTICATED, 403=E_FORBIDDEN, 404, 409=E_CONFLICT, 429=E_RATE_LIMITED) -
  **do not read `error` as a message, and do not branch business semantics on HTTP status**.

> Naming note: the Go field is `Code` with JSON name `error` - historical. Unchanged in 0.x
> (renaming breaks every existing consumer); the semantics above are the contract.

> **Unwrapping contract**: `webx.WriteErr` matches via `errors.As(*webx.Error)` — a
> framework error anywhere in a `%w` wrapping chain is unwrapped and written with
> its status/code; anything else becomes 500 `E_INTERNAL` + an Error-level log.
> Division of labor: framework packages construct with `webx.NewValidation/NewNotFound/...`
> (they own the status/code pairing); products that need custom wrapping build their
> own error type, embed `*webx.Error` (or wrap one with `%w`), and WriteErr still
> routes it — products do NOT re-derive status from the error string.

> Producer-side rule (aiblog D4 field report): never write raw driver errors to the HTTP
> surface — `http.Error(w, err.Error(), 500)` on a public page leaked the DB
> username/host/port to anonymous visitors during an outage. Handlers emit errors through
> `webx.WriteError(...)` / the `webx.ErrInternal(w)` shorthand (500 `E_INTERNAL`, no
> detail); the underlying error goes to the log with the request ID, never the body.

## Login throttling (identity): two limits, one answer

`SessionService.LoginWithPassword` counts failed attempts in `login_attempt`
over a sliding window (`SessionConfig.AttemptWindow`, 15 minutes by default):

- **per (IP, account)** — `SessionConfig.MaxAttemptsPerIP`, 10 by default. Stops one
  account being brute-forced from one address.
- **per IP, across all accounts** — `SessionConfig.MaxFailuresPerIP`, 0 = off (the
  default). This is the ceiling that sees one password sprayed across many
  accounts, which the pair above cannot. Enable it only behind a correctly
  configured `TRUSTED_PROXIES`: when every caller collapses onto the proxy's
  address the ceiling degrades into a site-wide login lockout. `devx.TrustedProxyCheck`
  flags that deployment in the `/dev/doctor` report — the checks run on demand
  (`GET /dev/doctor` under `PLOYKIT_DEV_ENABLED=1`, or the `run_doctor` MCP tool),
  they are not boot gates.

Both answer with the same 429 `E_RATE_LIMITED` body plus `Retry-After`, so the
response never tells which limit tripped. An IP over the cross-account ceiling is
answered before it records another row, so spraying cannot grow `login_attempt`
either. With the ceiling off, a spray is bounded only by a `webx.RateLimit` the
product mounts on `/auth/` (example: `authRateLimitMW`).

Neither limit is human verification. `Deps.BotGuard` deliberately leaves
`POST /auth/login` alone, so a password-only product (admin-provisioned accounts,
no SMTP) whose only door is the password form wires `Deps.LoginGuard` — the same
`webx.Turnstile` instance — and sets `turnstileOnPassword` on `SignInForm` /
`AdminSignInPage`, which makes the password form send `X-Turnstile-Token`. Wire
both or neither: only the server side logs everybody out, only the client side
adds a challenge nobody verifies.

The same password-only deployment can drop its hand-written route blocker by
setting `identityhttp.Deps.PasswordOnly: true`: `Mount` then skips registering
the email and third-party family (`register`, `send-code`, `verify-code`,
`forgot-password`, `reset-password`, `send-verification`, `verify-email`,
OAuth start/callback, federated start/callback) — those URLs fall through to
404 — while `/auth/login`, session/me, change-password, confirm-password, MFA,
sessions and PAT routes stay mounted. Pair it with the `passwordOnly` LoginPage
(empty `registerPath`/`resetPath`, no OAuth providers) so the UI advertises no
route that does not exist. Boundary: example does not wire it (example keeps
signup + the dev verification code).

## Housekeeping tables you must sweep (identity login_attempt / auth_challenge)

`identity` records login/auth-challenge attempts for its rate limiters and
grows `login_attempt` / `auth_challenge` unboundedly — the framework provides
`Repo.CleanupAttempts(ctx, before)` but deliberately no built-in scheduler
(what "old enough" means is a product policy). Every product must run it on a
timer (a 30-day retention in a simple ticker worker is the reference wiring in
example/cmd/app/main.go). Skipping it is invisible until the tables are
millions of rows and auth-path queries start paging (orkome pack-rollout addendum).

## Reusing framework services behind product authorization (aifengkong #3)

The framework's admin HTTP endpoints (e.g. `POST /api/admin/users/{id}/status`)
gate on RequirePlatformAdmin — products building their own menu-permission
matrices cannot reuse those endpoints. The intended path is the **service
layer**: `admin/app.AdminService.DisableUser/EnableUser` (and identity's
`AccountService.AdminCreateUser / AdminSetPassword / ListUsersByIDs`) accept
the caller as an audit actor, not as an authorization check — mount your own
permission middleware on your own endpoint and call the service method
directly. Disable semantics (login rejection + all-session revocation + audit)
stay identical to the framework endpoint because both share the same method.

## Distinguishing disabled accounts on login (aifengkong #6)

Login failures intentionally collapse to one 401 `invalid credentials`
(unknown email / wrong password / disabled account are indistinguishable, with
a dummy-hash timing equalizer) — that is the anti-enumeration default and it
stays. Operational visibility ("was the account disabled?") is served by the
`OnLoginFailed` hook: products inspect the user's status inside the hook and
log/alert on disabled-account attempts — operators see it, attackers probing
the login form do not.

## Step-up reauthentication (E_REAUTH_REQUIRED, two-phase protocol)

Sensitive operations can require a fresh password confirmation (the Laravel
`password.confirm` / GitHub sudo-mode pattern). Server side this is
`webx.RequireRecentAuth(maxAge)` mounted after `Authenticate`; clients see:

```json
HTTP 403
{ "error": "E_REAUTH_REQUIRED", "message": "password confirmation required",
  "details": { "max_age_seconds": 900 } }
```

The recovery protocol is **two-phase, not a redirect**:

1. catch the 403 (note: **403, never 401** — the caller IS authenticated, only the
   assurance is stale; treating it as 401 wrongly steers SPAs into full re-login);
2. prompt for the password, `POST /auth/confirm-password` `{"password": "..."}`
   (sessions born from password login/registration/password change start confirmed;
   code/third-party logins start unconfirmed — see ADR 0011);
3. **retry the original request** — the confirmation stamps the current session, no
   new cookie is issued.

Machine callers (PAT / system) get a plain `E_FORBIDDEN` instead — they can never
reauthenticate interactively, so scoped PATs must not reach actions reserved for a
present human. Failed confirmations share the login attempt limiter (429 after the
configured window). The reference wiring lives in example (workspace delete /
transfer-ownership, 15-minute window, `workspacehttp.Deps.StepUp`).

## Workspace scoping: the X-Workspace-Id header

Workspace-scoped API routes are guarded by `workspace.WorkspaceHeaderCtx`
(`workspace/adapters/http/routes.go`, wired in example/cmd/app/main.go): it
requires the `X-Workspace-Id` request header on **all** methods, validates the
credential's scope (`Principal.Scope.AllowsWorkspace` — a scoped PAT cannot
reach a workspace outside its grant), checks membership, and injects
WorkspaceID + Role into the principal before the handler runs.

- **Discovery** (the part integrators could not find): `GET /api/workspaces`
  — the workspace domain's own list endpoint, no header required — returns the
  caller's workspaces; a member workspace's id is the header's value. The
  `@ploykit/client` fetch wrapper attaches the header to `/api` calls
  automatically once the app registers `setWorkspaceIdProvider(fn)` (the
  `PloykitProvider` hook wires it to the current workspace).
- **GET fallback; writes are header-only**: a GET without the header may carry
  `?workspace_id=` instead — deliberate, for browser-native downloads
  (`<a download>`, `window.open`) that cannot set custom headers. Writes accept
  the header ONLY by design: a workspace id embedded in a write request's URL
  leaks via Referer headers and access logs. Symptom of getting this wrong: a
  write that puts the id in the URL 400s with `X-Workspace-Id header required`.

## identity mounts at the root (no /api/ prefix — by design)

Every business domain mounts under `/api/...`, but identity's `/auth/*`,
`/auth/sessions`, and PAT endpoints mount **at the root** — deliberately:
"entering the system" endpoints sit outside the API namespace, and the
cookie path, CSRF posture, and gateway auth chains conventionally treat
`/auth/` specially. The openapi contract and `@ploykit/client` hardcode these
root paths.

**Hosts wanting a unified API prefix** (reverse proxy / WAF rule simplicity):
do NOT change the Mount signature — `Mount` accepts `webx.Router`, so strip
the prefix at the router you pass in:

```go
type prefixStripper struct {
	webx.Router
	prefix string
}

func (s prefixStripper) HandleFunc(pattern string, f func(http.ResponseWriter, *http.Request)) {
	m, p, ok := strings.Cut(pattern, " ")
	if !ok { // method-less mount
		s.Router.HandleFunc(pattern, f)
		return
	}
	s.Router.HandleFunc(m+" "+s.prefix+p, f)
}
// identityhttp.Mount(prefixStripper{mux, "/api"}, deps)  -> routes land on /api/auth/*
```

The openapi contract stays at the root form; the rewrite happens at the edge.
(Parameterizing the Mount signature itself is on the ROADMAP — revisit only if
this wrapper pattern proves insufficient for a second product.)

## OAuth providers: static wiring vs the hot source (v0.23.0)

`identityapp.NewOAuthService(repo, providers, clock)` takes a fixed provider
set — the default wiring shape: build github/googleoidc adapters from env
credentials at boot and never look back. **example wires this static form
only** (`example/cmd/app/main.go` reads `GITHUB_CLIENT_ID`/`GOOGLE_CLIENT_ID`
etc.).

`WithProviderSource(src func() []OAuthProvider)` is the optional hot source
for products that register OAuth credentials as admin settings keys
(`settings.RegisterKeys` + `AdminSettingsPage`'s extra-keys card) and want
provider changes live without a restart:

- 30s TTL cached snapshot, rebuilt synchronously on first read after expiry;
  `Names()` / `Start()` / `Callback()` are concurrent-safe; the static form is
  byte-for-byte unchanged (no source = immutable boot set, zero locking).
- **The source owns the error policy** (billing `AtomicRegistry` semantics):
  the signature has no error — on a settings read failure, log and return the
  degraded set; **an empty slice is a valid snapshot meaning "all providers
  disabled"** (clearing `oauth_google_client_id` in the admin UI takes the
  provider offline within the TTL). Enable a provider pair when both id and
  secret are non-empty (`EffectiveKey`).
- Call it once during boot wiring, before serving traffic; swapping the source
  while requests are in flight is not supported.
- Boundary declaration (per the wiring discipline): example does NOT wire the
  hot source — the reference consumer is shuijing's OAuth admin-config
  integration (`docs/oauth-admin-config-design-audit-2026-10-31.md` in that
  repository, not this one); v0.23.0 ships the seam + the admin-settings save
  fix it depends on.

Related behavioral note (OA-1, v0.23.0): linking an OAuth account whose
`(provider, subject)` is already bound to a DIFFERENT user now fails closed
with `identityapp.ErrOAuthLinkConflict` (previously the conflict was silently
swallowed and the two identities drifted apart). The user-visible effect in
the rare concurrent-callback race: that one login fails with a clear error;
the next login resolves through the existing binding.

## Route style (Go stdlib ServeMux pitfalls)

All action endpoints in the framework use the **slash style**: `POST /{id}/accept`,
`POST /{id}/transfer-ownership`. Keep it in products, because the intuitive colon style
panics at startup under Go 1.22+ ServeMux:

```go
// FAIL: parsing "POST /admin/v1/fields/{id}:disable": at offset 22:
//         bad wildcard segment (must end with '}')
mux.HandleFunc("POST /admin/v1/fields/{id}:disable", h)

// framework convention
mux.HandleFunc("POST /admin/v1/fields/{id}/disable", h)
```

Sibling pitfall: the **root fallback must be the bare `/`** - registering `GET /` conflicts
with existing patterns and panics.

## Component authoring: compile never publishes; the SceneSpec is the author truth

The video component surface (example product domain) has one rule that shapes every
call sequence: **a compile produces a draft, and only a visual review publishes.** The
pitfalls integrations hit:

1. **Do not treat a 201 from `POST /api/video/components/compile` as "published".** The
   row is `draft`. The automated review in the response is evidence for a reviewer, not a
   verdict. To publish: read the evidence (`GET …/review/evidence`), then
   `POST …/review` with `{decision: "pass", note, evidenceDigest}` where `evidenceDigest`
   is the value the evidence endpoint returned.
2. **A conclusion is bound to the evidence it was drawn from.** Re-capturing evidence
   changes the digest; a conclusion that names an old digest is refused with
   409 `E_VIDEO_REVIEW_EVIDENCE_STALE` — fetch the evidence again and judge the new images.
   Resubmitting the identical conclusion is an idempotent replay, not an error. Two callers
   concluding at once (two processes, two tabs) are arbitrated by the database, in one
   conditional statement: the first conclusion lands, a different one answers 409
   `E_VIDEO_VARIANT_REVIEWED`, the same one replays — and an evidence refresh that lands
   between a conclusion's read and its write makes that conclusion stale, never the verdict
   of images nobody saw.
3. **A passing conclusion also re-verifies the variant's whole artifact set.** Evidence
   images vouch for pixels, not for the objects Replace, SceneSpec lowering and the catalog
   load: a bundle, manifest, IR snapshot, sidecar or tenant binding that went missing or was
   substituted after the evidence was taken refuses the publication with 409
   `E_VIDEO_VARIANT_ARTIFACTS_UNAVAILABLE` (the row stays draft). Recompile the same content:
   it repairs the objects and leaves the evidence binding alone, so the conclusion can be
   resubmitted. A failing conclusion needs no artifact — rejecting is the safe terminal
   state. External storage damage after publication is not undone by any database
   transaction: the catalog reports a variant unavailable when either object of its pair is
   gone, and the embed gates fail closed when they load it.
4. **WARN needs a reason.** When the automated review is `warn`, a passing conclusion must
   carry `overrideReason`; without it the review is refused (422). FAIL — automated or
   visual — rejects the row. A pre-gate published row that never had a visual review is
   not embeddable until it gets one in place.
5. **Respect `source_status` on every project write.** `legacy` and `custom` projects take
   raw IR mutations (`PUT …/ir`, `Mutate`-backed tools); a `synced` project does not — a raw
   mutation flips it to `custom` and `POST …/scene` answers 409 `E_SCENE_SOURCE_CONFLICT`
   until `POST …/scene/adopt` re-captures the IR. Edits that keep a project synced are a
   SceneSpec recompose and a component swap (the swap updates the spec's `variantId` and
   re-lowers the scene in one transaction). A swap never changes the compile identity: the
   target variant must share the incumbent's native viewport and fps (400
   `E_VIDEO_VARIANT_VIEWPORT_MISMATCH` / `E_VIDEO_VARIANT_FPS_MISMATCH` — an aspect or rate
   change is a SceneSpec recompile, and both the IR and the spec path refuse it with the
   same codes), and an instance that declares its `definitionRef` only takes variants
   compiled from that definition.
6. **Always send `expected_version`** on plan / adopt / swap / IR writes. The version is in
   the project detail envelope; omitting it disables the optimistic lock and lets a
   concurrent agent edit be overwritten silently.
7. **SceneSpec lowering refusals are 400s with a field, not 500s** — an unpublished or
   unreviewed variant, an unregistered layout, a component that does not fit its slot.
   Native template components support BOTH canvases of their shape: portrait (1080x1920)
   compiles on the authored canvas, landscape (1920x1080) reflows the same template on the
   swapped canvas (delivery audit r3 T3-06). Any other viewport is refused with a reason —
   the shape has exactly two canvases, not an open range.
8. **Timeout tiers**: compiling a component and analyzing a track run past the 5s REST
   default; both routes live under their own prefixes (`/api/video/components/compile`,
   `/api/video/tempo/`) so the composition root gives them their own tiers. A product that
   remounts them elsewhere must carry the tiers along.
9. **`typography.scale` is a type scale for both lanes, and a rescale is a new variant.** A
   native compile composes the profile's tokens onto the built-in theme (colors, weight,
   line height, scale, safe margin) and the template re-derives its sizes by the composed
   FontScale — the line capacity is recomputed at the RENDERED size, so a rescaled title
   re-wraps or is refused instead of overflowing. The node lane applies the scale to every
   text role before measuring. Nothing is scaled after the fact. The token is part of the
   style hash: a profile with another scale is another style. Version it rather than editing
   a published profile (the component library ships `ink@1` for native cards and `ink@2` for
   node components, the same look at the 1080p type scale).
10. **Scene and render reviews are ADVISORY — they are not another publish gate.**
    `POST /api/video/projects/{id}/scene/review` photographs the project's CURRENT lowered IR
    (automated ground checks + a real contact sheet); `POST /api/video/renders/{id}/review`
    extracts early/middle/late frames from a SUCCEEDED render's encoded MP4. Both persist a
    tenant/version/source-hash-bound report (`video_review_report`) and the GET returns the
    newest one (404 `E_VIDEO_REVIEW_NOT_FOUND` when none was generated); the MCP twins are
    `video_review_scene` / `video_get_scene_review` / `video_review_render` /
    `video_get_render_review`. Recompose and the render worker never read these rows: a FAIL
    is information, not a blocked operation. Reviewing a render that never succeeded answers
    409 `E_VIDEO_RENDER_NOT_SUCCEEDED`.
