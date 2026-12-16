package app

import (
	"context"

	"github.com/haozing/ploykit/identity"
	"github.com/haozing/ploykit/provisioning"
)

// installProvisioning attaches the personal-workspace provisioning factory
// and the legal acceptance hooks onto the identity session service (one
// chained hook value on the same slots).
func (s *fullState) installProvisioning(_ context.Context) error {
	s.sessionsSvc.WithHooks(identity.ChainHooks(
		provisioning.PersonalWorkspace(provisioning.PersonalConfig{
			Pool:       s.a.pool,
			Workspaces: s.wsRepo,
			Quota:      s.quotaSvc,
			Credits:    s.opts.ProvisioningCredits,
			Log:        s.a.log,
		}),
		s.legalMod.Hooks(),
	))
	return nil
}
