# ploykit API Index (a progressive-disclosure intermediary page)

> The index only points the way; it does not duplicate signatures — signatures live in each domain's `hooks.go`, and semantics and applicable scenarios are carried in the table below.

## Hook master table (30 existing, covering the seven hook-bearing domains; semantics quick reference at the end of the table)

| Hook | Location | Semantics | What products use it for |
|---|---|---|---|
| OnRegisterTx | identity/hooks.go | Transactional | Bind roles and other must-succeed-with-the-user state inside the registration transaction (password register, admin create only — the JIT paths have no caller transaction) |
| AfterRegister | identity/hooks.go | Observational (post-commit; failure is logged at ERROR, surfaced as `LoginResult.ProvisioningPending`, re-fired on the account's next login) | Provision personal workspace / welcome email / onboarding credits after commit on EVERY registration path (password, admin create, OAuth JIT, code JIT) — must be idempotent; never bind rollback-required state here (use OnRegisterTx) |
| AfterLogin | identity/hooks.go | Observational | Post-login analytics / risk control |
| OnLoginFailed | identity/hooks.go | Observational | Alert on failed-login risk signals (wrong password, bad/expired verification code, failed step-up confirmation; not rate-limit rejections or signup-gate blocks) |
| AfterPasswordChange | identity/hooks.go | Observational | Notify other devices that they have been logged out |
| ChainHooks | identity/chain.go | Combinator (not a hook itself) | `ChainHooks(hooks ...IdentityHooks)` composes several IdentityHooks into the one value WithHooks accepts — the extension points are composition magnets (provisioning + legal acceptance evidence both take AfterRegister/AfterLogin) and without a chain one product hook silently shadows the other; field semantics follow the rows above (OnRegisterTx runs in argument order and short-circuits on first error; observational fields run every chained hook, join errors with hook-index attribution, never short-circuit; nil args/fields skipped) |
| AfterCreate | workspace/hooks.go | Transactional | Seed default projects / boards / agents inside the workspace-creation transaction |
| BeforeDelete | workspace/hooks.go | Validating | Block deletion when open orders or active resources exist |
| OnTeardown | workspace/hooks.go | Cleanup | Cascade cleanup on workspace deletion (cancel active tasks, etc.) |
| AfterMemberJoin | workspace/hooks.go | Transactional | Send a welcome notification when a member joins (unified entry for invites/share codes) |
| BeforeMemberRemove | workspace/hooks.go | Validating | Block removing members with unfinished tasks |
| OnMemberRemoved | workspace/hooks.go | Cleanup | Cascade cleanup: revoke PATs → cancel tasks → delete subscriptions → archive sessions |
| BeforeOwnerChange | workspace/hooks.go | Validating | Block ownership transfers that fail preconditions (e.g., the target has unsettled billing) |
| OnOwnerTransfer | workspace/hooks.go | Observational | Notify the old and new owners after a successful ownership transfer |
| OnImpersonation | admin/hooks.go | Observational | Send security alerts after impersonation / feed external risk control |
| OnNearLimit | quota/hooks.go | Observational | Remind at 80% usage (fires on every threshold crossing; "once per month"-style dedup is the hook implementer's responsibility) |
| OnExhausted | quota/hooks.go | Observational | Guide plan upgrades on quota exhaustion (fires on every rejection; "once ever"-style dedup is the hook implementer's responsibility) |
| OnGrant | quota/hooks.go | Observational | Celebrate milestone unlocks (idempotency dedup is the hook implementer's responsibility) |
| OnReservationExpired | quota/hooks.go | Observational | Reconcile / alert / leave a trail when a two-phase reservation is expired and reclaimed by the TTL sweeper (once per row) |
| BeforeCheckout | billing/app/hooks.go | Validating | Custom eligibility validation before checkout (may block payment, e.g., "a phone number must be bound") |
| OnPlanChanged | billing/app/hooks.go | Observational | Provision or downgrade premium features after a plan change and send confirmation emails |
| OnPlanChangedTx | billing/app/hooks.go | Transactional | Record ledger entries inside the plan-change write transaction (the proration recording point; the formula belongs to the product) — division of labor with OnPlanChanged: Tx = rollback-safe ledger entries, OnPlanChanged = after-the-fact notification |
| OnPaymentFailed | billing/app/hooks.go | Observational | Send dunning notifications on payment failure |
| OnSubscriptionRenewed | billing/app/hooks.go | Observational | Refresh quota cycles and send renewal confirmations after a successful subscription renewal |
| OnMeteredOverage | billing/app/hooks.go | Observational | Send overage billing notifications / manual payment entry after the first overage order is billed |
| OnOrderPaidTx | billing/app/hooks.go | Transactional | Fulfill paid orders by purpose inside the same transaction as the order paid CAS + payment_event processed mark (e.g. credit_pack grants wallet credits; error rolls back order/benefit/event marker; duplicate events never re-run; unregistered credit_pack hook is an explicit configuration error) |
| OnOrderRefundedTx | billing/app/hooks.go | Transactional | Reverse/reclaim benefits inside the refund transaction (credit_pack revokes unspent wallet credits; consumed policy explicit; error rolls back; never downgrades subscription for non-subscription orders) |
| OnDeliveryFailed | webhooks/hooks.go | Observational | Raise alerts and dead-letter notifications on terminal delivery failure (retries exhausted / straight to terminal state) |
| OnSubscriptionDisabled | webhooks/hooks.go | Observational | Send a notification after a subscription is disabled |
| OnChanged | content/hooks.go | Observational (post-commit) | Every content write (admin create/update/publish/unpublish/delete, ingest) emits one Change carrying old+new slug, tags, translation key and status; invalidate renderx caches via the dependency graph and optionally push IndexNow |
| AfterIngestTx | content/hooks.go | Transactional (inside the ingest transaction, after the entry write, before commit; only actual created/updated writes) | Product-side work that must commit or roll back with an AI ingest write (e.g. update an external search index) |

Semantics quick reference: Transactional = returning an error rolls back the entire operation; Observational = logging only; Validating = may block the operation; Cleanup = best-effort cleanup where a single item's failure does not block.

## content domain (framework optional domain)

Collection-scoped publishing content: drafts/review/publish, translations + hreflang, tags, template/data fields, slug 301 redirects, Markdown/HTML sanitization, AI ingest and admin HTTP surfaces. Products declare collections (key, basePath, pageSize, tags) — it is not a CMS: no rich-text editor, comments or media library. Migration `056_content` creates `content_entry` and `content_redirect`. Boundary and rationale: ADR 0019.

Hooks: `OnChanged` (Observational, post-commit; every write emits one `Change` with old/new snapshots — invalidate renderx plus optional IndexNow) and `AfterIngestTx` (Transactional; inside the ingest transaction for actual writes, error rolls back the whole ingest). See the hook master table above.

Public route surface (`content.RegisterRoutes` + `RouteCount`): per collection, default language registers 4 patterns (`<base>`, `<base>/page/:n`, `<base>/:slug`, `<base>/tag/:tag`); `MultiLang: true` adds 4 more under `<base>/lang/:lang/...`. `Tags: false` keeps the tag pattern registered for route reconciliation while its Loader returns 404 and Paths returns empty. List/tag pages declare dependency on the detail pattern; publishing/updating/unpublishing invalidates detail, abandoned slug, old/new translation groups and old/new tags.

HTTP endpoints (full contract in docs/openapi.yaml; `{collection}` is a declared collection key):

| Endpoint | Semantics |
|---|---|
| POST /api/content/{collection}/ingest | AI ingest: Markdown with YAML front matter or JSON `{front, content}`; platform admin (or `CONTENT_INGEST_USER_IDS` allowlist; `BLOG_INGEST_USER_IDS` fallback); PAT scope `content:write` narrows only; idempotent on `(source, external_id, lang)`; drafts only, never overwrites published (409) |
| POST /api/content/{collection}/assets | Ingest image upload (platform admin/allowlist; multipart `file`; ≤3MB; jpeg/png/webp/gif) |
| GET /api/content/{collection}/admin/config | Collection metadata + defaultLang + published languages (platform admin) |
| GET /api/content/{collection}/admin/entries | Admin list (status/lang/page/size; no body) |
| POST /api/content/{collection}/admin/entries | Create a draft (admin editor fallback; AI path is ingest) |
| GET /api/content/{collection}/admin/entries/{id} | Entry detail by UUID + translation group |
| PUT /api/content/{collection}/admin/entries/{id} | Save entry; published slug change auto-301; lang immutable after create |
| DELETE /api/content/{collection}/admin/entries/{id} | Hard delete + clean redirects pointing at the entry |
| POST /api/content/{collection}/admin/entries/{id}/publish | Publish: stamp published_at, sync 301 map, emit OnChanged (cache invalidation/IndexNow) |
| POST /api/content/{collection}/admin/entries/{id}/unpublish | Unpublish: public page 404 + active redirects to it removed |
| POST /api/content/{collection}/admin/preview | Render preview with the same RenderHTML + allowlist sanitizer as public pages |
| POST /api/content/{collection}/admin/assets | Admin cover/body image upload (same limits as ingest assets) |

MCP tools (`content/adapters/mcp`, registered in example when `PLOYKIT_MCP_ENABLED=1`): `content_ingest` (content:write), `content_list` (content:read), `content_preview` (content:read), `content_publish` / `content_unpublish` / `content_delete` (content:write), `site_indexnow_push` (content:write) and `site_doctor` (dev:observe; optional Doctor callback). PAT-only, platform-admin (or allowlist) gated, scope narrows only.

Example wiring: collection `blog` (`basePath: /blog`, pageSize 12, tags enabled, MultiLang true) → 8 public routes, 12 API routes (`/api/content/blog/...`), old `example/internal/blog` deleted, and the two demo entries seeded through the content service. `CONTENT_DEFAULT_LANG` (fallback `BLOG_DEFAULT_LANG`, then `SITE_LANG`) selects the default language. Migrations 1004/1016 remain in example history only; new databases rely on framework migration 056.

## video domain (example product domain, Agent video studio)

HTTP endpoints (full contract in docs/openapi.yaml; workspace context via X-Workspace-Id, writes CSRF-protected, PAT scopes video:read / video:write / video:render):

| Endpoint | Semantics |
|---|---|
| GET /api/video/projects | List video projects in the workspace (updated_at desc) |
| POST /api/video/projects | Create a project (empty IR, version=1) |
| GET /api/video/projects/{id} | Project detail: metadata + full IR + optimistic-lock version (the version appears both inside `project` and at the envelope top level — same value) |
| PUT /api/video/projects/{id}/ir | Full IR replacement; `expected_version` required — 409 E_VIDEO_VERSION_CONFLICT on mismatch |
| DELETE /api/video/projects/{id} | Delete a project (renders cascade via DB) |
| GET /api/video/templates | Template + theme catalog for the script-to-video generator (`{templates, themes}`; each template carries a `layout` text description — G-08a). Returns empty catalogs (200, not 5xx) when the composer is unwired |
| POST /api/video/projects/{id}/compose | One-shot compose: script + template + theme → full renderable IR (server-side split / keyword-highlight / timing-window pipeline, optimistic lock version++). 503 E_NOT_CONFIGURED when the composer is unwired; unknown template/theme keys and out-of-range card counts are 400 E_VIDEO_IR_INVALID |
| GET /api/video/projects/{id}/preview.html | Single-projection preview HTML (iframe embed; same projection the render worker consumes) |
| POST /api/video/projects/{id}/renders | Submit a render → **201 + the full Render object** (`id, project_id, status, frames_done, frames_total, output_url?, thumb_url?, error?` — not the legacy `{render_id, status}` envelope). River `video` queue; snapshots ir_snapshot; video_renders_monthly quota; 503 E_NOT_CONFIGURED when capx lacks Chrome/ffmpeg. Optional `Idempotency-Key` header (trimmed to 128 chars): a retry with the same key replays the first submission's render — no second row, no second quota charge |
| GET /api/video/projects/{id}/renders | Render history for the project |
| POST /api/video/renders/{id}/cancel | Cancel a queued/running render (render permission): 200 `{id, status: "interrupted"}`; 409 `E_VIDEO_RENDER_NOT_CANCELLABLE` when the render is terminal, missing, or in another workspace |
| GET /api/video/renders/{id} | Render status / progress / output (polling fallback; live progress rides WS scope "video") |
| POST /api/video/renders/{id}/review · GET same | **Advisory** render review: extracts early/middle/late frames from a SUCCEEDED render's encoded MP4, verifies they decode and are non-blank, stores them as tenant-scoped evidence and persists the report. 409 `E_VIDEO_RENDER_NOT_SUCCEEDED` when there is no output to photograph; the render state machine is never modified |
| POST /api/video/assets | Upload an asset (multipart; `project_id` form field **required**; content-addressed storagex key, idempotent on identical bytes). **Two channels, two caps**: REST multipart ≤ **50MiB** (`UploadLimitLarge`, paired with the single-layer prefix body cap `BodyLimitByPrefix` + a 120s timeout tier in `app.WithBodyLimitPrefixLimits`/`WithTimeoutOverrides`), MCP base64 `video_upload_asset` ≤ **700KB** (`UploadLimit`, sized to the /mcp body limit) — same registration path, only the cap differs |
| POST /api/video/nodes | Ingest a compiled node package (multipart parts `manifest` ≤1MiB + `bundle` ≤16MiB; storage keys derived from workspace + content address; 201 `{manifestKey, bundleKey, bundleHash, frameCount, viewportW, viewportH, nodeId, background, alreadyExisted?}`; idempotent — a re-upload of identical content writes nothing) |
| GET /api/video/components | Unified component catalog (native / node / free-scene). Availability is variant-row truth: a variant is embeddable only when `published` AND visually verified; each variant carries `reviewStatus` (automated), `visualReview` and the accepted `reviewOverrideReason` |
| POST /api/video/components/compile | Compile a ComponentSource + StyleProfile + viewport + fps into an immutable variant — **always 201 draft** carrying the automated review report and its evidence. A compile never publishes |
| GET /api/video/component-variants/{id} | Variant detail: status, review report, evidence digest |
| GET /api/video/component-variants/{id}/review/evidence | The evidence set (contact sheet, motion strip, key frames) as authorized file URLs plus the `evidenceDigest` a visual conclusion must bind |
| POST /api/video/component-variants/{id}/review/evidence | Re-capture the evidence of a draft row (runs the capture bridge); any digest captured earlier goes stale |
| POST /api/video/component-variants/{id}/review | Submit the visual conclusion `{decision, note, evidenceDigest, overrideReason?, reviewer?}` — **the only publish lane**. A WARN automated review needs `overrideReason` to pass; a pass first re-verifies the variant's whole artifact set (409 `E_VIDEO_VARIANT_ARTIFACTS_UNAVAILABLE` when a bundle, manifest or binding went missing after the evidence was taken — recompile the same content to repair); a conclusion bound to superseded evidence is 409 `E_VIDEO_REVIEW_EVIDENCE_STALE`; resubmitting the identical conclusion replays idempotently |
| GET /api/video/components/{variantID}/export · POST /api/video/components/import | Single-package distribution. The export carries assets, fonts and evidence bytes with their hashes; the import re-derives tenant identities and lands drafts (never published rows) |
| PUT /api/video/projects/{id}/components/{elementID}/variant | Swap (or `restore`) the variant behind an embedded component. On a spec-authored (synced) project the SceneSpec's `variantId` is updated and the scene is re-lowered in the same transaction, so the row stays synced; an IR-only project takes the plain IR mutation |
| POST /api/video/projects/{id}/scene | Recompose the project from a SceneSpec (author truth). Lowering order: content validation → layout → style → motion → component variants → IR validate; lowering refusals are 400 with the offending field; a `custom` project answers 409 E_SCENE_SOURCE_CONFLICT until adopt |
| POST /api/video/projects/{id}/scene/adopt | Adopt the current IR as the new author truth (legacy/custom → synced); the IR and its version are untouched |
| POST /api/video/projects/{id}/scene/review · GET same | **Advisory** scene review (delivery audit r3 T3-13): generation photographs the project's CURRENT lowered IR (automated ground checks + contact sheet through the capture bridge) and persists a tenant/version/source-hash-bound report in `video_review_report`; GET returns the newest one (404 `E_VIDEO_REVIEW_NOT_FOUND` when none was generated). Recompose never consults it — a FAIL cannot block a scene write |
| POST /api/video/tempo/analyze | Optional beat analysis of the project's `voice` or `bgm` track → a TempoMap draft (estimated, confidence, `truncated` when only the head of a longer track was analyzed). `adopt=true` writes IR.tempo under `expected_version`. 503 E_BEAT_ANALYSIS_UNAVAILABLE when no analyzer is wired; the manual beat map never needs it |
| GET /api/video/files/{key...} | Authorized download with Range support (membership checked off the key's workspace prefix, plus the video_asset / video_render registration row; mp4 seeking requires 206) |
| GET /api/video/effects | Effects catalog menu for the script-to-video composer (`{effects: [...]}` with name/phase/summary/applies_to/target/params) |

Agent face: **43 `video_*` MCP tools today** and growing (28 `mcpAdd` calls in `example/internal/video/adapters/mcp/tools.go` plus the node embed, component catalog/review, scene, and tempo tools in the sibling `*_tools.go` files; verify with `grep -rc "mcpAdd(" example/internal/video/adapters/mcp/*.go` excluding `_test.go` — the registry across those files is the source of truth, so the number is a snapshot, not a frozen contract), **PAT-only**: `requireToolScope` rejects browser-session principals and enforces the per-tool scope (`video:read` / `video:write` / `video:render`). `/mcp` routes are contract-exempt (ADR 0014), so these tools do not appear in openapi.yaml. Rationale and the PAT-only decision: ADR 0017 (Decisions, D6).

Component authoring workflow (the contract behind the endpoints above): **a compile never publishes.** A compiled variant is a draft
plus evidence; a human or agent reviews the evidence and submits a conclusion bound to the evidence digest, and only that transition
publishes. Two parallel surfaces reach the same services: REST and the `video_*` MCP tools. The SceneSpec is the author truth of a
project (`source_status`: `legacy` = IR only, `synced` = IR and spec agree, `custom` = the IR was hand-edited and the spec no longer
describes it): a raw IR mutation flips synced → custom, a SceneSpec recompose or a component swap keeps it synced, adopt is the only way
back. Every write on a project takes `expected_version` (409 on mismatch).

Hooks: **video has no hooks in v1** — hook extension slots are reserved in the
`app/service.go` hooks shape (the domain's service layer is the single mutation entry; when
the first hook need appears, follow the existing domain `hooks.go` pattern).

## Other API surfaces

| Surface | Source of truth |
|---|---|
| HTTP endpoints | docs/openapi.yaml (drift guarded by tools/check_api.py) |
| Frontend components / hooks | packages/ui/src/index.ts, packages/client/src/index.ts, packages/hooks/src/index.ts |
| audit Recorder (Record synchronous best-effort — failures logged and swallowed, the write is bounded by its own timeout and detached from caller cancellation / **RecordTx in-transaction**) | audit/audit.go godoc |
| quota credit wallet + combined plan/wallet admission | quota/credit_wallet.go, quota/credit_combined.go + ADR 0020 |
| Platform packages | godoc of each platform/<pkg> package |
