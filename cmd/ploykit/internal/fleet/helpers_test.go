package fleet_test

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/haozing/ploykit/cmd/ploykit/internal/fleet"
	"github.com/haozing/ploykit/cmd/ploykit/internal/sitegen"
	"github.com/haozing/ploykit/templates"
	"github.com/haozing/ploykit/versions"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		data, err := os.ReadFile(filepath.Join(dir, "go.mod"))
		if err == nil && strings.Contains(string(data), "module github.com/haozing/ploykit") {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("could not locate repo root")
		}
		dir = parent
	}
}

func templateFiles(t *testing.T) map[string][]byte {
	t.Helper()
	files, err := sitegen.ReadTemplateFiles(templates.SiteFS())
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func copyFiles(in map[string][]byte) map[string][]byte {
	out := make(map[string][]byte, len(in))
	for k, v := range in {
		out[k] = append([]byte(nil), v...)
	}
	return out
}

func appendBytes(data []byte, suffix string) []byte {
	out := make([]byte, 0, len(data)+len(suffix))
	out = append(out, data...)
	out = append(out, suffix...)
	return out
}

// buildV1V2Templates returns two template fixtures: v1 is templates/site as-is;
// v2 changes cmd/app/main.go, changes deploy/Caddyfile (used for conflict tests)
// and adds cmd/app/version.go.
func buildV1V2Templates(t *testing.T) (v1, v2 map[string][]byte) {
	t.Helper()
	v1 = templateFiles(t)
	v2 = copyFiles(v1)
	v2["cmd/app/main.go"] = appendBytes(v2["cmd/app/main.go"], "\n// template v2 marker\n")
	v2["deploy/Caddyfile"] = appendBytes(v2["deploy/Caddyfile"], "\n# v2 caddy edit\n")
	v2["cmd/app/version.go"] = []byte("package main\n\nconst templateRevision = \"v2\"\n")
	return v1, v2
}

func newFixtureSite(t *testing.T, dir string, tpl map[string][]byte, version string) {
	t.Helper()
	man := versions.MustLoad()
	if _, err := sitegen.NewSite(sitegen.NewSiteOptions{
		Dir:             dir,
		Template:        sitegen.NewMemFS(tpl),
		TemplateVersion: version,
		GoModuleVersion: man.GoModule,
		NPMRanges:       man.NPM,
		Module:          "mysite",
		GeneratedFrom:   "ploykit " + man.GoModule,
	}); err != nil {
		t.Fatalf("NewSite %s (%s): %v", dir, version, err)
	}
}

func fixtureOptions(v1, v2 map[string][]byte) fleet.Options {
	store := map[string]fs.FS{
		"1.0.0": sitegen.NewMemFS(v1),
		"2.0.0": sitegen.NewMemFS(v2),
	}
	return fleet.Options{
		CurrentVersion:       "2.0.0",
		CurrentSchemaVersion: sitegen.SchemaVersion,
		GeneratedFrom:        "ploykit test",
		LoadTemplate: func(version string) (fs.FS, bool) {
			f, ok := store[version]
			return f, ok
		},
		HistoryVersions: []string{"1.0.0", "2.0.0"},
	}
}

func snapshotDir(t *testing.T, dir string) map[string][]byte {
	t.Helper()
	out := map[string][]byte{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		out[filepath.ToSlash(rel)] = data
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func assertSnapshotsEqual(t *testing.T, label string, before, after map[string][]byte) {
	t.Helper()
	if len(before) != len(after) {
		t.Fatalf("%s changed file count %d -> %d", label, len(before), len(after))
	}
	for p, b := range before {
		a, ok := after[p]
		if !ok {
			t.Fatalf("%s: file %s disappeared", label, p)
		}
		if !bytes.Equal(a, b) {
			t.Fatalf("%s: file %s changed", label, p)
		}
	}
}

func readFile(t *testing.T, dir, rel string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return data
}

func canonicalTemplatePath(t *testing.T, rel string) string {
	t.Helper()
	return filepath.Join(repoRoot(t), filepath.FromSlash(rel))
}
