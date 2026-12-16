package app

import (
	"context"

	"github.com/haozing/ploykit/authz"
	authzpg "github.com/haozing/ploykit/authz/adapters/pgrepo"
)

// installAuthz builds the default permission catalog and role set, lets the
// product extend them, builds the authorizer with the DB-backed custom-role
// provider, and resolves the strong-profile middleware hook.
func (s *fullState) installAuthz(_ context.Context) error {
	catalog := authz.NewCatalog(authz.DefaultPerms()...)
	roles := authz.DefaultRoles().Clone()
	if s.opts.ConfigureAuthz != nil {
		s.opts.ConfigureAuthz(catalog, roles)
	}
	s.authorizer = authz.New(catalog, roles, authz.WithProvider(authzpg.New(s.a.pool)))
	s.a.SetAuthorizer(s.authorizer)

	if s.opts.StrongAuthorization != nil {
		guard, err := s.opts.StrongAuthorization(s.a.db, s.a.authCfg, s.a.log)
		if err != nil {
			s.a.log.Error("strong-profile authorization", "err", err)
			return err
		}
		s.strongMW = guard
	}
	return nil
}
