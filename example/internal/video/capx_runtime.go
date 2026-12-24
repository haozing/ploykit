//go:build capx

package video

import (
	"github.com/haozing/ploykit/platform/capx"
)

// videoCapxRuntime is the capx build's bridge to platform/capx. The default
// build uses capx_runtime_stub.go instead so a plain `go build ./cmd/app`
// never links chromedp (ADR 0017).
type videoCapxRuntime struct {
	rt *capx.Runtime
}

func newVideoCapxRuntime(cfg videoCapxConfig) (*videoCapxRuntime, error) {
	enabled := cfg.Enabled
	rt, err := capx.New(capx.Config{
		Enabled:    &enabled,
		ChromePath: cfg.ChromePath,
		FFMpegPath: cfg.FFMpegPath,
		PoolSize:   cfg.PoolSize,
	})
	return &videoCapxRuntime{rt: rt}, err
}

// CapAvailable reports whether the runtime can render/encode (inert runtime,
// missing Chrome/ffmpeg, or Close all read false).
func (c *videoCapxRuntime) CapAvailable() bool {
	return c != nil && c.rt != nil && c.rt.Available()
}

// RenderRuntime exposes the underlying runtime as `any` so the tag-free
// feature composer can hand it to videorender.RenderRuntimeOf / NewWiring
// (Task 17: injected instances, no package-level slots). nil = runtime not
// constructed (degraded boot).
func (c *videoCapxRuntime) RenderRuntime() any {
	if c == nil || c.rt == nil {
		return nil
	}
	return c.rt
}

func (c *videoCapxRuntime) Close() error {
	if c == nil || c.rt == nil {
		return nil
	}
	return c.rt.Close()
}
