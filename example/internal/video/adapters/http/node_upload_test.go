package videohttp

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/haozing/ploykit/platform/storagex"
	"github.com/haozing/ploykit/platform/webx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	videoapp "myproduct/internal/video/app"
)

// Stage 3.7: POST /api/video/nodes — the controlled HTTP entry for node
// packages. The HTTP layer owns multipart parsing and status mapping only;
// every verification lives in Svc.IngestNodePackage (covered by the app
// package's TestIngestNodePackage_*). These tests drive the handler with a
// nil-pool service over an in-memory store and the REAL task27 package.

// nodeMemStore is the minimal storagex.Store double for the ingest handler.
type nodeMemStore struct{ objects map[string][]byte }

func newNodeMemStore() *nodeMemStore { return &nodeMemStore{objects: map[string][]byte{}} }

func (s *nodeMemStore) Put(_ context.Context, key, _ string, r io.Reader) (storagex.Object, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return storagex.Object{}, err
	}
	s.objects[key] = data
	return storagex.Object{Key: key, Size: int64(len(data))}, nil
}

func (s *nodeMemStore) Open(_ context.Context, key string) (io.ReadCloser, storagex.Object, error) {
	if data, ok := s.objects[key]; ok {
		return io.NopCloser(bytes.NewReader(data)), storagex.Object{Key: key, Size: int64(len(data))}, nil
	}
	return nil, storagex.Object{}, os.ErrNotExist
}

func (s *nodeMemStore) List(context.Context, string) ([]storagex.Object, error) { return nil, nil }
func (s *nodeMemStore) Delete(context.Context, string) error                    { return nil }
func (s *nodeMemStore) DeleteMulti(context.Context, ...string) error            { return nil }
func (s *nodeMemStore) URL(string) string                                       { return "" }
func (s *nodeMemStore) Presign(context.Context, string, time.Duration) (string, error) {
	return "", nil
}

func nodeSvc(store storagex.Store, allow bool) *videoapp.ProjectService {
	return videoapp.NewProjectService(nil, videoapp.Ports{Store: store, Membership: denyAll{allow}}, nil)
}

// nodeFixtureBytes reads the real task27 package (manifest keys are under
// video/ws-demo/nodes/).
func nodeFixtureBytes(t *testing.T) (manifest, bundle []byte) {
	t.Helper()
	dir := filepath.Join("..", "..", "testdata")
	manifest, err := os.ReadFile(filepath.Join(dir, "node_package_manifest.json"))
	require.NoError(t, err)
	bundle, err = os.ReadFile(filepath.Join(dir, "node_package_bundle.json"))
	require.NoError(t, err)
	return manifest, bundle
}

// nodePart is one multipart file part: form field name + body.
type nodePart struct {
	field string
	body  []byte
}

// postNode sends POST /api/video/nodes with the given file parts.
func postNode(t *testing.T, d Deps, p *webx.Principal, parts ...nodePart) *httptest.ResponseRecorder {
	t.Helper()
	const boundary = "NODEBOUNDARY"
	var buf bytes.Buffer
	for _, part := range parts {
		buf.WriteString("--" + boundary + "\r\n")
		buf.WriteString("Content-Disposition: form-data; name=\"" + part.field + "\"; filename=\"" + part.field + ".json\"\r\n")
		buf.WriteString("Content-Type: application/json\r\n\r\n")
		buf.Write(part.body)
		buf.WriteString("\r\n")
	}
	buf.WriteString("--" + boundary + "--\r\n")

	r := httptest.NewRequest(http.MethodPost, "/api/video/nodes", &buf)
	r.Header.Set("Content-Type", "multipart/form-data; boundary="+boundary)
	r = r.WithContext(webx.WithPrincipal(r.Context(), p))
	w := httptest.NewRecorder()
	d.handleUploadNode(w, r, p)
	return w
}

func bodyCode(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var body webx.ErrorBody
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body), "error body must be JSON: %s", w.Body.String())
	return body.Code
}

