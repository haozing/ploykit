package renderx

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/evanw/esbuild/pkg/api"
)

// BuildOptions configures the SSR bundle esbuild build. Fields map one-to-one
// onto esbuild options of the same name; differences and constraints are in
// each field's comment.
type BuildOptions struct {
	EntryPoints []string

	AbsWorkingDir string

	NodePaths []string

	Alias map[string]string

	// Define passes esbuild build-time constant replacements through
	// (identifier → JS expression source), mirroring Vite's `define`: bare
	// identifiers Vite replaced in the client bundle (e.g. `__BUILD_DATE__`)
	// would otherwise be a ReferenceError when the SSR bundle evaluates and
	// fail the whole prerender (a common cause of ErrServerSuspense). Products
	// should map the same Vite config define here so both sides agree:
	//
	//	// vite.config.ts:  define: { __BUILD_DATE__: JSON.stringify(date) }
	//	// Go side (cmd/render):
	//	renderx.BuildSSRBundle(renderx.BuildOptions{
	//		Define: map[string]string{"__BUILD_DATE__": strconv.Quote(date)},
	//		// ...EntryPoints / AbsWorkingDir / NodePaths / Alias as before
	//	})
	//
	// Values must be valid JS expression source text: string literals need
	// their quotes (strconv.Quote / JSON.stringify output, not a bare string).
	// process.env.NODE_ENV is always injected as `"production"` by the
	// framework; a product key colliding with it is an error — the SSR bundle
	// is production-only by construction, and overriding it usually signals
	// swapped dev/prod wiring, which an error exposes instead of silently
	// picking a side. nil/empty map keeps byte-identical behavior.
	Define map[string]string
}

func BuildSSRBundle(opts BuildOptions) ([]byte, error) {
	if len(opts.EntryPoints) == 0 {
		return nil, errors.New("renderx: BuildSSRBundle 需要 EntryPoints")
	}
	define, err := ssrDefine(opts.Define)
	if err != nil {
		return nil, err
	}
	result := api.Build(api.BuildOptions{
		EntryPoints:   opts.EntryPoints,
		AbsWorkingDir: opts.AbsWorkingDir,
		Bundle:        true,
		Platform:      api.PlatformNeutral,
		Format:        api.FormatIIFE,
		Define:        define,
		JSX:           api.JSXAutomatic,
		MainFields:    []string{"module", "main"},
		NodePaths:     opts.NodePaths,
		Alias:         opts.Alias,
		Loader:        map[string]api.Loader{".css": api.LoaderEmpty},
		Sourcemap:     api.SourceMapNone,
		Write:         false,
		LogLevel:      api.LogLevelWarning,
	})
	if len(result.Errors) > 0 {
		msgs := make([]string, 0, len(result.Errors))
		for _, e := range result.Errors {
			msgs = append(msgs, e.Text)
		}
		return nil, fmt.Errorf("renderx: esbuild SSR 构建失败: %s", strings.Join(msgs, "; "))
	}
	if len(result.OutputFiles) == 0 {
		return nil, errors.New("renderx: esbuild 未产出输出文件")
	}
	return result.OutputFiles[0].Contents, nil
}

const nodeEnvDefine = "process.env.NODE_ENV"

// ssrDefine merges the product Define map with the framework-injected
// process.env.NODE_ENV (`"production"`). A collision is an error instead of
// either side silently winning: the SSR bundle exists only with production
// semantics (the sandbox has no process; define removes the references), and
// a product trying to override it likely wired dev/prod swapped — silently
// letting the wrong track through makes that hard to trace. With no product
// Define it returns the NODE_ENV-only map, byte-identical to history.
func ssrDefine(product map[string]string) (map[string]string, error) {
	define := make(map[string]string, len(product)+1)
	for k, v := range product {
		if k == nodeEnvDefine {
			return nil, fmt.Errorf("renderx: BuildOptions.Define 含 %q——它由框架恒注入 \"production\"（SSR bundle 只有 production 轨），不可覆盖；请检查 vite define 是否把 dev/prod 值接反", k)
		}
		define[k] = v
	}
	define[nodeEnvDefine] = `"production"`
	return define, nil
}

func DefaultSSRAliases(webDir, packagesDir string) map[string]string {
	nodeModules := filepath.Join(webDir, "node_modules")
	return map[string]string{
		"react":                 filepath.Join(nodeModules, "react"),
		"react/jsx-runtime":     filepath.Join(nodeModules, "react", "jsx-runtime.js"),
		"react/jsx-dev-runtime": filepath.Join(nodeModules, "react", "jsx-dev-runtime.js"),
		"react-dom":             filepath.Join(nodeModules, "react-dom"),
		// Pin react-router to its production entry points: the package's root
		// module/main both point at dist/development, and a directory alias
		// would resolve to the development build in the SSR bundle (larger,
		// warning-laden, and diverging from the Vite client's production
		// router). react-router/dom has the same shape.
		"react-router":     filepath.Join(nodeModules, "react-router", "dist", "production", "index.mjs"),
		"react-router/dom": filepath.Join(nodeModules, "react-router", "dist", "production", "dom-export.mjs"),
		"react-router-dom": filepath.Join(nodeModules, "react-router-dom"),
		// Pinned to the consumer's copy: the runtime package imports the same
		// module for its RouterProvider/hooks, and two copies (a nested node_modules
		// copy next to a hoisted one) mean two React contexts — the router hooks
		// read null and every static route suspends to an empty page.
		"@tanstack/react-router": filepath.Join(nodeModules, "@tanstack", "react-router"),

		"@tanstack/react-query": filepath.Join(nodeModules, "@tanstack", "react-query"),
		"@ploykit/ui":           filepath.Join(packagesDir, "ui", "src"),
		"@ploykit/client":       filepath.Join(packagesDir, "client", "src"),
		"@ploykit/runtime":      filepath.Join(packagesDir, "runtime", "src"),
	}
}
