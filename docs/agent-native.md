# ploykit Agent-Native Design

> Living document: **session evidence first, infrastructure second** — what lands here is driven by findings from real Agent development sessions, on ploykit itself and on product repos built on ploykit. This document records current rules and surfaces only; construction history lives in git history.

---

## 1. Core Philosophy

Agents do not fear complexity; they fear ambiguity. Agent-Native is essentially about making the framework's **implicit knowledge explicit and contractual**:

| Principle | Meaning | ploykit landing point |
|---|---|---|
| Making implicit knowledge explicit | rules an Agent cannot derive go into AGENTS.md | the AGENTS.md dual layer (§4.1) |
| Constraints expressed as tests | rules rely not on Agent diligence but on go test enforcement | `internal/arch` boundary tests (§4.2) |
| Progressive disclosure | hand over a 40-line map first; open details on demand | the hooks.go pattern is a ready-made template |
| Errors must be actionable | errors carry location, cause, fix | arch test output format / `platform/webx` error codes / check_api drift guard |
| Feedback loop | a single entry point for verification | `make verify` + `python tools/check_api.py` |

**A ploykit-specific judgment (the biggest difference between this design and generic approaches)**: the Agent's main battlefield is not this repo but the product repo. Agents in product repos consume ploykit via `go get` / npm, and the only Agent-facing surfaces they can touch are four:

1. the comment contracts in each domain's `hooks.go`
2. godoc
3. the error-code vocabulary of `platform/webx` (`Code*` constants: E_UNAUTHENTICATED / E_FORBIDDEN / …, mirrored in the `Error` schema of `docs/openapi.yaml`, with a zh-CN mapping layer on the UI side in `packages/ui/src/lib/api-error.ts`)
4. the AGENTS.md bundled with the example template

However much infrastructure the framework builds in, nothing beats doing these four outlets well.

---

## 2. Current-State Inventory

### Existing assets

| Asset | Location | Assessment |
|---|---|---|
| hook contract comments | each domain's `hooks.go` (billing in `billing/app/hooks.go`) | ★ every hook carries semantics + evidence + applicable scenarios; a single ~30-line file is a complete "skill doc". 30 hooks, all wired in practice: identity 5 / workspace 8 / billing 8 / quota 4 / admin 1 / webhooks 2 / content 2 (master table in docs/api-index.md) |
| test system | `_test.go` suites across the repo (platform fully covered) + vitest suites in packages/ui | counts per `go test ./...` / `make verify-ui` output |
| API contract drift guard | `docs/openapi.yaml` + `tools/check_api.py` | the central contract is the single source of truth for frontend and backend; any extra/missing route on either the spec or the code side exits 1 — a ready-made implementation of "feedback loop + actionable errors" |
| stable error codes | `platform/webx` `Code*` constants + `docs/openapi.yaml` `Error` schema | machine-readable E_* codes + a zh-CN UI mapping layer |
| rendering subsystem | `platform/renderx` (engine / directive / loader / prerender / seo / cache / handler / dev) + `docs/rendering.md` + `example/cmd/render` (SSR entry fixture in `platform/renderx/testdata/`) | SSR/prerender/SEO engine; example `make build` is a three-step chain: vite build → cmd/render prerender → embed → go build |
| evidence-based architecture doc | `docs/architecture.md` | highly human-readable; should not be the Agent's entry point every time |
| decision records | `docs/adr/` | architecture rulings are set in stone, preventing endless re-litigation |
| residual dev-environment knowledge | `docs/dev-environment.md` | knowledge like npm workspaces hoisting and exact react-version pinning is exactly AGENTS.md material |
| composition library | `app/` (Config / New / Profile / Feature / Runtime; package doc in `app/app.go`, ADR 0018) | top-level assembly library extracted from the reference main.go: fixed install order, middleware shell, health endpoints, renderx/frontend mount; `Runtime` / `SaaSRuntime` expose typed accessor interfaces (Features never touch `App` internals); `Feature` / `SaaSFeature` are the installable units; `app.Full` (11 domains + legal + provisioning + authorization) and `app.Site` (thin site profile: settings keys, PasswordOnly identity, admin core via `adminhttp.MountCore`, content domain, optional SMTP) are the two profiles |
| composition-root exemplar | `example/cmd/app/main.go` | shows how the product fills `app.Config` / profile parameters and passes product features (`task`, `video`, …) into `app.New`; migrations stay dual-track: framework `migrations.FS` + the product's own embedded migrations |
| product command entry | `example/Makefile` | stable command names: db-up / db-down / backend / frontend / build / clean |
| hook semantics tests | `quota/hooks_test.go`, `webhooks/app/hooks_test.go` | hooks carry behavior contracts, not just wiring |
| architecture boundary tests | `internal/arch` (A1–A7 + allowlist + stale/validity dual detection + synthetic-graph canary self-check, three-part violation output) | the constraint layer's enforcement mechanism, run automatically by `go test ./...` (§4.2) |

