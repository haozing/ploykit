package versions

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func TestManifestMatchesWorkspacePackages(t *testing.T) {
	root := filepath.Join("..")
	rootManifest, err := os.ReadFile(filepath.Join(root, "versions.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(Raw(), rootManifest) {
		t.Fatalf("embedded manifest drifted from root versions.json; run `go generate ./versions` (python tools/sync_versions.py)")
	}
	m, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if m.Template == "" {
		t.Fatal("empty template version")
	}
	if !strings.HasPrefix(m.GoModule, "v") {
		t.Errorf("goModule %q should be a v-prefixed module version", m.GoModule)
	}

	// Every npm range must equal ^ + the workspace package's actual version.
	for name, rng := range m.NPM {
		if !strings.HasPrefix(name, "@ploykit/") {
			t.Errorf("npm entry %q is not @ploykit/*", name)
			continue
		}
		suffix := strings.TrimPrefix(name, "@ploykit/")
		pkgPath := filepath.Join(root, "packages", suffix, "package.json")
		data, err := os.ReadFile(pkgPath)
		if err != nil {
			t.Errorf("npm entry %q has no workspace package at %s: %v", name, pkgPath, err)
			continue
		}
		var pkg struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		}
		if err := json.Unmarshal(data, &pkg); err != nil {
			t.Errorf("parse %s: %v", pkgPath, err)
			continue
		}
		if pkg.Name != name {
			t.Errorf("%s declares name %q, expected %q", pkgPath, pkg.Name, name)
		}
		if want := "^" + pkg.Version; rng != want {
			t.Errorf("npm[%q] = %q, want %q (packages/%s version %s)", name, rng, want, suffix, pkg.Version)
		}
	}

	// Every packages/* workspace package must be covered by the manifest.
	entries, err := os.ReadDir(filepath.Join(root, "packages"))
	if err != nil {
		t.Fatal(err)
	}
	var workspace []string
	for _, e := range entries {
		if !e.IsDir() || e.Name() == "node_modules" {
			continue
		}
		if _, err := os.Stat(filepath.Join(root, "packages", e.Name(), "package.json")); err != nil {
			continue
		}
		workspace = append(workspace, "@ploykit/"+e.Name())
	}
	sort.Strings(workspace)
	var listed []string
	for name := range m.NPM {
		listed = append(listed, name)
	}
	sort.Strings(listed)
	if strings.Join(workspace, ",") != strings.Join(listed, ",") {
		t.Errorf("workspace packages %v do not match versions.json npm keys %v", workspace, listed)
	}

	// Template's web/package.json default ranges must equal the manifest too.
	tplPkgData, err := os.ReadFile(filepath.Join(root, "templates", "site", "web", "package.json"))
	if err != nil {
		t.Fatal(err)
	}
	var tplPkg struct {
		Dependencies map[string]string `json:"dependencies"`
	}
	if err := json.Unmarshal(tplPkgData, &tplPkg); err != nil {
		t.Fatal(err)
	}
	for name, rng := range m.NPM {
		if got := tplPkg.Dependencies[name]; got != rng {
			t.Errorf("templates/site/web/package.json %s = %q, want manifest range %q", name, got, rng)
		}
	}
}

func TestTemplateVersionMatchesHistoryDir(t *testing.T) {
	m, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	historyDir := filepath.Join("..", "cmd", "ploykit", "embedded", "history", m.Template)
	info, err := os.Stat(historyDir)
	if err != nil || !info.IsDir() {
		t.Fatalf("history snapshot dir missing for template version %s: %s (%v)", m.Template, historyDir, err)
	}
	archive := historyDir + ".tar.gz"
	if _, err := os.Stat(archive); err != nil {
		t.Fatalf("history snapshot archive missing for template version %s: %s (%v)", m.Template, archive, err)
	}
}

func TestTemplateSnapshotManifestsMatchManifest(t *testing.T) {
	m, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	manifests := []string{
		filepath.Join("templates", "site", "web", "package.json"),
		filepath.Join("templates", "_embedded", "site", "web", "package.json"),
		filepath.Join("cmd", "ploykit", "embedded", "history", m.Template, "web", "package.json"),
	}
	for _, rel := range manifests {
		p := filepath.Join("..", rel)
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		var pkg struct {
			Dependencies map[string]string `json:"dependencies"`
		}
		if err := json.Unmarshal(data, &pkg); err != nil {
			t.Fatalf("parse %s: %v", rel, err)
		}
		for name, rng := range m.NPM {
			if got := pkg.Dependencies[name]; got != rng {
				t.Errorf("%s %s = %q, want manifest range %q", rel, name, got, rng)
			}
		}
		for dep, spec := range pkg.Dependencies {
			low := strings.ToLower(spec)
			if strings.HasPrefix(low, "file:") || strings.HasPrefix(low, "link:") ||
				strings.HasPrefix(low, "portal:") || strings.HasPrefix(low, "workspace:") {
				t.Errorf("%s %s uses local override %q", rel, dep, spec)
			}
		}
	}
}