func TestHandleUploadNode_AcceptsValidPackage(t *testing.T) {
	manifest, bundle := nodeFixtureBytes(t)
	store := newNodeMemStore()
	d := Deps{Svc: nodeSvc(store, true)}

	w := postNode(t, d, principal("ws-demo", false),
		nodePart{"manifest", manifest}, nodePart{"bundle", bundle})
	require.Equal(t, http.StatusCreated, w.Code, w.Body.String())

	var result videoapp.NodeIngestResult
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
	assert.True(t, strings.HasPrefix(result.ManifestKey, "video/ws-demo/nodes/"))
	assert.True(t, strings.HasSuffix(result.ManifestKey, ".manifest.json"))
	assert.True(t, strings.HasSuffix(result.BundleKey, ".bundle.json"))
	assert.NotEqual(t, "", result.BundleHash)
	assert.Equal(t, 120, result.FrameCount)
	assert.Equal(t, 960.0, result.ViewportW)
	assert.Equal(t, 540.0, result.ViewportH)
	assert.Equal(t, "page", result.Background)
	assert.False(t, result.AlreadyExisted)
	assert.Len(t, store.objects, 2, "exactly the manifest and the bundle are stored")
	assert.Equal(t, bundle, store.objects[result.BundleKey], "stored byte-exact")
}

func TestHandleUploadNode_ReUploadIsIdempotent(t *testing.T) {
	manifest, bundle := nodeFixtureBytes(t)
	store := newNodeMemStore()
	d := Deps{Svc: nodeSvc(store, true)}
	p := principal("ws-demo", false)

	first := postNode(t, d, p, nodePart{"manifest", manifest}, nodePart{"bundle", bundle})
	require.Equal(t, http.StatusCreated, first.Code, first.Body.String())
	second := postNode(t, d, p, nodePart{"manifest", manifest}, nodePart{"bundle", bundle})
	require.Equal(t, http.StatusCreated, second.Code, second.Body.String())
	var result videoapp.NodeIngestResult
	require.NoError(t, json.Unmarshal(second.Body.Bytes(), &result))
	assert.True(t, result.AlreadyExisted, "same content re-uploaded is a no-op")
	assert.Len(t, store.objects, 2)
}

func TestHandleUploadNode_RejectsHashMismatch(t *testing.T) {
	manifest, bundle := nodeFixtureBytes(t)
	store := newNodeMemStore()
	d := Deps{Svc: nodeSvc(store, true)}

	tampered := append(append([]byte(nil), bundle...), ' ')
	w := postNode(t, d, principal("ws-demo", false),
		nodePart{"manifest", manifest}, nodePart{"bundle", tampered})
	require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	assert.Equal(t, "E_VIDEO_NODE_PACKAGE_INVALID", bodyCode(t, w))
	assert.Contains(t, w.Body.String(), "bundleBytesSha256 does not match")
	assert.Empty(t, store.objects, "a rejected upload stores nothing")
}

func TestHandleUploadNode_RejectsCrossWorkspace(t *testing.T) {
	manifest, bundle := nodeFixtureBytes(t)
	store := newNodeMemStore()
	d := Deps{Svc: nodeSvc(store, true)}

	// The manifest declares video/ws-demo/... keys; the caller is in
	// ws-attacker. The keys do not equal the ones derived from the caller's
	// workspace, so the package cannot be landed under another tenant.
	w := postNode(t, d, principal("ws-attacker", false),
		nodePart{"manifest", manifest}, nodePart{"bundle", bundle})
	require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	assert.Equal(t, "E_VIDEO_NODE_PACKAGE_INVALID", bodyCode(t, w))
	assert.Contains(t, w.Body.String(), "cross-workspace")
	assert.Empty(t, store.objects)
}

func TestHandleUploadNode_MembershipDeniedIs403(t *testing.T) {
	manifest, bundle := nodeFixtureBytes(t)
	store := newNodeMemStore()
	d := Deps{Svc: nodeSvc(store, false)}
	w := postNode(t, d, principal("ws-demo", false),
		nodePart{"manifest", manifest}, nodePart{"bundle", bundle})
	assert.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
	assert.Empty(t, store.objects)
}

