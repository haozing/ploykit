package upgrade_test

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/haozing/ploykit/cmd/ploykit/internal/sitegen"
	"github.com/haozing/ploykit/cmd/ploykit/internal/upgrade"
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

func copyFiles(t *testing.T, in map[string][]byte) map[string][]byte {
	t.Helper()
	out := make(map[string][]byte, len(in))
	for k, v := range in {
		out[k] = append([]byte(nil), v...)
	}
	return out
}

func templateFiles(t *testing.T) map[string][]byte {
	t.Helper()
	files, err := sitegen.ReadTemplateFiles(templates.SiteFS())
	if err != nil {
		t.Fatal(err)
	}
	return files
}

const v1SiteYAML = `name: FixtureSite
domain: fixture.example
lang: en
theme: default
collections:
  - key: guides
    base: /guides
    pageSize: 12
    tags: true
    templates: [article, comparison]
integrations:
  ga4: ""
  indexnow: true
`

const v2SiteYAML = `name: FixtureSiteV2Default
domain: fixture.example
lang: en
default_lang: en
collections:
  - key: guides
    base: /guides
    pageSize: 12
    tags: true
    templates: [article, comparison]
integrations:
  ga4: "G-V2DEFAULT"
  indexnow: false
  gsc_verification: "v2-token"
pages: [home, about, docs]
`

const userSiteYAML = `name: UserSite
domain: fixture.example
lang: en
theme: default
collections:
  - key: guides
    base: /guides
    pageSize: 20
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
`

func buildFixture(t *testing.T) (v1, v2 map[string][]byte) {
	t.Helper()
	v1 = templateFiles(t)
	// Fixture v1 site.yaml omits default_lang, pages and gsc_verification so v2
	// can exercise new-field defaults.
	v1[sitegen.PathSiteYAML] = []byte(v1SiteYAML)
	v1["docs/obsolete.txt"] = []byte("old doc\n")
	v1["docs/keep-me.txt"] = []byte("original\n")
	// Make routes-table in v1 base look like the template (already does).

	v2 = copyFiles(t, v1)
	v2[sitegen.PathSiteYAML] = []byte(v2SiteYAML)
	// Modified template file (user leaves untouched -> updated).
	v2["cmd/app/main.go"] = append(v2["cmd/app/main.go"], []byte("\n// template v2 marker\n")...)
	// Modified template file (user also edits -> conflict + .ploykit-new).
	v2["deploy/Caddyfile"] = append(v2["deploy/Caddyfile"], []byte("\n# v2 caddy edit\n")...)
	// Site-owned file changed by template (must still never be touched).
	v2["web/src/pages/Home.tsx"] = append(v2["web/src/pages/Home.tsx"], []byte("\n// template v2 home\n")...)
	v2["web/src/theme.css"] = append(v2["web/src/theme.css"], []byte("\n/* template v2 theme */\n")...)
	// New template file.
	v2["cmd/app/version.go"] = []byte("package main\n\nconst templateRevision = \"v2\"\n")
	// Removed template files.
	delete(v2, "docs/obsolete.txt")
	delete(v2, "docs/keep-me.txt")
	// Template base change around the generated routes block.
	v2[sitegen.PathRoutesTable] = append([]byte("// template-v2 routes base\n"), v2[sitegen.PathRoutesTable]...)
	return v1, v2
}

