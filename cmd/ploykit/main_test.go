package main

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/haozing/ploykit/cmd/ploykit/internal/sitegen"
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
	dir := filepath.Join(t.TempDir(), "cli-site")
	// Flags may appear in any order, including before/after the positional dir.
	code, out, errOut := runCLI(
		"new-site",
		"--local",
		"--brief", filepath.Join(root, "templates", "site", "site.yaml"),
		dir,
		"--repo", root,
	)
	if code != exitOK {
		t.Fatalf("new-site exit=%d stderr=%s", code, errOut)
	}
	if !strings.Contains(out, `Created site "MySite"`) || !strings.Contains(out, "Next steps:") || !strings.Contains(out, "scripts/site-up.sh") {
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
