package wsx

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/webx"
	"github.com/haozing/ploykit/platform/wswire"
)

func TestDropThenJoinLeavesNoZombie(t *testing.T) {
	h := NewHub(nil)
	h.conns.Add(1)
	c := &client{
		hub: h, scopes: map[string]struct{}{}, send: make(chan []byte, 1),
		done: make(chan struct{}), connCtx: context.Background(), cancel: func() {},
	}
	require.True(t, h.join(c, "room"))
	require.Equal(t, 1, h.RoomSize("room"))

	h.drop(c)
	require.Equal(t, 0, h.RoomSize("room"))

	assert.False(t, h.join(c, "room"), "a dropped client must never re-enter a room")
	assert.Equal(t, 0, h.RoomSize("room"))
}

func TestCloseUserClosesMatchingConnections(t *testing.T) {
	h := NewHub(nil)
	p := &webx.Principal{UserID: "u-close", Source: webx.SourceSession}
	_, url := newHubSrv(t, h, p)
	c := dial(t, url)
	require.Eventually(t, func() bool {
		return h.RoomSize(wswire.ScopeKey(wswire.ScopeUser, "u-close")) == 1
	}, 2*time.Second, 10*time.Millisecond)

	h.CloseUser("u-close")
	require.Eventually(t, func() bool {
		return h.RoomSize(wswire.ScopeKey(wswire.ScopeUser, "u-close")) == 0
	}, 2*time.Second, 10*time.Millisecond)
	_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
	require.Error(t, c.ReadJSON(&wswire.Frame{}), "closed connection should stop delivering")
}

func TestRevalidateClosesRevokedConnection(t *testing.T) {
	h := NewHub(nil)
	revoked := false
	h.Revalidate = func(context.Context, *webx.Principal) bool { return !revoked }
	h.RevalidateInterval = 20 * time.Millisecond
	p := &webx.Principal{UserID: "u-reval", Source: webx.SourceSession}
	_, url := newHubSrv(t, h, p)
	_ = dial(t, url)
	require.Eventually(t, func() bool {
		return h.RoomSize(wswire.ScopeKey(wswire.ScopeUser, "u-reval")) == 1
	}, 2*time.Second, 10*time.Millisecond)

	revoked = true
	require.Eventually(t, func() bool {
		return h.RoomSize(wswire.ScopeKey(wswire.ScopeUser, "u-reval")) == 0
	}, 2*time.Second, 10*time.Millisecond)
}

func TestMaxConnAgeClosesConnection(t *testing.T) {
	h := NewHub(nil)
	h.MaxConnAge = 40 * time.Millisecond
	h.RevalidateInterval = 15 * time.Millisecond
	p := &webx.Principal{UserID: "u-ttl", Source: webx.SourceSession}
	_, url := newHubSrv(t, h, p)
	_ = dial(t, url)
	require.Eventually(t, func() bool {
		return h.RoomSize(wswire.ScopeKey(wswire.ScopeUser, "u-ttl")) == 1
	}, 2*time.Second, 10*time.Millisecond)
	require.Eventually(t, func() bool {
		return h.RoomSize(wswire.ScopeKey(wswire.ScopeUser, "u-ttl")) == 0
	}, 2*time.Second, 10*time.Millisecond)
}

func TestMaxConnsRejectsOverCap(t *testing.T) {
	h := NewHub(nil)
	h.MaxConns = 1
	p := &webx.Principal{UserID: "u-cap", Source: webx.SourceSession}
	_, url := newHubSrv(t, h, p)
	c1 := dial(t, url)
	require.Eventually(t, func() bool { return h.conns.Load() == 1 }, 2*time.Second, 10*time.Millisecond)

	_, _, err := websocket.DefaultDialer.Dial(url, nil)
	require.Error(t, err, "second connection over MaxConns must be rejected")

	_ = c1.Close()
	require.Eventually(t, func() bool {
		return h.conns.Load() == 0
	}, 2*time.Second, 10*time.Millisecond)
	_, _, err = websocket.DefaultDialer.Dial(url, nil)
	assert.NoError(t, err, "slot must free after the first connection closes")
}

