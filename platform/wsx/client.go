package wsx

import (
	"context"
	"encoding/json"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"

	"github.com/haozing/ploykit/platform/webx"
	"github.com/haozing/ploykit/platform/wswire"
)

const (
	// callbackTimeout bounds each WorkspaceMember / PATResolve / Authorize
	// callback so a stalled database cannot pin a connection goroutine and its
	// pool connection indefinitely.
	callbackTimeout = 5 * time.Second

	// revalidatePeriod is the default interval for Hub.Revalidate checks.
	revalidatePeriod = 25 * time.Second

	// authFailureLimit/authFailureWindow bound failed first-frame PAT auth
	// attempts per unauthenticated connection. Each attempt hits the PAT store
	// (an UPDATE), so the 30s auth grace alone allowed a fast write-amplifying
	// loop; after the limit the connection is closed.
	authFailureLimit  = 5
	authFailureWindow = 30 * time.Second
)

type client struct {
	hub  *Hub
	conn *websocket.Conn
	send chan []byte
	done chan struct{}

	// stateMu guards principal/authed/connWS: readPump writes them while
	// writePump (revalidation) and CloseMatching read them.
	stateMu   sync.RWMutex
	principal *webx.Principal
	authed    bool
	connWS    string

	connCtx     context.Context
	cancel      context.CancelFunc
	connectedAt time.Time
	remoteIP    string

	scopes map[string]struct{} // guarded by hub.mu

	dedupMu    sync.Mutex
	dedup      map[string]struct{}
	dedupOrder []string
	dropped    atomic.Bool
	evicted    atomic.Bool

	subMu    sync.Mutex
	subCount int
	subReset time.Time

	authMu    sync.Mutex
	authFails int
	authReset time.Time
}

func (c *client) principalPtr() *webx.Principal {
	c.stateMu.RLock()
	defer c.stateMu.RUnlock()
	return c.principal
}

func (c *client) isAuthed() bool {
	c.stateMu.RLock()
	defer c.stateMu.RUnlock()
	return c.authed
}

func (c *client) authenticate(p *webx.Principal) {
	c.stateMu.Lock()
	c.principal = p
	c.authed = p != nil
	c.stateMu.Unlock()
	c.authMu.Lock()
	c.authFails = 0
	c.authMu.Unlock()
}

func (c *client) connWorkspace() string {
	c.stateMu.RLock()
	defer c.stateMu.RUnlock()
	return c.connWS
}

func (c *client) setConnWorkspace(ws string) {
	c.stateMu.Lock()
	c.connWS = ws
	c.stateMu.Unlock()
}

// callCtx returns a bounded context tied to the connection lifetime. All
// WorkspaceMember/PATResolve/Authorize callbacks use it so a closed connection
// cancels in-flight lookups and a stalled call cannot hang forever.
func (c *client) callCtx() (context.Context, context.CancelFunc) {
	base := c.connCtx
	if base == nil {
		base = context.Background()
	}
	return context.WithTimeout(base, callbackTimeout)
}

func (c *client) deliver(eventID string, data []byte) {
	if c.dropped.Load() {
		return
	}
	if eventID != "" {
		c.dedupMu.Lock()
		if c.dedup == nil {
			c.dedup = make(map[string]struct{}, dedupDepth)
		}
		if _, seen := c.dedup[eventID]; seen {
			c.dedupMu.Unlock()
			return
		}
		c.dedup[eventID] = struct{}{}
		c.dedupOrder = append(c.dedupOrder, eventID)
		if len(c.dedupOrder) > dedupDepth {
			oldest := c.dedupOrder[0]
			c.dedupOrder = c.dedupOrder[1:]
			delete(c.dedup, oldest)
		}
		c.dedupMu.Unlock()
	}
	select {
	case c.send <- data:
	default:

		if c.hub.Metrics != nil && c.evicted.CompareAndSwap(false, true) {
			c.hub.Metrics.Incr("ws_evictions")
		}
		c.close()
	}
}

func (c *client) sendJSON(frameType string, payload any) {
	if c.dropped.Load() {
		return
	}
	frame := wswire.Frame{Type: frameType}
	if payload != nil {
		p, err := json.Marshal(payload)
		if err != nil {
			c.hub.warn("wsx: marshal frame payload failed", "type", frameType, "err", err)
			return
		}
		frame.Payload = p
	}
	data, err := json.Marshal(frame)
	if err != nil {
		c.hub.warn("wsx: marshal frame failed", "type", frameType, "err", err)
		return
	}
	select {
	case c.send <- data:
	default:
	}
}

