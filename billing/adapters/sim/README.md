# billing/adapters/sim — simulated payment channel test interface (DEV-ONLY)

Three "simulated payment channel" dialects + a test Harness + a DEV HTTP surface
for **real-database end-to-end acceptance** of the full billing pipeline (order →
channel session → signed webhook → signature verification → five-laws mapping →
idempotency → reconciliation → entitlement → audit). It accepts the fix semantics
of the 2026-10-24 channel-framework overhaul (abandoned-order race revival /
renewal amount reconciliation / idempotency keys / refund anchors / JPY parsing /
`__SET__` short-circuit / poison-row isolation …), and also serves as a
regression guard for future channel changes.

## What it is

| Component | Location | Description |
|---|---|---|
| `simwaffo` | `waffo.go` | Mirrors the waffo envelope `{id (order-level, identical across periods), eventId (period-unique), eventType, mode, timestamp, data{...}}`; activated→completed / payment_succeeded (period 1 ignored, >1 renewed) / canceled / refund; idempotency key `eventType:eventId` (falls back to id); DisplayOrder 950 |
| `simpaypal` | `paypal.go` | Mirrors PayPal `{id (WH-xxx), event_type, resource{custom_id, billing_agreement_id, amount{total/value}, sale_id, total_refunded_amount}}`; ACTIVATED (no amount) / SALE.COMPLETED (customId+agreementId→renewed, sale id→PI anchor) / REFUNDED (both amount shapes; without agreementId falls back to sale_id lookup) / CANCELLED |
| `simstripe` | `stripe.go` | Mirrors Stripe `{id, type, data{object{...}}}`; checkout.session.completed (amount + payment_status gate) / invoice.paid (renewal) / charge.refunded (PI reverse-lookup anchor) / customer.subscription.deleted |
| `Harness` | `harness.go` | Three channels + manual + assembled `BillingService`; `Checkout` (real svc.CreateCheckout + amount/currency/expiry knobs), `Deliver` (builds a signed envelope and delivers it through the real HTTP layer `POST /webhooks/billing/{name}`, preserving the raw body) |
| `simhttp` | `simhttp/` | DEV HTTP surface (next section) |
| Real-DB pipeline tests | `pipeline_db_test.go` | 10 scenarios, one per fix; auto-skips when `TEST_DATABASE_URL` is unset |

Each channel implements the full `PaymentChannel` (CreateCheckout returns a local
approve URL, SessionRef, configurable ExpiresAt defaulting to 1h) +
`Capabilities` + `ConfigSchema` (one `secret` field). Signature verification:
`X-Sim-Signature: hex(HMAC-SHA256(secret, rawBody))`, with an independent secret
per channel (DB `billing_channel.<name>.secret` > env
`SIM{WAFFO,PAYPAL,STRIPE}_SECRET` > per-process randomly generated built-in dev
default `sim-dev-secret-<name>-<nonce>`; the default cannot be guessed externally
and changes on process restart). Intentional differences from real channels (see
package doc): signature transport is uniformly HMAC (key morphology is not under
test), `CatalogBased=false` (no channel-side product catalog; checkout succeeds
directly), and sim events always carry `Payload.mode="test"` (the simulator is a
dev/test surface). Event mappings, identifiers (e.g. simwaffo keeps the separate
checkout session id vs subscription order id), and payload fallbacks are kept in
parity with the real adapters.

## How to mount it (example wiring)

Two places in main.go, both **DEV-ONLY** (`!production && PLOYKIT_DEV_ENABLED=1`,
gated by the same dev switch as devx.Mount):

```go
// (1) End of the channelFactories block: register the three channels
// (DisplayOrder 950+ sorts after every real channel)
simDev := !production && env("PLOYKIT_DEV_ENABLED", "") == "1"
if simDev {
    for name, factory := range sim.Factories(os.Getenv) {
        channelFactories[name] = factory
    }
}
// (2) After devx.Mount: mount the DEV HTTP surface (Mount panics when Production=true)
if simDev {
    simhttp.Mount(mux, simhttp.Deps{Svc: billingSvc, Channels: channels,
        Repo: billingRepo, Pool: pool, Now: now, Log: log, Production: production})
}
```