### Agent loop additions (2026-12-17)

| Capability | Where | Contract |
|---|---|---|
| Pricing facts single source | `billing/app/catalog.go` + `example/internal/pricing`, ADR 0020 | `PublicPlanCatalog` derives minor-unit prices/currency/limits/sellable intervals from `plan`; HTML `/pricing`, HTTP `/api/billing/plans`, Checkout and MCP quotes consume the same projection |
| Order purpose + fulfillment | `billing/domain`, `billing/app`, ADR 0020 | Persisted `OrderPurpose` (`subscription` / `credit_pack` / `metered_overage`) dispatches paid/refund/manual paths; one-time never mutates the workspace subscription |
| Agent quota projection | `quota.Status` + `GET /api/usage`, ADR 0021 | `Available`/`Unlimited`/`Mode`/`OverLimit`/`Exhausted`/`ResetsAt` + `Remaining(ctx, ws, key, now)`; legacy `Exceeded()` semantics unchanged |
| MCP observation + task protocol | `platform/mcpx` (`Observer`, `AddTool`, `TaskView`, `ToolError`), ADR 0021 | App-level `mcpObserver` writes bounded `mcp_tool_called` analytics events (no args/result bodies); errors expose retryable/retry_after/next_action; async tools poll with `stage/current/total/poll_after_seconds` |
| First-touch attribution | `platform/attribution` + `analytics.user_attribution` + `app.AttributionHooks` | First cookie parsed server-side, persisted once per user; `AfterRegister`/`AfterLogin` failures never pollute provisioning or overwrite existing attribution |
| GEO observation | `platform/metrics` crawler classes, `renderx.PageChecks`, `tools/check-ai-crawl.mjs` | Bounded crawler counters (unknown → `other`); dynamic visible-body fact checks from loader props; crawler probe distinguishes Cloudflare edges from app responses |
| Credit wallet + order fulfillment | `quota/credit_wallet.go`, `quota/credit_combined.go`, migration 059, `billing/adapters/pgrepo/order_tx.go`, `app/wallet_wiring.go` | Ledger-backed FEFO lots; one transaction for order CAS + `OnOrderPaidTx`/`OnOrderRefundedTx` + event processed; combined plan+wallet admission with single idempotency key; task creation consumes plan-first then wallet with release on failure |
| Acquisition funnel | `example/internal/acquisition`, `GET /api/admin/acquisition?days=30` | Platform-admin read-only cohort by first-touch source/medium: registrations, PAT users, MCP active users, paid users/revenue (`metered_overage` excluded, no MCP payload selected) |
| Video admission (example-first) | `example/internal/video/app/admission.go`, product migration 1017 | Combined admission + DB concurrency lease + rolling 24h budget with UTC half-open window; compensation releases plan/wallet/lease/budget on failure/cancel/crash reconcile |

### Known open items

No open items as of 2026-12-24. Recently closed:

- **overrides override slots** — closed as won't-do: `architecture.md` §5B.1 explicitly states there is no runtime override registry; customization imports the exported pages/components and renders the product's own composition with explicit props (`web/src/overrides/` does not exist and is not planned).
- **`authorization` had zero consumers** — closed 2026-10-11 (ADR 0013): the runlynk rebuild fired restart triggers #1+#2; example reference wiring landed first per ADR 0005's order clause — workspace delete / transfer ownership behind the catalog evaluator (batch 1), TOTP MFA freshness with token.create as the AAL2-grade op (batch 2), per-operation transport exclusivity (batch 3). The "switch one operation at a time" claim now has a concrete instance: `example/internal/authorization`.
- **`app.Full` / `app.Site` profiles** — both landed (2026-12-16): `app.Full` backs `example` (all domains + product `SaaSFeature`s), `app.Site` is the thin content/tool-site profile (settings keys, `PasswordOnly` identity, `adminhttp.MountCore` + settings admin, content domain with render hooks/feeds/MCP, optional SMTP via `NotifyOptions`; no workspace/billing/webhooks/SSO/schedule). Product wiring still lives in `example/cmd/app/main.go` for the full witness.

---

## 3. Four-Layer Capability Model Mapping

