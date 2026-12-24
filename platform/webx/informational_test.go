package webx

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A 1xx status is informational: net/http writes it and the handler goes on to
// produce the final response. It must not settle the gzip decision — the
// final HTML still has to be compressed.
func TestGzipInformationalStatusKeepsCompressionForFinalResponse(t *testing.T) {
	body := "<html><body>" + strings.Repeat("hello ", 200) + "</body></html>"
	// httptest.ResponseRecorder cannot model 1xx-then-final responses: it latches
	// the first status and then rejects the body ("status code does not allow
	// body"). Use a real server so net/http's 1xx semantics are exercised.
	srv := httptest.NewServer(Gzip(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusEarlyHints)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, body)
	})))
	defer srv.Close()

	req, err := http.NewRequest(http.MethodGet, srv.URL, nil)
	require.NoError(t, err)
	req.Header.Set("Accept-Encoding", "gzip")
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, "gzip", resp.Header.Get("Content-Encoding"),
		"103 Early Hints must not disable gzip for the final response")
	assert.Contains(t, resp.Header.Get("Vary"), "Accept-Encoding")
	zr, err := gzip.NewReader(resp.Body)
	require.NoError(t, err)
	got, err := io.ReadAll(zr)
	require.NoError(t, err)
	assert.Equal(t, body, string(got))
}

// 101 Switching Protocols is the one 1xx status after which nothing else is
// written through the ResponseWriter: it stays a commit, and the upgraded
// connection is never compressed.
func TestGzipSwitchingProtocolsIsNeverCompressed(t *testing.T) {
	rec := gzipRoundtrip(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusSwitchingProtocols)
		_, _ = io.WriteString(w, "upgrade")
	}), "gzip")
	assert.Empty(t, rec.Header().Get("Content-Encoding"))
	assert.Equal(t, "upgrade", rec.Body.String())
}

// After an informational status the handler keeps going: the final status and
// the headers set after the 1xx must reach the real writer. Checked against a
// real server because httptest.ResponseRecorder does not model net/http's
// "1xx is written immediately, the final status is still open" rule.
func TestTimeoutWriterInformationalStatusDoesNotCommit(t *testing.T) {
	srv := httptest.NewServer(Timeout(time.Second)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Link", "</early.css>; rel=preload; as=style")
		w.WriteHeader(http.StatusEarlyHints)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Link", "</final.css>; rel=stylesheet")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte("<html></html>"))
	})))
	defer srv.Close()

	resp, err := http.Get(srv.URL)
	require.NoError(t, err)
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	assert.Equal(t, http.StatusCreated, resp.StatusCode, "the final status, not the informational one")
	assert.Equal(t, "text/html; charset=utf-8", resp.Header.Get("Content-Type"),
		"headers set after the 1xx must reach the final response")
	assert.Equal(t, "</final.css>; rel=stylesheet", resp.Header.Get("Link"),
		"the final header value, not the snapshot taken at the 1xx")
	assert.Equal(t, "<html></html>", string(body))
}

// Only the informational write is forwarded without committing: once the
// final status is out, a later WriteHeader is still ignored (net/http would
// log it as superfluous) and a partial response still aborts on timeout.
type finalStatusOnlyWriter struct {
	probe *probeResponseWriter
}

func (f *finalStatusOnlyWriter) Header() http.Header { return f.probe.Header() }

func (f *finalStatusOnlyWriter) WriteHeader(code int) {
	if code >= 100 && code <= 199 {
		return
	}
	f.probe.WriteHeader(code)
}

func (f *finalStatusOnlyWriter) Write(b []byte) (int, error) { return f.probe.Write(b) }

func TestTimeoutWriterFinalStatusCommitsExactlyOnce(t *testing.T) {
	probe := newProbeResponseWriter()
	w := &finalStatusOnlyWriter{probe: probe}
	h := Timeout(time.Second)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusEarlyHints)
		w.WriteHeader(http.StatusAccepted)
		w.WriteHeader(http.StatusTeapot)
		_, _ = w.Write([]byte("ok"))
	}))
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
	assert.Equal(t, http.StatusAccepted, probe.code, "first final status wins; later ones are dropped")
	assert.Equal(t, "ok", probe.body.String())
}
