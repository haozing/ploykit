package pgrepo

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/admin/app"
	"github.com/haozing/ploykit/migrations"
	"github.com/haozing/ploykit/platform/pgmigrate"
)

// An admin search term is a literal, not a LIKE pattern. Every search query
// splices the term between wildcards, so an unescaped `_` matched any
// character and an unescaped `%` matched everything: looking for "lit_x"
// returned "litxx" too, and a lone `%` returned the whole table (zhanoo.com
// walkthrough, 2026-12-13 — the same unescaped splice was live on a public,
// unthrottled search endpoint). pg.EscapeLike at the query sites is what
// these assertions pin, against the real LIKE default escape.
func TestSearchTermsMatchLiterally(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set, skipping integration test")
	}
	pool, err := pgxpool.New(context.Background(), dsn)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	ctx := context.Background()
	// Defensive, like admin's bootstrap test: a fresh database must work too.
	require.NoError(t, pgmigrate.Up(ctx, pool, migrations.FS, "."))

	tag := uuid.NewString()[:8]
	// Each pair differs by exactly one character at the metacharacter's
	// position, which is what an unescaped pattern cannot tell apart. The
	// twin markers are lowercase: user.email has an email = lower(email)
	// check. plainUser carries no metacharacter at all, so a lone wildcard —
	// which an unescaped query reads as "anything" — must never return it.
	type fixture struct{ email, name string }
	marked, twin, plainUser := "lit_"+tag, "litx"+tag, "plain"+tag
	users := []fixture{
		{marked + "@search.test", "pct%" + tag},
		{twin + "@search.test", "pctx" + tag},
		{plainUser + "@search.test", "plain " + tag},
	}
	owner := ""
	for _, u := range users {
		var id string
		require.NoError(t, pool.QueryRow(ctx,
			`INSERT INTO "user" (email, display_name) VALUES ($1, $2) RETURNING id`, u.email, u.name).Scan(&id))
		if owner == "" {
			owner = id
		}
		t.Cleanup(func() { _, _ = pool.Exec(ctx, `DELETE FROM "user" WHERE id = $1`, id) })
	}
	for i, name := range []string{marked + " 100%", twin + " 100x"} {
		slug := fmt.Sprintf("srch%d-%s", i, tag)
		var id string
		require.NoError(t, pool.QueryRow(ctx,
			`INSERT INTO workspace (slug, name, created_by) VALUES ($1, $2, $3) RETURNING id`, slug, name, owner).Scan(&id))
		t.Cleanup(func() { _, _ = pool.Exec(ctx, `DELETE FROM workspace WHERE id = $1`, id) })
	}

	repo := New(pool)
	emailsOf := func(rows []app.AdminUser) []string {
		out := make([]string, 0, len(rows))
		for _, r := range rows {
			out = append(out, r.Email)
		}
		return out
	}

	t.Run("users: underscore matches only itself", func(t *testing.T) {
		rows, err := repo.ListUsers(ctx, marked, "", 200, 0)
		require.NoError(t, err)
		assert.Contains(t, emailsOf(rows), users[0].email)
		assert.NotContains(t, emailsOf(rows), users[1].email, "the twin differs only at the underscore position")
		n, err := repo.CountUsers(ctx, marked, "")
		require.NoError(t, err)
		assert.Equal(t, 1, n)
	})

	t.Run("users: percent matches only itself", func(t *testing.T) {
		q := "pct%" + tag
		rows, err := repo.ListUsers(ctx, q, "", 200, 0)
		require.NoError(t, err)
		assert.Contains(t, emailsOf(rows), users[0].email)
		assert.NotContains(t, emailsOf(rows), users[1].email, "an unescaped %% would match both display names")
		n, err := repo.CountUsers(ctx, q, "")
		require.NoError(t, err)
		assert.Equal(t, 1, n)
	})

	t.Run("users: a lone wildcard is a literal search, not the whole table", func(t *testing.T) {
		for _, q := range []string{"%", "_"} {
			rows, err := repo.ListUsers(ctx, q, "", 500, 0)
			require.NoError(t, err, "term %q", q)
			assert.NotContains(t, emailsOf(rows), users[2].email,
				"term %q must not return the user whose email and name carry no such character", q)
		}
	})

	t.Run("workspaces: underscore and percent match only themselves", func(t *testing.T) {
		for _, q := range []string{marked, tag + " 100%"} {
			rows, err := repo.ListWorkspaces(ctx, q, 20, 0)
			require.NoError(t, err, "term %q", q)
			require.Len(t, rows, 1, "term %q", q)
			assert.Equal(t, marked+" 100%", rows[0].Name)
			n, err := repo.CountWorkspaces(ctx, q)
			require.NoError(t, err)
			assert.Equal(t, 1, n)
		}
	})

	t.Run("email-prefix lookup escapes the same way", func(t *testing.T) {
		ids, err := repo.UserIDsByEmailPrefix(ctx, marked, 20)
		require.NoError(t, err)
		assert.Equal(t, []string{owner}, ids, "the twin must not be resolved for the audit filter")
	})
}
