package wsx

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/webx"
	"github.com/haozing/ploykit/platform/wswire"
)

func dialWorkspace(t *testing.T, baseURL, wsID string) *websocket.Conn {
	t.Helper()
	c, _, err := websocket.DefaultDialer.Dial(baseURL+"?workspace_id="+wsID, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func TestPATScopeWorkspaceHandshake(t *testing.T) {
	const allowedWS = "11111111-1111-1111-1111-111111111111"
	const otherWS = "22222222-2222-2222-2222-222222222222"

	h := NewHub(nil)
	h.WorkspaceMember = allowAllWorkspaces
	h.Capabilities = []string{wswire.CapWorkspace}
	p := &webx.Principal{
		UserID: "u1", Source: webx.SourcePAT,
		Scope: &webx.CredentialScope{WorkspaceIDs: []string{allowedWS}},
	}
	_, url := newHubSrv(t, h, p)

	cOther := dialWorkspace(t, url, otherWS)
	require.Equal(t, wswire.ConnectedFrameType, readFrame(t, cOther).Type)
	assert.Equal(t, 0, h.RoomSize(wswire.ScopeKey(wswire.ScopeWorkspace, otherWS)),
		"workspace-scoped PAT must not join an undeclared workspace room via ?workspace_id=")
	assert.Equal(t, 0, h.RoomSize(wswire.ScopeKey(wswire.ScopeUser, "u1")),
		"workspace-bound PAT stays out of the unscoped user room")

	cAllowed := dialWorkspace(t, url, allowedWS)
	require.Equal(t, wswire.ConnectedFrameType, readFrame(t, cAllowed).Type)
	assert.Equal(t, 1, h.RoomSize(wswire.ScopeKey(wswire.ScopeWorkspace, allowedWS)),
		"declared workspace remains joinable")
}

func TestPATScopeWorkspaceFirstFrameAuth(t *testing.T) {
	const allowedWS = testWS
	const otherWS = "22222222-2222-2222-2222-222222222222"

	h := NewHub(nil)
	h.WorkspaceMember = allowAllWorkspaces
	h.PATResolve = func(_ context.Context, _ string) (*webx.Principal, error) {
		return &webx.Principal{
			UserID: "u9", Source: webx.SourcePAT,
			Scope: &webx.CredentialScope{WorkspaceIDs: []string{allowedWS}},
		}, nil
	}
	_, url := newHubSrv(t, h, nil)
	c := dial(t, url)

	require.NoError(t, c.WriteJSON(map[string]string{"type": "auth", "token": "tk_good"}))
	f := readFrame(t, c)
	assert.Equal(t, wswire.ConfirmPrefix+wswire.CtrlAuth, f.Type)

	require.NoError(t, c.WriteJSON(map[string]string{"type": "subscribe", "scope": "workspace", "id": otherWS}))
	f = readFrame(t, c)
	assert.Equal(t, wswire.RejectedPrefix+wswire.CtrlSubscribe, f.Type,
		"workspace-scoped PAT must not subscribe to an undeclared workspace")
	assert.Equal(t, 0, h.RoomSize(wswire.ScopeKey(wswire.ScopeWorkspace, otherWS)))

	require.NoError(t, c.WriteJSON(map[string]string{"type": "subscribe", "scope": "workspace", "id": allowedWS}))
	f = readFrame(t, c)
	assert.Equal(t, wswire.ConfirmPrefix+wswire.CtrlSubscribe, f.Type)
	require.Eventually(t, func() bool {
		return h.RoomSize(wswire.ScopeKey(wswire.ScopeWorkspace, allowedWS)) == 1
	}, 2*time.Second, 20*time.Millisecond)
}

// The scope guard in joinWorkspace must hold even when a product wires its own
// WorkspaceMember that does not use MemberGate.
func TestPATScopeGuardIndependentOfWorkspaceMember(t *testing.T) {
	const allowedWS = testWS
	const otherWS = "22222222-2222-2222-2222-222222222222"

	h := NewHub(nil)
	h.WorkspaceMember = allowAllWorkspaces
	h.PATResolve = func(_ context.Context, _ string) (*webx.Principal, error) {
		return &webx.Principal{
			UserID: "u9", Source: webx.SourcePAT,
			Scope: &webx.CredentialScope{WorkspaceIDs: []string{allowedWS}},
		}, nil
	}
	_, url := newHubSrv(t, h, nil)
	c := dial(t, url)
	require.NoError(t, c.WriteJSON(map[string]string{"type": "auth", "token": "tk_good"}))
	require.Equal(t, wswire.ConfirmPrefix+wswire.CtrlAuth, readFrame(t, c).Type)

	require.NoError(t, c.WriteJSON(map[string]string{"type": "subscribe", "scope": "workspace", "id": otherWS}))
	f := readFrame(t, c)
	assert.Equal(t, wswire.RejectedPrefix+wswire.CtrlSubscribe, f.Type)
	assert.Equal(t, 0, h.RoomSize(wswire.ScopeKey(wswire.ScopeWorkspace, otherWS)))
}

func TestPATUserRoomScope(t *testing.T) {
	cases := []struct {
		name       string
		scope      *webx.CredentialScope
		wantJoined bool
	}{
		{name: "nil scope unrestricted", scope: nil, wantJoined: true},
		{name: "empty scope unrestricted", scope: &webx.CredentialScope{}, wantJoined: true},
		{name: "narrow permission denied", scope: &webx.CredentialScope{Permissions: []string{"video:read"}}, wantJoined: false},
		{name: "notification permission allowed", scope: &webx.CredentialScope{Permissions: []string{ScopeUserRead}}, wantJoined: true},
		{name: "notification wildcard allowed", scope: &webx.CredentialScope{Permissions: []string{"notification:*"}}, wantJoined: true},
		{name: "workspace-bound denied", scope: &webx.CredentialScope{WorkspaceIDs: []string{testWS}}, wantJoined: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := NewHub(nil)
			h.WorkspaceMember = allowAllWorkspaces
			h.PATResolve = func(_ context.Context, _ string) (*webx.Principal, error) {
				return &webx.Principal{UserID: "u9", Source: webx.SourcePAT, Scope: tc.scope}, nil
			}
			_, url := newHubSrv(t, h, nil)
			c := dial(t, url)
			require.NoError(t, c.WriteJSON(map[string]string{"type": "auth", "token": "tk_good"}))
			require.Equal(t, wswire.ConfirmPrefix+wswire.CtrlAuth, readFrame(t, c).Type)

			want := 0
			if tc.wantJoined {
				want = 1
			}
			assert.Equal(t, want, h.RoomSize(wswire.ScopeKey(wswire.ScopeUser, "u9")),
				"user-room membership must follow the PAT credential scope")

			if tc.wantJoined {
				h.SendToUser(context.Background(), "u9", frame(t, "uf"))
				assert.Equal(t, "uf", readFrame(t, c).EventID)
			}
		})
	}
}

func TestPATScopeWorkspaceHTTPHandshake(t *testing.T) {
	const allowedWS = "11111111-1111-1111-1111-111111111111"
	const otherWS = "22222222-2222-2222-2222-222222222222"

	h := NewHub(nil)
	h.WorkspaceMember = allowAllWorkspaces
	h.Capabilities = []string{wswire.CapWorkspace}
	h.PATResolve = func(_ context.Context, token string) (*webx.Principal, error) {
		if token != "tk_pat" {
			return nil, assert.AnError
		}
		return &webx.Principal{
			UserID: "u9", Source: webx.SourcePAT,
			Scope: &webx.CredentialScope{WorkspaceIDs: []string{allowedWS}},
		}, nil
	}
	// Simulate the HTTP Authenticate middleware having resolved a PAT before
	// the upgrade, as the production chain does.
	mux := http.NewServeMux()
	mux.HandleFunc("/ws", func(w http.ResponseWriter, r *http.Request) {
		p, err := h.PATResolve(r.Context(), strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
		if err == nil {
			r = r.WithContext(webx.WithPrincipal(r.Context(), p))
		}
		h.ServeWS(w, r)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	base := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws"

	d := websocket.Dialer{HandshakeTimeout: 2 * time.Second}
	c, _, err := d.Dial(base+"?workspace_id="+otherWS, http.Header{"Authorization": []string{"Bearer tk_pat"}})
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Close() })
	require.Equal(t, wswire.ConnectedFrameType, readFrame(t, c).Type)
	assert.Equal(t, 0, h.RoomSize(wswire.ScopeKey(wswire.ScopeWorkspace, otherWS)),
		"Bearer-authenticated PAT handshake must respect declared workspace scope")
	assert.Equal(t, 0, h.RoomSize(wswire.ScopeKey(wswire.ScopeUser, "u9")),
		"workspace-bound PAT stays out of the unscoped user room")

	c2, _, err := d.Dial(base+"?workspace_id="+allowedWS, http.Header{"Authorization": []string{"Bearer tk_pat"}})
	require.NoError(t, err)
	t.Cleanup(func() { _ = c2.Close() })
	require.Equal(t, wswire.ConnectedFrameType, readFrame(t, c2).Type)
	assert.Equal(t, 1, h.RoomSize(wswire.ScopeKey(wswire.ScopeWorkspace, allowedWS)))
}
