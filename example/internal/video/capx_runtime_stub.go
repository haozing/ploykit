//go:build !capx

package video

// videoCapxRuntime is the default build's no-op bridge: platform/capx (and
// the chromedp dependency tree) is compiled only under the capx tag. The
// render package's own !capx stubs already degrade every render/snapshot call
// to ErrNotConfigured, so this wrapper only keeps feature.go build-portable.
type videoCapxRuntime struct{}

func newVideoCapxRuntime(_ videoCapxConfig) (*videoCapxRuntime, error) {
	return &videoCapxRuntime{}, nil
}

func (c *videoCapxRuntime) CapAvailable() bool { return false }

// RenderRuntime is nil on the default build: RenderRuntimeOf(nil) keeps every
// render bridge on its documented E_NOT_CONFIGURED degradation path.
func (c *videoCapxRuntime) RenderRuntime() any { return nil }

func (c *videoCapxRuntime) Close() error { return nil }
