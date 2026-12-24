package app

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/haozing/ploykit/identity"
	identityapp "github.com/haozing/ploykit/identity/app"
	"github.com/haozing/ploykit/platform/attribution"
	"github.com/haozing/ploykit/platform/webx"
)

// AttributionHooksOptions configures the identity attribution adapter.
//
// The Full profile's analytics service
// (*analyticsapp.TrackService) satisfies Store through its
// RecordFirstTouch/GetFirstTouch methods; app stays free of extra runtime
// accessors because SaaSRuntime.Analytics() already exposes that service.
type AttributionHooksOptions struct {
	// Store persists first-touch rows. nil makes the returned hooks no-ops.
	Store attribution.Store
	// UserCreatedAt resolves a user's registration time for the AfterLogin
	// backfill proof (first_seen_at <= created_at). In the Full profile pass
	// AttributionUserCreatedAt(s.idRepo).
	UserCreatedAt attribution.UserCreatedAtFunc
	Logger        *slog.Logger
	// OnError optionally receives failed attribution lookup/write operations
	// for logging/metrics; the hooks still return nil.
	OnError func(operation string, err error)
}

// AttributionHooks adapts the platform/attribution lifecycle hook to the
// identity domain's IdentityHooks pair. It MUST be combined with the existing
// hooks via identity.ChainHooks — never assigned over provisioning/legal:
//
//	s.sessionsSvc.WithHooks(identity.ChainHooks(
//		provisioning.PersonalWorkspace(...),
//		s.legalMod.Hooks(),
//		AttributionHooks(AttributionHooksOptions{
//			Store:         s.analyticsSvc,
//			Logger:        s.a.log,
//			UserCreatedAt: AttributionUserCreatedAt(s.idRepo),
//		}),
//	))
//
// Both hooks always return nil: a failed attribution write is logged and
// reported through OnError, never surfaced as ProvisioningPending or a
// failed login. The first-touch cookie remains in the browser for AfterLogin
// backfill when the row is still missing and the cookie predates the user.
func AttributionHooks(opts AttributionHooksOptions) identity.IdentityHooks {
	hook := attribution.NewHook(attribution.HookConfig{
		Store:         opts.Store,
		UserCreatedAt: opts.UserCreatedAt,
		Logger:        opts.Logger,
		OnError:       opts.OnError,
	})
	return identity.IdentityHooks{
		AfterRegister: hook.AfterRegister,
		AfterLogin:    hook.AfterLogin,
	}
}

// AttributionUserGetter is the narrow user lookup needed for the AfterLogin
// backfill proof. The identity pgrepo satisfies it via GetUser.
type AttributionUserGetter interface {
	GetUser(ctx context.Context, userID string) (identityapp.User, error)
}

// AttributionUserCreatedAt adapts a user lookup to the hook's created-at
// callback without pulling extra imports into the wiring site.
func AttributionUserCreatedAt(users AttributionUserGetter) attribution.UserCreatedAtFunc {
	return func(ctx context.Context, userID string) (time.Time, error) {
		if users == nil {
			return time.Time{}, nil
		}
		u, err := users.GetUser(ctx, userID)
		if err != nil {
			return time.Time{}, err
		}
		return u.CreatedAt, nil
	}
}

// AttributionCookieConfig derives the platform/attribution cookie/middleware
// config from the framework auth cookie settings and the server auth secret.
// Secure follows AuthConfig.Secure; SignKey is derived from authSecret via
// attribution.DeriveKey (domain-separated HMAC-SHA256 — never the raw secret).
// Use this with AttributionRequestMiddleware and
// AttributionDocumentMiddleware so both surfaces agree on cookie attributes
// and decode with the same key: a cookie written by document capture verifies
// on /auth/.
//
// An empty authSecret yields a nil SignKey and fails closed (capture writes
// no cookie; request context accepts none). App's normalizeConfig supplies
// DevAuthSecretDefault outside production and the production config gate
// rejects an empty or default AUTH_SECRET before boot.
func AttributionCookieConfig(authCfg webx.AuthConfig, authSecret string) attribution.Config {
	return attribution.Config{
		Secure:  authCfg.Secure,
		SignKey: attribution.DeriveKey(authSecret),
	}
}

// AttributionRequestMiddleware wraps the request surface (mounted so identity
// /auth/ routes run through it) and attaches the parsed first-touch cookie to
// the request context. Admin routes outside /auth/ intentionally receive no
// touch so admin-created accounts are not attributed to the admin's cookie.
func AttributionRequestMiddleware(cfg attribution.Config) func(http.Handler) http.Handler {
	return attribution.RequestContext(cfg)
}

// AttributionDocumentMiddleware wraps document handlers (renderx/SPA) so the
// first attributable GET/HEAD landing sets the first-touch cookie and marks
// responses carrying Set-Cookie as private (not shareable across users).
func AttributionDocumentMiddleware(cfg attribution.Config) func(http.Handler) http.Handler {
	return attribution.Capture(cfg)
}
