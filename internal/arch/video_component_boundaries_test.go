package arch

// video_component_boundaries_test.go — 架构边界测试（remediation plan
// 2026-12-03-video-component-architecture-remediation.md Task 17 Step 1）：
//
//	V1  app 不 import 业务 quota 包、也不 import 同域 render 包（渲染运行时
//	    只经端口注入，依赖方向恒为 render → app）；
//	V2  adapters（http/mcp/…）不 import render 包——取消走 RenderService，
//	    截图/抽帧桥接契约住进 app（render 只提供实现）；
//	V3  render/app 两个包不再有包级渲染运行时/取消环境全局变量——全部改为
//	    显式实例注入（WorkerOption/WithPipeline、NewCanceler、CancelRegistry）。
//
// AST 检查只分析生产文件；*_test.go 豁免（测试可以继续用 render 的 fake
// 类型与桥接内部，不把测试依赖误判为生产耦合）。

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// videoBoundaryDir resolves a video-domain package directory relative to the
// repository root. The arch tests live in the ROOT module; the video domain
// lives in the example module (example/internal/video/...), so the plan's
// "example/..."-prefixed paths resolve under the root found by findModuleRoot.
func videoBoundaryDir(t *testing.T, rel string) string {
	t.Helper()
	root := findModuleRoot(t)
	dir := filepath.Join(root, filepath.FromSlash(rel))
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		t.Fatalf("video boundary check: %s not a directory under repo root: %v", rel, err)
	}
	return dir
}

// videoProductionGoFiles lists dir's non-test .go files. When recursive is
// set it walks subdirectories too (skipping testdata and hidden dirs).
// Build-tagged files (capx / !capx) are all included on purpose: the
// global-state check must see the capx build's slots even when the test
// binary itself was compiled without the tag.
func videoProductionGoFiles(t *testing.T, dir string, recursive bool) []string {
	t.Helper()
	var out []string
	if !recursive {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatalf("video boundary check: read %s: %v", dir, err)
		}
		for _, e := range entries {
			if e.IsDir() || filepath.Ext(e.Name()) != ".go" {
				continue
			}
			if isGoTestFile(e.Name()) {
				continue // *_test.go 豁免（plan Task 17 Step 1 明确）
			}
			out = append(out, filepath.Join(dir, e.Name()))
		}
	} else {
		err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				name := d.Name()
				if p != dir && (name == "testdata" || strings.HasPrefix(name, ".")) {
					return filepath.SkipDir
				}
				return nil
			}
			if filepath.Ext(d.Name()) != ".go" || isGoTestFile(d.Name()) {
				return nil // *_test.go 豁免（plan Task 17 Step 1 明确）
			}
			out = append(out, p)
			return nil
		})
		if err != nil {
			t.Fatalf("video boundary check: walk %s: %v", dir, err)
		}
	}
	if len(out) == 0 {
		t.Fatalf("video boundary check: no production .go files under %s", dir)
	}
	return out
}

// isGoTestFile reports whether a file name is a Go test source (suffix _test.go).
func isGoTestFile(name string) bool {
	return len(name) > len("_test.go") && name[len(name)-len("_test.go"):] == "_test.go"
}

func parseBoundaryFile(t *testing.T, path string) (*ast.File, *token.FileSet) {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatalf("video boundary check: parse %s: %v", path, err)
	}
	return f, fset
}

// assertImportsNotMatch fails when any production file in dirRel imports one
// of the forbidden package paths (exact import-path match).
func assertImportsNotMatch(t *testing.T, dirRel string, forbidden ...string) {
	t.Helper()
	recursive := filepath.Base(dirRel) == "adapters" // adapters 覆盖 http/mcp/… 子包
	for _, path := range videoProductionGoFiles(t, videoBoundaryDir(t, dirRel), recursive) {
		f, fset := parseBoundaryFile(t, path)
		for _, imp := range f.Imports {
			impPath, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				continue
			}
			for _, bad := range forbidden {
				if impPath == bad {
					t.Errorf("[%s] %s imports %s (line %d) — 依赖方向违规：渲染运行时/配额只能经端口注入，组合只发生在 cmd/app/main.go",
						filepath.Base(dirRel), filepath.ToSlash(path), bad, fset.Position(imp.Pos()).Line)
				}
			}
		}
	}
}

// assertNoPackageLevelVars fails when any production file in dirRel declares a
// package-level var whose name is in forbidden (the global-slot ban: runtime
// bridges and cancel environments must be injected instances, not vars).
func assertNoPackageLevelVars(t *testing.T, dirRel string, forbidden ...string) {
	t.Helper()
	bad := map[string]bool{}
	for _, name := range forbidden {
		bad[name] = true
	}
	for _, path := range videoProductionGoFiles(t, videoBoundaryDir(t, dirRel), false) {
		f, fset := parseBoundaryFile(t, path)
		for _, decl := range f.Decls {
			gd, ok := decl.(*ast.GenDecl)
			if !ok || gd.Tok != token.VAR {
				continue
			}
			for _, spec := range gd.Specs {
				vs, ok := spec.(*ast.ValueSpec)
				if !ok {
					continue
				}
				for _, name := range vs.Names {
					if bad[name.Name] {
						t.Errorf("[%s] %s declares package-level var %s (line %d) — 全局槽已废除：渲染运行时/取消环境必须是显式注入的实例",
							filepath.Base(dirRel), filepath.ToSlash(path), name.Name, fset.Position(vs.Pos()).Line)
					}
				}
			}
		}
	}
}

// TestVideoAppDoesNotImportBusinessQuotaOrRender (plan Task 17 Step 1, V1):
// the app package speaks to quota only through its own QuotaPort and never
// imports the render worker package (the runtime flows app → render via
// injection at the composition root, never the reverse).
func TestVideoAppDoesNotImportBusinessQuotaOrRender(t *testing.T) {
	assertImportsNotMatch(t, "example/internal/video/app",
		"github.com/haozing/ploykit/quota", "myproduct/internal/video/render")
}

// TestVideoAdaptersDoNotCallRenderDirectly (V2): HTTP/MCP faces call
// RenderService.Cancel and receive bridge instances via Deps — they never
// import the render package (its globals and package-level CancelByUser are
// gone).
func TestVideoAdaptersDoNotCallRenderDirectly(t *testing.T) {
	assertImportsNotMatch(t, "example/internal/video/adapters",
		"myproduct/internal/video/render")
}

// TestNoGlobalRenderRuntimeOrCancelEnv (V3): no package-level render runtime
// or cancel-environment slots survive. renderCancels was declared in the app
// package (render/cancel.go only READ it via the app helpers), so both
// packages are checked for their own former globals.
func TestNoGlobalRenderRuntimeOrCancelEnv(t *testing.T) {
	assertNoPackageLevelVars(t, "example/internal/video/render",
		"CapxRuntime", "cancelEnv", "snapshotter", "frameExtractor")
	assertNoPackageLevelVars(t, "example/internal/video/app",
		"renderCancels")
}
