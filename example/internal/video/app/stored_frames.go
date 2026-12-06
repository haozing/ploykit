package videoapp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"

	"github.com/haozing/ploykit/platform/storagex"
	"github.com/haozing/ploykit/platform/webx"
)

// StoredFrameExtractor adapts the FILE-based FrameExtractor port to STORAGE
// KEYS (delivery audit R-15 #4). ffmpeg needs a real path and storagex
// exposes a stream on every backend (local or S3), so a storage key was never
// a path — yet the reviewer used to hand the output key straight to the
// extractor. The object is materialized to a temp file ONCE per call (every
// frame of that call reads the same copy) and removed afterwards. Nothing
// else about the extraction changes: the frames still come out of the
// encoder's own output, as lossless PNGs, in memory.
type StoredFrameExtractor struct {
	Store   storagex.Store
	Extract FrameExtractor
	// TmpDir is where the materialized copy lives ("" = the OS default).
	TmpDir string
	// maxBytes overrides the materialization budget (tests); 0 means
	// MaxProbeVideoBytes.
	maxBytes int64
}

// MaxProbeVideoBytes is the independent budget for materializing an ENCODED
// video to disk before probing frames (delivery audit r3, T3-07). It is NOT
// the audio analysis limit: a 90-minute render (this product's job ceiling)
// stays inside it up to ~12 Mbit/s sustained, while an oversized or hostile
// object is refused from trusted metadata BEFORE a byte is copied, with a
// streaming ceiling as the fallback for objects that under-report their size.
const MaxProbeVideoBytes = int64(8 << 30)

func (s *StoredFrameExtractor) limit() int64 {
	if s.maxBytes > 0 {
		return s.maxBytes
	}
	return MaxProbeVideoBytes
}

// StoredFrame is one extracted frame of a stored video.
type StoredFrame struct {
	Sec float64
	PNG []byte
}

// Frames pulls the given seconds out of the encoded video stored at key.
// The times are normalized (ProbeSeconds) and the frames come back in the
// same order, one per distinct time.
func (s *StoredFrameExtractor) Frames(ctx context.Context, key string, secs []float64) ([]StoredFrame, error) {
	if s == nil || s.Store == nil {
		return nil, webx.NewError(503, "E_NOT_CONFIGURED", "frame extraction: storage not wired for materializing the video")
	}
	if s.Extract == nil {
		return nil, webx.NewError(503, "E_NOT_CONFIGURED", "frame extraction: extractor bridge not wired")
	}
	times := ProbeSeconds(secs, 0)
	if len(times) == 0 {
		return nil, nil
	}
	src, obj, err := s.Store.Open(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("open video %s: %w", key, err)
	}
	limit := s.limit()
	tooLarge := func(size int64) error {
		return webx.NewError(400, "E_VIDEO_ASSET_TOO_LARGE",
			fmt.Sprintf("video object %s is %d bytes, over the %d-byte frame-probe limit", key, size, limit))
	}
	if obj.Size > limit {
		src.Close()
		return nil, tooLarge(obj.Size)
	}
	tmp, err := os.CreateTemp(s.TmpDir, "video-frames-*.mp4")
	if err != nil {
		src.Close()
		return nil, fmt.Errorf("materialize video: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	n, err := io.Copy(tmp, io.LimitReader(src, limit+1))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		src.Close()
		return nil, fmt.Errorf("materialize video: %w", err)
	}
	if err := src.Close(); err != nil {
		return nil, fmt.Errorf("materialize video: %w", err)
	}
	if n > limit {
		return nil, tooLarge(n)
	}
	frames := make([]StoredFrame, 0, len(times))
	for _, sec := range times {
		pngBytes, err := s.Extract.ExtractFrame(ctx, tmpName, sec)
		if err != nil {
			return nil, err
		}
		frames = append(frames, StoredFrame{Sec: sec, PNG: pngBytes})
	}
	return frames, nil
}

// ProbeSeconds normalizes probe times (delivery audit R-15 #5): negative and
// non-finite values are dropped, duplicates collapse, the rest are sorted and
// — when durationSec is known (> 0) — clamped to [0, durationSec]. The old
// first/middle/last triple produced the same second three times on clips
// under a second and a negative "duration − 0.5" on shorter ones.
func ProbeSeconds(secs []float64, durationSec float64) []float64 {
	out := make([]float64, 0, len(secs))
	for _, sec := range secs {
		if sec < 0 || sec != sec || sec > 1e308 {
			continue
		}
		if durationSec > 0 && sec > durationSec {
			sec = durationSec
		}
		out = append(out, sec)
	}
	sort.Float64s(out)
	deduped := out[:0]
	for i, sec := range out {
		if i == 0 || sec != out[i-1] {
			deduped = append(deduped, sec)
		}
	}
	return deduped
}

var errNoProbe = errors.New("probe: no valid probe time")

// RenderProbeTimes picks the probe seconds for one finished render: early,
// middle and late, distinct and inside the clip — fewer on clips too short
// to hold three distinct moments, but never none and never negative.
func RenderProbeTimes(durationSec float64) ([]float64, error) {
	if durationSec <= 0 {
		durationSec = 3
	}
	early := 0.5
	if early > durationSec/2 {
		early = durationSec / 2
	}
	late := durationSec - 0.5
	if late < durationSec/2 {
		late = durationSec / 2
	}
	times := ProbeSeconds([]float64{early, durationSec / 2, late}, durationSec)
	if len(times) == 0 {
		return nil, errNoProbe
	}
	return times, nil
}
