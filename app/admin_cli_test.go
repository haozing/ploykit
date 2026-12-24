package app

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRunAdminCLI_Parser(t *testing.T) {
	ctx := context.Background()

	t.Run("无参数 → usage exit 2", func(t *testing.T) {
		var out, errOut bytes.Buffer
		code := RunAdminCLI(ctx, Config{}, nil, strings.NewReader(""), &out, &errOut)
		assert.Equal(t, 2, code)
		assert.Contains(t, errOut.String(), "Usage: app admin create")
		assert.Empty(t, out.String())
	})

	t.Run("未知子命令 → exit 2", func(t *testing.T) {
		var out, errOut bytes.Buffer
		code := RunAdminCLI(ctx, Config{}, []string{"migrate"}, strings.NewReader(""), &out, &errOut)
		assert.Equal(t, 2, code)
		assert.Contains(t, errOut.String(), `unknown command "migrate"`)
	})

	t.Run("未知 flag → exit 2", func(t *testing.T) {
		var out, errOut bytes.Buffer
		code := RunAdminCLI(ctx, Config{}, []string{"create", "--email", "a@example.com", "--nope"},
			strings.NewReader("pw\n"), &out, &errOut)
		assert.Equal(t, 2, code)
		assert.Contains(t, errOut.String(), "flag provided but not defined")
	})

	t.Run("缺 --email → exit 2", func(t *testing.T) {
		var out, errOut bytes.Buffer
		code := RunAdminCLI(ctx, Config{}, []string{"create", "--password-stdin"},
			strings.NewReader("StrongPass123!\n"), &out, &errOut)
		assert.Equal(t, 2, code)
		assert.Contains(t, errOut.String(), "--email is required")
	})

	t.Run("缺 --password-stdin（密码不落 argv）→ exit 2", func(t *testing.T) {
		var out, errOut bytes.Buffer
		code := RunAdminCLI(ctx, Config{}, []string{"create", "--email", "a@example.com"},
			strings.NewReader("StrongPass123!\n"), &out, &errOut)
		assert.Equal(t, 2, code)
		assert.Contains(t, errOut.String(), "--password-stdin is required")
	})

	t.Run("多余的位置参数 → exit 2", func(t *testing.T) {
		var out, errOut bytes.Buffer
		code := RunAdminCLI(ctx, Config{}, []string{"create", "--email", "a@example.com", "--password-stdin", "extra"},
			strings.NewReader("StrongPass123!\n"), &out, &errOut)
		assert.Equal(t, 2, code)
		assert.Contains(t, errOut.String(), "unexpected argument")
	})

	t.Run("空 stdin 密码 → exit 1 且不回显", func(t *testing.T) {
		var out, errOut bytes.Buffer
		code := RunAdminCLI(ctx, Config{}, []string{"create", "--email", "a@example.com", "--password-stdin"},
			strings.NewReader("\n"), &out, &errOut)
		assert.Equal(t, 1, code)
		assert.Contains(t, errOut.String(), "password from stdin is empty")
		assert.Empty(t, out.String())
	})

	t.Run("多行 stdin 密码 → exit 1", func(t *testing.T) {
		var out, errOut bytes.Buffer
		code := RunAdminCLI(ctx, Config{}, []string{"create", "--email", "a@example.com", "--password-stdin"},
			strings.NewReader("line1\nline2\n"), &out, &errOut)
		assert.Equal(t, 1, code)
		assert.Contains(t, errOut.String(), "single line")
	})

	t.Run("数据库地址缺失 → exit 1 且错误输出通用文案、不回显密码", func(t *testing.T) {
		var out, errOut bytes.Buffer
		code := RunAdminCLI(ctx, Config{}, []string{"create", "--email", "a@example.com", "--password-stdin"},
			strings.NewReader("StrongPass123!\n"), &out, &errOut)
		assert.Equal(t, 1, code)
		assert.Contains(t, errOut.String(), "could not create user")
		assert.NotContains(t, errOut.String(), "StrongPass123!")
		assert.Empty(t, out.String())
	})
}

