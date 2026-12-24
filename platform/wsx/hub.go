package wsx

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"

	"github.com/haozing/ploykit/platform/ids"
	"github.com/haozing/ploykit/platform/webx"
	"github.com/haozing/ploykit/platform/wswire"
)

const (
	sendBuffer = 16
	dedupDepth = 128
	readLimit  = 64 << 10
	writeWait  = 10 * time.Second
	pongWait   = 60 * time.Second
	pingPeriod = 25 * time.Second
	maxOrigins = 32

	maxSubscribeIDLen = 128

	// DefaultPATPrefix is the fallback PAT token prefix for Hub.PATPrefix when
	// empty. It aliases webx.DefaultPATPrefix — the canonical constant of the
	// PAT chain (identity/domain mints, webx parses, wsx authenticates the
	// first WS frame); the internal/arch parity test pins them together.
	DefaultPATPrefix = webx.DefaultPATPrefix
)

var (
	authGrace = 30 * time.Second

	subscribeRateWindow = time.Minute
	subscribeRateLimit  = 30
)

type Broadcaster interface {
	Broadcast(ctx context.Context, scope string, frame wswire.Frame)
	SendToUser(ctx context.Context, userID string, frame wswire.Frame)
}

type Metrics interface {
	Incr(name string)
	Gauge(name string, v float64)
}

type Authorize func(ctx context.Context, p *webx.Principal, connWorkspace, scopePrefix, id string) bool

type WorkspaceMember func(ctx context.Context, p *webx.Principal, workspaceID string) bool

type PATResolve func(ctx context.Context, token string) (*webx.Principal, error)

// Hub is the in-process WebSocket room hub. Connections authenticate once at
// upgrade (or with a first auth frame); the Hub has no built-in revocation
// loop — wire Revalidate and/or MaxConnAge when sessions/PATs/memberships can
// be revoked while connections are open, and call CloseUser/CloseMatching
// from logout/disable/remove hooks.
type Hub struct {
	mu      sync.RWMutex
	rooms   map[string]map[*client]struct{}
	ipConns map[string]int

	conns atomic.Int64

	Log *slog.Logger

	Metrics Metrics

	// Authorize is the global fallback subscriber authorization callback for
	// product scopes. It receives connWorkspace (the connection's query
	// workspace_id ONLY when membership succeeded; empty otherwise), scope
	// prefix and id. Prefer RegisterScopeAuthorizer per scope: a single global
	// callback is overwritten when two features both assign it.
	Authorize Authorize

	WorkspaceMember WorkspaceMember

	PATResolve PATResolve

	PATPrefix string

	// Revalidate, when set, is called periodically (RevalidateInterval,
	// default 25s) for authenticated connections; returning false closes the
	// connection (session revoked, PAT expired/revoked, user disabled, …).
	Revalidate func(ctx context.Context, p *webx.Principal) bool
	// RevalidateInterval overrides the default revalidation period.
	RevalidateInterval time.Duration

	// MaxConnAge, when > 0, closes a connection after this duration; clients
	// reconnect and re-authenticate.
	MaxConnAge time.Duration

	// MaxConns / MaxConnsPerIP cap concurrent WebSocket connections (0 =
	// unlimited). New handshakes over either cap answer 503 before upgrade.
	MaxConns      int
	MaxConnsPerIP int

	// OnSubscribe/OnUnsubscribe are best-effort notifications fired outside
	// the hub lock after a room transitions empty↔non-empty. Because the
	// callbacks run outside the lock, ordering across concurrent goroutines is
	// not guaranteed (a rapid create/empty/create can deliver callbacks out of
	// order); callers that need strict ordering should serialize themselves.
	OnSubscribe   func(scope string)
	OnUnsubscribe func(scope string)

	// AllowedOrigins lists browser Origins allowed to open a WebSocket beside
	// the same-origin check. A bare "*" trusts EVERY origin — with cookie
	// session auth that disables CSWSH protection; never use "*" in
	// production.
	AllowedOrigins []string

	Capabilities []string

	originCapOnce sync.Once

	// wsMemberWarnOnce guards the nil-WorkspaceMember diagnostic (once per hub).
	wsMemberWarnOnce sync.Once

	authzMu    sync.RWMutex
	scopeAuthz map[string]Authorize

	Relay interface {
		PublishOut(ctx context.Context, scope string, frame wswire.Frame)
	}

	upgrader websocket.Upgrader
}

