package main

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/haozing/ploykit/cmd/ploykit/internal/sitegen"
	"github.com/haozing/ploykit/cmd/ploykit/internal/upgrade"
	"github.com/haozing/ploykit/templates"
	"github.com/haozing/ploykit/versions"
)

func runCLI(args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := run(args, &out, &errb)
	return code, out.String(), errb.String()
}

func repoRootFromTest(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("repo root not found")
		}
		dir = parent
	}
}

func TestVersionCommand(t *testing.T) {
	code, out, errOut := runCLI("version")
	if code != exitOK || errOut != "" {
		t.Fatalf("version exit=%d stderr=%q", code, errOut)
	}
	man := versions.MustLoad()
	want := "ploykit "
	if !strings.HasPrefix(out, want) || !strings.HasSuffix(out, "template "+man.Template+"\n") {
		t.Fatalf("unexpected version output %q", out)
	}
	// Help exits 0.
	for _, arg := range []string{"--help", "-h", "help"} {
		if code, out, _ := runCLI(arg); code != exitOK || !strings.Contains(out, "Usage:") {
			t.Errorf("%s: exit=%d out=%q", arg, code, out)
		}
	}
}

func TestUsageErrors(t *testing.T) {
	cases := [][]string{
		{},
		{"bogus"},
		{"new-site"},
		{"new-site", "--unknown", "x"},
		{"new-site", "--local=true", "x"},
		{"new-site", "a", "b"},
		{"new-site", "--brief"},
		{"new-site", "--repo", "/tmp", "x"},
		{"site"},
		{"site", "bogus"},
		{"site", "render", "--nope"},
		{"site", "render", "extra"},
		{"site", "render", "--dir"},
		{"site", "render", "--check=1"},
		{"site", "upgrade", "--nope"},
		{"site", "upgrade", "extra"},
		{"site", "upgrade", "--dir"},
		{"site", "upgrade", "--check=1"},
		{"version", "extra"},
	}
	for _, args := range cases {
		code, _, errOut := runCLI(args...)
		if code != exitUsage {
			t.Errorf("args %v: exit=%d want %d (stderr=%q)", args, code, exitUsage, errOut)
		}
		if errOut == "" && len(args) > 0 && args[0] != "site" {
			t.Errorf("args %v: expected stderr message", args)
		}
	}
}

