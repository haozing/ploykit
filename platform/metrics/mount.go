package metrics

import (
	"net/http"
	"sync"
)

// Config configures the metrics mount.
//
// SECURITY DEFAULTS (legacy, pinned by tests): Enabled == nil means the mount
// is ENABLED, and Token == "" means the /metrics endpoint is OPEN. This is
// the opposite of mcpx.Config, where Enabled == nil disables the mount. A
// production mount must set Enabled: &true and a non-empty Token (app's
// ValidateConfig enforces the token in production; use devx.MetricsExposureCheck
// for the doctor view).
type Config struct {
	// Enabled gates the mount. nil counts as enabled (legacy default); set a
	// non-nil false to disable.
	Enabled *bool

	// Path is the mount point. Defaults to "/metrics".
	Path string

	// Token gates the endpoint: Authorization: Bearer <Token> or ?token=<Token>.
	// Empty leaves the endpoint open. The query-parameter form is accepted for
	// Prometheus scrapers that cannot set headers, but it leaks the secret
	// into reverse-proxy access logs and shell history — prefer the Bearer
	// header and treat a query token as a deployment compromise.
	Token string
}

const defaultPath = "/metrics"

// WithRegistry reuses an existing Registry instead of creating one. When the
// mount is disabled (Enabled false) the option is ignored: Registry() returns
// nil — callers must nil-check.
func WithRegistry(r *Registry) Option {
	return func(c *config) { c.registry = r }
}

// Mount is the assembled metrics surface: Handler serves /metrics at Path and
// Middleware records HTTP request metrics.
type Mount struct {
	reg     *Registry
	path    string
	handler http.Handler

	seenMu sync.RWMutex
	seen   map[string]struct{}
}

// NewMount builds the metrics mount from cfg. See Config for the legacy
// zero-value semantics (nil Enabled = enabled, empty Token = open).
func NewMount(cfg Config, opts ...Option) *Mount {
	var c config
	for _, o := range opts {
		o(&c)
	}
	if cfg.Path == "" {
		cfg.Path = defaultPath
	}
	if cfg.Enabled != nil && !*cfg.Enabled {
		return &Mount{path: cfg.Path}
	}

	reg := c.registry
	if reg == nil {
		hasView := false
		for _, hv := range c.histogramViews {
			if hv.name == MetricHTTPDurationSeconds {
				hasView = true
				break
			}
		}
		if !hasView {
			opts = append(opts, WithHistogramBuckets(MetricHTTPDurationSeconds, DefaultDurationBuckets))
		}
		reg = New(opts...)
	}

	var h http.Handler
	if cfg.Token != "" {
		h = reg.HandlerWithToken(cfg.Token)
	} else {
		h = reg.Handler()
	}
	return &Mount{reg: reg, path: cfg.Path, handler: h}
}

// Path is the configured mount point (defaults to /metrics).
func (m *Mount) Path() string { return m.path }

// Handler returns the metrics HTTP handler, or a 404 handler when the mount is
// disabled.
func (m *Mount) Handler() http.Handler {
	if m.reg == nil {
		return http.NotFoundHandler()
	}
	return m.handler
}

// Registry returns the underlying Registry (nil when the mount is disabled).
func (m *Mount) Registry() *Registry { return m.reg }