func NewHub(log *slog.Logger) *Hub {
	h := &Hub{
		rooms: make(map[string]map[*client]struct{}),
		Log:   log,
	}
	h.upgrader = websocket.Upgrader{
		ReadBufferSize:  4096,
		WriteBufferSize: 4096,
		// originOK is the single origin policy; binding it here too keeps the
		// gorilla default second layer if a future path upgrades directly.
		CheckOrigin: h.originOK,
	}
	return h
}

// RegisterScopeAuthorizer installs the authorization callback for one product
// scope. Duplicate registration for the same scope returns an error instead
// of silently overwriting the first feature's guard. Handlers that prefer the
// global Hub.Authorize field stay supported as a fallback when no per-scope
// authorizer is registered.
func (h *Hub) RegisterScopeAuthorizer(scope string, fn Authorize) error {
	if scope == "" || fn == nil {
		return fmt.Errorf("wsx: RegisterScopeAuthorizer requires a scope and a non-nil callback")
	}
	h.authzMu.Lock()
	defer h.authzMu.Unlock()
	if h.scopeAuthz == nil {
		h.scopeAuthz = make(map[string]Authorize)
	}
	if _, exists := h.scopeAuthz[scope]; exists {
		return fmt.Errorf("wsx: scope authorizer already registered for %q", scope)
	}
	h.scopeAuthz[scope] = fn
	return nil
}

func (h *Hub) authorizerFor(scope string) Authorize {
	h.authzMu.RLock()
	fn := h.scopeAuthz[scope]
	h.authzMu.RUnlock()
	if fn != nil {
		return fn
	}
	return h.Authorize
}

func (h *Hub) warn(msg string, args ...any) {
	if h.Log != nil {
		h.Log.Warn(msg, args...)
		return
	}
	slog.Default().Warn(msg, args...)
}

// Broadcast fans a frame out to local room members and the relay. A frame
// that cannot be serialized is logged and dropped for local members.
func (h *Hub) Broadcast(ctx context.Context, scope string, frame wswire.Frame) {
	if err := h.broadcastLocal(scope, frame); err != nil {
		h.warn("wsx: broadcast frame dropped", "scope", scope, "type", frame.Type, "err", err)
	}
	if h.Relay != nil {
		h.Relay.PublishOut(ctx, scope, frame)
	}
}

// BroadcastEvent validates the payload as JSON and broadcasts the event frame.
// It returns an error when the payload is not valid JSON (so the caller's
// fallback/logging path actually triggers instead of a silent zero-delivery).
func (h *Hub) BroadcastEvent(ctx context.Context, scope, event string, payload []byte, eventID string) error {
	if len(payload) > 0 && !json.Valid(payload) {
		return fmt.Errorf("wsx: invalid JSON payload for %q", event)
	}
	if eventID == "" {
		eventID = ids.NewV7().String()
	}
	frame := wswire.Frame{Type: event, Payload: payload, EventID: eventID}
	if err := h.broadcastLocal(scope, frame); err != nil {
		return fmt.Errorf("wsx: broadcast %q: %w", event, err)
	}
	if h.Relay != nil {
		h.Relay.PublishOut(ctx, scope, frame)
	}
	return nil
}

func (h *Hub) DeliverRemote(scope string, frame wswire.Frame) {
	if err := h.broadcastLocal(scope, frame); err != nil {
		h.warn("wsx: remote frame dropped", "scope", scope, "type", frame.Type, "err", err)
	}
}

func (h *Hub) broadcastLocal(scope string, frame wswire.Frame) error {
	data, err := json.Marshal(frame)
	if err != nil {
		return err
	}
	h.mu.RLock()
	room := h.rooms[scope]
	if room == nil {
		h.mu.RUnlock()
		return nil
	}
	targets := make([]*client, 0, len(room))
	for c := range room {
		targets = append(targets, c)
	}
	h.mu.RUnlock()
	for _, c := range targets {
		c.deliver(frame.EventID, data)
	}
	return nil
}

