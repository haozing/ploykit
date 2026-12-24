package acquisition

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestNoCrossDomainImports guards the composition-layer contract: the
// acquisition query reads framework tables with SQL and must not import any
// ploykit business-domain package (identity/workspace/billing/quota/admin/
// notify/audit/analytics/webhooks/schedule/settings/content). The wiring
// helper in example/cmd/app may import admin/adapters/http solely for
// adminhttp.PlatformAdminGuard().
func TestNoCrossDomainImports(t *testing.T) {
	domains := []string{
		"identity", "workspace", "billing", "quota", "admin", "notify",
		"audit", "analytics", "webhooks", "schedule", "settings", "content",
	}
	const ploykitModule = "github.com/haozing/ploykit/"

	checkImports := func(t *testing.T, file string, allow func(rel string) bool) {
		t.Helper()
		parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
		require.NoError(t, err, "parse %s", file)
		for _, imp := range parsed.Imports {
			path, err := strconv.Unquote(imp.Path.Value)
			require.NoError(t, err)
			if !strings.HasPrefix(path, ploykitModule) {
				continue
			}
			rel := strings.TrimPrefix(path, ploykitModule)
			assert.Truef(t, allow(rel), "%s imports forbidden ploykit package %q", file, path)
		}
	}

	// 1. The acquisition package itself may only depend on platform/* (the
	// HTTP handler uses platform/webx). No business domain at all.
	entries, err := os.ReadDir(".")
	require.NoError(t, err)
	checked := 0
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		checked++
		checkImports(t, name, func(rel string) bool {
			for _, d := range domains {
				if rel == d || strings.HasPrefix(rel, d+"/") {
					return false
				}
			}
			return strings.HasPrefix(rel, "platform/")
		})
	}
	require.Positive(t, checked, "expected at least one non-test source file")

	// 2. The route wiring helper may import admin/adapters/http for the
	// framework platform-admin guard and platform/*, but no other domain.
	wiring := filepath.Join("..", "..", "cmd", "app", "acquisition_wiring.go")
	if _, err := os.Stat(wiring); err == nil {
		checkImports(t, wiring, func(rel string) bool {
			if rel == "admin/adapters/http" {
				return true
			}
			for _, d := range domains {
				if rel == d || strings.HasPrefix(rel, d+"/") {
					return false
				}
			}
			return strings.HasPrefix(rel, "platform/")
		})
	} else {
		t.Logf("wiring helper not found at %s (skipped)", wiring)
	}
}
