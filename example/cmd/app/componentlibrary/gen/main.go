// Command gen regenerates manifest.gen.json — the embedded mirror of the
// frozen component library (tovideo/component-library/manifest.json plus
// each entry's top-level input keys).
//
// Run it through `go generate ./cmd/app/componentlibrary` (the directive in
// library.go), or directly from the example module:
//
//	go run ./cmd/app/componentlibrary/gen
//
// The output is deterministic, so a regeneration that changes nothing is a
// no-op diff; the drift test in library_test.go fails when the frozen library
// moved and nobody regenerated.
package main

import (
	"fmt"
	"os"
	"path/filepath"

	"myproduct/cmd/app/componentlibrary"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "componentlibrary/gen:", err)
		os.Exit(1)
	}
}

func run() error {
	// The mirror lives next to library.go. go:generate (and `go run ./gen`
	// from the package) start IN the package; `go run` from the module root
	// does not — resolve the package directory from either.
	pkgDir := mustPackageDir(mustWD())
	libraryDir, ok := componentlibrary.FindLibraryDir(pkgDir)
	if !ok {
		return fmt.Errorf("tovideo/component-library/manifest.json not found above %s", pkgDir)
	}
	out, err := componentlibrary.Build(libraryDir)
	if err != nil {
		return err
	}
	target := filepath.Join(pkgDir, "manifest.gen.json")
	if prev, err := os.ReadFile(target); err == nil && string(prev) == string(out) {
		fmt.Println("manifest.gen.json is up to date")
		return nil
	}
	if err := os.WriteFile(target, out, 0o644); err != nil {
		return err
	}
	fmt.Printf("wrote %s (%d bytes)\n", target, len(out))
	return nil
}

func mustPackageDir(wd string) string {
	for _, candidate := range []string{wd, filepath.Join(wd, "cmd", "app", "componentlibrary")} {
		if _, err := os.Stat(filepath.Join(candidate, "library.go")); err == nil {
			return candidate
		}
	}
	panic("componentlibrary/gen: run from the componentlibrary package (go generate ./cmd/app/componentlibrary)")
}

func mustWD() string {
	wd, err := os.Getwd()
	if err != nil {
		panic(err)
	}
	return wd
}