func (h *Hub) SendToUser(ctx context.Context, userID string, frame wswire.Frame) {
	h.Broadcast(ctx, wswire.ScopeKey(wswire.ScopeUser, userID), frame)
}

func (h *Hub) Rooms() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.rooms)
}

func (h *Hub) RoomSize(scope string) int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.rooms[scope])
}

func (h *Hub) subscribed(c *client, scope string) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	_, ok := c.scopes[scope]
	return ok
}

// join adds c to a room. It refuses after the client has started dropping, so
// a subscribe racing with a dead writePump can never re-insert a zombie into
// h.rooms.
func (h *Hub) join(c *client, scope string) bool {
	var created bool
	h.mu.Lock()
	if c.dropped.Load() {
		h.mu.Unlock()
		return false
	}
	if h.rooms[scope] == nil {
		h.rooms[scope] = make(map[*client]struct{})
		created = true
	}
	if c.scopes == nil {
		c.scopes = make(map[string]struct{})
	}
	c.scopes[scope] = struct{}{}
	h.rooms[scope][c] = struct{}{}
	h.mu.Unlock()

	if created && h.OnSubscribe != nil {
		h.OnSubscribe(scope)
	}
	return true
}

func (h *Hub) leave(c *client, scope string) {
	var emptied bool
	h.mu.Lock()
	if room := h.rooms[scope]; room != nil {
		delete(room, c)
		if len(room) == 0 {
			delete(h.rooms, scope)
			emptied = true
		}
	}
	delete(c.scopes, scope)
	h.mu.Unlock()

	if emptied && h.OnUnsubscribe != nil {
		h.OnUnsubscribe(scope)
	}
}

// drop removes c from every room and tears the connection down. The removal
// is idempotent and runs on every call (a second drop after a racing join must
// still clean up); the one-time side effects (done close, connCtx cancel,
// OnUnsubscribe, conns gauge) are guarded by the first-call flag.
func (h *Hub) drop(c *client) {
	var emptied []string
	var first bool
	h.mu.Lock()
	if !c.dropped.Load() {
		c.dropped.Store(true)
		first = true
	}
	for scope := range c.scopes {
		if room := h.rooms[scope]; room != nil {
			delete(room, c)
			if len(room) == 0 {
				delete(h.rooms, scope)
				emptied = append(emptied, scope)
			}
		}
	}
	c.scopes = make(map[string]struct{})
	ip := c.remoteIP
	if first && ip != "" && h.ipConns != nil {
		if h.ipConns[ip] <= 1 {
			delete(h.ipConns, ip)
		} else {
			h.ipConns[ip]--
		}
	}
	h.mu.Unlock()

	if !first {
		return
	}
	close(c.done)
	if c.cancel != nil {
		c.cancel()
	}
	if h.OnUnsubscribe != nil {
		for _, scope := range emptied {
			h.OnUnsubscribe(scope)
		}
	}
	h.conns.Add(-1)
	h.observeConns()
}

// CloseUser closes every open connection authenticated as userID. Products
// call it from logout / password-change / account-disable hooks so revoked
// sessions stop receiving pushes immediately.
func (h *Hub) CloseUser(userID string) {
	h.CloseMatching(func(p *webx.Principal) bool { return p != nil && p.UserID == userID })
}

// CloseMatching closes every open connection whose principal satisfies pred.
func (h *Hub) CloseMatching(pred func(*webx.Principal) bool) {
	if pred == nil {
		return
	}
	h.mu.RLock()
	var targets []*client
	for _, room := range h.rooms {
		for c := range room {
			targets = append(targets, c)
		}
	}
	h.mu.RUnlock()
	seen := make(map[*client]struct{}, len(targets))
	for _, c := range targets {
		if _, dup := seen[c]; dup {
			continue
		}
		seen[c] = struct{}{}
		if pred(c.principalPtr()) {
			_ = c.conn.WriteControl(websocket.CloseMessage,
				websocket.FormatCloseMessage(websocket.CloseNormalClosure, "connection closed"), time.Now().Add(writeWait))
			_ = c.conn.Close()
			h.drop(c)
		}
	}
}

func (h *Hub) observeConns() {
	if h.Metrics != nil {
		h.Metrics.Gauge("ws_connections", float64(h.conns.Load()))
	}
}

