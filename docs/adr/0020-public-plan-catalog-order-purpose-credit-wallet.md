# ADR 0020 · Public plan catalog, order purpose, transactional fulfillment, and credit wallet

**Status:** Accepted (2026-12-17), implemented.

**Scope:** the `billing` domain's public plan projection (`PublicPlan` / `PublicPlanCatalog`), pricing-page source of truth and invalidation, the persisted `OrderPurpose` model and legacy backfill, the transactional order-fulfillment contract (`OnOrderPaidTx` / `OnOrderRefundedTx`), the persistent `quota` credit wallet and combined plan+wallet admission, and the commercial channel scope. Design source: docs/superpowers/plans/2026-12-17-geo-agent-commerce-loop.md §3 (D1–D4), §4.1, §4.2, §6.

## Context

The framework already has plans (`plan.limits` carries `price_monthly_cents` / `price_yearly_cents` / `price_one_time_cents`, plus `currency`), checkout channels, idempotent quota grants, and an order/payment-event pipeline. Those pieces were built for monthly/yearly subscriptions. The GEO -> agent commerce loop adds three requirements the existing shapes do not satisfy:

1. **One pricing truth.** The example pricing page hard-codes a CNY 99/month price while `SeedPlans` changes the plan currency to USD and migration `1002` keeps the price in minor units; `ListPlanViews` does not derive prices, so HTML, `GET /api/billing/plans`, MCP quote tools, and actual checkout can disagree.
2. **One-time purchases are not subscription changes.** `IntervalOneTime` is used by metered-overage orders (`InsertOverageOrder`) as well as credit packs. Today `handlePaid` changes the workspace plan for every paid order, `handleRefund` unconditionally downgrades to `free`, and `subscriptionExpiry` treats `one_time` as one month. Determining behavior from `Interval` alone is both wrong and lossy.
3. **One-time credit packs need a durable balance.** Monthly `quota_grant` rows are keyed by `period = YYYY-MM` and only the current period is read. A credit pack is a persistent balance with spend, failure release, refund, and expiry semantics that need their own state machine and transactional guarantees; the order state transition, benefit fulfillment, and payment-event processed marker must commit or roll back together.

## Decisions

### 1. `PublicPlanCatalog` is the single source of truth for public plan data

The `plan` table is the sole numeric source of truth: prices in minor units (`price_monthly_cents`, `price_yearly_cents`, `price_one_time_cents`), `currency`, and `limits`. `billing/app` exposes a read-only projection:

```go
type PublicPlan struct {
    Code              string
    Name              string
    Currency          string
    Monthly           int // minor units; -1 = not sold at this interval / unsupported
    Yearly            int
    OneTime           int
    TrialDays         int
    Limits            map[string]int
    Features          []string // product-owned copy, validated against Code/Limits
    RefundNote        string   // product-owned copy
    SellableIntervals []string // subset of monthly | yearly | one_time
}

type PublicPlanCatalog interface {
    List(ctx context.Context) ([]PublicPlan, error)
    Get(ctx context.Context, code string) (PublicPlan, bool, error)
}
```

