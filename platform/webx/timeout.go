package webx

import (
	"bufio"
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"time"
)

func Timeout(d time.Duration) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			serveWithTimeout(w, r, next, d)
		})
	}
}

// TimeoutExcept applies d to every path except the given prefixes. A matching
// prefix is FULLY exempt: the request context gets no deadline at all, so the
// handler owns its own time budget entirely (mounting pitfall #5 — exempted
// endpoints need their own statement-level guard). For per-route timeout
// values see Timeouts.
func TimeoutExcept(d time.Duration, exemptPrefixes ...string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			for _, prefix := range exemptPrefixes {
				if strings.HasPrefix(r.URL.Path, prefix) {
					next.ServeHTTP(w, r)
					return
				}
			}
			serveWithTimeout(w, r, next, d)
		})
	}
}

// Timeouts is the multi-tier form of TimeoutExcept: paths are matched against
// the override prefixes with the LONGEST matching prefix winning (so
// "/api": 5s, "/api/plans": 30s, "/api/plans/negotiate": 0 nests correctly),
// and a zero override exempts that prefix entirely — no context deadline, the
// handler manages its own budget (the form TimeoutExcept only expresses by
// nesting two middleware layers, where the outer cap can kill a handler that
// still had its own internal deadline to honor). Paths matching no prefix get
// base. Prefix matching is HasPrefix, same as TimeoutExcept: "/ws" also
// matches "/wsroom". Fails fast (panic) at wiring time on a non-positive base
// (which would instantly 504 every unmatched path) or a negative override
// (zero is the documented exempt value).
func Timeouts(base time.Duration, overrides map[string]time.Duration) func(http.Handler) http.Handler {
	if base <= 0 {
		panic("webx: Timeouts base must be > 0 (use a 0 override to exempt a prefix)")
	}
	// Map iteration order is random; sort prefixes by length descending so the
	// most specific match deterministically wins.
	prefixes := make([]string, 0, len(overrides))
	for p, d := range overrides {
		if d < 0 {
			panic("webx: Timeouts override for " + p + " must be >= 0 (0 = exempt)")
		}
		prefixes = append(prefixes, p)
	}
	sort.Slice(prefixes, func(i, j int) bool { return len(prefixes[i]) > len(prefixes[j]) })
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			for _, p := range prefixes {
				if strings.HasPrefix(r.URL.Path, p) {
					if d := overrides[p]; d > 0 {
						serveWithTimeout(w, r, next, d)
					} else {
						next.ServeHTTP(w, r)
					}
					return
				}
			}
			serveWithTimeout(w, r, next, base)
		})
	}
}

// doneGrace is the slack granted AFTER the deadline fires before the request
// is declared timed out: a handler finishing exactly at the deadline races
// ctx.Done vs done in the select, and the non-blocking re-check used to lose
// that race ~90% of the time (veilgateai issue 7 phenomenon 3: 268/300
// on-time handlers got a 504). Waiting a beat costs nothing — the deadline
// already passed — and turns every "finished within grace" handler into the
// success it is.
const doneGrace = 100 * time.Millisecond

func serveWithTimeout(w http.ResponseWriter, r *http.Request, next http.Handler, d time.Duration) {
	ctx, cancel := context.WithTimeout(r.Context(), d)
	defer cancel()
	r = r.WithContext(ctx)

	tw := newTimeoutWriter(w)
	done := make(chan struct{})
	panicChan := make(chan any, 1)
	go func() {
		defer func() {
			if p := recover(); p != nil {
				// Decide under tw.mu whether the middleware is still listening
				// for this panic (before timeout) or has already abandoned the
				// request. Sending while holding the lock closes the race with
				// the timeout branch setting timedOut and draining panicChan.
				tw.mu.Lock()
				if tw.timedOut {
					tw.mu.Unlock()
					slog.Error("webx: handler panicked after request timeout",
						"panic", p, "stack", string(debug.Stack()))
					return
				}
				panicChan <- p
				tw.mu.Unlock()
			}
		}()
		next.ServeHTTP(tw, r)
		close(done)
	}()

	select {
	case p := <-panicChan:

		panic(p)
	case <-done:
		tw.finish()
	case <-ctx.Done():
		// Grace window (see doneGrace): rescue handlers that completed at
		// (or microseconds after) the deadline before declaring the timeout.
		select {
		case p := <-panicChan:
			panic(p)
		case <-done:
			tw.finish()
			return
		case <-time.After(doneGrace):
		}
		tw.mu.Lock()
		alreadyWrote := tw.wrote
		tw.timedOut = true
		select {
		case p := <-panicChan:
			tw.mu.Unlock()
			panic(p)
		default:
		}
		tw.mu.Unlock()
		if !alreadyWrote {
			// Handler headers never reach the real writer while timed out, so
			// the 504 response is clean by construction. Drop Content-Length
			// defensively in case an outer layer preset one.
			w.Header().Del("Content-Length")
			WriteError(w, http.StatusGatewayTimeout, CodeTimeout, "request timeout", nil)
			return
		}
		// Already wrote part of the response: a normal return would let
		// net/http append the chunked terminator and the client would read the
		// truncated body as a complete, successful response (readErr=nil).
		// Abort the connection with the stdlib sentinel instead, so the client
		// sees an unexpected EOF (Recover re-panics it; net/http closes the
		// connection without a terminator).
		panic(http.ErrAbortHandler)
	}
}

