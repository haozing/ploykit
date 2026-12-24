package upgrade_test

import (
	"bytes"
	"encoding/json"
	"errors"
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

// TestUpgradeFailureLeavesDiskUntouched verifies the two-phase upgrade: a
// failure while merging/validating site.yaml must not leave template file
// updates or deletions on disk.
func TestUpgradeFailureLeavesDiskUntouched(t *testing.T) {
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
	dir := filepath.Join(t.TempDir(), "atomic-site")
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
		t.Fatal(err)
	}
	// A site.yaml that becomes invalid when merged: name is empty.
	invalidYAML := []byte("name: \"\"\ndomain: fixture.example\nlang: en\ntheme: default\ncollections:\n  - key: guides\n    base: /guides\n    pageSize: 12\n    tags: true\n    templates: [article]\nintegrations:\n  ga4: \"\"\n  indexnow: true\n")
	if err := os.WriteFile(filepath.Join(dir, "site.yaml"), invalidYAML, 0o644); err != nil {
		t.Fatal(err)
	}
	before := snapshotDir(t, dir)
	_, err := upgrade.Run(upgrade.Options{
		Dir:                  dir,
		CurrentVersion:       "2.0.0",
		LoadTemplate:         loader,
		HistoryVersions:      []string{"1.0.0", "2.0.0"},
		CurrentSchemaVersion: sitegen.SchemaVersion,
	})
	if err == nil {
		t.Fatal("expected merged site.yaml validation failure")
	}
	if !strings.Contains(err.Error(), "site.yaml") {
		t.Errorf("error = %v, want site.yaml validation failure", err)
	}
	after := snapshotDir(t, dir)
	if len(after) != len(before) {
		t.Fatalf("failed upgrade changed file count %d -> %d", len(before), len(after))
	}
	for p, b := range before {
		if !bytes.Equal(after[p], b) {
			t.Fatalf("failed upgrade modified %s on disk", p)
		}
	}
	m, err := sitegen.ReadManifest(dir)
	if err != nil {
		t.Fatal(err)
	}
	if m.Version != "1.0.0" {
		t.Errorf("manifest version = %q after failed upgrade, want 1.0.0", m.Version)
	}
}

// TestUpgradeRenderFailureLeavesDiskUntouchedAcrossSteps verifies that a
// failure in a later step of a multi-step chain rolls back (does not commit)
// mutations staged by earlier steps.
func TestUpgradeRenderFailureLeavesDiskUntouchedAcrossSteps(t *testing.T) {
	v1, v2 := buildFixture(t)
	v3 := copyFiles(t, v2)
	v3["README-step3.md"] = []byte("template step 3\n")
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
	dir := filepath.Join(t.TempDir(), "multistep-atomic")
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
		t.Fatal(err)
	}
	before := snapshotDir(t, dir)
	render := func(version string, answers sitegen.Answers, templateFS fs.FS) (map[string][]byte, error) {
		if version == "3.0.0" {
			return nil, errors.New("renderer boom")
		}
		return sitegen.RenderGenerated(answers, templateFS)
	}
	_, err := upgrade.Run(upgrade.Options{
		Dir:                  dir,
		CurrentVersion:       "3.0.0",
		LoadTemplate:         loader,
		HistoryVersions:      []string{"1.0.0", "2.0.0", "3.0.0"},
		RenderGenerated:      render,
		CurrentSchemaVersion: sitegen.SchemaVersion,
	})
	if err == nil || !strings.Contains(err.Error(), "renderer boom") {
		t.Fatalf("expected renderer failure, got %v", err)
	}
	after := snapshotDir(t, dir)
	if len(after) != len(before) {
		t.Fatalf("failed multi-step upgrade changed file count %d -> %d", len(before), len(after))
	}
	for p, b := range before {
		if !bytes.Equal(after[p], b) {
			t.Fatalf("failed multi-step upgrade modified %s on disk", p)
		}
	}
	m, err := sitegen.ReadManifest(dir)
	if err != nil {
		t.Fatal(err)
	}
	if m.Version != "1.0.0" {
		t.Errorf("manifest version = %q after failed multi-step upgrade, want 1.0.0", m.Version)
	}
}