| Layer | Generic approach | ploykit landing point | Status |
|---|---|---|---|
| Contract layer | AGENTS.md | dual layer: root + example | landed |
| Context layer | PROJECT_INDEX / api-index / llms.txt | hooks master table in docs/api-index.md (hand-written; no generator); openapi.yaml is already the machine-readable index of the API surface | partially landed; framework-docs llms.txt deferred (docs/ROADMAP.md) |
| Constraint layer | type systems / lint boundaries / arch tests | Go arch tests (`internal/arch` A1–A7) + the TS compiler (ruled in architecture.md §5B.1) + the check_api drift guard | landed |
| Autonomy layer | CLI doctor/fix, golden datasets | check_api + the hooks tests cover one corner; **the doctor landed 2026-10-12 as a library + endpoint (ADR 0014)**: `platform/devx` Doctor registry, five built-in boot checks, GET /dev/doctor + run_doctor MCP tool; golden HTTP snapshots remain open (docs/ROADMAP.md) | mostly landed |

---

## 4. Enforcement and Tooling

### 4.1 The AGENTS.md dual layer

**Root `AGENTS.md` (repo root, ≤40 lines).** Write only knowledge that cannot be derived from code; link everything else. Sections:

1. One-line positioning + the dependency iron rule: dependencies always flow one way, **product → framework**
2. Commands: `make verify` (contract check + build + vet + test); `make test-db` (full run with DB-gated tests, `make -C example db-up` first); `python tools/check_api.py`; `make verify-ui`
3. Hard constraints, each enforced by an arch test (§4.2): business domains must not import identity (decoupling via `webx.Principal` / `MemberCheck` / `RoleOf` closure injection, architecture.md §4.2); `platform/*` has zero business dependencies; `authz` is the cross-cutting shared layer; `authorization` is self-contained; no horizontal imports between business domains (exemptions: admin → audit read-only per ADR 0002, `admin/adapters/bridge` composition per ADR 0004); `app/` is the top-level composition layer — `platform/*` and business domains must not import it (A7, ADR 0018); framework migrations (001–999) are framework contract, product migrations number from **1001**; `internal/` is not exposed to products; wiring discipline (including the reverse clause); tenant credentials go through sealx
4. Navigation table: composition library → `app/` + ADR 0018; domain extension points → `<domain>/hooks.go` + docs/api-index.md; cross-cutting authz → `authz/`; rendering → `platform/renderx` + docs/rendering.md; API contract → docs/openapi.yaml + tools/check_api.py; platform capabilities → `platform/<pkg>` + docs/platform-api-index.md; frontend → packages/ui, packages/client; design → docs/architecture.md; rulings → docs/adr/; dev environment → docs/dev-environment.md; deferral registry → docs/ROADMAP.md
5. Hook four-semantics quick reference (Transactional / Observational / Validating / Cleanup, one line each)

**`example/AGENTS.md` (bundled with the product template).** This is the leverage point: every product repo scaffolded from example naturally carries Agent guidance. Content:

1. Layout: `web/src` (frontend, SSR dual entries `entry-client.tsx` / `entry-server.tsx` + `routes.tsx` + `pages/`), `internal/` (business logic), `cmd/app/main.go` (composition root — read it before adding a new domain)
2. Off-limits: the embedded framework migrations (`migrations.FS`) cannot be changed; product migrations number from **1001**; do not hand-edit build outputs (`web/dist`, `cmd/app/frontend`), `renderx-cache`, or `node_modules`; missing framework capability → change ploykit, do not bypass the framework in the product
3. Commands: `make db-up / db-down / backend / frontend / build` (build is the three-step chain: vite build → `cmd/render` prerender → embed → go build, see docs/rendering.md §4.6)
4. Golden reference: `main.go` is the only complete exemplar of how every domain is assembled
5. The §5B.1 overrides mechanism is not landed and must not be referenced; for page integration `web/src/routes.tsx` is the source of truth

### 4.2 Architecture boundary tests (`internal/arch`)

| # | Rule |
|---|---|
| A1 | `platform/*` must not import business domains |
| A2 | business domains must not import identity. Test-only fixture imports (e.g. `admin/adapters/http/impersonation_integration_test.go` importing identity/adapters/pgrepo) are also checked and require an exact package-pair entry in `internal/arch/test_allowlist.txt`; production allowlist entries never exempt test edges |
| A3 | no horizontal imports between business domains. Exemptions are explicit, exact-package allowlist entries with an `ADR NNNN` reference that must exist in `docs/adr/`: `admin/app`, `admin/adapters/http` and `admin/adapters/pgrepo` may read-only depend on the audit query surface (ADR 0002 — write paths still go through local Auditor port injection); the `admin/adapters/bridge` composition bridge (ADR 0004) |
| A4 | `internal/*` (except the `internal/arch` boundary-test harness) must not import business domains, platform packages, or `app` |
| A5 | `authz` must not import business domains, `app`, `provisioning`, or `authorization` (it depends only on `platform` — the de facto cross-cutting shared layer) |
| A6 | `authorization` must not import any other package of this module (self-contained: facts and rules are injected by callers) |
| A7 | `platform/*`, business domains, `authz` and `internal` packages must not import `app` or `provisioning` (top-level composition layers, ADR 0018: they may import them, never the reverse; the composition layer is not an allowlist exemption) |