func (h *Hub) joinWorkspace(c *client, workspaceID string) bool {
	p := c.principalPtr()
	if workspaceID == "" || p == nil || h.WorkspaceMember == nil {
		// orkome pack-rollout addendum: a nil WorkspaceMember silently rejects every workspace
		// subscription — one missed wiring line killed a product's realtime
		// workspace channel for weeks before anyone noticed. Fail loud on the
		// first workspace-scoped attempt (once per hub, never per request);
		// hubs that genuinely run user-scope-only never pass a workspace id,
		// so the warning stays silent for them.
		if workspaceID != "" && p != nil && h.WorkspaceMember == nil {
			h.wsMemberWarnOnce.Do(func() {
				if h.Log != nil {
					h.Log.Warn("wsx: workspace-scoped subscribe but Hub.WorkspaceMember is nil — every workspace subscription will be rejected; wire the membership callback (or drop the workspace capability)")
				}
			})
		}
		return false
	}
	if h.MaxConnAge > 0 && !c.withinMaxAge(time.Now()) {
		return false
	}
	// Independent PAT scope guard: custom WorkspaceMember callbacks do not
	// have to go through MemberGate, and a credential's workspace boundary
	// must hold regardless of how membership is wired.
	if !p.Scope.AllowsWorkspace(workspaceID) {
		return false
	}
	ctx, cancel := c.callCtx()
	defer cancel()
	if !h.WorkspaceMember(ctx, p, workspaceID) {
		return false
	}
	return h.join(c, wswire.ScopeKey(wswire.ScopeWorkspace, workspaceID))
}

// ScopeUserRead is the PAT permission covering the implicit user:<uid> realtime
// room (personal notification frames). Domain matching means "notification:*"
// covers it too.
const ScopeUserRead = "notification:read"

// canJoinUserRoom reports whether the implicit user:<uid> room is allowed for
// this principal. Browser sessions and system principals are not scope-bounded
// and keep the historical behavior. A PAT is scope-bounded: an unscoped PAT
// (nil Scope) keeps access, a workspace-restricted PAT is kept out (the user
// room is an unscoped personal fan-out that can carry events from workspaces
// outside its list), and a permission-restricted PAT must declare
// ScopeUserRead (or "notification:*") to receive personal frames.
func canJoinUserRoom(p *webx.Principal) bool {
	if p == nil || p.UserID == "" {
		return false
	}
	if p.Source != webx.SourcePAT || p.Scope == nil {
		return true
	}
	if p.Scope.WorkspaceIDs != nil {
		return false
	}
	return p.Scope.AllowsPermission(ScopeUserRead)
}

func (h *Hub) joinUserRoom(c *client) {
	p := c.principalPtr()
	if !canJoinUserRoom(p) {
		return
	}
	h.join(c, wswire.ScopeKey(wswire.ScopeUser, p.UserID))
}

// reserveConn enforces MaxConns/MaxConnsPerIP before the HTTP upgrade. A
// successful reservation increments the connection gauge and the per-IP
// counter; drop (or releaseConnReservation on upgrade failure) unwinds it.
func (h *Hub) reserveConn(ip string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.MaxConns > 0 && h.conns.Load() >= int64(h.MaxConns) {
		return false
	}
	if h.MaxConnsPerIP > 0 && ip != "" {
		if h.ipConns == nil {
			h.ipConns = make(map[string]int)
		}
		if h.ipConns[ip] >= h.MaxConnsPerIP {
			return false
		}
		h.ipConns[ip]++
	}
	h.conns.Add(1)
	return true
}

func (h *Hub) releaseConnReservation(ip string) {
	h.mu.Lock()
	if ip != "" && h.ipConns != nil {
		if h.ipConns[ip] <= 1 {
			delete(h.ipConns, ip)
		} else {
			h.ipConns[ip]--
		}
	}
	h.mu.Unlock()
	h.conns.Add(-1)
	h.observeConns()
}

func connRemoteIP(r *http.Request) string {
	if ip := webx.ClientIPFrom(r.Context()); ip != "" {
		return ip
	}
	return webx.ClientIP(r)
}