// TestUpgradePreservesSiteIdentityAcrossTemplateSteps verifies that a site
// created with a custom module (and optional --local file: deps) keeps its
// module, package name, framework pin and local deps through a multi-step
// upgrade, and that manifest hashes still match disk after template-unchanged
// steps so a later template change is not misreported as a false conflict.
func TestUpgradePreservesSiteIdentityAcrossTemplateSteps(t *testing.T) {
	base := templateFiles(t)
	base[sitegen.PathSiteYAML] = []byte(v1SiteYAML)
	v1 := copyFiles(t, base)
	v2 := copyFiles(t, v1)
	// Step 2 changes only an unrelated file so the identity-bearing files
	// (main.go, go.mod, package.json) take the template-unchanged branch.
	v2["README-step2.md"] = []byte("template step 2\n")
	v3 := copyFiles(t, v2)
	mainGo := append([]byte(nil), v3["cmd/app/main.go"]...)
	mainGo = append(mainGo, []byte("\n// template v3 main marker\n")...)
	v3["cmd/app/main.go"] = mainGo
	v3["cmd/app/version.go"] = []byte("package main\n\nimport _ \"mysite/internal/site\"\n\nconst templateRevision = \"v3\"\n")
	goMod := append([]byte(nil), v3["go.mod"]...)
	goMod = append(goMod, []byte("\n// template v3 go.mod marker\n")...)
	v3["go.mod"] = goMod
	pkgJSON := bytes.Replace(v3["web/package.json"], []byte(`"zod": "^4.0.0"`), []byte(`"zod": "^4.1.0"`), 1)
	if bytes.Equal(pkgJSON, v3["web/package.json"]) {
		t.Fatal("fixture package.json replacement did not match")
	}
	v3["web/package.json"] = pkgJSON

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
	repo := filepath.ToSlash(repoRoot(t))
	cases := []struct {
		name   string
		module string
		local  bool
	}{
		{name: "local-custom-module", module: "beadstudio", local: true},
		{name: "published-custom-module", module: "example.com/acme/beadstudio", local: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "identity-site")
			if _, err := sitegen.NewSite(sitegen.NewSiteOptions{
				Dir:             dir,
				Template:        store["1.0.0"],
				TemplateVersion: "1.0.0",
				GoModuleVersion: man.GoModule,
				NPMRanges:       man.NPM,
				Local:           tc.local,
				RepoRoot:        repoRoot(t),
				Module:          tc.module,
				GeneratedFrom:   "ploykit " + man.GoModule,
			}); err != nil {
				t.Fatalf("NewSite: %v", err)
			}
			res, err := upgrade.Run(upgrade.Options{
				Dir:                  dir,
				CurrentVersion:       "3.0.0",
				LoadTemplate:         loader,
				HistoryVersions:      []string{"1.0.0", "2.0.0", "3.0.0"},
				CurrentSchemaVersion: sitegen.SchemaVersion,
				GeneratedFrom:        "ploykit " + man.GoModule,
			})
			if err != nil {
				t.Fatalf("upgrade: %v", err)
			}
			if res.Count(upgrade.ActionConflict) != 0 {
				t.Fatalf("unexpected conflicts: %+v", res.Actions)
			}
			if _, err := os.Stat(filepath.Join(dir, "cmd", "app", "main.go.ploykit-new")); !os.IsNotExist(err) {
				t.Errorf("false conflict sidecar created for transformed template file: %v", err)
			}

			main, err := os.ReadFile(filepath.Join(dir, "cmd", "app", "main.go"))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(main), `"`+tc.module+`/internal/site"`) {
				t.Errorf("main.go lost site module import after upgrade:\n%s", main)
			}
			if strings.Contains(string(main), `"mysite/`) {
				t.Errorf("main.go reverted to template module import:\n%s", main)
			}
			if !strings.Contains(string(main), "// template v3 main marker") {
				t.Errorf("main.go did not receive template v3 update")
			}

			versionGo, err := os.ReadFile(filepath.Join(dir, "cmd", "app", "version.go"))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(versionGo), `"`+tc.module+`/internal/site"`) || strings.Contains(string(versionGo), `"mysite/`) {
				t.Errorf("added template Go file was not module-rewritten:\n%s", versionGo)
			}

			goModData, err := os.ReadFile(filepath.Join(dir, "go.mod"))
			if err != nil {
				t.Fatal(err)
			}
			gm := string(goModData)
			if !strings.Contains(gm, "module "+tc.module+"\n") {
				t.Errorf("go.mod module reverted:\n%s", gm)
			}
			if !strings.Contains(gm, "// template v3 go.mod marker") {
				t.Errorf("go.mod did not receive template v3 update:\n%s", gm)
			}
			if tc.local {
				wantReplace := "replace github.com/haozing/ploykit => " + repo
				if !strings.Contains(gm, wantReplace) {
					t.Errorf("go.mod lost local replace %q:\n%s", wantReplace, gm)
				}
				if !strings.Contains(gm, "github.com/haozing/ploykit v0.0.0") {
					t.Errorf("local go.mod framework version changed:\n%s", gm)
				}
			} else {
				if strings.Contains(gm, "replace github.com/haozing/ploykit") {
					t.Errorf("published go.mod gained a replace:\n%s", gm)
				}
				if !strings.Contains(gm, "github.com/haozing/ploykit "+man.GoModule) {
					t.Errorf("published go.mod lost framework version %s:\n%s", man.GoModule, gm)
				}
			}

			pkgData, err := os.ReadFile(filepath.Join(dir, "web", "package.json"))
			if err != nil {
				t.Fatal(err)
			}
			var pkg struct {
				Name         string            `json:"name"`
				Dependencies map[string]string `json:"dependencies"`
			}
			if err := json.Unmarshal(pkgData, &pkg); err != nil {
				t.Fatalf("parse upgraded package.json: %v\n%s", err, pkgData)
			}
			wantName := sitegen.WebPackageName(tc.module)
			if pkg.Name != wantName {
				t.Errorf("package.json name = %q, want %q", pkg.Name, wantName)
			}
			for name, rng := range man.NPM {
				got := pkg.Dependencies[name]
				var want string
				if tc.local {
					want = "file:" + repo + "/packages/" + strings.TrimPrefix(name, "@ploykit/")
				} else {
					want = rng
				}
				if got != want {
					t.Errorf("package.json %s = %q, want %q", name, got, want)
				}
			}
			if pkg.Dependencies["zod"] != "^4.1.0" {
				t.Errorf("template package.json change not applied: zod = %q", pkg.Dependencies["zod"])
			}

			m, err := sitegen.ReadManifest(dir)
			if err != nil {
				t.Fatal(err)
			}
			if len(m.PendingMerges) != 0 {
				t.Errorf("unexpected pending_merges: %v", m.PendingMerges)
			}
			for rel, rec := range m.Files {
				data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
				if err != nil {
					t.Errorf("manifest lists missing file %s: %v", rel, err)
					continue
				}
				if rec.SHA256 != sitegen.HashBytes(data) {
					t.Errorf("manifest hash drift for %s", rel)
				}
			}
			for _, rel := range []string{"cmd/app/main.go", "go.mod", "web/package.json"} {
				rec, ok := m.Files[rel]
				if !ok {
					t.Errorf("manifest missing %s", rel)
					continue
				}
				data, _ := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
				if rec.SHA256 != sitegen.HashBytes(data) {
					t.Errorf("manifest baseline hash for %s does not match disk", rel)
				}
			}
		})
	}
}

