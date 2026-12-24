package arch

import (
	"context"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// moduleRoot locates factory/ from this test file's path.
func moduleRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
}

func runGoList(t *testing.T, root string, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", append([]string{"list"}, args...)...)
	cmd.Dir = root
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go list %v failed: %v\n%s", args, err, out)
	}
	return string(out)
}

func TestFactoryNeverImportsPloykit(t *testing.T) {
	root := moduleRoot(t)
	out := runGoList(t, root, "-deps", "-test", "./...")
	for _, line := range strings.Split(out, "\n") {
		pkg := strings.TrimSpace(line)
		if pkg == "" {
			continue
		}
		if pkg == "github.com/haozing/ploykit" || strings.HasPrefix(pkg, "github.com/haozing/ploykit/") {
			t.Errorf("factory must never import ploykit package %q", pkg)
		}
	}
}

func TestFactoryDoesNotRequirePloykitModule(t *testing.T) {
	root := moduleRoot(t)
	out := runGoList(t, root, "-m", "-f", "{{.Path}}", "all")
	for _, line := range strings.Split(out, "\n") {
		mod := strings.TrimSpace(line)
		if mod == "" {
			continue
		}
		if mod == "github.com/haozing/ploykit" || strings.HasPrefix(mod, "github.com/haozing/ploykit/") {
			t.Errorf("factory must not depend on ploykit module %q", mod)
		}
	}
}