func (h *Hub) ServeWS(w http.ResponseWriter, r *http.Request) {
	if !h.originOK(r) {
		http.Error(w, "origin not allowed", http.StatusForbidden)
		return
	}
	remoteIP := connRemoteIP(r)
	if !h.reserveConn(remoteIP) {
		http.Error(w, "too many connections", http.StatusServiceUnavailable)
		return
	}
	conn, err := h.upgrader.Upgrade(w, r, nil)
	if err != nil {
		h.releaseConnReservation(remoteIP)
		return
	}
	h.observeConns()
	p := webx.PrincipalFrom(r.Context())
	connWS := wsHeader(r)
	connCtx, cancel := context.WithCancel(context.Background())
	c := &client{
		hub: h, conn: conn, send: make(chan []byte, sendBuffer), done: make(chan struct{}),
		scopes:  make(map[string]struct{}),
		connCtx: connCtx, cancel: cancel, connectedAt: time.Now(), remoteIP: remoteIP,
	}
	if p != nil {
		c.authenticate(p)

		// connWS is recorded only when the membership/scope check succeeds:
		// the URL query is client input and must never be treated as a
		// verified workspace context by product Authorize callbacks.
		if h.joinWorkspace(c, connWS) {
			c.setConnWorkspace(connWS)
		}
		h.joinUserRoom(c)

		if len(h.Capabilities) > 0 {
			c.sendJSON(wswire.ConnectedFrameType, h.capabilitiesPayload())
		}
	}
	go c.writePump()
	go c.readPump()
}

func (h *Hub) capabilitiesPayload() any {
	if len(h.Capabilities) == 0 {
		return nil
	}
	return map[string]any{"capabilities": h.Capabilities}
}

func wsHeader(r *http.Request) string {

	return r.URL.Query().Get("workspace_id")
}

func (h *Hub) originOK(r *http.Request) bool {
	orig := r.Header.Get("Origin")
	if orig == "" {
		return true
	}
	if sameOrigin(orig, r.Host) {
		return true
	}
	allowed := h.AllowedOrigins
	if len(allowed) > maxOrigins {
		h.originCapOnce.Do(func() {
			if h.Log != nil {
				h.Log.Error("wsx: AllowedOrigins exceeds maxOrigins, extra entries ignored",
					"configured", len(allowed), "effective", maxOrigins)
			}
		})
		allowed = allowed[:maxOrigins]
	}
	if len(allowed) == 0 {
		return false
	}
	for _, a := range allowed {
		if a == "*" || a == orig {
			return true
		}
	}
	return false
}

func sameOrigin(orig, reqHost string) bool {
	u, err := url.Parse(orig)
	if err != nil {
		return false
	}
	defPort := "80"
	if u.Scheme == "https" {
		defPort = "443"
	}
	oHost := strings.ToLower(u.Hostname())
	oPort := u.Port()
	if oPort == "" {
		oPort = defPort
	}
	rHost, rPort, err := net.SplitHostPort(reqHost)
	if err != nil {

		rHost, rPort = strings.ToLower(strings.Trim(reqHost, "[]")), defPort
	} else {
		rHost = strings.ToLower(rHost)
	}
	return oHost == rHost && oPort == rPort
}

func (h *Hub) patPrefix() string {
	if h.PATPrefix == "" {
		return DefaultPATPrefix
	}
	return h.PATPrefix
}