- **Product copy stays product-owned.** Display names, `Features`, and `RefundNote` are supplied by the product as a copy map keyed by plan/offer code and validated at startup or first use: every code in the copy map must exist in the catalog, and every limit key referenced by a feature must exist in the plan's limits. No copy or price is duplicated in a template.
- **`SellableIntervals` is explicit.** It is derived from the numeric prices and the product's offer mapping, not from what a page happens to render. A missing or zero price for a payable subscription interval marks that interval unsellable instead of producing a zero-amount checkout. `credit_pack` one-time offers are sellable only when the product declares a valid offer mapping; `metered_overage` is never exposed as a purchasable offer.
- **Subscription plans and one-time offers are distinct public surfaces.** `GET /api/billing/plans` reuses the projection and adds the derived price/currency/features/sellable-interval fields while keeping the existing `code / name / currency / limits` fields compatible. Billing pages and the admin change-plan selector filter on `SellableIntervals` and only offer subscription intervals (`monthly` / `yearly`); one-time offers are rendered as their own offer list and never enter plan-switch, renewal, or expiry logic. MCP account/quote tools reuse the same projection.
- **Pricing page is server-rendered and keeps hydration for GA4.** The example `/pricing` route becomes loader-backed SSR (or build-time static generation with database access plus runtime re-render after invalidation). Raw HTML must contain every plan's name, price, currency, and quota limits without JavaScript. The hard-coded `¥99` and duplicate feature/price copy are removed. The page keeps hydration (`hydrate: 'load'` or the default) so GA4 page-view/engagement/bounce collection is preserved; it must not be downgraded to `hydrate: 'none'`.
- **Seed currency and prices are unified.** `BILLING_CURRENCY`, `SeedPlans`, and product plan migrations must agree on currency and minor-unit prices; minor-unit validation happens before seeding/checkout.
- **Database-unavailable behavior is explicit, never silent.** At build time an unavailable database either fails the build explicitly or uses an explicitly configured build snapshot; at runtime an unavailable database returns an observable 503 or serves a previously cached valid page. The pipeline never silently renders empty or zero prices. Fresh-site and published-site CI cover the build path.
- **Plan-change invalidation is post-commit and best-effort.** `BillingAdminService.AdminUpdatePlan` accepts an injectable after-update callback/hook that fires only after the plan-update transaction commits. `billing` never imports `renderx`: the `app` composition layer wires the callback to `RenderControl.Invalidate("/pricing", ...)` and an IndexNow push (`renderx.IndexNow`; silently degrades when `INDEXNOW_KEY` is unset). Callback errors are logged and counted, never returned to the admin and never cause the billing transaction to roll back.
- **Multi-instance convergence is TTL-based.** `renderx.Invalidate` only clears process-local/local caches. Multi-instance deployments converge within a documented configurable TTL window; a cross-instance broadcast/message bus is not a hard dependency in this version. Tests cover the new price becoming visible after TTL expiry and the ETag changing after a price update/invalidation.

### 2. `OrderPurpose` is a persisted order property, not inferred from `Interval`

`billing/domain.Order` gains a persisted `Purpose` field of type `OrderPurpose` with values `subscription`, `credit_pack`, and `metered_overage`, stored in a framework migration (next free number in 001–999, with `.up.sql` / `.down.sql`). `one_time` is a payment interval, not a purpose discriminator: metered overage is also `one_time`.

- **Every creation path writes the purpose explicitly.** `CreateCheckout` writes `subscription` for subscription plans and `credit_pack` for a one-time credit-pack offer; `InsertOverageOrder` writes `metered_overage`; admin/manual order creation must also supply a purpose. Empty or unknown purpose is rejected at creation rather than guessed.
- **Legacy backfill rules are fixed in the migration and covered by tests:**
  1. Orders identifiable as metered overage from their source (`InsertOverageOrder` path, overage association, metering ref/metadata) become `metered_overage`.
  2. Remaining orders with `interval = 'one_time'` that are not overage become `credit_pack` (or follow an explicit product mapping confirmed by a pre-migration inventory of the stored distribution).
  3. `monthly` / `yearly` orders become `subscription`.
  4. Any row with no matching rule, an empty value, or an unknown interval makes the migration fail and emit an auditable list of offending rows; there is no silent default to `subscription`.
- **Dispatch matrix.** `handlePaid`, `handleRefund`, `MarkOrderPaid`, refunds, renewal/expiry, and late-payment revival all dispatch on the stored purpose:

| Purpose | First paid (`handlePaid`) | First refunded (`handleRefund`) | Manual `MarkOrderPaid` | `subscriptionExpiry` | Plan / subscription impact |
|---|---|---|---|---|---|
| `subscription` | Existing `ChangeWorkspacePlan` + subscription expiry semantics + hooks | Existing downgrade-to-`free` semantics (only when the current subscription matches) | Keep the ROADMAP manual-redemption rule: mark/event only, no automatic upgrade | Applies: sets the subscription expiry | Yes |
| `credit_pack` | Order `pending -> paid` + same-transaction `OnOrderPaidTx` grants wallet credits on the product side | Order `paid -> refunded` + same-transaction `OnOrderRefundedTx` recovers/records credits; never downgrades the workspace plan | Runs the same `credit_pack` fulfillment path idempotently | Ignored: never treated as a subscription period | No; never writes `subscription_ref` or `plan_expires_at` |
| `metered_overage` | Mark order paid + event only; no plan, credit, or subscription change | Mark refunded + event only; no plan or credit change | Mark/event only | Ignored | No |

