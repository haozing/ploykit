// Package quota provides plan-limit enforcement (monthly counters + grants),
// the two-phase reservation API (Reserve / Settle / ReleaseReservation /
// ExpireDueReservations), the persistent credit wallet ledger, and the
// periodic monthly grant templates.
//
// # Hook semantics
//
// Every hook in QuotaHooks is Observational: an error returned by a hook is
// logged and never rolls back the operation. Hooks never fire inside an open
// transaction: exhaustion hooks fire after the service-owned transaction has
// rolled back, near-limit/grant hooks fire after commit, and the Tx variants
// (ConsumeWithTx, ConsumeWithWalletTx) do not fire observation hooks at all —
// the caller owns Commit/Rollback and must observe the outcome itself.
//
// # Reservation API boundary
//
// The two-phase reservation surface (Reserve/Settle/ReleaseReservation,
// ExpireDueReservations, ActiveReservations) is available to products that
// need a hold before doing slow work. The example app does not call Reserve/
// Settle; its business domains use Consume/ConsumeWith/ConsumeWithWallet.
// Reservation rows reach a terminal state (settled/released/expired) and are
// not reusable: a replay of a reserved idempotency key returns the same id
// while the reservation is active, and a 409 conflict once it is terminal or
// expired. A reservation whose TTL elapsed still counts against capacity until
// a sweep (ExpireDueReservations, run by quota/adapters/workers.ExpiryWorker)
// releases it; the app composition wires that worker, and
// OnReservationExpired is not wired by the default app.
//
// # Credit wallet boundary
//
// Credit wallet operations (CreditGrant/CreditSpend/CreditRelease/CreditRefund,
// combined plan+wallet admission) are idempotent on their IdemKey via
// quota_credit_op; derived internal keys use a reserved control-character
// separator and caller keys containing control characters are rejected.
// ExpireDueCredits is an OPTIONAL scheduled cleanup: the framework app and the
// example do not schedule it, and lazy spend/balance checks already skip
// expired lots, so balances stay correct without it. Products that want
// materialized rows zeroed and expire ledger entries written must schedule
// ExpireDueCredits themselves (bounded batches).
package quota
