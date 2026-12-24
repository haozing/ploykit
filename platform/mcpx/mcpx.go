// Package mcpx is the mountable MCP (Model Context Protocol) server kernel:
// it turns a product's app into an agent-operable control plane by exposing
// intent-level tools over the streamable-HTTP MCP transport.
//
// The mount is env-gated and silent by default (same contract as
// platform/metrics): with Enabled=false the mount is inert and the port
// disappears. Auth is NOT built in — mount the handler behind
// webx.Authenticate + webx.RequireAuth (RequireScope alone is NOT an
// authentication gate: it deliberately lets anonymous requests and browser
// sessions through and only narrows PAT permissions; see platform/webx/scope.go).
// Products decide whether browser sessions may call each tool family and add
// role/scope checks inside the tool handlers. See
// docs/adr/0014-agent-eyes-and-hands.md for the shape rationale: ploykit is a
// framework, so "the framework's MCP server" is a component mounted into each
// product's app, not a hosted service; agents connect to the product app they
// are developing.
package mcpx

import (
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/haozing/ploykit/platform/webx"
)

// Config gates and shapes the mount.
type Config struct {
	// Enabled gates the whole surface. nil counts as false (silent
	// degradation); the mount returns an inert 404 handler instead of a
	// live endpoint.
	Enabled *bool
	// Path is the mount point. Defaults to "/mcp".
	Path string
	// ServerName/ServerVersion identify the MCP server in initialize.
	// Defaults: "ploykit" and "0.0.0-dev".
	ServerName    string
	ServerVersion string
	// Observer receives one bounded ToolCall per instrumented tool
	// invocation (see observer.go). Nil disables observation.
	Observer Observer
	// ToolTimeout, when > 0, gives every tool handler invocation a deadline
	// via context.WithTimeout. The MCP SDK does not propagate client
	// cancellation for older protocol versions, so a self-owned deadline is
	// the reliable way to stop long-running tools (Chrome capture, ffmpeg,
	// queue waits) after a client disconnects. Zero leaves the budget to the
	// tool; prefer an explicit value for tools that do external work.
	ToolTimeout time.Duration
	// MaxRequestBodyBytes limits a single MCP HTTP request body. Zero uses the
	// SDK default (4 MiB); a negative value disables the limit (not
	// recommended for untrusted clients).
	MaxRequestBodyBytes int64
	// CrossOriginProtection guards /mcp against browser cross-origin and DNS
	// rebinding requests. Nil installs http.NewCrossOriginProtection() —
	// non-browser clients (no Origin / Sec-Fetch-Site) and same-origin pages
	// pass, cross-origin browser requests are rejected.
	CrossOriginProtection *http.CrossOriginProtection
	// AllowedOrigins adds trusted browser origins to the effective
	// CrossOriginProtection (ignored when CrossOriginProtection is supplied).
	AllowedOrigins []string
}

// Mount is the assembled MCP surface. Mount it on the shared mux with
// .Handler() at .Path(), and gate it with auth middleware before serving.
type Mount struct {
	path   string
	server *mcp.Server
	get    func(*http.Request) *mcp.Server

	httpOpts *mcp.StreamableHTTPOptions

	mu       sync.Mutex
	inner    http.Handler // lazily built streamable handler
	disabled bool
}

// NewMount assembles the mount. tools registers the built-in tools (each
// product adds its own via Mount.Server() before serving traffic — tool
// registration must happen before the first session, or rely on the SDK's
// tools/list_changed notification).
func NewMount(cfg Config, register func(s *mcp.Server)) *Mount {
	enabled := cfg.Enabled != nil && *cfg.Enabled
	path := cfg.Path
	if path == "" {
		path = "/mcp"
	}
	name := cfg.ServerName
	if name == "" {
		name = "ploykit"
	}
	version := cfg.ServerVersion
	if version == "" {
		version = "0.0.0-dev"
	}
	m := &Mount{path: path, disabled: !enabled}
	if !enabled {
		return m
	}
	server := mcp.NewServer(&mcp.Implementation{
		Name:    name,
		Version: version,
	}, nil)
	if cfg.Observer != nil {
		observers.Store(server, cfg.Observer)
	}
	if cfg.ToolTimeout > 0 {
		toolTimeouts.Store(server, cfg.ToolTimeout)
	}
	if register != nil {
		register(server)
	}
	cop := cfg.CrossOriginProtection
	if cop == nil {
		cop = http.NewCrossOriginProtection()
		for _, origin := range cfg.AllowedOrigins {
			if err := cop.AddTrustedOrigin(origin); err != nil {
				panic("mcpx: invalid AllowedOrigins entry " + origin + ": " + err.Error())
			}
		}
	}
	opts := &mcp.StreamableHTTPOptions{
		Stateless:                    true,
		PropagateRequestCancellation: true,
		MaxRequestBodyBytes:          cfg.MaxRequestBodyBytes,
		CrossOriginProtection:        cop,
	}
	m.server = server
	m.get = func(*http.Request) *mcp.Server { return server }
	m.httpOpts = opts
	return m
}

