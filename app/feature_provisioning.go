package app

import (
	"context"

	"github.com/haozing/ploykit/identity"
	"github.com/haozing/ploykit/provisioning"
)

// installProvisioning attaches the personal-workspace provisioning factory,
// the legal acceptance hooks and the first-touch attribution hooks onto the
// identity session service (one chained hook value on the same slots).
func (s *fullState) installProvisioning(_ context.Context) error {
	legalHooks := s.legalMod.Hooks()
	s.sessionsSvc.WithHooks(identity.ChainHooks(
		provisioning.PersonalWorkspace(provisioning.PersonalConfig{
			Pool:       s.a.pool,
			Workspaces: s.wsRepo,
			Quota:      s.quotaSvc,
			Credits:    s.opts.ProvisioningCredits,
			Log:        s.a.log,
		}),
		identity.IdentityHooks{
			AfterRegister: legalHooks.AfterRegister,
			AfterLogin:    legalHooks.AfterLogin,
		},
		AttributionHooks(AttributionHooksOptions{
			Store:         s.analyticsSvc,
			Logger:        s.a.log,
			UserCreatedAt: AttributionUserCreatedAt(s.idRepo),
		}),
	))
	return nil
}
