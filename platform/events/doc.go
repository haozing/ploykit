// Package events is the transactional event substrate: Emit writes the event
// inside the caller's database transaction (outbox), a river worker picks it
// up and the dispatcher invokes every handler subscribed to the event kind.
//
// Handler contract: multiple handlers may subscribe to the same event kind;
// they run in registration order for each event and every handler is attempted
// even if an earlier one returns an error (the first error is returned to
// river for retry). Handlers must therefore be idempotent — a retry re-invokes
// all handlers for the kind. The substrate gives NO ordering across kinds:
// kinds execute asynchronously through river workers, so any sequencing a
// business flow needs (step A before step B) belongs inside the handler (or as
// explicit follow-up events), never in registration order. Multi-listener
// same-phase cascades with ordering guarantees are a consumer-side bus
// pattern, not provided here.
//
// Subscription lifecycle: register handlers during wiring, before workers
// start. Workers.Start freezes the registry synchronously so a late Subscribe
// panics deterministically instead of racing with dispatch. Each Emitter can
// own an instance registry (NewWithRegistry / Emitter.Subscribe) so multiple
// App instances in one process stay isolated; the package-level Subscribe is a
// process-wide one-time registration kept for backward compatibility.
//
// Delivery semantics: an event whose kind has no subscriber returns an error
// so river retries it with backoff (a rolling deploy lets a new instance pick
// it up; a permanently unsubscribed kind ends in river's discarded set with
// its 7-day retention instead of silently completing). At-least-once is the
// delivery guarantee; idempotency is the subscriber's contract.
package events