// timeoutWriter wraps the real writer while the handler runs. It owns a
// PRIVATE header map (like net/http.TimeoutHandler): handlers read and write
// only that map, which is copied onto the real writer under the lock when
// the response actually commits (first Write/WriteHeader, or a clean return).
// Without this isolation an abandoned handler calling w.Header().Set after
// net/http or the 504 fallback touched the real header map produced a fatal,
// unrecoverable "concurrent map writes" crash. Write and WriteHeader stop
// touching the real writer once timedOut is set, so the abandoned handler
// goroutine cannot interleave its bytes with the 504 (or with whatever the
// next middleware wrote). The escape hatches that would STILL reach the real
// writer unsynchronized are closed the same way:
//
//   - Unwrap returns nil after timeout. http.ResponseController discovers
//     Flush / extensions by walking the Unwrap chain; with nil returned, its
//     calls fail with "does not implement" instead of flushing the REAL
//     writer concurrently with net/http's finishRequest flush — the data
//     race stdlib TimeoutHandler avoids by never handing out its writer
//     (veilgateai issue 7 phenomenon 1: an abandoned handler flushed the
//     real writer 6 times after the middleware had returned).
//   - Hijack refuses after timeout (checked and executed under the lock).
//   - Flush is guarded by the same lock, commits buffered headers on the
//     first call, and becomes a no-op after timeout.
type timeoutWriter struct {
	w         http.ResponseWriter
	mu        sync.Mutex
	header    http.Header
	committed bool
	wrote     bool
	timedOut  bool
}

func newTimeoutWriter(w http.ResponseWriter) *timeoutWriter {
	h := w.Header().Clone()
	if h == nil {
		h = make(http.Header)
	}
	return &timeoutWriter{w: w, header: h}
}

// Header returns the private header map. The handler goroutine is its only
// writer while alive; after timeout nobody reads it, so late handler writes
// cannot race with the 504 path (which only touches the real writer).
func (t *timeoutWriter) Header() http.Header { return t.header }

// copyHeaderLocked replaces the real writer's headers with the private map.
// Called with t.mu held, before the real writer commits its status.
func (t *timeoutWriter) copyHeaderLocked() {
	dst := t.w.Header()
	for k := range dst {
		delete(dst, k)
	}
	for k, vv := range t.header {
		dst[k] = vv
	}
}

// finish commits headers for a handler that returned without writing anything
// (net/http would otherwise emit 200 with its headers; the private map has to
// be copied over before that happens).
func (t *timeoutWriter) finish() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.timedOut || t.committed {
		return
	}
	t.copyHeaderLocked()
	t.committed = true
}

func (t *timeoutWriter) WriteHeader(code int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.timedOut || t.committed {
		return
	}
	// Informational 1xx responses (except 101 Switching Protocols, which is a
	// terminal upgrade) are written immediately and do NOT commit the final
	// response: the handler may still set headers and write the final status.
	// Forward the current header snapshot for the 1xx, then keep the private
	// map open so later mutations reach the final commit.
	if code >= 100 && code <= 199 && code != http.StatusSwitchingProtocols {
		t.copyHeaderLocked()
		t.w.WriteHeader(code)
		return
	}
	t.copyHeaderLocked()
	t.committed = true
	t.wrote = true
	t.w.WriteHeader(code)
}

func (t *timeoutWriter) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.timedOut {
		return 0, http.ErrHandlerTimeout
	}
	if !t.committed {
		// Copy headers but let the real writer's Write perform the implicit
		// WriteHeader(200) so net/http still sniffs Content-Type from the body.
		t.copyHeaderLocked()
		t.committed = true
		t.wrote = true
	}
	return t.w.Write(p)
}

func (t *timeoutWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.timedOut {
		return nil, nil, errors.New("webx: request timed out; the connection is no longer the handler's to hijack")
	}
	h, ok := t.w.(http.Hijacker)
	if !ok {
		return nil, nil, errors.New("webx: underlying ResponseWriter does not implement http.Hijacker")
	}
	conn, rw, err := h.Hijack()
	if err == nil {
		t.wrote = true
	}
	return conn, rw, err
}

// Flush commits the private headers (if not yet committed) and flushes the
// real writer. The lock serializes it with the timeout branch so an abandoned
// handler cannot flush the real writer after the 504 has been written.
func (t *timeoutWriter) Flush() { _ = t.FlushError() }

// FlushError is the http.ResponseController form of Flush: it reports an error
// once the request has timed out instead of silently dropping the flush.
func (t *timeoutWriter) FlushError() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.timedOut {
		return http.ErrHandlerTimeout
	}
	if !t.committed {
		t.copyHeaderLocked()
		t.committed = true
		t.wrote = true
		t.w.WriteHeader(http.StatusOK)
	}
	return http.NewResponseController(t.w).Flush()
}

// Unwrap exposes the real writer to http.ResponseController while the request
// is alive (Flush, EnableFullDuplex, …), and hides it after timeout — see the
// timeoutWriter doc comment for why returning nil there is the point.
func (t *timeoutWriter) Unwrap() http.ResponseWriter {
	t.mu.Lock()
	timedOut := t.timedOut
	t.mu.Unlock()
	if timedOut {
		return nil
	}
	return t.w
}
