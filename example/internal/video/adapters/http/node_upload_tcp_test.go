package videohttp

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/haozing/ploykit/platform/storagex"
	"github.com/haozing/ploykit/platform/webx"
	"github.com/stretchr/testify/require"

	videoapp "myproduct/internal/video/app"
)

// POST /api/video/nodes over a REAL socket (2026-11-25).
//
// node_upload_test.go drives handleUploadNode through httptest.NewRecorder,
// which never opens a connection and never runs the middleware chain. The
// endpoint only works in production because cmd/app/main.go exempts it from
// the global 1 MiB body limit and from the 5 s request timeout (a bundle may
// be 16 MiB). That exemption was added in the same change as the endpoint and
// had only ever been compiled, never exercised.
//
// These tests start a real TCP listener, wrap the real handler in the SAME
// two middlewares main.go uses, and send real multipart requests with a real
// http.Client. The control case proves the middleware is actually in the path:
// the identical oversized request to a non-exempt path is refused with 413.

// nodeOverTCP builds the production-shaped chain around the real handler:
//
//	Timeouts(5s, {"/api/video/nodes": 60s})( BodyLimitExcept(1MiB, …/nodes)( mux ) )
//
// plus a shadow route on a NON-exempt path that shares the handler, so the
// same bytes can be sent through the limit and through the exemption.
func nodeOverTCP(t *testing.T, store storagex.Store) *httptest.Server {
	t.Helper()
	d := Deps{Svc: nodeSvc(store, true)}
	p := principal("ws-demo", false)

	mux := http.NewServeMux()
	// The exempt path: the real route. The principal is injected the way the
	// workspace middleware does it before the handler runs.
	mux.HandleFunc("POST /api/video/nodes", func(w http.ResponseWriter, r *http.Request) {
		d.handleUploadNode(w, r.WithContext(webx.WithPrincipal(r.Context(), p)), p)
	})
	// The control path: same handler, NOT exempt from the body limit.
	mux.HandleFunc("POST /api/video/control", func(w http.ResponseWriter, r *http.Request) {
		d.handleUploadNode(w, r.WithContext(webx.WithPrincipal(r.Context(), p)), p)
	})

	const globalBodyLimit = 1 << 20 // what main.go applies to /api/
	limit := webx.BodyLimitExcept(globalBodyLimit, "/api/video/assets", "/api/video/nodes")
	timeouts := webx.Timeouts(5*time.Second, map[string]time.Duration{
		"/api/video/nodes": 60 * time.Second,
	})
	srv := httptest.NewServer(timeouts(limit(mux)))
	t.Cleanup(srv.Close)
	return srv
}

// multipartBody encodes file parts exactly as a browser/SDK would.
func multipartBody(t *testing.T, parts ...nodePart) (string, io.Reader) {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for _, part := range parts {
		fw, err := w.CreateFormFile(part.field, part.field+".json")
		require.NoError(t, err)
		_, err = fw.Write(part.body)
		require.NoError(t, err)
	}
	require.NoError(t, w.Close())
	return w.FormDataContentType(), &buf
}

// postOverTCP sends the parts with a real client over the real socket.
func postOverTCP(t *testing.T, srv *httptest.Server, path string, parts ...nodePart) (*http.Response, string) {
	t.Helper()
	contentType, body := multipartBody(t, parts...)
	req, err := http.NewRequest(http.MethodPost, srv.URL+path, body)
	require.NoError(t, err)
	req.Header.Set("Content-Type", contentType)
	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp, string(raw)
}

// A real listener answered: proves a socket, not a recorder.
func assertRealSocket(t *testing.T, srv *httptest.Server) {
	t.Helper()
	host := strings.TrimPrefix(srv.URL, "http://")
	conn, err := net.DialTimeout("tcp", host, 2*time.Second)
	require.NoError(t, err, "the server must be listening on a real TCP port")
	require.NoError(t, conn.Close())
}

// The valid package round-trips through the real middleware chain.
func TestNodeUpload_RealHTTP_ValidPackage(t *testing.T) {
	manifest, bundle := nodeFixtureBytes(t)
	store := newNodeMemStore()
	srv := nodeOverTCP(t, store)
	assertRealSocket(t, srv)

	resp, raw := postOverTCP(t, srv, "/api/video/nodes", nodePart{"manifest", manifest}, nodePart{"bundle", bundle})
	require.Equal(t, http.StatusCreated, resp.StatusCode, raw)

	var result videoapp.NodeIngestResult
	require.NoError(t, json.NewDecoder(strings.NewReader(raw)).Decode(&result))
	require.Equal(t, 120, result.FrameCount)
	require.Equal(t, "page", result.Background)
	require.Len(t, store.objects, 2)
	require.Equal(t, bundle, store.objects[result.BundleKey], "stored byte-exact over the wire")
	t.Logf("real HTTP: %d %s -> manifest %s", resp.StatusCode, resp.Status, result.ManifestKey)
}

