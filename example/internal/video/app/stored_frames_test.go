package videoapp

// T3-07: the encoded-video materialization budget (delivery audit r3).
//
// StoredFrameExtractor copies a stored MP4 to a temp file so ffmpeg can read
// it. The old code used a bare io.Copy: an oversized or hostile object filled
// the temp disk before extraction could refuse anything. The budget is its own
// constant (NOT the audio analysis limit): trusted metadata refuses an
// oversized object before a byte is copied, and a streaming ceiling covers
// objects that under-report their size.

import (
	"context"
	"errors"
	"io"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/haozing/ploykit/platform/storagex"
)

// probeStore is a storagex.Store double for the materialization lane: Open
// reports a declared Size and streams a body of the test's choosing.
type probeStore struct {
	body      []byte
	declared  int64
	bytesRead atomic.Int64
}

func (s *probeStore) Put(context.Context, string, string, io.Reader) (storagex.Object, error) {
	return storagex.Object{}, errors.New("not used")
}

func (s *probeStore) Open(context.Context, string) (io.ReadCloser, storagex.Object, error) {
	return &countingReadCloser{inner: &byteReader{b: s.body, read: &s.bytesRead}}, storagex.Object{Size: s.declared}, nil
}

func (s *probeStore) List(context.Context, string) ([]storagex.Object, error) { return nil, nil }
func (s *probeStore) Delete(context.Context, string) error                    { return nil }
func (s *probeStore) DeleteMulti(context.Context, ...string) error            { return nil }
func (s *probeStore) URL(string) string                                       { return "" }
func (s *probeStore) Presign(context.Context, string, time.Duration) (string, error) {
	return "", nil
}

type byteReader struct {
	b    []byte
	off  int
	read *atomic.Int64
}

func (r *byteReader) Read(p []byte) (int, error) {
	if r.off >= len(r.b) {
		return 0, io.EOF
	}
	n := copy(p, r.b[r.off:])
	r.off += n
	r.read.Add(int64(n))
	return n, nil
}

type countingReadCloser struct{ inner io.Reader }

func (c *countingReadCloser) Read(p []byte) (int, error) { return c.inner.Read(p) }
func (c *countingReadCloser) Close() error               { return nil }

type recordingExtractor struct {
	paths []string
	bytes []int
}

func (r *recordingExtractor) ExtractFrame(_ context.Context, videoPath string, _ float64) ([]byte, error) {
	r.paths = append(r.paths, videoPath)
	raw, err := os.ReadFile(videoPath)
	if err != nil {
		return nil, err
	}
	r.bytes = append(r.bytes, len(raw))
	return []byte("PNG"), nil
}

func TestStoredFramesRefuseOversizedObjectFromMetadata(t *testing.T) {
	store := &probeStore{body: []byte("small"), declared: MaxProbeVideoBytes + 1}
	ex := &recordingExtractor{}
	ext := &StoredFrameExtractor{Store: store, Extract: ex}
	_, err := ext.Frames(context.Background(), "video/ws/renders/x/output.mp4", []float64{0.5})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "frame-probe limit")
	assert.Zero(t, store.bytesRead.Load(), "an object over the budget is refused BEFORE a byte is copied")
	assert.Empty(t, ex.paths, "the extractor never sees an oversized object")
}

func TestStoredFramesStreamingCeilingForUnderreportedSize(t *testing.T) {
	const limit = 1024
	store := &probeStore{body: make([]byte, limit+17), declared: 0} // metadata lies
	ex := &recordingExtractor{}
	tmp := t.TempDir()
	ext := &StoredFrameExtractor{Store: store, Extract: ex, TmpDir: tmp, maxBytes: limit}
	_, err := ext.Frames(context.Background(), "video/ws/renders/x/output.mp4", []float64{0.5})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "frame-probe limit")
	assert.LessOrEqual(t, store.bytesRead.Load(), int64(limit+1),
		"the stream is cut at the budget; the whole object is never pulled")
	assert.Empty(t, ex.paths)
	entries, rerr := os.ReadDir(tmp)
	require.NoError(t, rerr)
	assert.Empty(t, entries, "the partial temp file is removed on the refusal")
}

func TestStoredFramesMaterializesWithinBudgetAndCleansUp(t *testing.T) {
	store := &probeStore{body: []byte("MP4-PAYLOAD"), declared: 11}
	ex := &recordingExtractor{}
	tmp := t.TempDir()
	ext := &StoredFrameExtractor{Store: store, Extract: ex, TmpDir: tmp, maxBytes: 1024}
	frames, err := ext.Frames(context.Background(), "video/ws/renders/x/output.mp4", []float64{0.5, 1.5})
	require.NoError(t, err)
	require.Len(t, frames, 2)
	require.Len(t, ex.paths, 2)
	assert.Equal(t, 11, ex.bytes[0], "the extractor reads the materialized full object")
	assert.Equal(t, ex.paths[0], ex.paths[1], "one materialization serves every probe time")
	entries, rerr := os.ReadDir(tmp)
	require.NoError(t, rerr)
	assert.Empty(t, entries, "the temp copy is removed when the call returns")
}
