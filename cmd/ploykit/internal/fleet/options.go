package fleet

import (
	"context"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"time"

	"github.com/haozing/ploykit/cmd/ploykit/internal/sitegen"
	"github.com/haozing/ploykit/cmd/ploykit/internal/upgrade"
)

// DefaultProbeTimeout is the per-request timeout for /healthz and /readyz
// probes when Options.ProbeTimeout is zero.
const DefaultProbeTimeout = 5 * time.Second

// Options carries the generation/upgrade engine dependencies and process hooks
// shared by status and upgrade runs. Production wiring comes from the ploykit
// command (versions manifest + embedded template store); tests inject fixtures.
type Options struct {
	CurrentVersion       string
	CurrentSchemaVersion int
	GeneratedFrom        string
	// LoadTemplate returns the template filesystem for a version (same loader
	// used by `ploykit site upgrade`).
	LoadTemplate func(version string) (fs.FS, bool)
	// HistoryVersions lists the available snapshot versions.
	HistoryVersions []string
	// RenderGenerated overrides the generator renderer (tests).
	RenderGenerated func(version string, answers sitegen.Answers, templateFS fs.FS) (map[string][]byte, error)

	// HTTPClient overrides the client used for status probes (tests).
	HTTPClient *http.Client
	// ProbeTimeout bounds one health probe (default DefaultProbeTimeout).
	ProbeTimeout time.Duration

	Stdout io.Writer
	Stderr io.Writer

	// RunCmd runs the deploy command in the site directory. Nil uses
	// DefaultRunCmd (inherits stdout/stderr/stdin).
	RunCmd func(ctx context.Context, dir, name string, args ...string) error
}

// DefaultRunCmd runs name with args in dir, inheriting the process's standard
// streams.
func DefaultRunCmd(ctx context.Context, dir, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func (o Options) stdout() io.Writer {
	if o.Stdout != nil {
		return o.Stdout
	}
	return os.Stdout
}

func (o Options) stderr() io.Writer {
	if o.Stderr != nil {
		return o.Stderr
	}
	return os.Stderr
}

func (o Options) probeTimeout() time.Duration {
	if o.ProbeTimeout > 0 {
		return o.ProbeTimeout
	}
	return DefaultProbeTimeout
}

func upgradeOptions(dir string, check bool, opts Options) upgrade.Options {
	return upgrade.Options{
		Dir:                  dir,
		CurrentVersion:       opts.CurrentVersion,
		LoadTemplate:         opts.LoadTemplate,
		HistoryVersions:      opts.HistoryVersions,
		RenderGenerated:      opts.RenderGenerated,
		Check:                check,
		CurrentSchemaVersion: opts.CurrentSchemaVersion,
		GeneratedFrom:        opts.GeneratedFrom,
	}
}
