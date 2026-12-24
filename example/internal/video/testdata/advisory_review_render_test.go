//go:build capx

package l1

// Evidence realism of the ADVISORY review lanes (delivery audit r3, T3-13).
//
// The service layer (generation, tenant/version provenance, persistence,
// readback, advisory semantics) is covered by the app DB lane
// (review_report_db_test.go). THIS test pins what the production reviewer —
// the same GoReviewer instance the composition root wires for component
// publication — actually produces when asked for a scene or a render report:
//
//   - a scene review photographs the lowered IR through REAL Chrome and stores
//     a contact sheet under the tenant's review prefix;
//   - a render review pulls early/middle/late frames out of a REAL encoded MP4
//     and stores them;
//   - every recorded sha256 matches the bytes in the store, and the digest is
//     the one binding them.
//
// A fake-only report ("no images and PASS") is exactly what the audit refused,
// so these assertions are on stored objects, not on a boolean.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/capx"
	"github.com/haozing/ploykit/platform/storagex"

	videoreview "myproduct/internal/video/adapters/review"
	videorender "myproduct/internal/video/render"
	videoapp "myproduct/internal/video/app"
)

func advisoryRuntime(t *testing.T) *capx.Runtime {
	t.Helper()
	enabled := true
	rt, err := capx.New(capx.Config{
		Enabled:    &enabled,
		ChromePath: chromePath(t),
		FFMpegPath: ffmpegPath(t),
		PoolSize:   1,
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = rt.Close() })
	require.True(t, rt.Available())
	return rt
}

func storedSHA(t *testing.T, store storagex.Store, key string) string {
	t.Helper()
	rc, _, err := store.Open(context.Background(), key)
	require.NoError(t, err)
	defer rc.Close()
	h := sha256.New()
	_, err = h.Write(readAll(t, rc))
	require.NoError(t, err)
	return hex.EncodeToString(h.Sum(nil))
}

func readAll(t *testing.T, rc interface{ Read([]byte) (int, error) }) []byte {
	t.Helper()
	var buf bytes.Buffer
	_, err := buf.ReadFrom(rc)
	require.NoError(t, err)
	return buf.Bytes()
}

func TestAdvisorySceneReviewRealBrowserEvidence(t *testing.T) {
	ir := c01IR()
	require.NoError(t, videoapp.Validate(ir))
	videoapp.ResolveAll(ir, nil)

	store, err := storagex.NewLocal(t.TempDir())
	require.NoError(t, err)
	rt := advisoryRuntime(t)
	reviewer := &videoreview.GoReviewer{
		Snapshots: videorender.NewCapxSnapshotter(rt),
		Store:     store,
	}

	report, err := reviewer.ReviewScene(context.Background(), "ws-advisory", "proj-advisory", ir, nil)
	require.NoError(t, err)
	require.NotNil(t, report)
	key, ok := report.Images["contact-sheet"]
	require.True(t, ok, "a scene review carries REAL evidence: %v", report.Checks)
	assert.True(t, bytes.HasPrefix([]byte(key), []byte("video/ws-advisory/")),
		"evidence lives under the requesting tenant's prefix, got %s", key)
	assert.NotEmpty(t, report.EvidenceDigest, "the conclusion binds to the evidence digest")
	want := report.ImageHashes["contact-sheet"]
	require.NotEmpty(t, want)
	assert.Equal(t, want, storedSHA(t, store, key), "the recorded sha256 is the stored bytes")
	assert.Equal(t, videoapp.EvidenceDigestOf(report.Images, report.ImageHashes), report.EvidenceDigest)

	// The contact sheet is a real composed image, not a placeholder.
	rc, obj, err := store.Open(context.Background(), key)
	require.NoError(t, err)
	defer rc.Close()
	raw := readAll(t, rc)
	require.Greater(t, len(raw), 1000, "a contact sheet is a decoded raster, got %d bytes", len(raw))
	assert.EqualValues(t, len(raw), obj.Size)
}

func TestAdvisoryRenderReviewRealMP4Evidence(t *testing.T) {
	// VS-C02 is a real 5s encode whose early/middle/late probe frames all
	// carry content (several L2 clips open on a blank card by design).
	raw, err := os.ReadFile("l2/VS-C02/output.mp4")
	require.NoError(t, err)

	store, err := storagex.NewLocal(t.TempDir())
	require.NoError(t, err)
	key := "video/ws-advisory/renders/r-advisory/output.mp4"
	_, err = store.Put(context.Background(), key, "video/mp4", bytes.NewReader(raw))
	require.NoError(t, err)
	rt := advisoryRuntime(t)
	reviewer := &videoreview.GoReviewer{
		Store:  store,
		Frames: videorender.NewRuntimeFrameExtractor(rt),
	}

	report, err := reviewer.ReviewRender(context.Background(), "ws-advisory", "r-advisory", key, 5.0)
	require.NoError(t, err)
	require.NotNil(t, report)
	assert.Equal(t, "r-advisory", report.RenderID)
	assert.Equal(t, videoapp.ReviewPass, report.Status, "checks: %v", report.Checks)
	require.Len(t, report.Images, 3, "early/middle/late frames: %v", report.Images)
	for name, imgKey := range report.Images {
		assert.True(t, bytes.HasPrefix([]byte(imgKey), []byte("video/ws-advisory/")), imgKey)
		assert.Equal(t, report.ImageHashes[name], storedSHA(t, store, imgKey), "%s bytes match their hash", name)
	}
	assert.Equal(t, videoapp.EvidenceDigestOf(report.Images, report.ImageHashes), report.EvidenceDigest)
}