Subscription renewal and late revival (`canceled_by = 'expiry'`) remain `subscription` paths. `subscriptionExpiry` explicitly ignores non-`subscription` orders and must never treat a `one_time` order as one month.

- **New hooks:** `billing/app/hooks.go` adds:

```go
OnOrderPaidTx     func(ctx context.Context, tx pgx.Tx, order domain.Order) error
OnOrderRefundedTx func(ctx context.Context, tx pgx.Tx, order domain.Order) error
```

They fire only when the order first transitions to `paid` / `refunded`, inside that same transaction. The hook implementation dispatches by purpose. Returning an error rolls back order status, fulfillment, and the payment-event processed marker together. Subscription, renewal, manual, and late-revival paths share the same "first time rights take effect" CAS check. `docs/api-index.md` documents the new hooks with their transactional/rollback semantics.

### 3. Order transaction contract (fault-injectable)

All order state transitions and benefit fulfillment obey one transaction contract:

1. Resolve the `payment_event` and its order; lock the order row (`SELECT ... FOR UPDATE`) and inspect its status.
2. If the order is not yet paid, inside one transaction `T`: perform the order `pending -> paid` CAS (including `canceled_by = 'expiry'` revival) + purpose-specific fulfillment (`ChangeWorkspacePlan` or `OnOrderPaidTx`) + `MarkEventProcessed`. Any failure rolls back all of `T`.
3. If the order is already paid, do not run fulfillment or trigger wallet grants again. For the current `payment_event`, only mark it processed. A second event for the same order (same or different event id) cannot produce a second benefit.
4. When `T` fails, record `MarkEventError` in an **independent** transaction, preserving the same `channel_event_id` so a redelivery of that event reopens/reprocesses the event. A failure to record the error is logged/counted and the handler still returns a retryable result. After rollback there must be no partial state: no deducted quota, no created lot/ledger entry, and no processed marker.
5. Refund: `paid -> refunded` CAS + `OnOrderRefundedTx` + event processed in one transaction. Duplicate refund events are idempotent; late or repeated webhooks never re-run fulfillment. A payment arriving after an expiry-canceled order is revived per step 2 and fulfilled normally.
6. Admin `MarkOrderPaid` follows the same transactional path on the manual channel; it must not emit a side effect outside the transaction. If the order is already paid, return an explicit idempotent result instead of 409 or duplicate issuance.
7. If `OnOrderPaidTx` / `OnOrderRefundedTx` is not registered, fulfilling a `credit_pack` order returns an explicit configuration error rather than marking it paid and losing the entitlement. `subscription` and `metered_overage` remain compatible with the dispatch matrix.

**Fault-injection requirements (mandatory tests):**

- Same `channel_event_id`, first attempt fails in wallet persistence/DB constraint (fake hook returns an error): the transaction rolls back, the order is not paid, no lot/ledger/quota change exists, and the event is marked `error`; redelivering the same event succeeds, the order is paid, and the wallet is granted exactly once with the event processed.
- Duplicate webhooks with the same and different event ids; late payment reviving an expiry-canceled order; duplicate refund; concurrent refund and fulfillment; repeated manual `MarkOrderPaid` calls.

### 4. Credit wallet state machine

The persistent credit wallet is a `quota` framework capability (new framework migration, next free number; first implementation used the working name `057_quota_credit`, final number assigned at implementation). It supports balances that remain valid across months until consumed, refunded, or expired.

#### 4.1 Schema, constraints, and source of truth