func TestHandleUploadNode_RejectsWrongProfile(t *testing.T) {
	manifest, bundle := nodeFixtureBytes(t)
	store := newNodeMemStore()
	d := Deps{Svc: nodeSvc(store, true)}
	var m map[string]any
	require.NoError(t, json.Unmarshal(manifest, &m))
	m["consumerProfile"] = "reference-svg-v9@2"
	raw, err := json.Marshal(m)
	require.NoError(t, err)

	w := postNode(t, d, principal("ws-demo", false),
		nodePart{"manifest", raw}, nodePart{"bundle", bundle})
	require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	assert.Equal(t, "E_VIDEO_NODE_PACKAGE_INVALID", bodyCode(t, w))
	assert.Contains(t, w.Body.String(), "consumerProfile")
	assert.Empty(t, store.objects)
}

func TestHandleUploadNode_MultipartValidation(t *testing.T) {
	manifest, bundle := nodeFixtureBytes(t)
	d := Deps{Svc: nodeSvc(newNodeMemStore(), true)}
	p := principal("ws-demo", false)

	cases := map[string][]nodePart{
		"no parts":             nil,
		"manifest only":        {nodePart{"manifest", manifest}},
		"bundle only":          {nodePart{"bundle", bundle}},
		"wrong field names":    {nodePart{"file", manifest}, nodePart{"bundle", bundle}},
		"duplicate manifest":   {nodePart{"manifest", manifest}, nodePart{"manifest", manifest}, nodePart{"bundle", bundle}},
		"duplicate bundle":     {nodePart{"manifest", manifest}, nodePart{"bundle", bundle}, nodePart{"bundle", bundle}},
		"unexpected third":     {nodePart{"manifest", manifest}, nodePart{"bundle", bundle}, nodePart{"extra", []byte("x")}},
		"manifest is not json": {nodePart{"manifest", []byte("not json")}, nodePart{"bundle", bundle}},
		"empty manifest":       {nodePart{"manifest", nil}, nodePart{"bundle", bundle}},
	}
	for name, parts := range cases {
		name, parts := name, parts
		t.Run(name, func(t *testing.T) {
			w := postNode(t, d, p, parts...)
			assert.Equal(t, http.StatusBadRequest, w.Code, "%s: %s", name, w.Body.String())
		})
	}
}

func TestHandleUploadNode_OversizedPartIsRejectedWithoutStoring(t *testing.T) {
	manifest, _ := nodeFixtureBytes(t)
	store := newNodeMemStore()
	d := Deps{Svc: nodeSvc(store, true)}

	// A bundle part one byte over the 16MiB read cap: the reader stops at
	// the cap and the handler rejects it instead of buffering the rest.
	oversized := make([]byte, (16<<20)+2)
	w := postNode(t, d, principal("ws-demo", false),
		nodePart{"manifest", manifest}, nodePart{"bundle", oversized})
	require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	assert.Equal(t, "E_VIDEO_ASSET_TOO_LARGE", bodyCode(t, w))
	assert.Empty(t, store.objects)

	// A manifest part over its 1MiB cap is rejected the same way.
	bigManifest := make([]byte, (1<<20)+2)
	w = postNode(t, d, principal("ws-demo", false),
		nodePart{"manifest", bigManifest}, nodePart{"bundle", []byte("{}")})
	require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	assert.Equal(t, "E_VIDEO_ASSET_TOO_LARGE", bodyCode(t, w))
	assert.Empty(t, store.objects)
}

func TestHandleUploadNode_NotAMultipartRequest(t *testing.T) {
	d := Deps{Svc: nodeSvc(newNodeMemStore(), true)}
	p := principal("ws-demo", false)
	r := httptest.NewRequest(http.MethodPost, "/api/video/nodes", strings.NewReader("{}"))
	r = r.WithContext(webx.WithPrincipal(r.Context(), p))
	w := httptest.NewRecorder()
	d.handleUploadNode(w, r, p)
	assert.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
}
