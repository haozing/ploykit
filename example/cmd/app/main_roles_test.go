package main

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/haozing/ploykit/app"
	"github.com/haozing/ploykit/authz"
)

// TestFullProfileAuthzOwnPermissions pins the task permission wiring: RequireOwn
// derives "<base>_own" from the base permission, and tasks:write_own must be
// registered/granted while the unused tasks:delete_own key stays out.
func TestFullProfileAuthzOwnPermissions(t *testing.T) {
	opts := fullProfileOptions(app.Config{}, nil)
	catalog := authz.NewCatalog(authz.DefaultPerms()...)
	roles := authz.DefaultRoles()
	opts.ConfigureAuthz(catalog, roles)

	assert.True(t, catalog.Has("tasks:write"), "tasks:write registered")
	assert.True(t, catalog.Has("tasks:write_own"), "tasks:write_own registered for RequireOwn")
	assert.False(t, catalog.Has("tasks:delete_own"), "unused tasks:delete_own must not remain a dead permission")
	for _, role := range []string{authz.RoleOwner, authz.RoleAdmin, authz.RoleMember} {
		assert.Contains(t, roles.Perms(role), authz.Permission("tasks:write_own"), "role %s", role)
	}
}
