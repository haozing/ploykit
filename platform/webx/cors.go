package webx

import (
	"net/http"
	"net/url"
	"strings"
)

// ParseOrigins parses a comma-separated origin allowlist (typically
// FRONTEND_ORIGINS). Entries are trimmed, trailing slashes are dropped and
// scheme/host are lowercased so a hand-entered value like
// "https://app.example.com/" still matches the browser's normalized
// "Origin: https://app.example.com".
func ParseOrigins(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var out []string
	for _, p := range strings.Split(raw, ",") {
		if p = normalizeOriginEntry(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func normalizeOriginEntry(raw string) string {
	p := strings.TrimSpace(raw)
	if p == "" || p == "*" {
		return p
	}
	p = strings.TrimRight(p, "/")
	if u, err := url.Parse(p); err == nil && u.Scheme != "" && u.Host != "" {
		u.Scheme = strings.ToLower(u.Scheme)
		u.Host = strings.ToLower(u.Host)
		return u.String()
	}
	return p
}

// CORS returns a permissive-by-request CORS middleware for the allowlist.
//
// WARNING: allowCredentials=true with "*" in allowedOrigins reflects every
// request Origin and echoes Access-Control-Allow-Credentials: true along with
// the requested methods/headers — effectively trusting any website to read
// credentialed responses. Use an explicit origin list (ParseOrigins) whenever
// cookies or other credentials are involved, and keep "*" for credential-free
// public APIs only.
func CORS(allowedOrigins []string, allowCredentials bool) func(http.Handler) http.Handler {
	wildcard := false
	set := make(map[string]bool, len(allowedOrigins))
	for _, o := range allowedOrigins {
		o = normalizeOriginEntry(o)
		if o == "*" {
			wildcard = true
			continue
		}
		set[o] = true
	}
	return func(next http.Handler) http.Handler {
		if len(allowedOrigins) == 0 {
			return next
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			origin := normalizeOriginEntry(r.Header.Get("Origin"))
			allowed := origin != "" && (wildcard || set[origin])
			preflight := r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != ""
			if !allowed {
				addVaryHeader(w.Header(), "Origin")
				if preflight {
					w.WriteHeader(http.StatusNoContent)
					return
				}
				next.ServeHTTP(w, r)
				return
			}
			h := w.Header()
			addVaryHeader(h, "Origin")

			h.Set("Access-Control-Expose-Headers", HeaderRequestID)
			if wildcard && !allowCredentials {
				h.Set("Access-Control-Allow-Origin", "*")
			} else {
				h.Set("Access-Control-Allow-Origin", origin)
			}
			if allowCredentials {
				h.Set("Access-Control-Allow-Credentials", "true")
			}
			if preflight {
				addVaryHeader(h, "Access-Control-Request-Method")
				addVaryHeader(h, "Access-Control-Request-Headers")
				if m := r.Header.Get("Access-Control-Request-Method"); m != "" {
					h.Set("Access-Control-Allow-Methods", m)
				}
				if hdrs := r.Header.Get("Access-Control-Request-Headers"); hdrs != "" {
					h.Set("Access-Control-Allow-Headers", hdrs)
				}
				h.Set("Access-Control-Max-Age", "600")
				w.WriteHeader(http.StatusNoContent)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func addVaryHeader(h http.Header, token string) {
	if !hasVaryToken(h, token) {
		h.Add("Vary", token)
	}
}
