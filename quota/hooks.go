package quota

import "context"

// QuotaHooks are Observational callbacks: returning an error is logged and
// never rolls back or fails the surrounding operation. None of them fires
// while a transaction is still open (see the package doc).
type QuotaHooks struct {
	// OnNearLimit fires after a successful non-transactional Consume when
	// usage reaches 80% of the effective capacity (limit + granted). The
	// limit argument is that effective capacity. It fires on every consume
	// above the threshold, not only on the first crossing; the Tx variants do
	// not fire it.
	OnNearLimit func(ctx context.Context, workspaceID, key string, used, limit int64) error

	// OnExhausted fires when admission is rejected for lack of capacity, after
	// the transaction outcome is final (post-rollback for service-owned
	// transactions). ConsumeWithTx does not fire it because the caller's
	// transaction is still open.
	OnExhausted func(ctx context.Context, workspaceID, key string) error

	// OnGrant fires after a new grant row is materialized (Grant, GrantPeriodic
	// and RefreshPeriodicGrants). Idempotent replays that insert no row do not
	// fire it. GrantTx deliberately does not fire it (the caller's transaction
	// may still roll back).
	OnGrant func(ctx context.Context, workspaceID, key, reason, refID string, amount int) error

	// OnReservationExpired fires after an expiry sweep commits, once per
	// reservation row that transitioned to expired. The default app wiring
	// does not set it.
	OnReservationExpired func(ctx context.Context, reservationID, workspaceID, quotaKey string, amount int64) error
}
