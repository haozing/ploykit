package metrics

import (
	"bufio"
	"net"
	"net/http"
	"path"
	"strings"
	"time"
)

const (
	MetricHTTPRequests = "ploykit_http_requests"

	MetricHTTPDurationSeconds = "ploykit_http_request_duration_seconds"

	labelMethod = "method"
	labelRoute  = "route"

	routeFallback = "other"

	maxRoutes = 512
)

var DefaultDurationBuckets = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10}

// methodLabel maps a request method to a small closed set of HTTP method
// tokens. Go's net/http accepts any RFC 9110 token as a method, so using
// req.Method verbatim lets an anonymous caller mint one label series (and
// one mirror entry / OTel series) per invented method token — a cheap way to
// exhaust the SDK's 2000-series cardinality budget and blind real metrics.
func methodLabel(method string) string {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut,
		http.MethodPatch, http.MethodDelete, http.MethodOptions,
		http.MethodConnect, http.MethodTrace:
		return method
	default:
		return routeFallback
	}
}

// statusWriter captures the response status so the middleware can recognise
// an unmatched 404 (a route that fell through to http.NotFound with no
// req.Pattern) and fold it into the fixed fallback bucket instead of letting
// arbitrary 404 paths consume the route-label budget. It forwards the
// optional interfaces the chain relies on (Flush, Hijack, Push, Unwrap).
type statusWriter struct {
	http.ResponseWriter
	code  int
	wrote bool
}

func (w *statusWriter) WriteHeader(code int) {
	if code >= 200 && !w.wrote {
		w.wrote = true
		w.code = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if !w.wrote {
		w.wrote = true
		w.code = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

func (w *statusWriter) status() int {
	if !w.wrote {
		return http.StatusOK
	}
	return w.code
}

func (w *statusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *statusWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	h, ok := w.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, http.ErrNotSupported
	}
	return h.Hijack()
}

func (w *statusWriter) Push(target string, opts *http.PushOptions) error {
	if p, ok := w.ResponseWriter.(http.Pusher); ok {
		return p.Push(target, opts)
	}
	return http.ErrNotSupported
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (m *Mount) Middleware(next http.Handler) http.Handler {
	if m.reg == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w}
		defer func() {
			// Read req.Pattern after next: when the middleware wraps the mux,
			// ServeMux fills Pattern during dispatch. Reading it before the
			// handler ran saw "" for every request and collapsed route labels
			// to the heuristic path normalizer (which cannot fold alphabetic
			// slugs such as /blog/my-post).
			route := m.routeLabel(req, sw.status())
			attrs := map[string]string{labelMethod: methodLabel(req.Method), labelRoute: route}
			m.reg.IncrAttrs(MetricHTTPRequests, attrs)
			m.reg.ObserveAttrs(MetricHTTPDurationSeconds, time.Since(start).Seconds(), attrs)
		}()
		next.ServeHTTP(sw, req)
	})
}

func (m *Mount) routeLabel(req *http.Request, status int) string {
	if status == http.StatusNotFound && req.Pattern == "" {
		return routeFallback
	}
	route := routeTemplate(req)

	m.seenMu.RLock()
	_, seen := m.seen[route]
	m.seenMu.RUnlock()
	if seen {
		return route
	}

	m.seenMu.Lock()
	defer m.seenMu.Unlock()
	if m.seen == nil {
		m.seen = make(map[string]struct{})
	}
	if _, ok := m.seen[route]; ok || len(m.seen) < maxRoutes {
		m.seen[route] = struct{}{}
		return route
	}
	return routeFallback
}

func routeTemplate(req *http.Request) string {
	if p := req.Pattern; p != "" {
		return p
	}
	return normalizePath(req.URL.Path)
}

func normalizePath(p string) string {
	c := path.Clean("/" + p)
	if c == "/" {
		return "/"
	}
	segs := strings.Split(c[1:], "/")
	for i, s := range segs {
		if looksLikeValue(s) {
			segs[i] = "{id}"
		}
	}
	return "/" + strings.Join(segs, "/")
}

func looksLikeValue(s string) bool {
	if isDigits(s) {
		return true
	}
	if isUUID(s) {
		return true
	}
	if len(s) >= 8 && isHex(s) {
		return true
	}
	return len(s) >= 16 && isAlnum(s) && hasAlpha(s) && hasDigit(s)
}

func isDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != ""
}

func isHex(s string) bool {
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9', r >= 'a' && r <= 'f', r >= 'A' && r <= 'F':
		default:
			return false
		}
	}
	return s != ""
}

func isAlnum(s string) bool {
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9', r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z':
		default:
			return false
		}
	}
	return s != ""
}

func hasAlpha(s string) bool {
	for _, r := range s {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' {
			return true
		}
	}
	return false
}

func hasDigit(s string) bool {
	for _, r := range s {
		if r >= '0' && r <= '9' {
			return true
		}
	}
	return false
}

func isUUID(s string) bool {
	if len(s) == 36 {
		return isHex(s[0:8]) && s[8] == '-' && isHex(s[9:13]) && s[13] == '-' &&
			isHex(s[14:18]) && s[18] == '-' && isHex(s[19:23]) && s[23] == '-' && isHex(s[24:36])
	}
	return len(s) == 32 && isHex(s)
}