Implementation: `internal/arch` builds its package graph from the `Imports`, `TestImports` and `XTestImports` fields of `go list -json ./...` (production and test-only edges are tracked separately) and judges reachability via BFS; violations print the three-part output: **file:line + the violated rule + fix guidance** (transitive violations get directory-level localization with the full path; test import lines are located too). Module-internal imports whose target is absent from `go list ./...` are recorded and must be explicitly allowed (`templates -> templates/_embedded` only today) instead of being silently dropped. Production exemptions live in `internal/arch/allowlist.txt` (8 exact entries: `admin/app`, `admin/adapters/http`, `admin/adapters/pgrepo` -> `audit` per ADR 0002, and `admin/adapters/bridge -> {identity,workspace,notify,billing,webhooks}/app` per ADR 0004); every reason must cite an existing `ADR NNNN` file, duplicates/subtree overlaps fail, stale entries are flagged red, and A2 only accepts the ADR 0004 `admin/adapters/bridge -> identity/app` waiver. Test-only exemptions live in `internal/arch/test_allowlist.txt` as exact package pairs with a reason (freshness-checked against test-only edges). `arch_canary_test.go` self-checks the rules on a synthetic graph (every rule turns red on a known violation; the healthy layering yields zero false positives; exemptions apply only to A2/A3, and non-bridge A2 entries are ignored). `example_reinvention_test.go` AST-scans example Go files for hand-written framework reinventions (CORS header, `workspace:` scope prefix, SQLSTATE `23505` string/int, `compress/gzip` import) without matching comments/strings falsely. `migrations_contract_test.go` statically checks framework/product migration numbering, `pk_` tables, the `x_` extension-column contract, and framework-table protection. Silent exemptions are not allowed.

### 4.3 Root `Makefile`

```make
verify:
	python tools/check_api.py
	go build ./... && go vet ./... && go test ./...

test-db:
	TEST_DATABASE_URL=postgres://pk:pk@localhost:5437/pk?sslmode=disable go test -p 1 ./...

verify-ui:
	cd packages/ui && npx vitest run
```

Notes: DB-gated tests auto-skip when `TEST_DATABASE_URL` is unset; `verify-ui` is separate from `verify` so the main gate stays intact on node-less machines; example is an independent Go module with its own Makefile.

---

## 5. Deferred items (single registry: docs/ROADMAP.md)

Trigger-driven deferrals live in the single registry, `docs/ROADMAP.md` (agent-tooling items under
**API & Tooling**) — this document does not keep a parallel deferral table. The former `TS
props doctor` row is not a deferral: the TS compiler is the contract (architecture.md §5B.1).

**Promoted 2026-10-12 (ADR 0014, "agent eyes and hands")** — the former "agentlog JSON log system" and "llms.txt / MCP server" rows:

- **agentlog** → landed as `platform/logring` (in-memory ring keyed by request id, capture via `logx.Options.WrapHandler`) + `platform/devx` (GET /dev/logs). The renderx-build-chain landing spot is obsolete: the consumer is the running app itself, queried by request id.
- **MCP server** → landed as `platform/mcpx` (mountable official-SDK control plane, stateless streamable HTTP) + `platform/devx.RegisterTools` (six built-in tools: tail_request_logs / list_failed_jobs / get_job / retry_job / cancel_job / run_doctor). Products add intent-level tools of their own (example: `provision_dev_tenant` in example/internal/devtools). Trigger that fired: five product repos are developed by agents — "external Agent consumers" is past tense.

---

## 6. AGENTS.md Maintenance Discipline

1. ≤40 lines; write only residual knowledge not derivable from code; link details to docs/, never copy them.
2. Path for new constraints: **write the arch test first, then add one line to AGENTS.md** — the doc only describes test-enforced rules and never carries enforcement on its own.
3. Content that proves useless for 5 consecutive Agent sessions → trim it (prevent bloat).

---

## 7. Diagnosing Agent Friction (Q1–Q5)

When an Agent gets stuck, crosses boundaries, invents its own verification, or reworks, diagnose with:

| # | Question | Fix lands as |
|---|---|---|
| Q1 | Did the Agent find the right file/package on the first try? | a missing navigation entry → extend the AGENTS.md navigation table |
| Q2 | Did the Agent cross boundaries (modify what it should not)? | the constraint is not explicit or not test-enforced → arch test first, then one AGENTS.md line |
| Q3 | Did the Agent invent its own verification command / use the wrong one? | missing commands → extend the Makefile / AGENTS.md |
| Q4 | Did the Agent read a large doc end to end? | progressive disclosure failed → split the index |
| Q5 | Did the same class of problem appear a second time? | solidify it: arch test / error code / doctor check item |
