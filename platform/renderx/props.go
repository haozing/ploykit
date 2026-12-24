package renderx

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
)

// PropsHandlerDeps wires a PropsHandler. Routes is the SSR route projection
// (the same slice passed to Handler); Registry defaults to the package-level
// default registry, which is where RegisterLoader writes.
type PropsHandlerDeps struct {
	Routes   []RouteSpec
	Registry *Registry
	// Warn is called on loader failures (never on the expected 204 paths).
	Warn func(format string, args ...any)
}

type propsResponse struct {
	PageID string          `json:"pageId"`
	Props  json.RawMessage `json:"props"`
}

// maxPropsPathLen bounds the client-supplied path (defense in depth: the value
// only ever reaches the in-process route matcher, but an unbounded query
// string should not reach a regex-ish matcher at all).
const maxPropsPathLen = 2048

// PropsHandler serves Loader props for client-side (SPA) navigation:
//
//	GET /__renderx/props?path=/templates/room_shell_A
//	→ 200 {"pageId":"template-landing-page","props":{...}}
//
// This is the server half of @ploykit/runtime/router-tanstack's
// `loadProps`/`createPropsLoader` (props-on-navigation): the initial page gets
// its props from the SSR props script, every later navigation asks here.
//
// Status semantics (the client treats 204/404 as "no props" and retries other
// non-2xx responses on a later navigation):
//   - 204 No Content — the path matches no static route, or the route has no
//     Loader; the page renders its own empty/not-found state.
//   - 400 Bad Request — the path query parameter is missing, not absolute
//     (must start with "/") or longer than 2048 bytes.
//   - 404 Not Found — the Loader returned ErrPageNotFound (unknown slug).
//   - 405 Method Not Allowed — any method other than GET.
//   - 500 — the Loader raised a real error; Warn carries the detail.
//
// Cache-Control: no-store is set on every response (including 204/404/405/500):
// 204 and 404 are heuristically cacheable by RFC 9111, and a cached 404 for an
// unpublished slug would keep SPA navigation broken after the content ships.
//
// Security boundary: this endpoint runs the SAME Loaders that render the page,
// so mount it wherever the pages themselves are reachable (public marketing
// pages: route-level). Do not expose Loaders that read per-tenant data to
// unauthenticated callers — that would be an authorization change, not a
// rendering one. Responses are no-store: props are derived from live data.
func PropsHandler(deps PropsHandlerDeps) http.Handler {
	reg := deps.Registry
	if reg == nil {
		reg = defaultRegistry.Load()
	}
	warn := deps.Warn
	if warn == nil {
		warn = func(string, ...any) {}
	}
	statics := staticRoutes(deps.Routes)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		path := r.URL.Query().Get("path")
		if path == "" || !strings.HasPrefix(path, "/") || len(path) > maxPropsPathLen {
			http.Error(w, "path query parameter must be an absolute path (max 2048 bytes)", http.StatusBadRequest)
			return
		}
		rt, params, ok := matchStatic(statics, path)
		if !ok {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if _, err := reg.LookupLoader(rt.Path); err != nil {
			if errors.Is(err, ErrPatternNotFound) {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			warn("renderx: props route loader lookup failed (%s): %v", rt.Path, err)
			http.Error(w, "props lookup failed", http.StatusInternalServerError)
			return
		}
		raw, err := propsForRoute(r.Context(), reg, rt.Path, params)
		if err != nil {
			if errors.Is(err, ErrPageNotFound) {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			warn("renderx: props route load failed (%s): %v", path, err)
			http.Error(w, "props load failed", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(propsResponse{PageID: rt.PageID, Props: raw})
	})
}