func (c *client) close() {
	_ = c.conn.WriteControl(websocket.CloseMessage,
		websocket.FormatCloseMessage(websocket.ClosePolicyViolation, "slow consumer"), time.Now().Add(writeWait))
	_ = c.conn.Close()
	c.hub.drop(c)
}

func (c *client) allowSubscribe(now time.Time) bool {
	c.subMu.Lock()
	defer c.subMu.Unlock()
	if c.subReset.IsZero() || now.Sub(c.subReset) >= subscribeRateWindow {
		c.subReset = now
		c.subCount = 0
	}
	if c.subCount >= subscribeRateLimit {
		return false
	}
	c.subCount++
	return true
}

// allowAuthAttempt reports whether the connection may try another PAT auth
// frame within the current failure window.
func (c *client) allowAuthAttempt(now time.Time) bool {
	c.authMu.Lock()
	defer c.authMu.Unlock()
	if c.authReset.IsZero() || now.Sub(c.authReset) >= authFailureWindow {
		c.authReset = now
		c.authFails = 0
	}
	return c.authFails < authFailureLimit
}

// noteAuthFailure records one failed auth attempt and reports whether the
// failure limit has been reached (caller should close the connection).
func (c *client) noteAuthFailure(now time.Time) bool {
	c.authMu.Lock()
	defer c.authMu.Unlock()
	if c.authReset.IsZero() || now.Sub(c.authReset) >= authFailureWindow {
		c.authReset = now
		c.authFails = 0
	}
	c.authFails++
	return c.authFails >= authFailureLimit
}

func (c *client) withinMaxAge(now time.Time) bool {
	if c.hub.MaxConnAge <= 0 {
		return true
	}
	return now.Sub(c.connectedAt) <= c.hub.MaxConnAge
}

// checkAlive applies the connection max age and the optional Revalidate hook.
func (c *client) checkAlive() bool {
	now := time.Now()
	if !c.withinMaxAge(now) {
		return false
	}
	reval := c.hub.Revalidate
	p := c.principalPtr()
	if reval == nil || p == nil {
		return true
	}
	ctx, cancel := c.callCtx()
	defer cancel()
	return reval(ctx, p)
}

func (c *client) writePump() {
	ticker := time.NewTicker(pingPeriod)
	defer ticker.Stop()
	defer func() {
		_ = c.conn.Close()
		c.hub.drop(c)
	}()

	var liveTicker *time.Ticker
	var liveC <-chan time.Time
	if c.hub.Revalidate != nil || c.hub.MaxConnAge > 0 {
		interval := c.hub.RevalidateInterval
		if interval <= 0 {
			interval = revalidatePeriod
		}
		if c.hub.MaxConnAge > 0 && c.hub.MaxConnAge < interval {
			interval = c.hub.MaxConnAge
		}
		liveTicker = time.NewTicker(interval)
		defer liveTicker.Stop()
		liveC = liveTicker.C
	}
	for {
		select {
		case <-c.done:
			return
		case data, ok := <-c.send:
			if !ok {
				return
			}
			_ = c.conn.SetWriteDeadline(time.Now().Add(writeWait))
			if err := c.conn.WriteMessage(websocket.TextMessage, data); err != nil {
				return
			}
		case <-liveC:
			if !c.checkAlive() {
				return
			}
		case <-ticker.C:
			if !c.checkAlive() {
				return
			}
			_ = c.conn.SetWriteDeadline(time.Now().Add(writeWait))
			if err := c.conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		}
	}
}

func (c *client) readPump() {
	defer func() {
		_ = c.conn.Close()
		c.hub.drop(c)
	}()
	c.conn.SetReadLimit(readLimit)
	_ = c.conn.SetReadDeadline(time.Now().Add(pongWait))
	c.conn.SetPongHandler(func(string) error {

		if !c.isAuthed() {
			return nil
		}
		return c.conn.SetReadDeadline(time.Now().Add(pongWait))
	})
	if !c.isAuthed() {

		_ = c.conn.SetReadDeadline(time.Now().Add(authGrace))
	}
	for {
		mt, data, err := c.conn.ReadMessage()
		if err != nil {
			return
		}
		if mt != websocket.TextMessage {
			continue
		}
		c.hub.handleControl(c, data)
		if c.isAuthed() {
			_ = c.conn.SetReadDeadline(time.Now().Add(pongWait))
		}
	}
}
