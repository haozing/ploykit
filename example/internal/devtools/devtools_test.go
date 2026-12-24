package devtools

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/mcpx"
	"github.com/haozing/ploykit/platform/webx"
)

func TestAuthorizeProvision(t *testing.T) {
	ctxWith := func(p *webx.Principal) context.Context {
		return webx.WithPrincipal(context.Background(), p)
	}
	cases := []struct {
		name    string
		ctx     context.Context
		wantErr bool
	}{
		{"anonymous", context.Background(), true},
		{"ordinary session", ctxWith(&webx.Principal{UserID: "u1", Source: webx.SourceSession}), true},
		{"impersonated admin", ctxWith(&webx.Principal{UserID: "u1", Source: webx.SourceSession, IsPlatformAdmin: true, ImpersonatedBy: "op"}), true},
		{"admin session", ctxWith(&webx.Principal{UserID: "op", Source: webx.SourceSession, IsPlatformAdmin: true}), false},
		{"admin PAT without scope", ctxWith(&webx.Principal{UserID: "op", Source: webx.SourcePAT, IsPlatformAdmin: true, Scope: &webx.CredentialScope{Permissions: []string{"content:read"}}}), true},
		{"admin PAT with dev:operate", ctxWith(&webx.Principal{UserID: "op", Source: webx.SourcePAT, IsPlatformAdmin: true, Scope: &webx.CredentialScope{Permissions: []string{"dev:operate"}}}), false},
		{"non-admin PAT with dev:operate", ctxWith(&webx.Principal{UserID: "u1", Source: webx.SourcePAT, IsPlatformAdmin: false, Scope: &webx.CredentialScope{Permissions: []string{"dev:operate"}}}), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := authorizeProvision(tc.ctx)
			if tc.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestValidateDevEmail(t *testing.T) {
	got, err := validateDevEmail("")
	require.NoError(t, err)
	assert.Equal(t, "dev@tenant.local", got)

	got, err = validateDevEmail(" QA@Example.COM ")
	require.NoError(t, err)
	assert.Equal(t, "qa@example.com", got)

	for _, bad := range []string{"not-an-email", "user@realcompany.com", "x@sub.evil.org"} {
		if _, err := validateDevEmail(bad); err == nil {
			t.Errorf("email %q must be rejected", bad)
		}
	}
}

func TestProvisionDevTenantToolRejectsNonAdmin(t *testing.T) {
	enabled := true
	m := mcpx.NewMount(mcpx.Config{Enabled: &enabled}, func(s *mcp.Server) {
		// nil pool is safe as long as the authorization gate rejects first.
		RegisterProductTools(s, nil, nil)
	})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := webx.WithPrincipal(r.Context(), &webx.Principal{
			UserID: "u1", Source: webx.SourceSession,
		})
		m.Handler().ServeHTTP(w, r.WithContext(ctx))
	}))
	defer srv.Close()

	ctx := context.Background()
	client := mcp.NewClient(&mcp.Implementation{Name: "test-agent", Version: "0"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: srv.URL}, nil)
	require.NoError(t, err)
	defer session.Close()

	res, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "provision_dev_tenant",
		Arguments: map[string]any{"email": "dev@tenant.local"},
	})
	require.NoError(t, err)
	require.True(t, res.IsError)
	require.NotEmpty(t, res.Content)
	txt, ok := res.Content[0].(*mcp.TextContent)
	require.True(t, ok)
	assert.Contains(t, txt.Text, webx.CodeForbidden)
}
