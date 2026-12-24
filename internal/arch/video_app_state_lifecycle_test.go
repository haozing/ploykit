package arch

// video_app_state_lifecycle_test.go — 交付审计 P1-13 修复：包级状态的"生命
// 周期语义"检查。前置的 TestNoGlobalRenderRuntimeOrCancelEnv（V3）只拉黑已
// 知坏名字（renderCancels / CapxRuntime / cancelEnv…）——任何新的包级可变状
// 态（静态缓存、注册表、运行时槽）换一个名字就能溜进来，这正是 staticCache
// Default 当年的藏身处：一个普通 bool 包级变量，名字检查永远拦不住它。
//
// 本测试把检查升级为两半语义：
//
//	L1（构造纪律）  app 包生产文件里的每一个包级 var 都必须逐项出现在
//	                reviewedVideoAppPackageVars 受审清单里——新增即失败。
//	                修复路径是实例字段 + 构造注入（New*/With*），先例：
//	                staticCacheDefault → Projector.staticCache + WithStaticCache，
//	                renderCancels → CancelRegistry 实例。
//	L2（只读纪律）  受审名字在运行期不得被赋值（= / 复合赋值 / ++/-- / map
//	                元素与字段赋值）——清单条目必须是 init 期定形、此后只读。
//
// 两条合起来等价于：这个包不允许"包级可变状态"这个类别存在；要新增状态，
// 只能走实例化。范围：example/internal/video/app 的生产文件（含 capx 构建
// 标签文件；*_test.go 豁免——测试可以在自己的包里造全局 fixture，不构成生
// 产生命周期）。render 包的包级 var 全部是错误哨兵，已由 V3 的名字黑名单覆
// 盖；本文件聚焦 ProjectService/projector 所在的 app 包。

import (
	"go/ast"
	"go/token"
	"path/filepath"
	"testing"
)

// reviewedVideoAppPackageVars 是 video app 包包级 var 的完整受审清单：
// name → 类别。类别只做文档，不做豁免——每一类都受 L2 只读纪律约束。把新
// 名字加进来之前先问：这能不能是一个实例字段？能，就不许进清单。
var reviewedVideoAppPackageVars = map[string]string{
	// --- contract error sentinels（§4.6 错误码；init 期创建、此后只读）---
	"ErrNotFound":                    "error sentinel",
	"ErrVariantNotFound":             "error sentinel",
	"ErrVariantNotEmbeddable":        "error sentinel",
	"ErrVariantNotNodeBundle":        "error sentinel",
	"ErrVariantReviewFailed":         "error sentinel",
	"ErrNodePackageInvalid":          "error sentinel",
	"ErrRenderNotCancellable":        "error sentinel",
	"ErrSnapshotUnwired":             "error sentinel",
	"ErrSnapshotNotConfigured":       "error sentinel",
	"ErrSceneSourceConflict":         "error sentinel",
	"ErrProjectNotFound":             "error sentinel",
	"ErrRenderNotFound":              "error sentinel",
	"ErrVersionConflict":             "error sentinel",
	"ErrAnchorNotFound":              "error sentinel",
	"ErrRenderActive":                "error sentinel",
	"ErrNotConfigured":               "error sentinel",
	"ErrForbidden":                   "error sentinel",
	"ErrInternalPreview":             "error sentinel",
	"ErrAssetTooLarge":               "error sentinel",
	"ErrAssetUnsupported":            "error sentinel",
	"ErrAssetMismatch":               "error sentinel",
	"ErrAssetUndecodable":            "error sentinel",
	"ErrElementNotFound":             "error sentinel",
	"ErrVariantAlreadyReviewed":      "error sentinel",
	"ErrVariantNotVisuallyVerified":  "error sentinel",
	"ErrReviewEvidenceMissing":       "error sentinel",
	"ErrReviewEvidenceStale":         "error sentinel",
	"ErrReviewVisualFailed":          "error sentinel",
	"ErrVariantArtifactsUnavailable": "error sentinel",
	"ErrReviewVerdictConflict":       "error sentinel",
	"ErrReviewReportChanged":         "error sentinel",
	"ErrReviewReportNotFound":        "error sentinel",
	"ErrRenderNotReviewable":         "error sentinel",
	"ErrBeatAnalysisUnavailable":     "error sentinel",
	"errNoProbe":                     "error sentinel",

	// --- read-only validation tables（校验/词表 map；init 字面量后只读）---
	"validMixBlendModes":        "read-only validation table",
	"validFPS":                  "read-only validation table",
	"validEffects":              "read-only validation table",
	"validElementTypes":         "read-only validation table",
	"validAnimationTypes":       "read-only validation table",
	"validEasings":              "read-only validation table",
	"validWordSources":          "read-only validation table",
	"validTextAligns":           "read-only validation table",
	"validGradientTypes":        "read-only validation table",
	"validRoles":                "read-only validation table",
	"roleColorToken":            "read-only token table",
	"sceneContentExclude":       "read-only validation table",
	"supportedNodeCapabilities": "read-only validation table",
	"nodeCapabilityVocabulary":  "read-only validation table",
	"nonGoalCapabilities":       "read-only capability table",
	"NonGoals":                  "read-only doc table",

	// --- init-compiled matchers / templates（编译期定形、不可变使用）---
	"validFontFamilyRe": "init-compiled regexp",
	"transformOriginRe": "init-compiled regexp",
	"validCSSColorRe":   "init-compiled regexp",
	"validFontWeightRe": "init-compiled regexp",
	"bootTmpl":          "init-compiled template",

	// --- embed 资源（//go:embed；装载后只读）---
	"gsapFS":       "embed artifact",
	"builderFS":    "embed artifact",
	"consumerFS":   "embed artifact",
	"fontVFSubset": "embed artifact",

	// --- init-only default structs（取值方按值拷贝；直接改字段会被 L2 拦下）---
	"DefaultHostProfile": "init-only default struct",
	"DefaultNodeBudgets": "init-only default struct",
}

