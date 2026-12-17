package sitegen

import (
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/haozing/ploykit/templates"
	"github.com/haozing/ploykit/versions"
)

func findRepoRoot(t *testing.T) string {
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
			t.Fatal("could not find repo root")
		}
		dir = parent
	}
}

func manifestOpts(t *testing.T, dir string) NewSiteOptions {
	t.Helper()
	man, err := versions.Load()
	if err != nil {
		t.Fatal(err)
	}
	return NewSiteOptions{
		Dir:             dir,
		Template:        templates.SiteFS(),
		TemplateVersion: man.Template,
		GoModuleVersion: man.GoModule,
		NPMRanges:       man.NPM,
	}
}

func TestNewSiteDefaultMatchesTemplate(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "site")
	opts := manifestOpts(t, dir)
	res, err := NewSite(opts)
	if err != nil {
		t.Fatalf("NewSite: %v", err)
	}
	if res.SiteName != "MySite" || res.Module != "mysite" || res.WebPackage != "mysite-web" {
		t.Fatalf("unexpected result: %+v", res)
	}
	if res.FileCount == 0 {
		t.Fatal("no files generated")
	}
	siteFS := templates.SiteFS()
	// Generated files and site.yaml must match the template byte-for-byte.
	for _, p := range []string{PathSiteYAML, PathSiteGo, PathSiteConfig, PathRoutesTable, PathWebIndex, PathLlmsTxt} {
		want, err := fs.ReadFile(siteFS, p)
		if err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(p)))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s does not match template source", p)
		}
	}
	// All other copied files except go.mod (version/replace rewrite) are
	// identical to the template too.
	tplFiles, err := ReadTemplateFiles(siteFS)
	if err != nil {
		t.Fatal(err)
	}
	for p, want := range tplFiles {
		if p == "go.mod" || p == "web/package.json" || p == PathWebIndex {
			continue
		}
		got, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(p)))
		if err != nil {
			t.Fatalf("missing %s: %v", p, err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s changed unexpectedly", p)
		}
	}
	// Non-local go.mod pins the published module version and drops replace.
	goMod, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	gm := string(goMod)
	if !strings.Contains(gm, "module mysite\n") {
		t.Errorf("go.mod module line:\n%s", gm)
	}
	if !strings.Contains(gm, "github.com/haozing/ploykit "+versions.MustLoad().GoModule) {
		t.Errorf("go.mod missing pinned framework version:\n%s", gm)
	}
	if strings.Contains(gm, "replace github.com/haozing/ploykit") {
		t.Errorf("non-local go.mod must not contain replace:\n%s", gm)
	}
	// package.json keeps name and manifest ranges.
	pkgJSON, err := os.ReadFile(filepath.Join(dir, "web", "package.json"))
	if err != nil {
		t.Fatal(err)
	}
	var pkg struct {
		Name            string            `json:"name"`
		Dependencies    map[string]string `json:"dependencies"`
		DevDependencies map[string]string `json:"devDependencies"`
		Overrides       map[string]any    `json:"overrides"`
		Resolutions     map[string]any    `json:"resolutions"`
		Workspaces      any               `json:"workspaces"`
	}
	if err := json.Unmarshal(pkgJSON, &pkg); err != nil {
		t.Fatal(err)
	}
	if pkg.Name != "mysite-web" {
		t.Errorf("package name = %q", pkg.Name)
	}
	for name, rng := range versions.MustLoad().NPM {
		if pkg.Dependencies[name] != rng {
			t.Errorf("dep %s = %q want %q", name, pkg.Dependencies[name], rng)
		}
	}
	for _, deps := range []map[string]string{pkg.Dependencies, pkg.DevDependencies} {
		for dep, spec := range deps {
			low := strings.ToLower(spec)
			for _, prefix := range []string{"file:", "link:", "portal:", "workspace:"} {
				if strings.HasPrefix(low, prefix) {
					t.Errorf("non-local %s uses local override %q", dep, spec)
				}
			}
			if strings.HasPrefix(spec, ".") || strings.HasPrefix(spec, "/") || strings.HasPrefix(spec, `\`) || (len(spec) > 2 && spec[1] == ':' && (spec[0] >= 'A' && spec[0] <= 'Z' || spec[0] >= 'a' && spec[0] <= 'z')) {
				t.Errorf("non-local %s uses local path %q", dep, spec)
			}
			if strings.HasPrefix(dep, "@ploykit/") {
				if _, ok := versions.MustLoad().NPM[dep]; !ok {
					t.Errorf("non-local generated package depends on %s missing from versions.json", dep)
				}
			}
		}
	}
	if len(pkg.Overrides) > 0 || len(pkg.Resolutions) > 0 || pkg.Workspaces != nil {
		t.Errorf("non-local package.json must not carry overrides/resolutions/workspaces: %s", pkgJSON)
	}
	if _, err := os.Lstat(filepath.Join(dir, "web", "node_modules")); !os.IsNotExist(err) {
		t.Errorf("non-local generated site must not have web/node_modules: %v", err)
	}
	// Manifest hashes match the files on disk and cover every generated file.
	man, err := ReadManifest(dir)
	if err != nil {
		t.Fatal(err)
	}
	if man.Template != TemplateName || man.Version != versions.MustLoad().Template || man.SchemaVersion != SchemaVersion {
		t.Errorf("manifest header: %+v", man)
	}
	if man.Answers.Name != "MySite" || man.Answers.Collections[0].Key != "guides" {
		t.Errorf("manifest answers: %+v", man.Answers)
	}
	if man.GeneratedFrom != "ploykit "+versions.MustLoad().GoModule {
		t.Errorf("generated_from = %q", man.GeneratedFrom)
	}
	onDisk := map[string]bool{}
	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		rel = filepath.ToSlash(rel)
		if rel == ManifestFile {
			return nil
		}
		onDisk[rel] = true
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rec, ok := man.Files[rel]
		if !ok {
			t.Errorf("manifest missing file %s", rel)
			return nil
		}
		if rec.SHA256 != HashBytes(data) {
			t.Errorf("hash mismatch for %s", rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for rel := range man.Files {
		if !onDisk[rel] {
			t.Errorf("manifest lists missing file %s", rel)
		}
	}
	// Spot-check ownership classification.
	owners := map[string]string{
		PathSiteYAML:                  OwnerAnswers,
		PathSiteGo:                    OwnerAnswers,
		PathSiteConfig:                OwnerAnswers,
		PathRoutesTable:               OwnerAnswers,
		PathWebIndex:                  OwnerAnswers,
		PathLlmsTxt:                   OwnerAnswers,
		"web/src/theme.css":           OwnerSite,
		"web/src/pages/Home.tsx":      OwnerSite,
		"web/src/templates/index.tsx": OwnerSite,
		"cmd/app/main.go":             OwnerTemplate,
		"deploy/Dockerfile":           OwnerTemplate,
		"go.mod":                      OwnerTemplate,
		"web/package.json":            OwnerTemplate,
	}
	for p, want := range owners {
		if got := man.Files[p].Owner; got != want {
			t.Errorf("owner(%s) = %q want %q", p, got, want)
		}
	}
	// Re-running into a non-empty directory must fail.
	if _, err := NewSite(opts); err == nil || !strings.Contains(err.Error(), "not empty") {
		t.Errorf("expected non-empty error, got %v", err)
	}
}

func TestNewSiteCustomBriefModuleRewrite(t *testing.T) {
	brief := []byte(`name: Bead Size
domain: beadsize.com
lang: en
default_lang: en
theme: default
collections:
  - key: guides
    base: /guides
    pageSize: 10
    tags: true
    templates: [article, comparison]
  - key: news
    base: /news
    pageSize: 5
    tags: false
    templates: [article]
integrations:
  ga4: ""
  indexnow: true
  gsc_verification: ""
pages: [home, about]
`)
	briefPath := filepath.Join(t.TempDir(), "brief.yaml")
	if err := os.WriteFile(briefPath, brief, 0o644); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "bead")
	opts := manifestOpts(t, dir)
	opts.Brief = brief
	res, err := NewSite(opts)
	if err != nil {
		t.Fatalf("NewSite: %v", err)
	}
	if res.Module != "beadsize" || res.WebPackage != "beadsize-web" || res.SiteName != "Bead Size" {
		t.Fatalf("unexpected result: %+v", res)
	}
	mainGo, _ := os.ReadFile(filepath.Join(dir, "cmd", "app", "main.go"))
	if !strings.Contains(string(mainGo), `"beadsize/internal/site"`) || strings.Contains(string(mainGo), `"mysite/`) {
		t.Errorf("module import not rewritten:\n%s", mainGo)
	}
	renderGo, _ := os.ReadFile(filepath.Join(dir, "cmd", "render", "main.go"))
	if !strings.Contains(string(renderGo), `"beadsize/internal/site"`) {
		t.Error("cmd/render import not rewritten")
	}
	goMod, _ := os.ReadFile(filepath.Join(dir, "go.mod"))
	if !strings.Contains(string(goMod), "module beadsize\n") {
		t.Errorf("go.mod module not rewritten:\n%s", goMod)
	}
	pkgJSON, _ := os.ReadFile(filepath.Join(dir, "web", "package.json"))
	if !strings.Contains(string(pkgJSON), `"name": "beadsize-web"`) {
		t.Errorf("package name not rewritten:\n%s", pkgJSON)
	}
	siteGo, _ := os.ReadFile(filepath.Join(dir, "internal", "site", "site.go"))
	for _, want := range []string{`Name:        "Bead Size"`, `Key:      "news"`, `BasePath: "/news"`, `PageSize: 10`} {
		if !strings.Contains(string(siteGo), want) {
			t.Errorf("site.go missing %q", want)
		}
	}
	cfg, _ := os.ReadFile(filepath.Join(dir, "web", "src", "lib", "site-config.ts"))
	if !strings.Contains(string(cfg), "export const SITE_NAME = 'Bead Size'") || !strings.Contains(string(cfg), "key: 'news'") {
		t.Errorf("site-config not rendered:\n%s", cfg)
	}
	routes, _ := os.ReadFile(filepath.Join(dir, "web", "src", "routes-table.tsx"))
	if !strings.Contains(string(routes), `'/news/lang/:lang/tag/:tag': { component: SiteContentTagLang, render: 'static' },`) {
		t.Errorf("routes-table missing news routes")
	}
	man, err := ReadManifest(dir)
	if err != nil {
		t.Fatal(err)
	}
	if man.Answers.Name != "Bead Size" || len(man.Answers.Collections) != 2 || man.Answers.Collections[0].PageSize != 10 {
		t.Errorf("manifest answers: %+v", man.Answers)
	}
	// The brief omits integrations.llms_txt (default false): the template's
	// default llms.txt must not leak into the generated site.
	if _, err := os.Stat(filepath.Join(dir, "web", "public", "llms.txt")); !os.IsNotExist(err) {
		t.Errorf("llms.txt generated without integrations.llms_txt: %v", err)
	}
	if _, ok := man.Files[PathLlmsTxt]; ok {
		t.Errorf("manifest should not list disabled llms.txt")
	}

	// Enabling llms_txt generates the optional file from the brief answers.
	llmsBrief := []byte(`name: Bead Size
description: Bead sizing made simple.
domain: beadsize.com
lang: en
collections:
  - key: guides
    base: /guides
    pageSize: 10
    tags: true
    templates: [article, comparison, alternative]
integrations:
  llms_txt: true
pages: [home, about]
`)
	dirLlms := filepath.Join(t.TempDir(), "bead-llms")
	optsLlms := manifestOpts(t, dirLlms)
	optsLlms.Brief = llmsBrief
	if _, err := NewSite(optsLlms); err != nil {
		t.Fatalf("NewSite llms: %v", err)
	}
	llmsData, err := os.ReadFile(filepath.Join(dirLlms, "web", "public", "llms.txt"))
	if err != nil {
		t.Fatalf("llms.txt not generated: %v", err)
	}
	llms := string(llmsData)
	for _, want := range []string{
		"# Bead Size",
		"> Bead sizing made simple.",
		"- [Home](https://beadsize.com/)",
		"- [Guides](https://beadsize.com/guides): Guides collection (templates: article, comparison, alternative)",
	} {
		if !strings.Contains(llms, want) {
			t.Errorf("generated llms.txt missing %q:\n%s", want, llms)
		}
	}
	manLlms, err := ReadManifest(dirLlms)
	if err != nil {
		t.Fatal(err)
	}
	if rec, ok := manLlms.Files[PathLlmsTxt]; !ok || rec.Owner != OwnerAnswers || rec.SHA256 != HashBytes(llmsData) {
		t.Errorf("manifest llms.txt record wrong: %+v ok=%v", rec, ok)
	}

	// Explicit --module with a path yields last-segment web package name.
	dir2 := filepath.Join(t.TempDir(), "site2")
	opts2 := manifestOpts(t, dir2)
	opts2.Brief = brief
	opts2.Module = "example.com/acme/bead-tool"
	res2, err := NewSite(opts2)
	if err != nil {
		t.Fatalf("NewSite explicit module: %v", err)
	}
	if res2.WebPackage != "bead-tool-web" {
		t.Errorf("web package = %q", res2.WebPackage)
	}
	mainGo2, _ := os.ReadFile(filepath.Join(dir2, "cmd", "app", "main.go"))
	if !strings.Contains(string(mainGo2), `"example.com/acme/bead-tool/internal/site"`) {
		t.Error("explicit module import not rewritten")
	}
}

func TestNewSiteLocalMode(t *testing.T) {
	root := findRepoRoot(t)
	dir := filepath.Join(t.TempDir(), "local-site")
	opts := manifestOpts(t, dir)
	opts.Local = true
	opts.RepoRoot = root
	if _, err := NewSite(opts); err != nil {
		t.Fatalf("NewSite local: %v", err)
	}
	slashRoot := filepath.ToSlash(root)
	goMod, _ := os.ReadFile(filepath.Join(dir, "go.mod"))
	if !strings.Contains(string(goMod), "replace github.com/haozing/ploykit => "+slashRoot) {
		t.Errorf("go.mod missing local replace %q:\n%s", slashRoot, goMod)
	}
	if !strings.Contains(string(goMod), "github.com/haozing/ploykit v0.0.0") {
		t.Errorf("local go.mod should require v0.0.0:\n%s", goMod)
	}
	pkgJSON, _ := os.ReadFile(filepath.Join(dir, "web", "package.json"))
	for pkg, suffix := range map[string]string{"@ploykit/client": "client", "@ploykit/hooks": "hooks", "@ploykit/runtime": "runtime", "@ploykit/ui": "ui", "@ploykit/vite": "vite"} {
		want := `"` + pkg + `": "file:` + slashRoot + `/packages/` + suffix + `"`
		if !strings.Contains(string(pkgJSON), want) {
			t.Errorf("package.json missing %s\n%s", want, pkgJSON)
		}
	}
}

func TestNewSiteErrors(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "bad")
	opts := manifestOpts(t, dir)
	opts.Brief = []byte("name: X\ndomain: x.com\nlang: en\n")
	if _, err := NewSite(opts); err == nil {
		t.Error("expected validation error for missing collections")
	}
	if _, err := os.Stat(dir); err == nil {
		t.Error("target directory should not be created on validation failure")
	}
	opts = manifestOpts(t, dir)
	opts.Module = "bad module"
	if _, err := NewSite(opts); err == nil {
		t.Error("expected invalid module error")
	}
}

func TestNewSiteLocalBuilds(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping go build smoke test in -short mode")
	}
	root := findRepoRoot(t)
	dir := filepath.Join(t.TempDir(), "build-site")
	opts := manifestOpts(t, dir)
	opts.Local = true
	opts.RepoRoot = root
	if _, err := NewSite(opts); err != nil {
		t.Fatalf("NewSite: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", "build", "./...")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOFLAGS=-mod=mod", "GOWORK=off")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("generated site go build failed: %v\n%s", err, out)
	}
}
