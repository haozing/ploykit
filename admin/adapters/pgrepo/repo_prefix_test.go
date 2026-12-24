package pgrepo

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/audit"
	"github.com/haozing/ploykit/platform/pg"
)

func TestAuditExtWhereEmailPrefix(t *testing.T) {
	where, args := auditExtWhere(audit.ListQuery{Action: "a"}, nil, "alice_@")
	assert.Contains(t, where, `actor_id IN (SELECT id::text FROM "user" WHERE email ILIKE $2 || '%')`)
	require.Len(t, args, 2)
	assert.Equal(t, "a", args[0])
	assert.Equal(t, pg.EscapeLike("alice_@"), args[1], "prefix is escaped as a literal LIKE term")

	where, args = auditExtWhere(audit.ListQuery{}, nil, "")
	assert.Empty(t, where)
	assert.Empty(t, args)
}
