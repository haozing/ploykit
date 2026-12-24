package webx

import (
	"bytes"
	"context"
	"encoding/json"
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

// probeResponseWriter records what the middleware actually sent to the real
// writer and can synchronize the 504 path with the abandoned handler.
type probeResponseWriter struct {
	header        http.Header
	mu            sync.Mutex
	code          int
	body          bytes.Buffer
	onWriteHeader func(code int)
}

func newProbeResponseWriter() *probeResponseWriter {
	return &probeResponseWriter{header: make(http.Header)}
}

func (p *probeResponseWriter) Header() http.Header { return p.header }

func (p *probeResponseWriter) WriteHeader(code int) {
	if p.onWriteHeader != nil {
		p.onWriteHeader(code)
	}
	p.mu.Lock()
	p.code = code
	p.mu.Unlock()
}

func (p *probeResponseWriter) Write(b []byte) (int, error) {
	p.mu.Lock()
	if p.code == 0 {
		p.code = http.StatusOK
	}
	defer p.mu.Unlock()
	return p.body.Write(b)
}

// A late handler header write after the timeout must stay on the timeoutWriter's
// private header map: it must neither appear on the real response nor race
// with the middleware/net/http finishing the 504.
func TestTimeout_LateHandlerHeaderIsolatedFromTimeoutResponse(t *testing.T) {
	probe := newProbeResponseWriter()
	timeoutWritten := make(chan struct{})
	lateHeaderDone := make(chan struct{})
	lateHeaderRan := false

	probe.onWriteHeader = func(code int) {
		if code != http.StatusGatewayTimeout {
			return
		}
		close(timeoutWritten)
		// Hold the real writer inside WriteHeader while the abandoned handler
		// writes its headers, reading the real header map concurrently: on the
		// old shared map this was a concurrent map read/write; on the private
		// map the real response stays untouched.
		for {
			select {
			case <-lateHeaderDone:
				return
			default:
				_ = probe.header.Get("Content-Type")
			}
		}
	}

	h := Timeout(30 * time.Millisecond)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
		<-timeoutWritten
		for i := 0; i < 100; i++ {
			w.Header().Set("X-Handler-Late", "late")
			w.Header().Add("X-Handler-Many", strings.Repeat("x", 64))
		}
		lateHeaderRan = true
		close(lateHeaderDone)
	}))

	done := make(chan struct{})
	go func() {
		h.ServeHTTP(probe, httptest.NewRequest(http.MethodGet, "/", nil))
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("timeout middleware did not return")
	}

	assert.True(t, lateHeaderRan, "handler late header write must have executed")
	assert.Equal(t, http.StatusGatewayTimeout, probe.code)
	assert.Empty(t, probe.header.Get("X-Handler-Late"), "late handler header must not leak onto the real 504 response")
	assert.Empty(t, probe.header.Values("X-Handler-Many"), "late handler headers are isolated in the private map")
	assert.Equal(t, "application/json; charset=utf-8", probe.header.Get("Content-Type"))
	var body ErrorBody
	require.NoError(t, json.Unmarshal(probe.body.Bytes(), &body))
	assert.Equal(t, CodeTimeout, body.Code)
}

func TestTimeout_HeadersCommittedOnSuccess(t *testing.T) {
	t.Run("explicit response keeps outer and handler headers", func(t *testing.T) {
		outer := func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("X-Outer", "1")
				next.ServeHTTP(w, r)
			})
		}
		h := outer(Timeout(time.Second)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("X-Handler", "1")
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte("ok"))
			w.Header().Set("X-After-Write", "ignored")
		})))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		assert.Equal(t, http.StatusCreated, rec.Code)
		assert.Equal(t, "1", rec.Header().Get("X-Outer"))
		assert.Equal(t, "1", rec.Header().Get("X-Handler"))
		assert.Equal(t, "", rec.Header().Get("X-After-Write"),
			"headers set after WriteHeader must not reach the real writer")
		assert.Equal(t, "ok", rec.Body.String())
	})

	t.Run("headers-only handler return still commits headers", func(t *testing.T) {
		outer := func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("X-Outer", "1")
				next.ServeHTTP(w, r)
			})
		}
		h := outer(Timeout(time.Second)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("X-Handler", "1")
		})))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		assert.Equal(t, http.StatusOK, rec.Code)
		assert.Equal(t, "1", rec.Header().Get("X-Outer"))
		assert.Equal(t, "1", rec.Header().Get("X-Handler"))
	})

	t.Run("header-only timeout response is a clean 504", func(t *testing.T) {
		h := Timeout(30 * time.Millisecond)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Length", "999")
			w.Header().Set("X-Handler-Preset", "1")
			<-r.Context().Done()
			time.Sleep(150 * time.Millisecond)
		}))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		assert.Equal(t, http.StatusGatewayTimeout, rec.Code)
		assert.Equal(t, "", rec.Header().Get("Content-Length"))
		assert.Equal(t, "", rec.Header().Get("X-Handler-Preset"))
		var body ErrorBody
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
		assert.Equal(t, CodeTimeout, body.Code)
	})
}

// flushBeforeCommit response writer: check immediate Flush inside Timeout
// commits headers through the guarded FlushError path.
func TestTimeout_FlushCommitsHeaders(t *testing.T) {
	rec := httptest.NewRecorder()
	h := Timeout(time.Second)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Stream", "yes")
		f, ok := w.(http.Flusher)
		require.True(t, ok, "timeoutWriter supports Flush")
		f.Flush()
		_, _ = w.Write([]byte("chunk"))
	}))
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "yes", rec.Header().Get("X-Stream"))
	assert.Equal(t, "chunk", rec.Body.String())
	assert.True(t, rec.Flushed)
}

type chanLogHandler struct {
	records chan slog.Record
}

func (h *chanLogHandler) Enabled(context.Context, slog.Level) bool { return true }
func (h *chanLogHandler) Handle(_ context.Context, r slog.Record) error {
	select {
	case h.records <- r.Clone():
	default:
	}
	return nil
}
func (h *chanLogHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *chanLogHandler) WithGroup(string) slog.Handler      { return h }

func TestTimeout_LatePanicIsLogged(t *testing.T) {
	old := slog.Default()
	hlog := &chanLogHandler{records: make(chan slog.Record, 8)}
	slog.SetDefault(slog.New(hlog))
	defer slog.SetDefault(old)

	h := Timeout(30 * time.Millisecond)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		time.Sleep(220 * time.Millisecond) // past deadline + doneGrace
		panic("late-boom-after-timeout")
	}))
	rec := httptest.NewRecorder()
	require.NotPanics(t, func() {
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	})
	assert.Equal(t, http.StatusGatewayTimeout, rec.Code)

	deadline := time.After(2 * time.Second)
	for {
		select {
		case r := <-hlog.records:
			if strings.Contains(r.Message, "panicked after request timeout") {
				assert.Equal(t, slog.LevelError, r.Level)
				var panicVal string
				r.Attrs(func(a slog.Attr) bool {
					if a.Key == "panic" {
						panicVal = a.Value.String()
						return false
					}
					return true
				})
				assert.Contains(t, panicVal, "late-boom-after-timeout")
				return
			}
		case <-deadline:
			t.Fatal("late handler panic was not logged after the 504")
		}
	}
}