- `quota_credit_lot`: `id`, `workspace_id`, `quota_key`, `amount`, `remaining`, `reason`, `ref_id`, `expires_at` (nullable), `created_at`. Constraints: `CHECK (remaining >= 0 AND remaining <= amount)` and `UNIQUE (workspace_id, quota_key, reason, ref_id)` for grant idempotency.
- `quota_credit_entry`: append-only ledger with `id`, `workspace_id`, `quota_key`, `lot_id`, `kind` (`grant | spend | release | refund | expire | adjust`), `amount`, `idempotency_key`, `ref_order_id`, `ref_key`, `created_at`; a unique constraint on the idempotency key (scoped per workspace, `UNIQUE (workspace_id, idempotency_key)`) enforces replay safety.
- **The ledger is the source of truth; `lot.remaining` is a materialized cache.** `quota_credit_lot.remaining` may only change under a row lock (`FOR UPDATE`) in the same transaction as its ledger entry, protected by the CHECK constraint. A reconciliation function/test asserts that the sum of `remaining` over currently valid (unexpired) lots matches the balance derived from ledger entries; it runs in tests and can run periodically in operations.
- All wallet operations run in a transaction with `FOR UPDATE` locking and a single idempotency key.

#### 4.2 Operations

| Operation | Contract |
|---|---|
| `CreditGrantTx` | Creates a lot and a `grant` entry. Replaying the same `(workspace_id, key, reason, ref_id)` returns the existing result without granting again. |
| `CreditSpendTx` | Spends across lots **FEFO** (earliest `expires_at` first, permanent/no-expiry lots last; ties by created order/id), writing one `spend` entry per lot and returning the per-lot allocation. Insufficient balance fails the whole spend with no partial deduction. |
| `CreditReleaseTx` | On task failure/cancel/expiry, returns previously spent units to their **original lots** by reversing the original spend allocation. Writes a `release` entry, restores `remaining`, and uses an idempotency key to prevent double release. An expired original lot is never revived: the transaction records the release obligation plus a paired `expire` write-off entry for that amount, leaves `remaining` unchanged, and returns the amount as expired/lost with an explanation. Tests pin this behavior. |
| `CreditRefundTx` | Recovers the unconsumed portion attributable to the original order `ref_id` / spend allocation, writing a `refund` entry. The consumed portion is not clawed back by default; the result returns `consumed_amount` and `refunded_amount`. An explicit `ClawbackConsumed` policy creates a negative `adjust` entry/debt record instead; it never silently drives a balance negative and never silently swallows the difference. |
| Expiry | Consuming skips expired lots lazily; an optional scheduled cleanup writes `expire` entries. The default is no expiry (permanent credits); expiry policy is product configuration. |
| `CreditBalance` | Returns available balance over unexpired lots, earliest expiry time, and a breakdown by source/expiry. |

- **One-time offers reuse the `plan` table for the first version.** A product declares an offer row with `price_one_time_cents` and maintains a product-side `code -> {purpose, quota_key, amount}` mapping validated at startup against the offer row and limits. This avoids changing the framework `plan` schema; a second product requiring dynamic multi-SKU offers triggers extraction of a `billing_sku` model. The offer's purpose mapping must match the order purpose.

#### 4.3 Combined plan + wallet admission

- The combined operation (`ConsumeWithWalletTx`, working name) is a single transaction with a single idempotency key (request/task ID) that decides how much to charge against the monthly plan allowance and how much against wallet credits, returning the split and remaining available amounts.
- Lock order is fixed and documented (monthly counter/reservation first, then wallet lots, or a single workspace lock) to avoid deadlocks.
- Products declare an explicit `WalletPolicy`: `plan_first` or `wallet_first`.
- **Soft mode is explicit.** By default, `soft` only relaxes the plan's own limit rejection; it must not skip the wallet share that the policy says is due. A per-key configuration may explicitly allow plan-overage bypass of the wallet; that must be declared, not implicit. Both soft and hard modes have dedicated tests.
- Admission reports exhausted only when the combined plan + wallet capacity cannot cover the requested amount. `OnExhausted` / `OnNearLimit` fire only after the transaction outcome is final, via a post-commit callback/event; they never fire inside the transaction before wallet fallback or on a rolled-back attempt. `ConsumeWithTx` does not implicitly fire observation hooks, or it returns a post-commit handle that the caller executes.
- Required tests: plan insufficient but wallet sufficient does not report exhausted or trigger `OnExhausted`; both insufficient does; concurrent charges do not oversell; idempotent replay with the same key does not double-debit; soft/hard behavior; wallet release on failed/cancelled tasks.