func (h *Hub) handleControl(c *client, raw []byte) {
	// F16: control fields decode from BOTH shapes — the flat form the Go tests
	// speak and the nested {type,payload:{...}} form the JS WsClient's send()
	// encodes. Before this, the JS client's subscribe frames carried empty
	// top-level scope/id and were dropped by IsRegisteredScope("") in total
	// silence — the framework's own client could not subscribe at all.
	in, ok := wswire.DecodeControl(raw)
	if !ok {
		// Unparseable control frame: name the rejection instead of dropping it
		// silently — the sender (or the operator reading the client's console)
		// gets a frame back instead of a dead connection.
		c.sendJSON(wswire.RejectedPrefix+"control", nil)
		return
	}
	switch in.Type {
	case wswire.CtrlAuth:
		if c.isAuthed() {
			// The connection was already authenticated at upgrade (cookie
			// session). Acknowledge anyway: clients that hold a PAT token wait
			// for confirmed:auth before replaying scope subscriptions, and
			// staying silent here would leave them unsubscribed forever.
			c.sendJSON(wswire.ConfirmPrefix+wswire.CtrlAuth, h.capabilitiesPayload())
			return
		}
		now := time.Now()
		if !c.allowAuthAttempt(now) {
			c.sendJSON(wswire.RejectedPrefix+wswire.CtrlAuth, nil)
			c.close()
			return
		}
		failAuth := func() {
			c.sendJSON(wswire.RejectedPrefix+wswire.CtrlAuth, nil)
			if c.noteAuthFailure(now) {
				c.close()
			}
		}
		if h.PATResolve == nil || !strings.HasPrefix(in.Token, h.patPrefix()) {
			failAuth()
			return
		}
		ctx, cancel := c.callCtx()
		p, err := h.PATResolve(ctx, in.Token)
		cancel()
		if err != nil || p == nil {
			failAuth()
			return
		}
		c.authenticate(p)
		h.joinUserRoom(c)
		c.sendJSON(wswire.ConfirmPrefix+wswire.CtrlAuth, h.capabilitiesPayload())
	case wswire.CtrlSubscribe:
		if !c.isAuthed() {
			c.sendJSON(wswire.RejectedPrefix+wswire.CtrlSubscribe, nil)
			return
		}
		rejectSubscribe := func() {
			c.sendJSON(wswire.RejectedPrefix+wswire.CtrlSubscribe, map[string]string{"scope": in.Scope, "id": in.ID})
		}
		switch in.Scope {
		case wswire.ScopeWorkspace:
			key := wswire.ScopeKey(wswire.ScopeWorkspace, in.ID)
			if h.subscribed(c, key) {
				c.sendJSON(wswire.ConfirmPrefix+wswire.CtrlSubscribe, map[string]string{"scope": in.Scope})
				return
			}
			if !validSubscribeID(in.ID) {
				rejectSubscribe()
				return
			}
			if !c.allowSubscribe(time.Now()) {
				rejectSubscribe()
				return
			}
			if h.joinWorkspace(c, in.ID) {
				c.sendJSON(wswire.ConfirmPrefix+wswire.CtrlSubscribe, map[string]string{"scope": in.Scope})
				return
			}
			rejectSubscribe()
		default:

			if !wswire.IsRegisteredScope(in.Scope) {
				return
			}

			if !validSubscribeID(in.ID) {
				rejectSubscribe()
				return
			}

			if h.subscribed(c, wswire.ScopeKey(in.Scope, in.ID)) {
				c.sendJSON(wswire.ConfirmPrefix+wswire.CtrlSubscribe, map[string]string{"scope": in.Scope})
				return
			}

			if !c.allowSubscribe(time.Now()) {
				rejectSubscribe()
				return
			}

			authorize := h.authorizerFor(in.Scope)
			if authorize == nil {
				rejectSubscribe()
				return
			}
			ctx, cancel := c.callCtx()
			allowed := authorize(ctx, c.principalPtr(), c.connWorkspace(), in.Scope, in.ID)
			cancel()
			if !allowed {
				rejectSubscribe()
				return
			}
			if !h.join(c, wswire.ScopeKey(in.Scope, in.ID)) {
				rejectSubscribe()
				return
			}
			c.sendJSON(wswire.ConfirmPrefix+wswire.CtrlSubscribe, map[string]string{"scope": in.Scope})
		}
	case wswire.CtrlUnsub:
		if in.Scope != "" && in.ID != "" {
			h.leave(c, wswire.ScopeKey(in.Scope, in.ID))
		}
	case "ping":
		// Application-level keepalive used by @ploykit/client when protocol
		// pings are unavailable; answer pong instead of a rejected:control.
		c.sendJSON("pong", nil)
	default:
		// F16: unknown control types used to fall through in silence — a
		// protocol mismatch on the sender side was indistinguishable from a
		// working subscription. Reject with the unknown type named.
		c.sendJSON(wswire.RejectedPrefix+"control", map[string]string{"type": in.Type})
	}
}

func validSubscribeID(id string) bool {
	if len(id) == 0 || len(id) > maxSubscribeIDLen {
		return false
	}
	for i := 0; i < len(id); i++ {
		if id[i] < 0x20 || id[i] > 0x7e {
			return false
		}
	}
	return true
}
