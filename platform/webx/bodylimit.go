package webx

import (
	"net/http"
	"sort"
	"strings"
)

func BodyLimit(n int64) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Body != nil && n > 0 {
				r.Body = http.MaxBytesReader(w, r.Body, n)
			}
			next.ServeHTTP(w, r)
		})
	}
}

// BodyLimitByPrefix applies ONE http.MaxBytesReader per request whose limit
// is chosen by the longest matching prefix in overrides, falling back to
// defaultLimit. It is the safe replacement for raising a limit through
// BodyLimitExcept: an exempted route that also parses multipart with
// ParseMultipartForm (maxMemory is a memory threshold, not a total cap) has
// no byte ceiling at all and streams unbounded data to the OS temp directory.
// Empty prefixes and non-positive limits in overrides are ignored.
func BodyLimitByPrefix(defaultLimit int64, overrides map[string]int64) func(http.Handler) http.Handler {
	type rule struct {
		prefix string
		limit  int64
	}
	rules := make([]rule, 0, len(overrides))
	for p, n := range overrides {
		if p == "" || n <= 0 {
			continue
		}
		rules = append(rules, rule{prefix: p, limit: n})
	}
	sort.Slice(rules, func(i, j int) bool { return len(rules[i].prefix) > len(rules[j].prefix) })
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			limit := defaultLimit
			for _, ru := range rules {
				if strings.HasPrefix(r.URL.Path, ru.prefix) {
					limit = ru.limit
					break
				}
			}
			if r.Body != nil && limit > 0 {
				r.Body = http.MaxBytesReader(w, r.Body, limit)
			}
			next.ServeHTTP(w, r)
		})
	}
}

// BodyLimitExcept is the legacy prefix-exemption variant (storage-walk #11):
// exempt prefixes BYPASS the limit reader entirely instead of getting a
// second, larger MaxBytesReader layered on top. Layering two MaxBytesReaders
// nests the constraints — the effective limit is the MINIMUM, so the common
// product wiring of pathGate(BodyLimit(6MB), "/api/upload/") over a global
// 1MB BodyLimit silently kept 1MB in charge (field-report verified).
//
// Deprecated: bypassing the limit removes the only transport-level byte
// ceiling; prefer BodyLimitByPrefix. Empty prefixes are ignored (a "" prefix
// used to match every path and exempt the whole app).
//
// Pairing rule (#12): a prefix whose body limit you raise almost always also
// needs TimeoutExcept — reading a large (possibly slow) body consumes the
// request-timeout budget, and a 5s global timeout bisects slow uploads no
// matter how generous the body limit is.
func BodyLimitExcept(n int64, exemptPrefixes ...string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			for _, p := range exemptPrefixes {
				if p != "" && strings.HasPrefix(r.URL.Path, p) {
					next.ServeHTTP(w, r)
					return
				}
			}
			if r.Body != nil && n > 0 {
				r.Body = http.MaxBytesReader(w, r.Body, n)
			}
			next.ServeHTTP(w, r)
		})
	}
}