func customV2Renderer(t *testing.T) func(version string, answers sitegen.Answers, templateFS fs.FS) (map[string][]byte, error) {
	t.Helper()
	return func(version string, answers sitegen.Answers, templateFS fs.FS) (map[string][]byte, error) {
		out, err := sitegen.RenderGenerated(answers, templateFS)
		if err != nil {
			return nil, err
		}
		if version == "2.0.0" {
			rt := out[sitegen.PathRoutesTable]
			marker := []byte("      // v2 generator rule: collection routes regenerated\n")
			endMarker := []byte("      // END generated from site.yaml (collections)")
			idx := bytes.Index(rt, endMarker)
			if idx < 0 {
				t.Fatalf("routes-table missing END marker")
			}
			rt = append(append(append([]byte(nil), rt[:idx]...), marker...), rt[idx:]...)
			out[sitegen.PathRoutesTable] = rt
		}
		return out, nil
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

func TestUpgradeV1ToV2FixtureE2E(t *testing.T) {
	v1, v2 := buildFixture(t)
	store := map[string]fs.FS{
		"1.0.0": sitegen.NewMemFS(v1),
		"2.0.0": sitegen.NewMemFS(v2),
	}
	loader := func(v string) (fs.FS, bool) {
		f, ok := store[v]
		return f, ok
	}
	render := customV2Renderer(t)
	man := versions.MustLoad()
	dir := filepath.Join(t.TempDir(), "fixture-site")
	if _, err := sitegen.NewSite(sitegen.NewSiteOptions{
		Dir:             dir,
		Template:        store["1.0.0"],
		TemplateVersion: "1.0.0",
		GoModuleVersion: man.GoModule,
		NPMRanges:       man.NPM,
		Local:           true,
		RepoRoot:        repoRoot(t),
		Module:          "mysite",
		GeneratedFrom:   "ploykit " + man.GoModule,
	}); err != nil {
		t.Fatalf("NewSite fixture v1: %v", err)
	}

	// User edits before upgrade.
	appendFile(t, dir, "web/src/theme.css", "\n/* user theme */\n")
	appendFile(t, dir, "web/src/pages/Home.tsx", "\n// user home customization\n")
	appendFile(t, dir, "deploy/Caddyfile", "\n# user caddy edit\n")
	appendFile(t, dir, "Makefile", "\n# user makefile edit\n")
	appendFile(t, dir, "internal/site/site.go", "\n// user local drift\n")
	appendFile(t, dir, "docs/keep-me.txt", "user kept edit\n")
	if err := os.WriteFile(filepath.Join(dir, "site.yaml"), []byte(userSiteYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("my notes\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	opts := upgrade.Options{
		Dir:                  dir,
		CurrentVersion:       "2.0.0",
		LoadTemplate:         loader,
		HistoryVersions:      []string{"1.0.0", "2.0.0"},
		RenderGenerated:      render,
		CurrentSchemaVersion: sitegen.SchemaVersion,
		GeneratedFrom:        "ploykit " + man.GoModule,
	}

	// --check first: pending actions reported, nothing written.
	beforeCheck := snapshotDir(t, dir)
	checkRes, err := runWithCheck(opts, true)
	if err != nil {
		t.Fatalf("upgrade --check: %v", err)
	}
	if checkRes.UpToDate || !checkRes.Pending() {
		t.Fatalf("check should report pending updates: %+v", checkRes)
	}
	if len(checkRes.Actions) == 0 {
		t.Fatal("check reported no actions")
	}
	afterCheck := snapshotDir(t, dir)
	if len(afterCheck) != len(beforeCheck) {
		t.Fatalf("--check wrote files: before %d after %d", len(beforeCheck), len(afterCheck))
	}
	for p, b := range beforeCheck {
		if !bytes.Equal(afterCheck[p], b) {
			t.Fatalf("--check modified %s", p)
		}
	}
	for p := range afterCheck {
		if strings.HasSuffix(p, ".ploykit-new") || strings.HasSuffix(p, ".ploykit-local") {
			t.Fatalf("--check created sidecar %s", p)
		}
	}

	res, err := upgrade.Run(opts)
	if err != nil {
		t.Fatalf("upgrade: %v", err)
	}
	if res.UpToDate || res.FromVersion != "1.0.0" || res.ToVersion != "2.0.0" {
		t.Fatalf("unexpected result header: %+v", res)
	}

	// --- assertions on files ---
	// Unmodified template file updated to v2.
	assertFileEqual(t, dir, "cmd/app/main.go", v2["cmd/app/main.go"])
	// New template file added.
	assertFileEqual(t, dir, "cmd/app/version.go", v2["cmd/app/version.go"])
	// Removed unmodified template file deleted.
	if _, err := os.Stat(filepath.Join(dir, "docs", "obsolete.txt")); !os.IsNotExist(err) {
		t.Errorf("docs/obsolete.txt should be deleted, stat err=%v", err)
	}
	// User-modified template file with template change: local kept + .ploykit-new.
	caddy, _ := os.ReadFile(filepath.Join(dir, "deploy", "Caddyfile"))
	if !strings.Contains(string(caddy), "# user caddy edit") {
		t.Errorf("deploy/Caddyfile user edits lost")
	}
	assertFileEqual(t, dir, "deploy/Caddyfile.ploykit-new", v2["deploy/Caddyfile"])
	// User-modified template file with unchanged template: kept, no sidecar.
	mk, _ := os.ReadFile(filepath.Join(dir, "Makefile"))
	if !strings.Contains(string(mk), "# user makefile edit") {
		t.Errorf("Makefile user edits lost")
	}
	if _, err := os.Stat(filepath.Join(dir, "Makefile.ploykit-new")); !os.IsNotExist(err) {
		t.Errorf("unexpected Makefile.ploykit-new")
	}
	// Removed template file that was modified locally: kept + conflict report.
	keep, _ := os.ReadFile(filepath.Join(dir, "docs", "keep-me.txt"))
	if !strings.Contains(string(keep), "user kept edit") {
		t.Errorf("docs/keep-me.txt modified file was not kept: %q", keep)
	}
	// Site-owned files never touched, even when the template changed them.
	theme, _ := os.ReadFile(filepath.Join(dir, "web", "src", "theme.css"))
	if !strings.Contains(string(theme), "/* user theme */") || strings.Contains(string(theme), "template v2 theme") {
		t.Errorf("theme.css touched by upgrade")
	}
	home, _ := os.ReadFile(filepath.Join(dir, "web", "src", "pages", "Home.tsx"))
	if !strings.Contains(string(home), "// user home customization") || strings.Contains(string(home), "template v2 home") {
		t.Errorf("Home.tsx touched by upgrade")
	}
	// Untracked user file preserved and not in manifest.
	notes, err := os.ReadFile(filepath.Join(dir, "notes.txt"))
	if err != nil || string(notes) != "my notes\n" {
		t.Errorf("notes.txt not preserved: %v %q", err, notes)
	}

	// Generated file drift: backed up to .ploykit-local, re-rendered from answers.
	drift, err := os.ReadFile(filepath.Join(dir, "internal", "site", "site.go.ploykit-local"))
	if err != nil || !strings.Contains(string(drift), "// user local drift") {
		t.Errorf("site.go.ploykit-local missing/wrong: %v %q", err, drift)
	}
	siteGo, _ := os.ReadFile(filepath.Join(dir, "internal", "site", "site.go"))
	for _, want := range []string{`Name:        "UserSite"`, `Key:      "guides"`, `Key:      "news"`, `PageSize: 20`, `BasePath: "/www"`[:0] + `BasePath: "/news"`} {
		if !strings.Contains(string(siteGo), want) {
			t.Errorf("re-rendered site.go missing %q\n%s", want, siteGo)
		}
	}
	cfg, _ := os.ReadFile(filepath.Join(dir, "web", "src", "lib", "site-config.ts"))
	for _, want := range []string{"SITE_NAME = 'UserSite'", "key: 'news'", "OG_LOCALE = 'en_US'"} {
		if !strings.Contains(string(cfg), want) {
			t.Errorf("site-config.ts missing %q", want)
		}
	}
	routes, _ := os.ReadFile(filepath.Join(dir, "web", "src", "routes-table.tsx"))
	for _, want := range []string{
		"// template-v2 routes base",
		"// v2 generator rule: collection routes regenerated",
		`'/guides/lang/:lang/:slug': { component: SiteContentEntryLang, render: 'static' },`,
		`'/news/lang/:lang/tag/:tag': { component: SiteContentTagLang, render: 'static' },`,
	} {
		if !strings.Contains(string(routes), want) {
			t.Errorf("routes-table.tsx missing %q", want)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "web", "src", "routes-table.tsx.ploykit-local")); !os.IsNotExist(err) {
		t.Errorf("routes-table should not have drift backup")
	}

	// Answers merged: user values preserved, new defaults added, removed field dropped.
	mergedYAML, _ := os.ReadFile(filepath.Join(dir, "site.yaml"))
	if strings.Contains(string(mergedYAML), "theme:") {
		t.Errorf("removed theme field should be dropped from site.yaml:\n%s", mergedYAML)
	}
	answers, err := sitegen.ParseAnswers(mergedYAML)
	if err != nil {
		t.Fatalf("merged site.yaml invalid: %v\n%s", err, mergedYAML)
	}
	if answers.Name != "UserSite" || answers.Domain != "fixture.example" {
		t.Errorf("user answers lost: %+v", answers)
	}
	if len(answers.Collections) != 2 || answers.Collections[0].PageSize != 20 || answers.Collections[1].Key != "news" || answers.Collections[1].Base != "/news" {
		t.Errorf("collections not merged: %+v", answers.Collections)
	}
	if answers.DefaultLang != "en" {
		t.Errorf("new top-level default_lang not added: %+v", answers)
	}
	if answers.Integrations.GA4 != "" || answers.Integrations.IndexNow != true || answers.Integrations.GSCVerification != "v2-token" {
		t.Errorf("integrations merge wrong: %+v", answers.Integrations)
	}
	if len(answers.Pages) != 3 || answers.Pages[2] != "docs" {
		t.Errorf("new pages default not added: %+v", answers.Pages)
	}

	// Report actions.
	wantAction := func(kind upgrade.ActionKind, path string) bool {
		for _, a := range res.Actions {
			if a.Kind == kind && a.Path == path {
				return true
			}
		}
		return false
	}
	for _, tc := range []struct {
		kind upgrade.ActionKind
		path string
	}{
		{upgrade.ActionUpdate, "cmd/app/main.go"},
		{upgrade.ActionAdd, "cmd/app/version.go"},
		{upgrade.ActionDelete, "docs/obsolete.txt"},
		{upgrade.ActionConflict, "deploy/Caddyfile"},
		{upgrade.ActionConflict, "docs/keep-me.txt"},
		{upgrade.ActionSkip, "Makefile"},
		{upgrade.ActionBackup, "internal/site/site.go"},
		{upgrade.ActionGenerated, "internal/site/site.go"},
		{upgrade.ActionAnswers, "site.yaml"},
		{upgrade.ActionVersion, ""},
	} {
		if !wantAction(tc.kind, tc.path) {
			t.Errorf("missing action %s %s in %+v", tc.kind, tc.path, res.Actions)
		}
	}
	// Field reports include new defaults and removed theme.
	fieldText := ""
	for _, a := range res.Actions {
		if a.Kind == upgrade.ActionField {
			fieldText += a.Detail + "\n"
		}
	}
	for _, want := range []string{"default_lang", "integrations.gsc_verification", "pages", "removed field theme"} {
		if !strings.Contains(fieldText, want) {
			t.Errorf("field report missing %q:\n%s", want, fieldText)
		}
	}

	// Manifest updated.
	manAfter, err := sitegen.ReadManifest(dir)
	if err != nil {
		t.Fatal(err)
	}
	if manAfter.Version != "2.0.0" || manAfter.SchemaVersion != sitegen.SchemaVersion {
		t.Errorf("manifest version/schema: %+v", manAfter)
	}
	if manAfter.Answers.Name != "UserSite" || len(manAfter.Answers.Collections) != 2 || manAfter.Answers.Collections[0].PageSize != 20 {
		t.Errorf("manifest answers not updated: %+v", manAfter.Answers)
	}
	if _, ok := manAfter.Files["docs/obsolete.txt"]; ok {
		t.Errorf("manifest still lists deleted obsolete.txt")
	}
	if _, ok := manAfter.Files["docs/keep-me.txt"]; ok {
		t.Errorf("manifest should drop removed modified keep-me.txt")
	}
	if _, ok := manAfter.Files["notes.txt"]; ok {
		t.Errorf("manifest must not track untracked user notes.txt")
	}
	if _, ok := manAfter.Files["deploy/Caddyfile.ploykit-new"]; ok {
		t.Errorf("manifest must not track .ploykit-new sidecar")
	}
	if _, ok := manAfter.Files["internal/site/site.go.ploykit-local"]; ok {
		t.Errorf("manifest must not track .ploykit-local sidecar")
	}
	rec, ok := manAfter.Files["cmd/app/version.go"]
	if !ok || rec.Owner != sitegen.OwnerTemplate || rec.SHA256 != sitegen.HashBytes(v2["cmd/app/version.go"]) {
		t.Errorf("version.go manifest record wrong: %+v ok=%v", rec, ok)
	}
	rec, ok = manAfter.Files["cmd/app/main.go"]
	if !ok || rec.SHA256 != sitegen.HashBytes(v2["cmd/app/main.go"]) {
		t.Errorf("main.go manifest record wrong: %+v ok=%v", rec, ok)
	}
	rec, ok = manAfter.Files["deploy/Caddyfile"]
	if !ok || rec.SHA256 != sitegen.HashBytes(v2["deploy/Caddyfile"]) {
		t.Errorf("conflict Caddyfile record should hold v2 baseline hash: %+v ok=%v", rec, ok)
	}
	rec, ok = manAfter.Files["internal/site/site.go"]
	if !ok || rec.Owner != sitegen.OwnerAnswers || rec.SHA256 != sitegen.HashBytes(siteGo) {
		t.Errorf("site.go manifest record wrong: %+v ok=%v", rec, ok)
	}
	rec, ok = manAfter.Files["web/src/theme.css"]
	if !ok || rec.Owner != sitegen.OwnerSite || rec.SHA256 != sitegen.HashBytes(theme) {
		t.Errorf("theme.css manifest record wrong: %+v ok=%v", rec, ok)
	}
	rec, ok = manAfter.Files["web/src/pages/Home.tsx"]
	if !ok || rec.Owner != sitegen.OwnerSite || rec.SHA256 != sitegen.HashBytes(home) {
		t.Errorf("Home.tsx manifest record wrong: %+v ok=%v", rec, ok)
	}

	// Build smoke after upgrade (Go side).
	if !testing.Short() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, "go", "build", "./...")
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GOFLAGS=-mod=mod", "GOWORK=off")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("upgraded fixture site go build failed: %v\n%s", err, out)
		}
	}

	if _, ok := manAfter.Files["web/src/pages/Home.tsx"]; !ok {
		t.Errorf("Home.tsx manifest record missing")
	}
	if got := manAfter.PendingMerges["deploy/Caddyfile"]; got != sitegen.PendingMergeTemplateChanged {
		t.Errorf("manifest pending_merges for Caddyfile = %q, want %q (all: %v)", got, sitegen.PendingMergeTemplateChanged, manAfter.PendingMerges)
	}

	// While the conflict sidecar remains, --check must not report up to date.
	beforeSecond := snapshotDir(t, dir)
	pendingCheck, err := runWithCheck(opts, true)
	if err != nil {
		t.Fatalf("pending-conflict check: %v", err)
	}
	if pendingCheck.UpToDate || !pendingCheck.Pending() || pendingCheck.Count(upgrade.ActionConflict) != 1 {
		t.Fatalf("conflict site check should report pending conflict: %+v", pendingCheck)
	}
	afterPendingCheck := snapshotDir(t, dir)
	if len(afterPendingCheck) != len(beforeSecond) {
		t.Fatalf("conflict check wrote files (%d -> %d)", len(beforeSecond), len(afterPendingCheck))
	}
	for p, b := range beforeSecond {
		if !bytes.Equal(afterPendingCheck[p], b) {
			t.Fatalf("conflict check modified %s", p)
		}
	}

	// Resolve the conflict: merge the sidecar into the local file and delete it.
	caddyPath := filepath.Join(dir, "deploy", "Caddyfile")
	sidecarPath := caddyPath + ".ploykit-new"
	mergedCaddy, err := os.ReadFile(caddyPath)
	if err != nil {
		t.Fatal(err)
	}
	mergedCaddy = append(mergedCaddy, []byte("\n# merged from .ploykit-new\n")...)
	if err := os.WriteFile(caddyPath, mergedCaddy, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(sidecarPath); err != nil {
		t.Fatal(err)
	}

	resolved, err := upgrade.Run(opts)
	if err != nil {
		t.Fatalf("upgrade after conflict resolution: %v", err)
	}
	if !resolved.UpToDate {
		t.Fatalf("resolved conflict run should be up to date: %+v", resolved)
	}
	manResolved, err := sitegen.ReadManifest(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(manResolved.PendingMerges) != 0 {
		t.Errorf("pending_merges not cleared after resolving sidecar: %v", manResolved.PendingMerges)
	}

	// Re-running is idempotent: up to date and no file changes.
	beforeThird := snapshotDir(t, dir)
	res3, err := upgrade.Run(opts)
	if err != nil {
		t.Fatalf("third upgrade: %v", err)
	}
	if !res3.UpToDate {
		t.Fatalf("third upgrade should be up to date: %+v", res3)
	}
	afterThird := snapshotDir(t, dir)
	if len(beforeThird) != len(afterThird) {
		t.Fatalf("third upgrade changed file count %d -> %d", len(beforeThird), len(afterThird))
	}
	for p, b := range beforeThird {
		if !bytes.Equal(afterThird[p], b) {
			t.Fatalf("third upgrade modified %s", p)
		}
	}
	// --check on an up-to-date site reports up to date.
	upToDateCheck, err := runWithCheck(opts, true)
	if err != nil || !upToDateCheck.UpToDate || upToDateCheck.Pending() {
		t.Fatalf("up-to-date --check: %+v err=%v", upToDateCheck, err)
	}
}

func runWithCheck(opts upgrade.Options, check bool) (upgrade.Result, error) {
	opts.Check = check
	return upgrade.Run(opts)
}

func appendFile(t *testing.T, dir, rel, suffix string) {
	t.Helper()
	full := filepath.Join(dir, filepath.FromSlash(rel))
	data, err := os.ReadFile(full)
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	if err := os.WriteFile(full, append(data, []byte(suffix)...), 0o644); err != nil {
		t.Fatalf("write %s: %v", rel, err)
	}
}

func assertFileEqual(t *testing.T, dir, rel string, want []byte) {
	t.Helper()
	got, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
	if err != nil {
		t.Errorf("missing %s: %v", rel, err)
		return
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s content mismatch\n got: %q\nwant: %q", rel, got, want)
	}
}

func TestUpgradeErrors(t *testing.T) {
	v1, _ := buildFixture(t)
	man := versions.MustLoad()
	dir := filepath.Join(t.TempDir(), "site")
	if _, err := sitegen.NewSite(sitegen.NewSiteOptions{
		Dir:             dir,
		Template:        sitegen.NewMemFS(v1),
		TemplateVersion: "1.0.0",
		GoModuleVersion: man.GoModule,
		NPMRanges:       man.NPM,
		Local:           true,
		RepoRoot:        repoRoot(t),
		Module:          "errsite",
	}); err != nil {
		t.Fatal(err)
	}
	// Unavailable history snapshot for the recorded version.
	_, err := upgrade.Run(upgrade.Options{
		Dir:             dir,
		CurrentVersion:  "2.0.0",
		LoadTemplate:    func(string) (fs.FS, bool) { return nil, false },
		HistoryVersions: []string{"2.0.0"},
	})
	if err == nil || !strings.Contains(err.Error(), "unavailable") {
		t.Errorf("expected unavailable history error, got %v", err)
	}
	// Missing manifest.
	_, err = upgrade.Run(upgrade.Options{
		Dir:            filepath.Join(t.TempDir(), "empty"),
		CurrentVersion: "2.0.0",
		LoadTemplate:   func(string) (fs.FS, bool) { return nil, false },
	})
	if err == nil || !strings.Contains(err.Error(), sitegen.ManifestFile) {
		t.Errorf("expected missing manifest error, got %v", err)
	}
	// Newer answers schema_version than this ploykit supports.
	m, err := sitegen.ReadManifest(dir)
	if err != nil {
		t.Fatal(err)
	}
	m.SchemaVersion = 99
	if err := sitegen.WriteManifest(dir, m); err != nil {
		t.Fatal(err)
	}
	_, err = upgrade.Run(upgrade.Options{
		Dir:                  dir,
		CurrentVersion:       "1.0.0",
		LoadTemplate:         func(string) (fs.FS, bool) { return sitegen.NewMemFS(v1), true },
		HistoryVersions:      []string{"1.0.0"},
		CurrentSchemaVersion: 1,
	})
	if err == nil || !strings.Contains(err.Error(), "newer") {
		t.Errorf("expected schema newer error, got %v", err)
	}
}

func TestUpgradeAnswersSchemaMigration(t *testing.T) {
	v1, v2 := buildFixture(t)
	store := map[string]fs.FS{
		"1.0.0": sitegen.NewMemFS(v1),
		"2.0.0": sitegen.NewMemFS(v2),
	}
	loader := func(v string) (fs.FS, bool) {
		f, ok := store[v]
		return f, ok
	}
	man := versions.MustLoad()
	dir := filepath.Join(t.TempDir(), "migrate-site")
	if _, err := sitegen.NewSite(sitegen.NewSiteOptions{
		Dir:             dir,
		Template:        store["1.0.0"],
		TemplateVersion: "1.0.0",
		GoModuleVersion: man.GoModule,
		NPMRanges:       man.NPM,
		Module:          "mysite",
	}); err != nil {
		t.Fatal(err)
	}
	migrations := map[int]upgrade.SchemaMigration{
		1: func(a sitegen.Answers) (sitegen.Answers, error) {
			a.Name = "Migrated-" + a.Name
			return a, nil
		},
	}
	res, err := upgrade.Run(upgrade.Options{
		Dir:                  dir,
		CurrentVersion:       "2.0.0",
		LoadTemplate:         loader,
		HistoryVersions:      []string{"1.0.0", "2.0.0"},
		CurrentSchemaVersion: 2,
		Migrations:           migrations,
	})
	if err != nil {
		t.Fatalf("upgrade with schema migration: %v", err)
	}
	if res.UpToDate {
		t.Fatal("expected upgrade actions")
	}
	m, err := sitegen.ReadManifest(dir)
	if err != nil {
		t.Fatal(err)
	}
	if m.Version != "2.0.0" || m.SchemaVersion != 2 || m.Answers.Name != "Migrated-FixtureSite" {
		t.Errorf("manifest not migrated: %+v", m)
	}
	siteGo, _ := os.ReadFile(filepath.Join(dir, "internal", "site", "site.go"))
	if !strings.Contains(string(siteGo), `Name:        "Migrated-FixtureSite"`) {
		t.Errorf("rendered site.go not using migrated answers: %s", siteGo)
	}
	siteYAML, _ := os.ReadFile(filepath.Join(dir, "site.yaml"))
	if !strings.Contains(string(siteYAML), "Migrated-FixtureSite") {
		t.Errorf("site.yaml not migrated: %s", siteYAML)
	}
	// Re-running with schema 2 is up to date.
	res2, err := upgrade.Run(upgrade.Options{
		Dir:                  dir,
		CurrentVersion:       "2.0.0",
		LoadTemplate:         loader,
		HistoryVersions:      []string{"1.0.0", "2.0.0"},
		CurrentSchemaVersion: 2,
		Migrations:           migrations,
	})
	if err != nil || !res2.UpToDate {
		t.Errorf("second run should be up to date: %+v err=%v", res2, err)
	}
}

func TestUpgradeLlmsTxtGeneratedFromTemplateDefaultAndRemovedWhenDisabled(t *testing.T) {
	const oldYAML = `name: LlmsSite
domain: llms.example
lang: en
default_lang: en
collections:
  - key: guides
    base: /guides
    pageSize: 12
    tags: true
    templates: [article, comparison, alternative]
integrations:
  ga4: ""
  indexnow: true
  gsc_verification: ""
pages: [home]
`
	const newYAML = `name: LlmsSite
description: LlmsSite answers questions with dated guides.
domain: llms.example
lang: en
default_lang: en
collections:
  - key: guides
    base: /guides
    pageSize: 12
    tags: true
    templates: [article, comparison, alternative]
integrations:
  ga4: ""
  indexnow: true
  gsc_verification: ""
  llms_txt: true
pages: [home, about]
`
	v1 := templateFiles(t)
	v1[sitegen.PathSiteYAML] = []byte(oldYAML)
	v2 := copyFiles(t, v1)
	v2[sitegen.PathSiteYAML] = []byte(newYAML)
	v3 := copyFiles(t, v2)

	store := map[string]fs.FS{
		"1.0.0": sitegen.NewMemFS(v1),
		"2.0.0": sitegen.NewMemFS(v2),
		"3.0.0": sitegen.NewMemFS(v3),
	}
	loader := func(v string) (fs.FS, bool) {
		f, ok := store[v]
		return f, ok
	}
	man := versions.MustLoad()
	dir := filepath.Join(t.TempDir(), "llms-site")
	if _, err := sitegen.NewSite(sitegen.NewSiteOptions{
		Dir:             dir,
		Template:        store["1.0.0"],
		TemplateVersion: "1.0.0",
		GoModuleVersion: man.GoModule,
		NPMRanges:       man.NPM,
		Local:           true,
		RepoRoot:        repoRoot(t),
		Module:          "mysite",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "web", "public", "llms.txt")); !os.IsNotExist(err) {
		t.Fatalf("llms.txt present before enabling it: %v", err)
	}

	opts := upgrade.Options{
		Dir:                  dir,
		CurrentVersion:       "2.0.0",
		LoadTemplate:         loader,
		HistoryVersions:      []string{"1.0.0", "2.0.0", "3.0.0"},
		CurrentSchemaVersion: sitegen.SchemaVersion,
		GeneratedFrom:        "ploykit " + man.GoModule,
	}
	res, err := upgrade.Run(opts)
	if err != nil {
		t.Fatalf("upgrade 1 -> 2: %v", err)
	}
	foundGenerated := false
	for _, a := range res.Actions {
		if a.Kind == upgrade.ActionGenerated && a.Path == sitegen.PathLlmsTxt {
			foundGenerated = true
		}
	}
	if !foundGenerated {
		t.Errorf("upgrade did not report generated llms.txt: %+v", res.Actions)
	}
	llmsData, err := os.ReadFile(filepath.Join(dir, "web", "public", "llms.txt"))
	if err != nil {
		t.Fatalf("llms.txt not generated on upgrade: %v", err)
	}
	for _, want := range []string{
		"# LlmsSite",
		"> LlmsSite answers questions with dated guides.",
		"- [Home](https://llms.example/): Start page with site overview",
		"- [Guides](https://llms.example/guides): Guides collection (templates: article, comparison, alternative)",
	} {
		if !strings.Contains(string(llmsData), want) {
			t.Errorf("llms.txt missing %q:\n%s", want, llmsData)
		}
	}
	m, err := sitegen.ReadManifest(dir)
	if err != nil {
		t.Fatal(err)
	}
	if rec, ok := m.Files[sitegen.PathLlmsTxt]; !ok || rec.Owner != sitegen.OwnerAnswers || rec.SHA256 != sitegen.HashBytes(llmsData) {
		t.Errorf("llms.txt manifest record wrong: %+v ok=%v", rec, ok)
	}
	if !m.Answers.Integrations.LlmsTxt || m.Answers.Description != "LlmsSite answers questions with dated guides." {
		t.Errorf("merged answers missing new llms defaults: %+v", m.Answers)
	}
	siteYAML, _ := os.ReadFile(filepath.Join(dir, "site.yaml"))
	if !strings.Contains(string(siteYAML), "llms_txt: true") || !strings.Contains(string(siteYAML), "description: LlmsSite answers") {
		t.Errorf("site.yaml missing merged llms fields:\n%s", siteYAML)
	}

	// User disables llms.txt, then a later template upgrade drops the stale file.
	disabledYAML := strings.Replace(string(siteYAML), "llms_txt: true", "llms_txt: false", 1)
	if err := os.WriteFile(filepath.Join(dir, "site.yaml"), []byte(disabledYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	opts.CurrentVersion = "3.0.0"
	res2, err := upgrade.Run(opts)
	if err != nil {
		t.Fatalf("upgrade 2 -> 3: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "web", "public", "llms.txt")); !os.IsNotExist(err) {
		t.Errorf("stale llms.txt should be removed when disabled: %v", err)
	}
	m2, err := sitegen.ReadManifest(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := m2.Files[sitegen.PathLlmsTxt]; ok {
		t.Errorf("manifest still lists removed llms.txt")
	}
	if m2.Answers.Integrations.LlmsTxt {
		t.Errorf("manifest answers should keep user llms_txt=false: %+v", m2.Answers)
	}
	foundDeleted := false
	for _, a := range res2.Actions {
		if a.Kind == upgrade.ActionDelete && a.Path == sitegen.PathLlmsTxt {
			foundDeleted = true
		}
	}
	if !foundDeleted {
		t.Errorf("upgrade did not report deleting disabled llms.txt: %+v", res2.Actions)
	}
}
