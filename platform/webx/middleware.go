package webx

import (
	"bufio"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"runtime/debug"
	"sync/atomic"
	"time"
)

// Recover converts handler panics into a logged 500. http.ErrAbortHandler is
// deliberately re-panicked, NOT swallowed: it is the standard-library
// sentinel a handler (or this framework's timeout layer) panics with to cut
// a stream short, and net/http terminates the chunked response with it so
// the CLIENT sees an unexpected EOF. Recovering it instead would let net/http
// append the chunked terminator — the client then reads the truncated stream
// as a complete response (veilgateai issue 7: measured, same truncated
// stream reads as unexpected EOF under stdlib and as readErr=nil under
// webx.Recover).
//
// A panic AFTER anything has been written follows the same rule: the status
// line and bytes are already on the wire (a 500 cannot replace them), so the
// recovered panic is logged with its stack and the request is aborted with
// http.ErrAbortHandler. Returning normally there would make net/http append
// the chunked terminator and hand the client a truncated body that reads as
// a complete response. Only a panic before any write becomes a clean 500.
func Recover(log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
			defer func() {
				if p := recover(); p != nil {
					if p == http.ErrAbortHandler {
						panic(p)
					}
					log.Error("panic recovered", "path", r.URL.Path, "panic", p,
						"stack", string(debug.Stack()))
					if rec.wrote.Load() {
						panic(http.ErrAbortHandler)
					}
					WriteError(w, http.StatusInternalServerError, "E_INTERNAL", "internal error", nil)
				}
			}()
			next.ServeHTTP(rec, r)
		})
	}
}

type statusRecorder struct {
	http.ResponseWriter
	status int
	wrote  atomic.Bool
}

func (r *statusRecorder) WriteHeader(code int) {
	r.wrote.Store(true)
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Write(p []byte) (int, error) {
	r.wrote.Store(true)
	return r.ResponseWriter.Write(p)
}

func (r *statusRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	h, ok := r.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, errors.New("webx: underlying ResponseWriter does not implement http.Hijacker")
	}
	return h.Hijack()
}

func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// Flush preserves streaming through the recorder: http.ResponseController
// walks the Unwrap chain (so nested recorders/timeout wrappers work), and a
// successful flush commits the headers, which marks the response as written.
func (r *statusRecorder) Flush() {
	if err := http.NewResponseController(r.ResponseWriter).Flush(); err == nil {
		r.wrote.Store(true)
	}
}

func AccessLog(log *slog.Logger, trustedProxies ...*net.IPNet) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
			next.ServeHTTP(rec, r)
			level := slog.LevelInfo
			switch {
			case rec.status >= 500:
				level = slog.LevelError
			case rec.status >= 400:
				level = slog.LevelWarn
			}

			user := ""
			if cell := principalCellFrom(r.Context()); cell != nil {
				if p := cell.Get(); p != nil {
					user = p.UserID
				}
			} else if p := PrincipalFrom(r.Context()); p != nil {
				user = p.UserID
			}
			clientPlatform, clientVersion, clientOS := ClientMetadataFrom(r.Context())

			log.Log(r.Context(), level, "http",
				"method", r.Method, "path", r.URL.Path, "status", rec.status,
				"ms", time.Since(start).Milliseconds(), "ip", ClientIP(r, trustedProxies...), "user_id", user,
				"request_id", RequestIDFromCtx(r.Context()),
				"client_platform", clientPlatform, "client_version", clientVersion, "client_os", clientOS)
		})
	}
}

func SecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		next.ServeHTTP(w, r)
	})
}