func TestScopeAuthorizerRegistrationAndPrecedence(t *testing.T) {
	registerTestScope(t)
	h := NewHub(nil)
	// Global fallback must NOT be used when a per-scope authorizer exists.
	h.Authorize = func(context.Context, *webx.Principal, string, string, string) bool {
		t.Error("global Authorize must not run when a scope authorizer is registered")
		return false
	}
	var gotScope, gotID string
	fn := func(_ context.Context, _ *webx.Principal, _, scope, id string) bool {
		gotScope, gotID = scope, id
		return id == "allowed"
	}
	require.NoError(t, h.RegisterScopeAuthorizer(testScope, fn))
	require.Error(t, h.RegisterScopeAuthorizer(testScope, fn), "duplicate scope registration must fail")

	p := &webx.Principal{UserID: "u-authz", Source: webx.SourceSession}
	_, url := newHubSrv(t, h, p)
	c := dial(t, url)

	require.NoError(t, c.WriteJSON(map[string]string{"type": "subscribe", "scope": testScope, "id": "denied"}))
	f := readFrame(t, c)
	assert.Equal(t, wswire.RejectedPrefix+wswire.CtrlSubscribe, f.Type)

	require.NoError(t, c.WriteJSON(map[string]string{"type": "subscribe", "scope": testScope, "id": "allowed"}))
	f = readFrame(t, c)
	assert.Equal(t, wswire.ConfirmPrefix+wswire.CtrlSubscribe, f.Type)
	assert.Equal(t, testScope, gotScope)
	assert.Equal(t, "allowed", gotID)
}

func TestBroadcastEventRejectsInvalidJSONPayload(t *testing.T) {
	h := NewHub(nil)
	err := h.BroadcastEvent(context.Background(), "room", "task.created", []byte("not-json"), "")
	require.Error(t, err)
	assert.ErrorContains(t, err, "invalid JSON payload")

	err = h.BroadcastEvent(context.Background(), "room", "task.created", []byte(`{"ok":true}`), "")
	assert.NoError(t, err)
}

func TestPingReturnsPong(t *testing.T) {
	h := NewHub(nil)
	p := &webx.Principal{UserID: "u-ping", Source: webx.SourceSession}
	_, url := newHubSrv(t, h, p)
	c := dial(t, url)
	require.Eventually(t, func() bool {
		return h.RoomSize(wswire.ScopeKey(wswire.ScopeUser, "u-ping")) == 1
	}, 2*time.Second, 10*time.Millisecond)

	require.NoError(t, c.WriteJSON(map[string]string{"type": "ping"}))
	f := readFrame(t, c)
	assert.Equal(t, "pong", f.Type)
}

func TestAuthFrameFailureLimitClosesConnection(t *testing.T) {
	h := NewHub(nil)
	var calls int
	h.PATResolve = func(context.Context, string) (*webx.Principal, error) {
		calls++
		return nil, errors.New("invalid token")
	}
	_, url := newHubSrv(t, h, nil)
	c := dial(t, url)

	for i := 0; i < authFailureLimit; i++ {
		require.NoError(t, c.WriteJSON(map[string]string{"type": "auth", "token": "tk_wrong"}))
		_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
		var f wswire.Frame
		if err := c.ReadJSON(&f); err != nil {
			break // connection closed at the limit
		}
		assert.Equal(t, wswire.RejectedPrefix+wswire.CtrlAuth, f.Type)
	}
	require.Eventually(t, func() bool { return h.conns.Load() == 0 }, 2*time.Second, 10*time.Millisecond)
	assert.LessOrEqual(t, calls, authFailureLimit, "auth attempts must be bounded per connection")
	assert.GreaterOrEqual(t, calls, authFailureLimit)
}

func TestIdempotentSubscribeDoesNotConsumeRateLimit(t *testing.T) {
	oldLimit := subscribeRateLimit
	subscribeRateLimit = 1
	defer func() { subscribeRateLimit = oldLimit }()

	registerTestScope(t)
	h := NewHub(nil)
	h.Authorize = func(context.Context, *webx.Principal, string, string, string) bool { return true }
	p := &webx.Principal{UserID: "u-ratelimit", Source: webx.SourceSession}
	_, url := newHubSrv(t, h, p)
	c := dial(t, url)

	for i := 0; i < 2; i++ {
		require.NoError(t, c.WriteJSON(map[string]string{"type": "subscribe", "scope": testScope, "id": "same"}))
		f := readFrame(t, c)
		assert.Equal(t, wswire.ConfirmPrefix+wswire.CtrlSubscribe, f.Type)
	}
	require.NoError(t, c.WriteJSON(map[string]string{"type": "subscribe", "scope": testScope, "id": "other"}))
	f := readFrame(t, c)
	assert.Equal(t, wswire.RejectedPrefix+wswire.CtrlSubscribe, f.Type)
}
