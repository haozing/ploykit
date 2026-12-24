package webx

import (
	"compress/gzip"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type unwrapOnlyWriter struct{ http.ResponseWriter }

func (u *unwrapOnlyWriter) Unwrap() http.ResponseWriter { return u.ResponseWriter }

func TestStatusRecorderImplementsFlusher(t *testing.T) {
	rec := httptest.NewRecorder()
	h := AccessLog(slog.Default())(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		f, ok := w.(http.Flusher)
		require.True(t, ok, "statusRecorder must expose http.Flusher for direct assertions")
		f.Flush()
	}))
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	assert.True(t, rec.Flushed, "flush must reach the underlying recorder")
}

func TestStatusRecorderFlushPenetratesUnwrapChain(t *testing.T) {
	rec := httptest.NewRecorder()
	rec2 := &statusRecorder{ResponseWriter: &unwrapOnlyWriter{ResponseWriter: rec}, status: http.StatusOK}
	f, ok := any(rec2).(http.Flusher)
	require.True(t, ok)
	f.Flush()
	assert.True(t, rec.Flushed, "flush must unwrap through a non-Flusher wrapper")
}

func TestGzipFlushPenetratesNestedWrappers(t *testing.T) {
	var logged bool
	wrapped := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(&unwrapOnlyWriter{ResponseWriter: w}, r)
		})
	}
	rec := httptest.NewRecorder()
	// Same nesting direction as production: an outer non-Flusher wrapper →
	// Gzip → Recover (statusRecorder) → handler. The handler receives the
	// statusRecorder; flushing must reach all the way through gzip to the
	// unwrap-only writer and the recorder.
	h := wrapped(Recover(captureLogger(&logged))(Gzip(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, "first")
		f, ok := w.(http.Flusher)
		require.True(t, ok)
		f.Flush()
	}))))
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	h.ServeHTTP(rec, req)
	assert.True(t, rec.Flushed, "gzip Flush must use ResponseController to penetrate non-Flusher wrappers")
	assert.Equal(t, "gzip", rec.Header().Get("Content-Encoding"))
}

func TestGzipFlushBeforeWriteDecidesCompression(t *testing.T) {
	rec := httptest.NewRecorder()
	h := Gzip(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		f, ok := w.(http.Flusher)
		require.True(t, ok)
		f.Flush()
		_, _ = io.WriteString(w, "<html>"+strings.Repeat("x", 1024)+"</html>")
	}))
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	h.ServeHTTP(rec, req)
	assert.Equal(t, "gzip", rec.Header().Get("Content-Encoding"),
		"a Flush before the first Write settles compression from Content-Type")
	zr, err := gzip.NewReader(rec.Body)
	require.NoError(t, err)
	got, err := io.ReadAll(zr)
	require.NoError(t, err)
	assert.True(t, len(got) > 1000)
}

func TestFlushStreamsFirstChunkBeforeHandlerReturns(t *testing.T) {
	for _, withGzip := range []bool{false, true} {
		name := "plain"
		if withGzip {
			name = "gzip"
		}
		t.Run(name, func(t *testing.T) {
			release := make(chan struct{})
			var once sync.Once
			releaseFn := func() { once.Do(func() { close(release) }) }
			t.Cleanup(releaseFn)

			handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/plain; charset=utf-8")
				_, _ = io.WriteString(w, "first-chunk")
				f, ok := w.(http.Flusher)
				if !ok {
					t.Error("response writer is not an http.Flusher")
					return
				}
				f.Flush()
				select {
				case <-release:
				case <-r.Context().Done():
					return
				}
				_, _ = io.WriteString(w, "second-chunk")
			})

			var h http.Handler
			if withGzip {
				h = AccessLog(slog.Default())(Recover(slog.Default())(Gzip(handler)))
			} else {
				h = AccessLog(slog.Default())(Recover(slog.Default())(handler))
			}
			srv := httptest.NewServer(h)
			t.Cleanup(srv.Close)

			client := &http.Client{Timeout: 3 * time.Second}
			req, err := http.NewRequest(http.MethodGet, srv.URL, nil)
			require.NoError(t, err)
			if withGzip {
				req.Header.Set("Accept-Encoding", "gzip")
			}
			resp, err := client.Do(req)
			require.NoError(t, err, "first chunk must flush before the handler returns")
			defer resp.Body.Close()

			var reader io.Reader = resp.Body
			if withGzip {
				zr, err := gzip.NewReader(resp.Body)
				require.NoError(t, err)
				defer zr.Close()
				reader = zr
			}
			first := make([]byte, len("first-chunk"))
			_, err = io.ReadFull(reader, first)
			require.NoError(t, err, "first chunk must arrive while the handler is still blocked")
			assert.Equal(t, "first-chunk", string(first))

			releaseFn()
			rest, err := io.ReadAll(reader)
			require.NoError(t, err)
			assert.Equal(t, "second-chunk", string(rest))
		})
	}
}