// Close removes the mount from the package-level observer registry, letting a
// discarded Mount (tests, hot reload, dynamic mounts) be garbage collected.
// It does not shut down in-flight requests; call it after the HTTP server
// backing the mount has drained.
func (m *Mount) Close() {
	if m == nil || m.server == nil {
		return
	}
	observers.Delete(m.server)
	toolTimeouts.Delete(m.server)
}

// Path is the configured mount point (always non-empty, even when disabled,
// so wiring code can mux.Handle unconditionally).
func (m *Mount) Path() string { return m.path }

// Handler serves the MCP streamable-HTTP endpoint. When the mount is disabled
// it answers 404 (like metrics' token gate — indistinguishable from a missing
// route).
//
// The endpoint runs in Stateless mode: every POST is self-contained, so the
// product's HTTP middleware chain (Authenticate, RequireAuth, role/scope
// guards) evaluates the caller on every request and context values it
// installs (Principal, request id) flow into tool handlers — the sessionful
// transport would only carry headers. That is the right shape for a control
// plane embedded in a product app: no session affinity, no server-side session
// state, auth semantics identical to the product's other API routes.
//
// Request cancellation is propagated for new-protocol MCP clients; older
// protocol versions cannot signal disconnect cancellation through the SDK, so
// long-running tools must rely on Config.ToolTimeout (or their own budget).
func (m *Mount) Handler() http.Handler {
	if m.disabled {
		return http.HandlerFunc(http.NotFound)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.inner == nil {
		opts := m.httpOpts
		if opts == nil {
			opts = &mcp.StreamableHTTPOptions{Stateless: true, PropagateRequestCancellation: true}
		}
		m.inner = mcp.NewStreamableHTTPHandler(m.get, opts)
	}
	return m.inner
}

// Server exposes the underlying SDK server so the product (or framework
// packages like devx) can register additional tools. Register through
// mcpx.AddTool, not raw mcp.AddTool: only the wrapper attaches the observer
// and the panic guard that keeps a tool handler panic from killing the
// process. Panics when the mount is disabled — calling it is a wiring bug, not
// a runtime condition.
func (m *Mount) Server() *mcp.Server {
	if m.disabled || m.server == nil {
		panic("mcpx: Server() on a disabled mount; check Config.Enabled at wiring time")
	}
	return m.server
}

// ToolResultText builds a plain-text tool result for the success path.
//
// Do NOT return a raw Go error from a tool handler to let the SDK pack it:
// the SDK copies err.Error() verbatim into the tool's text content, leaking
// SQL/transport details. Return mcpx.ToolErrorResult(err) for failures — it
// applies ToolErrorFrom's sanitization (unknown errors become E_INTERNAL) and
// carries structured retry guidance.
func ToolResultText(s string) (*mcp.CallToolResult, error) {
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: s}}}, nil
}

// RawArgs is a convenience for raw-schema tools: unmarshal the request's raw
// arguments into a typed struct. Used by framework-internal tools whose input
// shape is declared via a hand-written JSON schema.
//
// A decode failure returns a stable validation error without Go type/field
// names (the raw json error would otherwise reach the caller through the
// SDK's error-text path). The request must have been decoded by the SDK from
// a bounded body (MaxRequestBodyBytes protects the size).
func RawArgs(req *mcp.CallToolRequest, into any) error {
	if len(req.Params.Arguments) == 0 {
		return nil
	}
	if err := json.Unmarshal(req.Params.Arguments, into); err != nil {
		return webx.NewValidation("invalid tool arguments")
	}
	return nil
}
