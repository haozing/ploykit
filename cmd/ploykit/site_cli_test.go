package main

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/haozing/ploykit/cmd/ploykit/internal/sitegen"
	"github.com/haozing/ploykit/templates"
	"github.com/haozing/ploykit/versions"
)

func TestSiteRenderCLI(t *testing.T) {
	man := versions.MustLoad()
	dir := filepath.Join(t.TempDir(), "render-cli")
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

	code, out, errOut := runCLI("site", "render", "--dir", dir, "--check")
	if code != exitOK || !strings.Contains(out, "up to date") {
		t.Fatalf("render --check fresh: exit=%d out=%q err=%q", code, out, errOut)
	}
	beforeFresh := snapshotMain(t, dir)
	code, out, errOut = runCLI("site", "render", "--dir", dir)
	if code != exitOK || !strings.Contains(out, "up to date") {
		t.Fatalf("render fresh: exit=%d out=%q err=%q", code, out, errOut)
	}
	afterFresh := snapshotMain(t, dir)
	if len(afterFresh) != len(beforeFresh) {
		t.Fatalf("up-to-date render changed file count %d -> %d", len(beforeFresh), len(afterFresh))
	}
	for p, b := range beforeFresh {
		if string(afterFresh[p]) != string(b) {
			t.Fatalf("up-to-date render modified %s", p)
		}
	}

	siteYAMLPath := filepath.Join(dir, "site.yaml")
	data, err := os.ReadFile(siteYAMLPath)
	if err != nil {
		t.Fatal(err)
	}
	edited := strings.Replace(string(data), "name: MySite", "name: RenderRenamed", 1)
	if edited == string(data) {
		t.Fatal("site.yaml name replacement failed")
	}
	if err := os.WriteFile(siteYAMLPath, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	beforeCheck := snapshotMain(t, dir)
	code, out, errOut = runCLI("site", "render", "--dir", dir, "--check")
	if code != exitPending {
		t.Fatalf("render --check after edit: exit=%d want %d out=%q err=%q", code, exitPending, out, errOut)
	}
	if !strings.Contains(out, "pending updates") {
		t.Errorf("render --check output = %q", out)
	}
	assertMainSnapshotEqual(t, "render --check", beforeCheck, snapshotMain(t, dir))

	code, out, errOut = runCLI("site", "render", "--dir", dir)
	if code != exitOK {
		t.Fatalf("render apply: exit=%d out=%q err=%q", code, out, errOut)
	}
	siteGoData, err := os.ReadFile(filepath.Join(dir, "internal", "site", "site.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(siteGoData), `Name:        "RenderRenamed"`) {
		t.Errorf("site render did not regenerate site.go:\n%s", siteGoData)
	}
	code, out, errOut = runCLI("site", "render", "--dir", dir, "--check")
	if code != exitOK || !strings.Contains(out, "up to date") {
		t.Fatalf("render --check after apply: exit=%d out=%q err=%q", code, out, errOut)
	}

	// Same-version site.yaml edit is also picked up by site upgrade.
	edited2 := strings.Replace(edited, "name: RenderRenamed", "name: UpgradeRerender", 1)
	if err := os.WriteFile(siteYAMLPath, []byte(edited2), 0o644); err != nil {
		t.Fatal(err)
	}
	code, out, errOut = runCLI("site", "upgrade", "--dir", dir, "--check")
	if code != exitPending {
		t.Fatalf("same-version upgrade --check after site.yaml edit: exit=%d out=%q err=%q", code, out, errOut)
	}
	code, out, errOut = runCLI("site", "upgrade", "--dir", dir)
	if code != exitOK {
		t.Fatalf("same-version upgrade apply: exit=%d out=%q err=%q", code, out, errOut)
	}
	siteGoData, _ = os.ReadFile(filepath.Join(dir, "internal", "site", "site.go"))
	if !strings.Contains(string(siteGoData), `Name:        "UpgradeRerender"`) {
		t.Errorf("site upgrade did not re-render site.yaml edit:\n%s", siteGoData)
	}

	// Render refuses an outdated manifest version and points at site upgrade.
	m, err := sitegen.ReadManifest(dir)
	if err != nil {
		t.Fatal(err)
	}
	m.Version = "0.0.1"
	if err := sitegen.WriteManifest(dir, m); err != nil {
		t.Fatal(err)
	}
	code, _, errOut = runCLI("site", "render", "--dir", dir)
	if code != exitError || !strings.Contains(errOut, "site upgrade") {
		t.Errorf("render outdated manifest: exit=%d stderr=%q", code, errOut)
	}
}

func TestSiteUpgradeConflictExitAndFleetStatusCLI(t *testing.T) {
	realMan, err := versions.Load()
	if err != nil {
		t.Fatal(err)
	}
	v1 := cloneTemplateFiles(t)
	v2 := cloneTemplateFiles(t)
	v2["deploy/Caddyfile"] = append(append([]byte(nil), v2["deploy/Caddyfile"]...), []byte("\n# v2 caddy edit\n")...)

	dir := filepath.Join(t.TempDir(), "conflict-cli")
	if _, err := sitegen.NewSite(sitegen.NewSiteOptions{
		Dir:             dir,
		Template:        sitegen.NewMemFS(v1),
		TemplateVersion: "1.0.0",
		GoModuleVersion: realMan.GoModule,
		NPMRanges:       realMan.NPM,
		Module:          "mysite",
		GeneratedFrom:   "ploykit " + realMan.GoModule,
	}); err != nil {
		t.Fatal(err)
	}
	caddyPath := filepath.Join(dir, "deploy", "Caddyfile")
	caddy, err := os.ReadFile(caddyPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(caddyPath, append(caddy, []byte("\n# local caddy edit\n")...), 0o644); err != nil {
		t.Fatal(err)
	}

	oldLoad, oldStore := loadVersions, openTemplateStore
	defer func() {
		loadVersions, openTemplateStore = oldLoad, oldStore
	}()
	currentFS := sitegen.NewMemFS(v2)
	historyFS := sitegen.NewMemFS(v1)
	loadVersions = func() (versions.Manifest, error) {
		m := realMan
		m.Template = "2.0.0"
		return m, nil
	}
	openTemplateStore = func(current string) (*templateStore, error) {
		return &templateStore{
			current:   current,
			currentFS: currentFS,
			history:   map[string]fs.FS{"1.0.0": historyFS, "2.0.0": currentFS},
		}, nil
	}

	// --check sees the conflict and writes nothing.
	before := snapshotMain(t, dir)
	code, out, errOut := runCLI("site", "upgrade", "--dir", dir, "--check")
	if code != exitPending || !strings.Contains(out, "conflict") {
		t.Fatalf("conflict check: exit=%d out=%q err=%q", code, out, errOut)
	}
	assertMainSnapshotEqual(t, "conflict check", before, snapshotMain(t, dir))

	// Applying a conflicting upgrade exits non-zero and records pending_merges.
	code, out, errOut = runCLI("site", "upgrade", "--dir", dir)
	if code != exitPending {
		t.Fatalf("conflicting upgrade apply: exit=%d want %d out=%q err=%q", code, exitPending, out, errOut)
	}
	if !strings.Contains(out, "conflict(s)") && !strings.Contains(out, "conflict") {
		t.Errorf("conflict apply output = %q", out)
	}
	if _, err := os.Stat(filepath.Join(dir, "deploy", "Caddyfile.ploykit-new")); err != nil {
		t.Fatalf("conflict sidecar missing: %v", err)
	}
	m, err := sitegen.ReadManifest(dir)
	if err != nil {
		t.Fatal(err)
	}
	if m.PendingMerges["deploy/Caddyfile"] != sitegen.PendingMergeTemplateChanged {
		t.Fatalf("manifest pending_merges = %v", m.PendingMerges)
	}

	// Repeated --check still reports the unresolved merge.
	code, out, errOut = runCLI("site", "upgrade", "--dir", dir, "--check")
	if code != exitPending || !strings.Contains(out, "unresolved merge") {
		t.Fatalf("post-conflict check: exit=%d out=%q err=%q", code, out, errOut)
	}

	// fleet status must not report the conflicted site as healthy/up to date.
	cfgPath := writeFleetConfig(t, fmt.Sprintf("sites:\n  - name: conflicted\n    dir: %q\n", dir))
	code, out, errOut = runCLI("fleet", "status", "--config", cfgPath, "--json")
	if code != exitError {
		t.Fatalf("fleet status on conflict: exit=%d out=%q err=%q", code, out, errOut)
	}
	var doc struct {
		Sites []struct {
			TemplateVersion string `json:"template_version"`
			TargetVersion   string `json:"target_version"`
			Pending         bool   `json:"pending"`
			Conflicts       int    `json:"conflicts"`
			Healthy         bool   `json:"healthy"`
		} `json:"sites"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("decode fleet status json: %v\n%s", err, out)
	}
	if len(doc.Sites) != 1 {
		t.Fatalf("fleet status sites = %d", len(doc.Sites))
	}
	st := doc.Sites[0]
	if !st.Pending || st.Conflicts != 1 || st.Healthy || st.TemplateVersion != "2.0.0" || st.TargetVersion != "2.0.0" {
		t.Errorf("fleet status conflict site = %+v", st)
	}

	// Resolve the conflict (delete the sidecar after merging) and re-run.
	if err := os.Remove(filepath.Join(dir, "deploy", "Caddyfile.ploykit-new")); err != nil {
		t.Fatal(err)
	}
	code, out, errOut = runCLI("site", "upgrade", "--dir", dir)
	if code != exitOK || !strings.Contains(out, "up to date") {
		t.Fatalf("upgrade after resolving conflict: exit=%d out=%q err=%q", code, out, errOut)
	}
	m2, err := sitegen.ReadManifest(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(m2.PendingMerges) != 0 {
		t.Errorf("pending_merges not cleared: %v", m2.PendingMerges)
	}
	code, out, errOut = runCLI("fleet", "status", "--config", cfgPath, "--json")
	if code != exitOK {
		t.Fatalf("fleet status after resolution: exit=%d out=%q err=%q", code, out, errOut)
	}
	doc.Sites = nil
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("decode fleet status json: %v", err)
	}
	if len(doc.Sites) != 1 || !doc.Sites[0].Healthy || doc.Sites[0].Pending || doc.Sites[0].Conflicts != 0 {
		t.Errorf("fleet status after resolution = %+v", doc.Sites)
	}
}

func assertMainSnapshotEqual(t *testing.T, label string, before, after map[string][]byte) {
	t.Helper()
	if len(before) != len(after) {
		t.Fatalf("%s changed file count %d -> %d", label, len(before), len(after))
	}
	for p, b := range before {
		a, ok := after[p]
		if !ok {
			t.Fatalf("%s: file %s disappeared", label, p)
		}
		if string(a) != string(b) {
			t.Fatalf("%s: file %s changed", label, p)
		}
	}
}