// assignableNames 提取一个赋值语句左值里"被写"的包级标识符：裸 ident、
// map 元素（index 目标）与字段（selector 目标）都算——给 validFPS[k] 赋值
// 就是给包级表赋值。DEFINE（:=）不算写包级变量，它声明的是新局部。
func assignableNames(lhs ast.Expr) []string {
	switch t := lhs.(type) {
	case *ast.Ident:
		return []string{t.Name}
	case *ast.IndexExpr:
		return assignableNames(t.X)
	case *ast.SelectorExpr:
		return assignableNames(t.X)
	default:
		return nil
	}
}

// TestVideoAppStateLifecycle（交付审计 P1-13）：L1 清单全覆盖 + L2 只读纪律，
// 见文件头注释。
func TestVideoAppStateLifecycle(t *testing.T) {
	dir := videoBoundaryDir(t, "example/internal/video/app")
	seen := map[string]bool{}

	for _, path := range videoProductionGoFiles(t, dir, false) {
		f, fset := parseBoundaryFile(t, path)
		base := filepath.Base(path)

		// L1: every package-level var must be in the reviewed inventory.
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
					seen[name.Name] = true
					if _, reviewed := reviewedVideoAppPackageVars[name.Name]; !reviewed {
						t.Errorf("[%s] line %d declares package-level var %s — 包级可变状态未受审：可变状态必须经构造注入（实例字段 + New*/With*；先例 staticCacheDefault→Projector.WithStaticCache、renderCancels→CancelRegistry）。若确属 init 期只读常量语义，先补 reviewedVideoAppPackageVars 再过审",
							base, fset.Position(vs.Pos()).Line, name.Name)
					}
				}
			}
		}

		// L2: reviewed names must never be ASSIGNED at runtime. Walk each
		// function body; track := -defined locals so a same-named shadow
		// never masks (nor fakes) a package-var write.
		for _, decl := range f.Decls {
			fd, ok := decl.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			locals := map[string]bool{}
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				switch s := n.(type) {
				case *ast.AssignStmt:
					if s.Tok == token.DEFINE {
						for _, e := range s.Lhs {
							if id, ok := e.(*ast.Ident); ok {
								locals[id.Name] = true
							}
						}
					}
				case *ast.RangeStmt:
					if s.Tok == token.DEFINE {
						for _, e := range []ast.Expr{s.Key, s.Value} {
							if id, ok := e.(*ast.Ident); ok {
								locals[id.Name] = true
							}
						}
					}
				}
				return true
			})
			report := func(pos ast.Node, name, kind string) {
				if locals[name] {
					return // shadowed local, not the package var
				}
				if _, reviewed := reviewedVideoAppPackageVars[name]; reviewed {
					t.Errorf("[%s] line %d assigns package-level var %s (%s) at runtime — 受审包级 var 在 init 后必须只读；可变状态请改为实例字段",
						base, fset.Position(pos.Pos()).Line, name, kind)
				}
			}
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				switch s := n.(type) {
				case *ast.AssignStmt:
					if s.Tok == token.DEFINE {
						return true
					}
					for _, e := range s.Lhs {
						for _, name := range assignableNames(e) {
							report(s, name, s.Tok.String())
						}
					}
				case *ast.RangeStmt:
					if s.Tok == token.DEFINE {
						return true
					}
					for _, e := range []ast.Expr{s.Key, s.Value} {
						if e == nil {
							continue
						}
						for _, name := range assignableNames(e) {
							report(s, name, "range-assign")
						}
					}
				case *ast.IncDecStmt:
					if id, ok := s.X.(*ast.Ident); ok {
						report(s, id.Name, "++/--")
					}
				}
				return true
			})
		}
	}

	// List hygiene: a reviewed name that no longer exists anywhere is stale —
	// prune it, otherwise the list rots into an exemption dump.
	for name := range reviewedVideoAppPackageVars {
		if !seen[name] {
			t.Errorf("reviewedVideoAppPackageVars lists %q but no such package-level var exists in the app package — prune the stale entry (清单只做受审账本，不做预留)", name)
		}
	}
}
