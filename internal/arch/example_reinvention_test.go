package arch

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

type reinventionFeature struct {
	pattern string
	why     string
}

// exampleReinventionFeatures are framework capabilities already provided by
// platform/*; product code must call the framework helper instead of
// hand-rolling its own copy.
var exampleReinventionFeatures = []reinventionFeature{
	{
		pattern: "Access-Control-Allow-Origin",
		why:     "已有 webx.CORS（platform/webx/cors.go），禁止手写 CORS",
	},
	{
		pattern: "workspace:",
		why:     "已有 wsx.WorkspaceScope（platform/wsx/register.go），禁止手拼 scope 前缀",
	},
	{
		pattern: "23505",
		why:     "已有 pg.IsUniqueViolation / pg.AsDuplicate（platform/pg/pg.go），禁止手写 23505 判定",
	},
	{
		pattern: "compress/gzip",
		why:     "已有 webx.Gzip（platform/webx/gzip.go），禁止手写 gzip 中间件",
	},
}

type reinventionHit struct {
	feature string
	value   string
	line    int
}

func matchesReinvention(feature, value string) bool {
	switch feature {
	case "Access-Control-Allow-Origin":
		return strings.EqualFold(value, "Access-Control-Allow-Origin")
	case "workspace:":
		// Covers `"workspace:" + id`, `fmt.Sprintf("workspace:%s", id)` and
		// similar format strings, without flagging prose like "workspace: ...".
		if value == "workspace:" {
			return true
		}
		if !strings.HasPrefix(value, "workspace:") {
			return false
		}
		rest := value[len("workspace:"):]
		for rest != "" {
			if rest[0] != '%' || len(rest) < 2 {
				return false
			}
			rest = rest[2:]
		}
		return true
	case "23505":
		return value == "23505"
	case "compress/gzip":
		return value == "compress/gzip"
	}
	return false
}

// constString evaluates a string constant expression (literal, concatenation of
// literals) so `"Access-Control-" + "Allow-Origin"` cannot dodge the check.
func constString(expr ast.Expr) (string, bool) {
	switch e := expr.(type) {
	case *ast.BasicLit:
		if e.Kind != token.STRING {
			return "", false
		}
		s, err := strconv.Unquote(e.Value)
		return s, err == nil
	case *ast.ParenExpr:
		return constString(e.X)
	case *ast.BinaryExpr:
		if e.Op != token.ADD {
			return "", false
		}
		left, ok1 := constString(e.X)
		right, ok2 := constString(e.Y)
		if !ok1 || !ok2 {
			return "", false
		}
		return left + right, true
	case *ast.Ident:
		return "", false
	}
	return "", false
}

func intValue(lit *ast.BasicLit) (int64, bool) {
	if lit.Kind != token.INT {
		return 0, false
	}
	v, err := strconv.ParseInt(strings.ReplaceAll(lit.Value, "_", ""), 0, 64)
	return v, err == nil
}

func reinventionHits(f *ast.File, fset *token.FileSet) []reinventionHit {
	var hits []reinventionHit
	seen := map[string]bool{}
	report := func(feature, value string, pos token.Pos) {
		key := feature + "\x00" + value + "\x00" + strconv.Itoa(int(pos))
		if seen[key] {
			return
		}
		seen[key] = true
		hits = append(hits, reinventionHit{
			feature: feature,
			value:   value,
			line:    fset.Position(pos).Line,
		})
	}

	// Imports are checked as AST ImportSpec paths, never as raw text.
	for _, imp := range f.Imports {
		if imp.Path == nil {
			continue
		}
		if path, err := strconv.Unquote(imp.Path.Value); err == nil {
			for _, feat := range exampleReinventionFeatures {
				if matchesReinvention(feat.pattern, path) {
					report(feat.pattern, path, imp.Path.Pos())
				}
			}
		}
	}

	ast.Inspect(f, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.BasicLit:
			if node.Kind == token.STRING {
				if s, err := strconv.Unquote(node.Value); err == nil {
					for _, feat := range exampleReinventionFeatures {
						if feat.pattern == "compress/gzip" {
							continue // import path only
						}
						if matchesReinvention(feat.pattern, s) {
							report(feat.pattern, s, node.Pos())
						}
					}
				}
			} else if node.Kind == token.INT {
				if v, ok := intValue(node); ok && v == 23505 {
					report("23505", "23505", node.Pos())
				}
			}
		case *ast.BinaryExpr:
			if node.Op != token.ADD {
				return true
			}
			if s, ok := constString(node); ok {
				for _, feat := range exampleReinventionFeatures {
					if feat.pattern == "compress/gzip" {
						continue
					}
					if matchesReinvention(feat.pattern, s) {
						report(feat.pattern, s, node.Pos())
					}
				}
			}
		}
		return true
	})
	return hits
}

func TestExampleNoReinvention(t *testing.T) {
	root := filepath.Join("..", "..", "example")
	webDir := filepath.Join(root, "web")
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case "node_modules", ".git", "dist":
				return fs.SkipDir
			}
			// Only the frontend build dir is skipped; a Go package under a
			// directory named web elsewhere must still be checked.
			if path == webDir {
				return fs.SkipDir
			}
			return nil
		}
		// Test files are exempt: assertions and fixtures legitimately mention
		// raw headers/SQLSTATE codes. Non-test product code is guarded.
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, path, data, parser.SkipObjectResolution)
		if err != nil {
			t.Errorf("解析 %s 失败: %v", filepath.ToSlash(path), err)
			return nil
		}
		rel := filepath.ToSlash(path)
		for _, hit := range reinventionHits(file, fset) {
			why := ""
			for _, feat := range exampleReinventionFeatures {
				if feat.pattern == hit.feature {
					why = feat.why
				}
			}
			t.Errorf("%s:%d 命中特征 %q：%s", rel, hit.line, hit.feature, why)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk example: %v", err)
	}
}

func TestReinventionDetectorHandlesEquivalentForms(t *testing.T) {
	src := `package p

import (
	"compress/gzip"
	_ "fmt"
)

func f(h map[string]string, id string) string {
	h["access-control-allow-origin"] = "*"
	h["Access-Control-"+"Allow-Origin"] = "*"
	s := ` + "`" + `23505` + "`" + `
	n := 23505
	scope := "workspace:" + id
	_ = gzip.NewWriter(nil) // 23505 comment only: ignored
	// Access-Control-Allow-Origin comment only
	return s + scope + string(rune(n))
}
`
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "fixture.go", src, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	hits := reinventionHits(file, fset)
	want := map[string]int{
		"Access-Control-Allow-Origin": 2,
		"23505":                       2,
		"workspace:":                  1,
		"compress/gzip":               1,
	}
	got := map[string]int{}
	for _, h := range hits {
		got[h.feature]++
	}
	for k, n := range want {
		if got[k] != n {
			t.Errorf("feature %q hits = %d, want %d (all hits: %+v)", k, got[k], n, hits)
		}
	}
}

func TestReinventionDetectorIgnoresProse(t *testing.T) {
	src := `package p

const msg = "known project in this workspace: membership decides"
const fmtMsg = "with 23505 in prose is not a code match"
`
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "fixture.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	if hits := reinventionHits(file, fset); len(hits) != 0 {
		t.Errorf("prose should not match: %+v", hits)
	}
}
