package webx

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// veilgateai issue 7 regression battery.

// The grace window must rescue a handler that finishes exactly at the
// deadline: the deadline race used to 504 it ~90% of the time (268/300 in
// the field report) because ctx.Done and done become ready in the same
// instant and the non-blocking re-check lost.
func TestTimeout_HandlerFinishingAtDeadlineIsNot504(t *testing.T) {
	const d = 60 * time.Millisecond
	h := Timeout(d)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(d) // return exactly when the deadline fires
		w.WriteHeader(http.StatusOK)
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	assert.Equal(t, http.StatusOK, rec.Code,
		"an on-time handler must not be 504'd by the deadline race")
}

// After the timeout fires, the abandoned handler goroutine must not be able
// to reach the real writer: Unwrap hides it (ResponseController calls then
// fail instead of racing net/http's own flush), and Hijack refuses.
func TestTimeout_UnwrapAndHijackSealedAfterTimeout(t *testing.T) {
	unwrapped := make(chan http.ResponseWriter, 1)
	hijackErr := make(chan error, 1)
	h := Timeout(30 * time.Millisecond)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Outlive deadline + grace (30ms + 100ms) so timedOut is already set
		// when the abandoned goroutine pokes at the escape hatches.
		time.Sleep(250 * time.Millisecond)
		tw, ok := w.(*timeoutWriter)
		require.True(t, ok, "handler runs under the timeout wrapper")
		unwrapped <- tw.Unwrap()
		_, _, err := tw.Hijack()
		hijackErr <- err
	}))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
	assert.Nil(t, <-unwrapped,
		"Unwrap must hide the real writer once timed out (ResponseController escape hatch sealed)")
	require.Error(t, <-hijackErr, "Hijack must refuse once timed out")
}

// A handler that panics http.ErrAbortHandler to cut a stream must stay a
// TRUNCATED response for the client: with Recover swallowing the sentinel,
// net/http appended the chunked terminator and clients read the truncated
// stream as complete (field report: readErr=nil where stdlib produced
// unexpected EOF). A real server + real client is required to observe it.
func TestRecover_ErrAbortHandlerKeepsTruncationVisible(t *testing.T) {
	var flushed int64
	srv := httptest.NewServer(Recover(slog.Default())(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt64(&flushed, 1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("partial payload"))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		panic(http.ErrAbortHandler)
	})))
	defer srv.Close()

	resp, err := http.Get(srv.URL)
	if err != nil {
		// Transport-level failure (connection reset before headers landed):
		// the truncation is loud, which is the point — the old code turned it
		// into a clean response instead.
		require.EqualValues(t, 1, atomic.LoadInt64(&flushed))
		return
	}
	defer resp.Body.Close()
	_, readErr := io.ReadAll(resp.Body)
	require.Error(t, readErr,
		"the truncated stream must surface as a read error (unexpected EOF), not a clean end")
	require.EqualValues(t, 1, atomic.LoadInt64(&flushed))
}

// The plain panic path still recovers with a 500 (guard against the sentinel
// re-panic change swallowing ordinary panics too).
func TestRecover_OrdinaryPanicStill500(t *testing.T) {
	h := Recover(slog.Default())(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		panic("ordinary failure")
	}))
	rec := httptest.NewRecorder()
	require.NotPanics(t, func() { h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil)) })
	assert.Equal(t, http.StatusInternalServerError, rec.Code)
}