### 5. Channel scope

- `Stripe`, `sim`, and `manual` support one-time credit-pack purchases end to end (checkout, webhook, admin/manual fulfillment).
- `PayPal` and `Waffo` continue to reject `one_time` explicitly. Their rejection remains documented; the catalog/API marks unsupported channels as unsellable, and UI never renders a payment button that would fail with 400.
- `metered_overage` is never exposed as a purchasable offer through the catalog or storefront.

### 6. Rollback and feature flags

- `PublicPlanCatalog` rollout is additive: new fields and endpoints first; existing `code / name / currency / limits` consumers keep working.
- `OnOrderPaidTx` / `OnOrderRefundedTx` have effect only when registered.
- Every new migration ships `.up.sql` and `.down.sql`; product behavior is isolated by the persisted `OrderPurpose` column.
- The example/product exposes a credit-pack feature flag/channel switch to disable selling and fulfilling `credit_pack` independently. Disabling it leaves subscription and `metered_overage` behavior unchanged. Existing subscription payment/refund semantics are not changed.

## Consequences

Positive:

- HTML, `GET /api/billing/plans`, MCP quotes, and checkout share one numeric source, eliminating split price/currency truth; pricing pages remain crawlable without JavaScript and keep GA4 hydration.
- Persisted `OrderPurpose` makes one-time purchases, metered overage, and subscriptions structurally distinct; credit-pack purchases cannot mutate a workspace plan or subscription.
- Transactional order CAS + fulfillment + event processing removes partial-state and duplicate-issuance classes of bugs; fault-injection tests make the rollback contract executable.
- The wallet's ledger-first design with a materialized lot cache, FEFO spend, original-lot release, explicit refund/clawback policy, and combined admission gives idempotent, concurrent-safe credit accounting that spans months.

Negative / boundaries:

- `plan` remains the only numeric source for prices; product display copy is an injected map that must be kept in sync at startup, and the migration must inventory and backfill legacy order purposes before it can proceed.
- Multi-instance pricing invalidation is eventually consistent within the configured TTL; a message bus is deliberately out of scope.
- Wallet and order-hook contracts add framework schema and hook surface under semver; product-specific SKU tables (`billing_sku`) are deferred until a second consumer proves the need.

## Non-goals

- No dynamic multi-SKU pricing table or tax engine in this round; one-time offers reuse `plan` rows with product-side mappings.
- No cross-instance cache broadcast or message-bus dependency for pricing invalidation.
- No PayPal/Waffo one-time support and no storefront exposure of metered overage as a purchasable offer.
- No change to legacy `quota_grant` period semantics; credit packs use the separate persistent wallet.

## References

- docs/superpowers/plans/2026-12-17-geo-agent-commerce-loop.md — §3 D1–D4, §4.1, §4.2, §6
- `billing/app/hooks.go`, `billing/app/service.go`, `billing/app/service_markpaid.go`, `billing/app/service_planview.go`, `billing/app/service_adminops.go`, `billing/domain/model.go`
- `quota/quota.go`, `quota/consume.go`, `quota/consume_tx.go`, `quota/reservation.go`
- `billing/planseed.go`, `migrations/006_governance.up.sql`, `migrations/008_billing.up.sql`
- `example/web/src/pages/StaticPages.tsx`, `example/cmd/app/main.go`, `example/cmd/app/migrations/1002_pro_price.up.sql`
- docs/api-index.md — billing/quota hook table updates
- docs/adr/0021-agent-quota-mcp-attribution-geo.md — agent-facing quota projection, MCP contracts, attribution, and GEO checks