// THE point of the main.go change: a body larger than the global 1 MiB limit
// must reach the handler on the exempt path.
//
// The oversized payload is a REAL package — 160 bars, each with a 400-key
// scaleY loop over 600 frames (6.4 MB of bundle, ~6x the limit) — produced by
// the real compiler with a real hash. It has to be real: the host verifies
// the bundle bytes against bundleBytesSha256 before anything else, so a
// padded or synthetic body is refused as a hash mismatch and would prove
// nothing about the body limit. (An earlier draft padded a small bundle with
// whitespace and both the exempt and the control path returned 400 for exactly
// that reason.)
//
// Fixture: reports/e2e-big-node.mts (in the external tovideo workspace)
func TestNodeUpload_RealHTTP_BodyLimitIsExempt(t *testing.T) {
	manifest, bundle := bigNodeFixtureBytes(t)
	require.Greater(t, len(bundle), 1<<20, "the fixture must exceed the 1 MiB global limit to be a real test")

	t.Run("exempt path accepts the oversized real package", func(t *testing.T) {
		store := newNodeMemStore()
		srv := nodeOverTCP(t, store)
		resp, raw := postOverTCP(t, srv, "/api/video/nodes", nodePart{"manifest", manifest}, nodePart{"bundle", bundle})
		require.Equal(t, http.StatusCreated, resp.StatusCode, raw)
		var result videoapp.NodeIngestResult
		require.NoError(t, json.NewDecoder(strings.NewReader(raw)).Decode(&result))
		require.Equal(t, 600, result.FrameCount)
		require.Equal(t, bundle, store.objects[result.BundleKey], "6.4 MB stored byte-exact over the wire")
		t.Logf("real HTTP: %d, %d-byte bundle ingested on the exempt path", resp.StatusCode, len(bundle))
	})

	t.Run("control: the SAME bytes on a non-exempt path are refused by the limit", func(t *testing.T) {
		store := newNodeMemStore()
		srv := nodeOverTCP(t, store)
		resp, raw := postOverTCP(t, srv, "/api/video/control", nodePart{"manifest", manifest}, nodePart{"bundle", bundle})
		t.Logf("control: status=%d stored=%d body=%s", resp.StatusCode, len(store.objects), strings.TrimSpace(raw))
		// Assert the INVARIANT, not a status code. The 1 MiB limit cuts the
		// 6.4 MB body off mid-multipart, so the parser finds no "manifest"/
		// "bundle" parts and the HANDLER answers 400 before the middleware can
		// write its own 413. (An earlier draft asserted 413 and failed: the
		// limit was working the whole time — nothing was stored — only the
		// status was chosen by the handler.) What must hold is: refused, and
		// not a single byte persisted.
		require.NotEqual(t, http.StatusCreated, resp.StatusCode,
			"the oversized package must NOT be ingested without the exemption")
		require.GreaterOrEqual(t, resp.StatusCode, 400)
		require.Empty(t, store.objects, "nothing is stored when the limit cuts the request off")
	})
}

// bigNodeFixtureBytes reads the >1 MiB package the compiler produced.
func bigNodeFixtureBytes(t *testing.T) (manifest, bundle []byte) {
	t.Helper()
	dir := filepath.Join("..", "..", "testdata", "node-big-e2e")
	manifest, err := os.ReadFile(filepath.Join(dir, "node.manifest.json"))
	require.NoError(t, err, "generate it: tsx reports/e2e-big-node.mts in tovideo")
	bundle, err = os.ReadFile(filepath.Join(dir, "node.bundle.json"))
	require.NoError(t, err)
	return manifest, bundle
}

// A tampered bundle must be refused over the wire, and nothing stored.
func TestNodeUpload_RealHTTP_TamperedBundleIsRefused(t *testing.T) {
	manifest, bundle := nodeFixtureBytes(t)
	tampered := append([]byte{}, bundle...)
	// Flip one byte inside the JSON text, keeping it valid JSON.
	i := bytes.Index(tampered, []byte(`"frameCount"`))
	require.Greater(t, i, 0)
	tampered[i+5] ^= 0x01

	store := newNodeMemStore()
	srv := nodeOverTCP(t, store)
	resp, raw := postOverTCP(t, srv, "/api/video/nodes", nodePart{"manifest", manifest}, nodePart{"bundle", tampered})
	require.NotEqual(t, http.StatusCreated, resp.StatusCode, raw)
	require.Empty(t, store.objects, "a tampered bundle must not be stored")
	t.Logf("tampered upload -> %d %s", resp.StatusCode, strings.TrimSpace(raw))
}

// A principal from another workspace must not be able to write into ours.
func TestNodeUpload_RealHTTP_CrossWorkspaceRefused(t *testing.T) {
	manifest, bundle := nodeFixtureBytes(t)
	// A service whose membership check denies ws-demo.
	d := Deps{Svc: nodeSvc(newNodeMemStore(), false)}
	mux := http.NewServeMux()
	p := principal("ws-demo", false)
	mux.HandleFunc("POST /api/video/nodes", func(w http.ResponseWriter, r *http.Request) {
		d.handleUploadNode(w, r.WithContext(webx.WithPrincipal(r.Context(), p)), p)
	})
	srv := httptest.NewServer(webx.BodyLimitExcept(1<<20, "/api/video/nodes")(mux))
	t.Cleanup(srv.Close)

	resp, raw := postOverTCP(t, srv, "/api/video/nodes", nodePart{"manifest", manifest}, nodePart{"bundle", bundle})
	require.NotEqual(t, http.StatusCreated, resp.StatusCode, raw)
	t.Logf("denied membership -> %d %s", resp.StatusCode, strings.TrimSpace(raw))
}
