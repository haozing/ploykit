package attribution

import (
	"context"
	"log/slog"
	"time"
)

// Operation names reported to HookConfig.OnError for metric/log wiring.
const (
	OperationAfterRegister = "after_register"
	OperationAfterLogin    = "after_login"
)

// Store is the persistence port for first-touch attribution. The analytics
// TrackService satisfies it; platform/attribution stays free of business
// domain imports by depending on this narrow interface.
type Store interface {
	RecordFirstTouch(ctx context.Context, userID string, t FirstTouch) error
	GetFirstTouch(ctx context.Context, userID string) (FirstTouch, bool, error)
}

// UserCreatedAtFunc resolves a user's registration timestamp. AfterLogin uses
// it to prove that a still-present first-touch cookie predates the account
// (first_seen_at <= created_at) before backfilling a missing attribution row.
type UserCreatedAtFunc func(ctx context.Context, userID string) (time.Time, error)

// HookConfig configures the registration/login attribution adapter.
type HookConfig struct {
	Store         Store
	UserCreatedAt UserCreatedAtFunc
	Logger        *slog.Logger
	// OnError is an optional metric/diagnostic callback invoked whenever a
	// persistence or lookup attempt fails. Hooks still return nil.
	OnError func(operation string, err error)
}

// Hook adapts first-touch persistence to identity lifecycle hooks without
// importing the identity domain.
//
// Error isolation is deliberate: AfterRegister and AfterLogin always return
// nil. ChainHooks joins returned errors into provisioning state, so a failed
// attribution write must never mark ProvisioningPending or block a login. The
// first-touch cookie is never cleared by the hook, so a later login from the
// same browser can backfill a missing row.
type Hook struct {
	store         Store
	userCreatedAt UserCreatedAtFunc
	log           *slog.Logger
	onError       func(operation string, err error)
}

// NewHook builds a Hook. A nil Logger falls back to slog.Default.
func NewHook(cfg HookConfig) *Hook {
	log := cfg.Logger
	if log == nil {
		log = slog.Default()
	}
	return &Hook{
		store:         cfg.Store,
		userCreatedAt: cfg.UserCreatedAt,
		log:           log,
		onError:       cfg.OnError,
	}
}

// AfterRegister attempts an idempotent first-touch write when the request
// context carries a first-touch record. No cookie/touch is a no-op (covers
// admin-create and direct-signup users). Failures are logged/reported and
// swallowed (returns nil) so provisioning is never polluted.
func (h *Hook) AfterRegister(ctx context.Context, userID string) error {
	if h == nil || h.store == nil || ctx == nil {
		return nil
	}
	touch, ok := FirstTouchFrom(ctx)
	if !ok || touch.IsEmpty() {
		return nil
	}
	if err := h.store.RecordFirstTouch(ctx, userID, touch); err != nil {
		h.fail(OperationAfterRegister, userID, err)
	}
	return nil
}

// AfterLogin backfills a missing attribution row only when the request still
// carries a first-touch cookie whose first_seen_at is at or before the user's
// registration time. Existing attribution is never overwritten and existing
// users without pre-registration proof are not retroactively attributed.
// Lookup/write failures are logged/reported and swallowed.
func (h *Hook) AfterLogin(ctx context.Context, userID, _ string) error {
	if h == nil || h.store == nil || ctx == nil {
		return nil
	}
	touch, ok := FirstTouchFrom(ctx)
	if !ok || touch.IsEmpty() {
		return nil
	}
	// Check existence first: an existing row is a no-op and must never be
	// overwritten.
	_, found, err := h.store.GetFirstTouch(ctx, userID)
	if err != nil {
		h.fail(OperationAfterLogin, userID, err)
		return nil
	}
	if found {
		return nil
	}
	if h.userCreatedAt == nil || touch.FirstSeenAt.IsZero() {
		return nil
	}
	createdAt, err := h.userCreatedAt(ctx, userID)
	if err != nil {
		h.fail(OperationAfterLogin, userID, err)
		return nil
	}
	if createdAt.IsZero() || touch.FirstSeenAt.After(createdAt) {
		return nil
	}
	if err := h.store.RecordFirstTouch(ctx, userID, touch); err != nil {
		h.fail(OperationAfterLogin, userID, err)
	}
	return nil
}

func (h *Hook) fail(operation, userID string, err error) {
	if err == nil {
		return
	}
	if h.log != nil {
		h.log.Warn("attribution: "+operation+" failed (non-blocking)",
			"operation", operation, "user_id", userID, "err", err)
	}
	if h.onError != nil {
		h.onError(operation, err)
	}
}