func TestRunAdminCLI_EnsureParser(t *testing.T) {
	ctx := context.Background()

	t.Run("usage lists both create and ensure", func(t *testing.T) {
		var out, errOut bytes.Buffer
		code := RunAdminCLI(ctx, Config{}, nil, strings.NewReader(""), &out, &errOut)
		assert.Equal(t, 2, code)
		assert.Contains(t, errOut.String(), "Usage: app admin create")
		assert.Contains(t, errOut.String(), "app admin ensure")
		assert.Contains(t, errOut.String(), "21 another platform admin exists")
	})

	t.Run("ensure missing --email → exit 2", func(t *testing.T) {
		var out, errOut bytes.Buffer
		code := RunAdminCLI(ctx, Config{}, []string{"ensure", "--password-stdin"},
			strings.NewReader("StrongPass123!\n"), &out, &errOut)
		assert.Equal(t, 2, code)
		assert.Contains(t, errOut.String(), "admin ensure: --email is required")
	})

	t.Run("ensure missing --password-stdin → exit 2", func(t *testing.T) {
		var out, errOut bytes.Buffer
		code := RunAdminCLI(ctx, Config{}, []string{"ensure", "--email", "a@example.com"},
			strings.NewReader("StrongPass123!\n"), &out, &errOut)
		assert.Equal(t, 2, code)
		assert.Contains(t, errOut.String(), "admin ensure: --password-stdin is required")
	})

	t.Run("ensure empty stdin password → exit 1, no echo", func(t *testing.T) {
		var out, errOut bytes.Buffer
		code := RunAdminCLI(ctx, Config{}, []string{"ensure", "--email", "a@example.com", "--password-stdin"},
			strings.NewReader("\n"), &out, &errOut)
		assert.Equal(t, 1, code)
		assert.Contains(t, errOut.String(), "admin ensure: password from stdin is empty")
		assert.Empty(t, out.String())
	})

	t.Run("ensure database missing → exit 1 generic message, no password", func(t *testing.T) {
		var out, errOut bytes.Buffer
		code := RunAdminCLI(ctx, Config{}, []string{"ensure", "--email", "a@example.com", "--password-stdin"},
			strings.NewReader("StrongPass123!\n"), &out, &errOut)
		assert.Equal(t, 1, code)
		assert.Contains(t, errOut.String(), "admin ensure: could not ensure platform admin")
		assert.NotContains(t, errOut.String(), "StrongPass123!")
		assert.Empty(t, out.String())
	})
}

func TestAdminEnsure_ValidationBeforeDB(t *testing.T) {
	ctx := context.Background()
	_, err := AdminEnsure(ctx, Config{}, AdminEnsureOptions{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "database url is required")

	_, err = AdminEnsure(ctx, Config{DatabaseURL: "postgres://invalid"}, AdminEnsureOptions{Password: "StrongPass123!"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "email is required")

	_, err = AdminEnsure(ctx, Config{DatabaseURL: "postgres://invalid"}, AdminEnsureOptions{Email: "a@example.com"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "password is required")
}

func TestDefaultAdminDisplayName(t *testing.T) {
	assert.Equal(t, "alice", defaultAdminDisplayName("alice@example.com"))
	assert.Equal(t, "admin", defaultAdminDisplayName("@example.com"))
	assert.Equal(t, strings.Repeat("a", 100), defaultAdminDisplayName(strings.Repeat("a", 120)+"@example.com"))
}

func TestAdminCreate_ValidationBeforeDB(t *testing.T) {
	ctx := context.Background()
	_, err := AdminCreate(ctx, Config{}, AdminCreateOptions{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "database url is required")

	_, err = AdminCreate(ctx, Config{DatabaseURL: "postgres://invalid"}, AdminCreateOptions{Password: "StrongPass123!"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "email is required")

	_, err = AdminCreate(ctx, Config{DatabaseURL: "postgres://invalid"}, AdminCreateOptions{Email: "a@example.com"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "password is required")
}

func TestAdminCLI_ProductionRequiresExplicitAuthSecret(t *testing.T) {
	ctx := context.Background()
	for _, cfg := range []Config{
		{Production: true, DatabaseURL: "postgres://invalid"},
		{Production: true, AuthSecret: DevAuthSecretDefault, DatabaseURL: "postgres://invalid"},
	} {
		_, err := AdminCreate(ctx, cfg, AdminCreateOptions{Email: "a@example.com", Password: "StrongPass123!"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "AUTH_SECRET")
		_, err = AdminEnsure(ctx, cfg, AdminEnsureOptions{Email: "a@example.com", Password: "StrongPass123!"})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "AUTH_SECRET")
	}
}
