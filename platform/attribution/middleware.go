package attribution

import (
	"log/slog"
	"net/http"
	"strings"
)

// Capture returns a document-response middleware that records the first
// attributable landing. On GET/HEAD requests without a valid first-touch
// cookie it parses the whitelisted query fields and Referer host; if a
// document response is produced (2xx/3xx HTML or redirect), it writes the
// first-touch cookie once and replaces Cache-Control with a private policy so
// shared caches never store or replay a response carrying Set-Cookie. Requests
// that already carry a valid cookie are passed through untouched (never
// overwritten) and the existing touch is attached to the request context.
//
// Mount it around the document handler (renderx/FrontendHandler), not around
// API routes. Pair it with RequestContext on /auth/ so registration/login
// hooks can read the cookie from the context. Without a signing key Capture
// is a pass-through: no cookie is ever emitted (fail closed).
func Capture(cfg Config) func(http.Handler) http.Handler {
	cfg = cfg.normalized()
	if len(cfg.SignKey) == 0 {
		return func(next http.Handler) http.Handler { return next }
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				next.ServeHTTP(w, r)
				return
			}
			if existing, ok := ReadCookieWithConfig(r, cfg); ok {
				next.ServeHTTP(w, r.WithContext(WithFirstTouch(r.Context(), existing)))
				return
			}
			touch, ok := ParseRequest(r, cfg.now())
			if !ok {
				next.ServeHTTP(w, r)
				return
			}
			ctx := WithFirstTouch(r.Context(), touch)
			cw := &captureWriter{
				ResponseWriter: w,
				cfg:            cfg,
				touch:          touch,
				secure:         cfg.Secure || isHTTPS(r),
			}
			next.ServeHTTP(cw, r.WithContext(ctx))
			cw.finish()
		})
	}
}

func isHTTPS(r *http.Request) bool {
	if r == nil {
		return false
	}
	if r.TLS != nil {
		return true
	}
	return r.URL != nil && strings.EqualFold(r.URL.Scheme, "https")
}

// captureWriter decides whether a first-touch cookie may be emitted once the
// downstream status and Content-Type are known. It mirrors the status-aware
// response writers in platform/webx (HTMLNoCache, CachePrefix).
type captureWriter struct {
	http.ResponseWriter
	cfg      Config
	touch    FirstTouch
	secure   bool
	wrote    bool
	deferred bool
	code     int
}

func (w *captureWriter) WriteHeader(code int) {
	if w.wrote {
		w.ResponseWriter.WriteHeader(code)
		return
	}
	if w.deferred {
		return
	}
	// A 200 with no declared Content-Type may still turn out to be JSON or an
	// asset; wait for the first Write so the type can be sniffed like net/http
	// would do. HTML handlers declare the header before WriteHeader.
	if code == http.StatusOK && w.Header().Get("Content-Type") == "" {
		w.deferred = true
		w.code = code
		return
	}
	w.emit(code)
}

func (w *captureWriter) Write(b []byte) (int, error) {
	if w.deferred {
		code := w.code
		w.deferred = false
		w.code = 0
		if w.Header().Get("Content-Type") == "" && len(b) > 0 {
			w.Header().Set("Content-Type", http.DetectContentType(b))
		}
		w.emit(code)
	} else if !w.wrote {
		if w.Header().Get("Content-Type") == "" && len(b) > 0 {
			w.Header().Set("Content-Type", http.DetectContentType(b))
		}
		w.emit(http.StatusOK)
	}
	return w.ResponseWriter.Write(b)
}

func (w *captureWriter) emit(code int) {
	if w.wrote {
		return
	}
	w.wrote = true
	if w.shouldAttach(code) {
		if err := writeCookie(w.ResponseWriter, w.touch, w.cfg, w.secure); err == nil {
			if w.cfg.PrivateCacheControl != "" {
				w.Header().Set("Cache-Control", w.cfg.PrivateCacheControl)
			}
			appendVary(w.Header(), "Cookie")
		} else {
			// Never fail silently: an encoding/size failure means attribution
			// is dropped for this visitor. The error carries no query text.
			slog.Warn("attribution: first-touch cookie not set", "err", err)
		}
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *captureWriter) shouldAttach(code int) bool {
	if code < 200 || code >= 400 || code == http.StatusNotModified {
		return false
	}
	if code >= 300 {
		// Redirects (for example trailing-slash canonicalization) may carry
		// the first-touch cookie; there is no HTML Content-Type to inspect.
		return true
	}
	ct := strings.ToLower(strings.TrimSpace(w.Header().Get("Content-Type")))
	if i := strings.IndexByte(ct, ';'); i >= 0 {
		ct = strings.TrimSpace(ct[:i])
	}
	return ct == "text/html" || ct == "application/xhtml+xml"
}

// finish applies the decision for handlers that return without writing a
// status or body (net/http treats that as an implicit 200).
func (w *captureWriter) finish() {
	if w.wrote {
		return
	}
	if w.deferred {
		code := w.code
		w.deferred = false
		w.code = 0
		w.emit(code)
		return
	}
	w.emit(http.StatusOK)
}

// Flush preserves streaming support for any document handler that uses it.
func (w *captureWriter) Flush() {
	if !w.wrote {
		if w.deferred {
			code := w.code
			w.deferred = false
			w.code = 0
			w.emit(code)
		} else {
			w.emit(http.StatusOK)
		}
	}
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// appendVary adds a token to the Vary header without duplicating an existing
// case-insensitive match.
func appendVary(h http.Header, token string) {
	for _, value := range h.Values("Vary") {
		for _, part := range strings.Split(value, ",") {
			if strings.EqualFold(strings.TrimSpace(part), token) {
				return
			}
		}
	}
	h.Add("Vary", token)
}

// Unwrap keeps http.ResponseController working through this layer.
func (w *captureWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
