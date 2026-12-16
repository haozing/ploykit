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