### DEV HTTP surface

Every endpoint requires an **authenticated platform admin** (`webx.Principal`
with `IsPlatformAdmin=true` in the request context): anonymous 401, regular
session 403. These endpoints forge payment events and rewrite plan prices, so
they must never be open to anonymous users or ordinary workspace members.
`Deps.Guard` is only an optional outer middleware and does not replace the
built-in admin check.

```
POST /dev/billing-sim/{channel}/checkout
     body: {"workspace":"<ws-uuid>","plan":"pro","interval":"monthly",
            "amount":1900,"currency":"USD","expires_in":-3600}
     → 201 {order_id, action_url, session_ref, expires_at, webhook_hint}
     amount=cents (overrides plan price; change the plan before checkout so the
     real pipeline produces the order amount);
     expires_in=seconds (may be negative: move order.expires_at into the past to
     drive abandoned-order/race scenarios);
     order belongs to the calling principal (non-admins can only touch their own workspace)

POST /dev/billing-sim/{channel}/event
     body: {"event_type":"subscription.activated","order_id":"<uuid>",
            "event_id":"EVT-2","id":"ORD-x","amount":"4500","currency":"JPY",
            "period_number":2,"sale_id":"S1","payment_status":"paid",
            "agreement_id":null,"custom_id":null,"repeat":1}
     → 200 {status:"received",...}
     agreement_id/custom_id tri-state: omitted=auto-fill, ""=explicitly absent,
     non-empty=as specified;
     repeat>1 = replay the same signed envelope (idempotency test), capped at 100

GET  /dev/billing-sim/{channel}/approve?order=<id>
     → local approve placeholder page (no side effects; explains the next step)
```

### Harness (Go tests)

```go
h, err := sim.Assemble(sim.AssembleDeps{Pool: pool})
defer h.Close()
h.EnsurePlan(ctx, "simpro", "Sim Pro", "USD", 1900, 19000)
_, ws, _ := h.EnsureWorkspace(ctx, "t1")
res, err := h.Checkout(ctx, sim.NameStripe, ws, "simpro", domain.IntervalMonthly,
    sim.CheckoutOpts{ExpiresAt: time.Now().Add(-time.Hour)})
h.Svc.ExpireStaleOrders(ctx, time.Now(), 10)
h.Deliver(ctx, sim.NameStripe, sim.EventSpec{Type: "checkout.session.completed", OrderID: res.Order.ID})
```

## Boundary declaration

- **example mounts DEV-ONLY, disabled in production**: sim channels enter
  channelFactories only when `!production && PLOYKIT_DEV_ENABLED=1`; simhttp
  mounts under the same switch, and `Deps.Production=true` panics as a backstop.
  Even if accidentally mounted on a shared network, simhttp still requires a
  platform-admin session and its default webhook secret is a per-process random
  nonce (not predictable), so anonymous/ordinary users cannot forge payment
  events. It forges payment webhooks — shipping it to production would be an
  endpoint that grants entitlements to anyone.
- **Not in the OpenAPI contract**: simhttp lives in
  `billing/adapters/sim/simhttp` (check_api only scans each domain's
  `adapters/http` and example's main literal routes); the dev test surface is not
  product API surface; `python tools/check_api.py` reports zero drift.
- **Paths consumed by example**: the DEV wiring block (channel registration +
  HTTP surface) is the entire example consumption surface; the Harness
  fixture/assertion helpers (the full set of EnsurePlan/EnsureWorkspace/Deliver
  knobs) are consumed only by `pipeline_db_test.go` — "works because example
  tests it" does not apply to the Harness paths example does not consume; their
  boundary is proven by this package's own tests.
- **Real-DB tests**: point `TEST_DATABASE_URL` at a throwaway database (each test
  creates its own scratch database and runs all migrations);
  `TEST_DATABASE_URL=... go test ./billing/adapters/sim/ -count=1`; the hermetic
  cases pass green without any env.
