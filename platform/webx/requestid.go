package webx

import (
	"context"
	"net/http"

	"github.com/haozing/ploykit/platform/ids"
)

const HeaderRequestID = "X-Request-Id"

type requestIDKey struct{}

func RequestIDFromCtx(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey{}).(string)
	return id
}

func withRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, requestIDKey{}, id)
}

// RequestIDMiddleware propagates an inbound X-Request-Id when it is a bounded,
// visible-ASCII token (1..128 bytes of 0x21..0x7E, excluding quote and
// backslash); otherwise it mints a fresh UUIDv7. The value is echoed in the
// response, stored in ctx, and consumed by access/error logs and audit
// correlation — accepting an unbounded header verbatim amplified every log
// line and could spoof another request's correlation id.
func RequestIDMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get(HeaderRequestID)
		if !validRequestID(id) {
			id = ids.NewV7().String()
		}
		w.Header().Set(HeaderRequestID, id)
		next.ServeHTTP(w, r.WithContext(withRequestID(r.Context(), id)))
	})
}

func validRequestID(id string) bool {
	if len(id) == 0 || len(id) > 128 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if c < 0x21 || c > 0x7e || c == '"' || c == '\\' {
			return false
		}
	}
	return true
}