func TestNewSiteAndUpgradeCLI(t *testing.T) {
	root := repoRootFromTest(t)
	// Default (non-local) new-site must pin published versions from
	// versions.json and keep no workspace/local overrides.
	nonLocalDir := filepath.Join(t.TempDir(), "cli-nonlocal")
	code, out, errOut := runCLI(
		"new-site",
		nonLocalDir,
		"--brief", filepath.Join(root, "tools", "fixtures", "site.yaml"),
	)
	if code != exitOK {
		t.Fatalf("non-local new-site exit=%d stderr=%s", code, errOut)
	}
	if !strings.Contains(out, "Created site") {
		t.Errorf("unexpected non-local new-site output:\n%s", out)
	}
	pkgData, err := os.ReadFile(filepath.Join(nonLocalDir, "web", "package.json"))
	if err != nil {
		t.Fatal(err)
	}
	var pkg struct {
		Dependencies map[string]string `json:"dependencies"`
		Overrides    map[string]any    `json:"overrides"`
		Workspaces   any               `json:"workspaces"`
	}
	if err := json.Unmarshal(pkgData, &pkg); err != nil {
		t.Fatal(err)
	}
	for name, rng := range versions.MustLoad().NPM {
		if got := pkg.Dependencies[name]; got != rng {
			t.Errorf("non-local %s = %q, want %q", name, got, rng)
		}
	}
	for dep, spec := range pkg.Dependencies {
		low := strings.ToLower(spec)
		for _, prefix := range []string{"file:", "link:", "portal:", "workspace:"} {
			if strings.HasPrefix(low, prefix) {
				t.Errorf("non-local %s uses local override %q", dep, spec)
			}
		}
	}
	if len(pkg.Overrides) > 0 || pkg.Workspaces != nil {
		t.Errorf("non-local web/package.json must not carry overrides/workspaces: %s", pkgData)
	}
	goModData, err := os.ReadFile(filepath.Join(nonLocalDir, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	goMod := string(goModData)
	if !strings.Contains(goMod, "github.com/haozing/ploykit "+versions.MustLoad().GoModule) {
		t.Errorf("non-local go.mod missing pinned framework version:\n%s", goMod)
	}
	if strings.Contains(goMod, "replace ") {
		t.Errorf("non-local go.mod must not contain replace directives:\n%s", goMod)
	}
	if _, err := os.Lstat(filepath.Join(nonLocalDir, "web", "node_modules")); !os.IsNotExist(err) {
		t.Errorf("non-local site must not pre-populate web/node_modules: %v", err)
	}

	dir := filepath.Join(t.TempDir(), "cli-site")
	// Flags may appear in any order, including before/after the positional dir.
	code, out, errOut = runCLI(
		"new-site",
		"--local",
		"--brief", filepath.Join(root, "templates", "site", "site.yaml"),
		dir,
		"--repo", root,
	)
	if code != exitOK {
		t.Fatalf("new-site exit=%d stderr=%s", code, errOut)
	}
	if !strings.Contains(out, `Created site "MySite"`) || !strings.Contains(out, "Next steps:") || !strings.Contains(out, "scripts/site-up.sh") || !strings.Contains(out, "--email admin@example.com") || strings.Contains(out, "admin@localhost") {
		t.Errorf("unexpected new-site output:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(dir, ".ploykit-template.json")); err != nil {
		t.Fatalf("manifest missing: %v", err)
	}
	// Existing non-empty target is a runtime error (exit 1).
	code, _, errOut = runCLI("new-site", dir, "--repo", root, "--local")
	if code != exitError || !strings.Contains(errOut, "not empty") {
		t.Errorf("non-empty target: exit=%d stderr=%q", code, errOut)
	}
	// Missing brief file is a runtime error.
	code, _, _ = runCLI("new-site", filepath.Join(t.TempDir(), "x"), "--brief", filepath.Join(t.TempDir(), "nope.yaml"))
	if code != exitError {
		t.Errorf("missing brief exit=%d", code)
	}
	// Upgrade --check and upgrade on the generated site: up to date, exit 0.
	code, out, errOut = runCLI("site", "upgrade", "--dir", dir, "--check")
	if code != exitOK || !strings.Contains(out, "up to date") {
		t.Errorf("upgrade --check: exit=%d out=%q stderr=%q", code, out, errOut)
	}
	code, out, _ = runCLI("site", "upgrade", "--dir", dir)
	if code != exitOK || !strings.Contains(out, "up to date") {
		t.Errorf("upgrade: exit=%d out=%q", code, out)
	}
	// Missing manifest is a runtime error.
	empty := t.TempDir()
	code, _, errOut = runCLI("site", "upgrade", "--dir", empty, "--check")
	if code != exitError || !strings.Contains(errOut, ".ploykit-template.json") {
		t.Errorf("missing manifest: exit=%d stderr=%q", code, errOut)
	}
}

func TestUpgradeCheckPendingExitCode(t *testing.T) {
	realMan, err := versions.Load()
	if err != nil {
		t.Fatal(err)
	}
	// Build a generated site on template version 1.0.0 using the current
	// template content, then swap in a fake manifest/current version 2.0.0.
	dir := filepath.Join(t.TempDir(), "pending-site")
	if _, err := sitegen.NewSite(sitegen.NewSiteOptions{
		Dir:             dir,
		Template:        templates.SiteFS(),
		TemplateVersion: "1.0.0",
		GoModuleVersion: realMan.GoModule,
		NPMRanges:       realMan.NPM,
		GeneratedFrom:   "ploykit " + realMan.GoModule,
	}); err != nil {
		t.Fatal(err)
	}
	oldLoad, oldStore := loadVersions, openTemplateStore
	defer func() {
		loadVersions, openTemplateStore = oldLoad, oldStore
	}()
	currentFS := templates.SiteFS()
	loadVersions = func() (versions.Manifest, error) {
		m := realMan
		m.Template = "2.0.0"
		return m, nil
	}
	openTemplateStore = func(current string) (*templateStore, error) {
		return &templateStore{
			current:   current,
			currentFS: currentFS,
			history:   map[string]fs.FS{"1.0.0": currentFS},
		}, nil
	}

	before := snapshotMain(t, dir)
	code, out, errOut := runCLI("site", "upgrade", "--dir", dir, "--check")
	if code != exitPending {
		t.Fatalf("pending --check exit=%d want %d\nout=%s\nerr=%s", code, exitPending, out, errOut)
	}
	if !strings.Contains(out, "pending updates") || !strings.Contains(out, "template 1.0.0 -> 2.0.0") {
		t.Errorf("unexpected check report:\n%s", out)
	}
	after := snapshotMain(t, dir)
	if len(before) != len(after) {
		t.Fatalf("--check wrote files (%d -> %d)", len(before), len(after))
	}
	for p, b := range before {
		if !bytes.Equal(after[p], b) {
			t.Fatalf("--check modified %s", p)
		}
	}

	// Applying the upgrade updates the manifest and succeeds.
	code, out, errOut = runCLI("site", "upgrade", "--dir", dir)
	if code != exitOK {
		t.Fatalf("upgrade exit=%d\nout=%s\nerr=%s", code, out, errOut)
	}
	m, err := sitegen.ReadManifest(dir)
	if err != nil {
		t.Fatal(err)
	}
	if m.Version != "2.0.0" {
		t.Errorf("manifest version = %q", m.Version)
	}
	code, out, _ = runCLI("site", "upgrade", "--dir", dir, "--check")
	if code != exitOK || !strings.Contains(out, "up to date") {
		t.Errorf("post-upgrade --check: exit=%d out=%q", code, out)
	}
}

func TestSiteUpgradeCLIRejectsUnsafeManifestPath(t *testing.T) {
	dir := t.TempDir()
	manifest := `{"template":"site","version":"0.0.1","schema_version":1,"files":{"../outside.txt":{"sha256":"00","owner":"template"}}}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, sitegen.ManifestFile), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"site", "upgrade", "--dir", dir, "--check"},
		{"site", "upgrade", "--dir", dir},
	} {
		code, _, errOut := runCLI(args...)
		if code != exitError {
			t.Errorf("%v: exit=%d want %d (stderr=%q)", args, code, exitError, errOut)
		}
		if !strings.Contains(errOut, sitegen.ManifestFile) || !strings.Contains(errOut, "../outside.txt") {
			t.Errorf("%v: stderr should name manifest and offending key, got %q", args, errOut)
		}
	}
}

// TestUpgradeOriginal010SiteToCurrent generates a site from the preserved
// 0.1.0 history snapshot (the pre-fix baseline) and upgrades it to the current
// template. Template fixes that were previously applied under the same 0.1.0
// version — uploads volume/upload dir permissions, the admin ensure bootstrap
// and the Dockerfile frontend-free build — must reach old generated sites via
// the upgrade, and the historical 0.1.0 snapshot itself must stay pristine.
func TestUpgradeOriginal010SiteToCurrent(t *testing.T) {
	man, err := versions.Load()
	if err != nil {
		t.Fatal(err)
	}
	if man.Template == "0.1.0" {
		t.Fatal("current template version must be newer than the preserved 0.1.0 baseline")
	}
	store, err := newTemplateStore(man.Template)
	if err != nil {
		t.Fatal(err)
	}
	oldFS, ok := store.Load("0.1.0")
	if !ok {
		t.Fatalf("original 0.1.0 history snapshot missing (have %v)", store.Versions())
	}
	oldFiles, err := sitegen.ReadTemplateFiles(oldFS)
	if err != nil {
		t.Fatal(err)
	}
	oldCompose := string(oldFiles["deploy/docker-compose.yml"])
	if strings.Contains(oldCompose, "UPLOADS_DIR") || strings.Contains(oldCompose, "uploads:/app/uploads") {
		t.Fatal("preserved 0.1.0 baseline already contains the uploads-volume fix; history was overwritten")
	}
	oldDockerfile := string(oldFiles["deploy/Dockerfile"])
	if strings.Contains(oldDockerfile, "mkdir -p /app/uploads") {
		t.Fatal("preserved 0.1.0 baseline already contains the uploads permissions fix; history was overwritten")
	}
	oldSiteUp := string(oldFiles["scripts/site-up.sh"])
	if strings.Contains(oldSiteUp, "admin ensure") {
		t.Fatal("preserved 0.1.0 baseline already contains admin ensure; history was overwritten")
	}

	dir := filepath.Join(t.TempDir(), "old-010-site")
	if _, err := sitegen.NewSite(sitegen.NewSiteOptions{
		Dir:             dir,
		Template:        oldFS,
		TemplateVersion: "0.1.0",
		GoModuleVersion: man.GoModule,
		NPMRanges:       man.NPM,
		GeneratedFrom:   "ploykit " + man.GoModule,
	}); err != nil {
		t.Fatal(err)
	}
	res, err := upgrade.Run(upgrade.Options{
		Dir:             dir,
		CurrentVersion:  man.Template,
		LoadTemplate:    store.Load,
		HistoryVersions: store.Versions(),
	})
	if err != nil {
		t.Fatalf("upgrade 0.1.0 -> %s: %v", man.Template, err)
	}
	if res.FromVersion != "0.1.0" || res.ToVersion != man.Template || res.UpToDate {
		t.Fatalf("unexpected upgrade result: from=%q to=%q upToDate=%v", res.FromVersion, res.ToVersion, res.UpToDate)
	}
	changed := map[string]bool{}
	for _, c := range res.Plan {
		changed[c.Path] = true
	}
	for _, p := range []string{"deploy/docker-compose.yml", "deploy/Dockerfile", "Makefile", "scripts/site-up.sh"} {
		if !changed[p] {
			t.Errorf("upgrade plan did not update %s", p)
		}
		data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(p)))
		if err != nil {
			t.Fatal(err)
		}
		switch p {
		case "deploy/docker-compose.yml":
			s := string(data)
			for _, want := range []string{"UPLOADS_DIR: /app/uploads", "uploads:/app/uploads"} {
				if !strings.Contains(s, want) {
					t.Errorf("%s missing %q after upgrade", p, want)
				}
			}
		case "deploy/Dockerfile":
			s := string(data)
			if !strings.Contains(s, "mkdir -p /app/uploads && chown -R app:app /app") {
				t.Errorf("%s missing uploads permissions fix after upgrade", p)
			}
			if strings.Contains(s, "# syntax=docker/dockerfile") {
				t.Errorf("%s still contains the dockerfile frontend syntax directive", p)
			}
			if !strings.Contains(s, "go mod tidy") || !strings.Contains(s, "go mod download") {
				t.Errorf("%s missing published-site local-replace module resolution after upgrade", p)
			}
		case "Makefile":
			s := string(data)
			if !strings.Contains(s, "deps:") || !strings.Contains(s, "go mod tidy") {
				t.Errorf("%s missing deps go mod tidy target after upgrade", p)
			}
		case "scripts/site-up.sh":
			s := string(data)
			if !strings.Contains(s, "app admin ensure --email") {
				t.Errorf("%s does not use admin ensure after upgrade", p)
			}
			if !strings.Contains(s, "a different platform admin already exists") {
				t.Errorf("%s missing admin ensure exit-code handling after upgrade", p)
			}
		}
	}
	m, err := sitegen.ReadManifest(dir)
	if err != nil {
		t.Fatal(err)
	}
	if m.Version != man.Template {
		t.Errorf("manifest version = %q, want %q", m.Version, man.Template)
	}
}

func snapshotMain(t *testing.T, dir string) map[string][]byte {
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

// TestInitAliasUsesPublishedFrontend verifies the `init` entry point keeps the
// initialized project on published @ploykit/* packages: no workspace/link
// overrides, so the released frontend packages are not modified.
func TestInitAliasUsesPublishedFrontend(t *testing.T) {
	root := repoRootFromTest(t)
	dir := filepath.Join(t.TempDir(), "cli-init")
	code, out, errOut := runCLI("init", dir, "--brief", filepath.Join(root, "tools", "fixtures", "site.yaml"))
	if code != exitOK {
		t.Fatalf("init exit=%d stderr=%s", code, errOut)
	}
	if !strings.Contains(out, "Created site") {
		t.Errorf("unexpected init output:\n%s", out)
	}
	pkgData, err := os.ReadFile(filepath.Join(dir, "web", "package.json"))
	if err != nil {
		t.Fatal(err)
	}
	var pkg struct {
		Dependencies map[string]string `json:"dependencies"`
		Overrides    map[string]any    `json:"overrides"`
		Workspaces   any               `json:"workspaces"`
	}
	if err := json.Unmarshal(pkgData, &pkg); err != nil {
		t.Fatal(err)
	}
	for name, rng := range versions.MustLoad().NPM {
		if got := pkg.Dependencies[name]; got != rng {
			t.Errorf("init %s = %q, want published %q", name, got, rng)
		}
	}
	for dep, spec := range pkg.Dependencies {
		low := strings.ToLower(spec)
		for _, prefix := range []string{"file:", "link:", "portal:", "workspace:"} {
			if strings.HasPrefix(low, prefix) {
				t.Errorf("init %s uses local override %q", dep, spec)
			}
		}
	}
	if len(pkg.Overrides) > 0 || pkg.Workspaces != nil {
		t.Errorf("init web/package.json must not carry overrides/workspaces: %s", pkgData)
	}
}
