package admin

import "context"

type Hooks struct {
	// OnImpersonation is observational and invoked by the admin HTTP
	// impersonation route only, after the impersonated session is minted and
	// audited; an error is logged and never blocks or rolls back the request.
	OnImpersonation func(ctx context.Context, adminUserID, targetUserID string) error
}