// TestRenderRegeneratesAfterSiteYAMLEdit covers `site render` / same-version
// regeneration: editing site.yaml updates the answers-owned files, backs up
// generated-file drift, updates the manifest, and --check writes nothing.
func TestRenderRegeneratesAfterSiteYAMLEdit(t *testing.T) {
	man := versions.MustLoad()
	dir := filepath.Join(t.TempDir(), "render-site")
	if _, err := sitegen.NewSite(sitegen.NewSiteOptions{
		Dir:             dir,
		Template:        templates.SiteFS(),
		TemplateVersion: man.Template,
		GoModuleVersion: man.GoModule,
		NPMRanges:       man.NPM,
		Module:          "mysite",
		GeneratedFrom:   "ploykit " + man.GoModule,
	}); err != nil {
		t.Fatal(err)
	}
	loader := func(v string) (fs.FS, bool) {
		if v == man.Template {
			return templates.SiteFS(), true
		}
		return nil, false
	}
	baseOpts := upgrade.Options{
		Dir:                  dir,
		CurrentVersion:       man.Template,
		LoadTemplate:         loader,
		HistoryVersions:      []string{man.Template},
		CurrentSchemaVersion: sitegen.SchemaVersion,
	}

	checkOpts := baseOpts
	checkOpts.Check = true
	fresh, err := upgrade.Render(checkOpts)
	if err != nil {
		t.Fatalf("Render fresh --check: %v", err)
	}
	if !fresh.UpToDate || fresh.Pending() {
		t.Fatalf("fresh site render --check should be up to date: %+v", fresh)
	}

	siteYAMLPath := filepath.Join(dir, "site.yaml")
	orig, err := os.ReadFile(siteYAMLPath)
	if err != nil {
		t.Fatal(err)
	}
	edited := strings.Replace(string(orig), "name: MySite", "name: RenamedSite", 1)
	edited = strings.Replace(edited, "llms_txt: true", "llms_txt: false", 1)
	edited = strings.Replace(edited,
		"  - key: guides\n    base: /guides\n    pageSize: 12\n    tags: true\n    templates: [article, comparison, alternative]\n",
		"  - key: guides\n    base: /guides\n    pageSize: 12\n    tags: true\n    templates: [article, comparison, alternative]\n  - key: news\n    base: /news\n    pageSize: 5\n    tags: false\n    templates: [article]\n",
		1)
	if edited == string(orig) || !strings.Contains(edited, "name: RenamedSite") || !strings.Contains(edited, "key: news") {
		t.Fatalf("site.yaml edit fixture did not apply:\n%s", edited)
	}
	if err := os.WriteFile(siteYAMLPath, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}

	// --check reports pending and writes nothing.
	before := snapshotDir(t, dir)
	pending, err := upgrade.Render(checkOpts)
	if err != nil {
		t.Fatalf("Render --check: %v", err)
	}
	if pending.UpToDate || !pending.Pending() || len(pending.Plan) == 0 {
		t.Fatalf("edited site.yaml render --check should report pending: %+v", pending)
	}
	assertSnapshotsEqualT(t, "render --check", before, snapshotDir(t, dir))
	if _, err := os.Stat(filepath.Join(dir, "web", "public", "llms.txt")); err != nil {
		t.Errorf("render --check removed llms.txt: %v", err)
	}

	// Applying re-renders all answers-owned files.
	res, err := upgrade.Render(baseOpts)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if res.UpToDate {
		t.Fatalf("render with edits should not be up to date: %+v", res)
	}
	if res.Count(upgrade.ActionGenerated) == 0 {
		t.Errorf("render reported no generated actions: %+v", res.Actions)
	}
	siteGoData, err := os.ReadFile(filepath.Join(dir, "internal", "site", "site.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`Name:        "RenamedSite"`, `Key:      "news"`} {
		if !strings.Contains(string(siteGoData), want) {
			t.Errorf("site.go missing %q:\n%s", want, siteGoData)
		}
	}
	cfgData, _ := os.ReadFile(filepath.Join(dir, "web", "src", "lib", "site-config.ts"))
	if !strings.Contains(string(cfgData), "SITE_NAME = 'RenamedSite'") {
		t.Errorf("site-config.ts not updated:\n%s", cfgData)
	}
	indexData, _ := os.ReadFile(filepath.Join(dir, "web", "index.html"))
	if !strings.Contains(string(indexData), "<title>RenamedSite</title>") {
		t.Errorf("index.html title not updated:\n%s", indexData)
	}
	routesData, _ := os.ReadFile(filepath.Join(dir, "web", "src", "routes-table.tsx"))
	if !strings.Contains(string(routesData), `'/news/lang/:lang/tag/:tag': { component: SiteContentTagLang, render: 'static' },`) {
		t.Errorf("routes-table.tsx missing new collection routes")
	}
	if _, err := os.Stat(filepath.Join(dir, "web", "public", "llms.txt")); !os.IsNotExist(err) {
		t.Errorf("llms.txt should be removed when disabled: %v", err)
	}
	m, err := sitegen.ReadManifest(dir)
	if err != nil {
		t.Fatal(err)
	}
	if m.Answers.Name != "RenamedSite" || m.Answers.Integrations.LlmsTxt || len(m.Answers.Collections) != 2 || m.Answers.Collections[1].Key != "news" {
		t.Errorf("manifest answers not updated: %+v", m.Answers)
	}
	if _, ok := m.Files[sitegen.PathLlmsTxt]; ok {
		t.Errorf("manifest still lists disabled llms.txt")
	}
	for _, rel := range []string{sitegen.PathSiteGo, sitegen.PathSiteConfig, sitegen.PathRoutesTable, sitegen.PathWebIndex} {
		rec, ok := m.Files[rel]
		if !ok {
			t.Errorf("manifest missing %s", rel)
			continue
		}
		data, _ := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
		if rec.SHA256 != sitegen.HashBytes(data) || rec.Owner != sitegen.OwnerAnswers {
			t.Errorf("manifest record for %s wrong: %+v", rel, rec)
		}
	}
	if m.Version != man.Template {
		t.Errorf("render changed template version to %q", m.Version)
	}

	// Re-running is up to date and writes nothing.
	beforeSecond := snapshotDir(t, dir)
	again, err := upgrade.Render(baseOpts)
	if err != nil || !again.UpToDate || again.Pending() {
		t.Fatalf("Render after apply should be up to date: %+v err=%v", again, err)
	}
	assertSnapshotsEqualT(t, "render idempotent", beforeSecond, snapshotDir(t, dir))

	// Drifted generated file is backed up to .ploykit-local and overwritten.
	appendFile(t, dir, sitegen.PathSiteGo, "\n// local generated drift\n")
	driftCheck, err := upgrade.Render(checkOpts)
	if err != nil {
		t.Fatal(err)
	}
	if driftCheck.UpToDate {
		t.Fatal("drifted generated file should make render --check pending")
	}
	driftRes, err := upgrade.Render(baseOpts)
	if err != nil {
		t.Fatalf("Render drift: %v", err)
	}
	if driftRes.Count(upgrade.ActionBackup) != 1 || driftRes.Count(upgrade.ActionGenerated) == 0 {
		t.Errorf("drift render actions = %+v", driftRes.Actions)
	}
	driftBackup, err := os.ReadFile(filepath.Join(dir, "internal", "site", "site.go.ploykit-local"))
	if err != nil || !strings.Contains(string(driftBackup), "// local generated drift") {
		t.Errorf("site.go.ploykit-local missing drift backup: err=%v data=%q", err, driftBackup)
	}
	restored, _ := os.ReadFile(filepath.Join(dir, "internal", "site", "site.go"))
	if strings.Contains(string(restored), "// local generated drift") {
		t.Errorf("site.go drift not overwritten by render")
	}

	// Invalid site.yaml fails without any writes.
	if err := os.WriteFile(siteYAMLPath, []byte("name: \"\"\ndomain: x.com\nlang: en\ncollections:\n  - key: guides\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	beforeInvalid := snapshotDir(t, dir)
	if _, err := upgrade.Render(baseOpts); err == nil || !strings.Contains(err.Error(), "site.yaml") {
		t.Fatalf("Render invalid site.yaml error = %v", err)
	}
	assertSnapshotsEqualT(t, "render invalid site.yaml", beforeInvalid, snapshotDir(t, dir))
}

// TestUpgradeSameVersionRerendersSiteYAMLChanges verifies that `site upgrade`
// at the recorded template version no longer returns up-to-date blindly when
// site.yaml was edited; it re-renders answers-owned files instead.
func TestUpgradeSameVersionRerendersSiteYAMLChanges(t *testing.T) {
	man := versions.MustLoad()
	dir := filepath.Join(t.TempDir(), "same-version-site")
	if _, err := sitegen.NewSite(sitegen.NewSiteOptions{
		Dir:             dir,
		Template:        templates.SiteFS(),
		TemplateVersion: man.Template,
		GoModuleVersion: man.GoModule,
		NPMRanges:       man.NPM,
		Module:          "mysite",
		GeneratedFrom:   "ploykit " + man.GoModule,
	}); err != nil {
		t.Fatal(err)
	}
	loader := func(v string) (fs.FS, bool) {
		if v == man.Template {
			return templates.SiteFS(), true
		}
		return nil, false
	}
	opts := upgrade.Options{
		Dir:                  dir,
		CurrentVersion:       man.Template,
		LoadTemplate:         loader,
		HistoryVersions:      []string{man.Template},
		CurrentSchemaVersion: sitegen.SchemaVersion,
	}
	siteYAMLPath := filepath.Join(dir, "site.yaml")
	data, err := os.ReadFile(siteYAMLPath)
	if err != nil {
		t.Fatal(err)
	}
	edited := strings.Replace(string(data), "name: MySite", "name: UpgradedName", 1)
	if err := os.WriteFile(siteYAMLPath, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	checkOpts := opts
	checkOpts.Check = true
	pending, err := upgrade.Run(checkOpts)
	if err != nil {
		t.Fatalf("same-version upgrade --check: %v", err)
	}
	if pending.UpToDate || !pending.Pending() {
		t.Fatalf("same-version upgrade --check should report pending for site.yaml edit: %+v", pending)
	}
	res, err := upgrade.Run(opts)
	if err != nil {
		t.Fatalf("same-version upgrade: %v", err)
	}
	if res.UpToDate {
		t.Fatalf("same-version upgrade did not re-render site.yaml edit: %+v", res)
	}
	siteGoData, _ := os.ReadFile(filepath.Join(dir, "internal", "site", "site.go"))
	if !strings.Contains(string(siteGoData), `Name:        "UpgradedName"`) {
		t.Errorf("site.go not re-rendered by same-version upgrade:\n%s", siteGoData)
	}
	m, err := sitegen.ReadManifest(dir)
	if err != nil {
		t.Fatal(err)
	}
	if m.Answers.Name != "UpgradedName" {
		t.Errorf("manifest answers not updated: %+v", m.Answers)
	}
	again, err := upgrade.Run(opts)
	if err != nil || !again.UpToDate {
		t.Fatalf("second same-version run should be up to date: %+v err=%v", again, err)
	}
}

func assertSnapshotsEqualT(t *testing.T, label string, before, after map[string][]byte) {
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
