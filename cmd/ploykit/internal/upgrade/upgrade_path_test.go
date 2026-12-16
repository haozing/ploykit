package upgrade_test

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/haozing/ploykit/cmd/ploykit/internal/sitegen"
	"github.com/haozing/ploykit/cmd/ploykit/internal/upgrade"
	"github.com/haozing/ploykit/versions"
)

func newUpgradeFixtureSite(t *testing.T, dir string, tpl map[string][]byte) {
	t.Helper()
	man := versions.MustLoad()
	if _, err := sitegen.NewSite(sitegen.NewSiteOptions{
		Dir:             dir,
		Template:        sitegen.NewMemFS(tpl),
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
}

func upgradeStore(v1, v2 map[string][]byte) func(string) (fs.FS, bool) {
	store := map[string]fs.FS{
		"1.0.0": sitegen.NewMemFS(v1),
		"2.0.0": sitegen.NewMemFS(v2),
	}
	return func(v string) (fs.FS, bool) {
		f, ok := store[v]
		return f, ok
	}
}

func fixtureUpgradeOptions(dir string, loader func(string) (fs.FS, bool), check bool) upgrade.Options {
	return upgrade.Options{
		Dir:                  dir,
		CurrentVersion:       "2.0.0",
		LoadTemplate:         loader,
		HistoryVersions:      []string{"1.0.0", "2.0.0"},
		Check:                check,
		CurrentSchemaVersion: sitegen.SchemaVersion,
	}
}

func TestUpgradeRejectsEscapingManifestPath(t *testing.T) {
	v1, v2 := buildFixture(t)
	dir := filepath.Join(t.TempDir(), "site")
	newUpgradeFixtureSite(t, dir, v1)

	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "outside.txt")
	sentinel := []byte("outside secret\n")
	if err := os.WriteFile(outsideFile, sentinel, 0o644); err != nil {
		t.Fatal(err)
	}

	m, err := sitegen.ReadManifest(dir)
	if err != nil {
		t.Fatal(err)
	}
	m.Files["../outside.txt"] = sitegen.FileRecord{
		SHA256: sitegen.HashBytes(sentinel),
		Owner:  sitegen.OwnerTemplate,
	}
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, sitegen.ManifestFile), append(raw, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}

	before := snapshotDir(t, dir)
	opts := fixtureUpgradeOptions(dir, upgradeStore(v1, v2), true)
	for _, check := range []bool{true, false} {
		opts.Check = check
		_, err := upgrade.Run(opts)
		if err == nil {
			t.Fatalf("upgrade check=%v accepted escaping manifest path", check)
		}
		if !strings.Contains(err.Error(), "../outside.txt") {
			t.Errorf("check=%v error should name offending key, got %v", check, err)
		}
		data, err := os.ReadFile(outsideFile)
		if err != nil {
			t.Fatalf("check=%v outside file missing: %v", check, err)
		}
		if string(data) != string(sentinel) {
			t.Errorf("check=%v outside file modified: %q", check, data)
		}
	}
	after := snapshotDir(t, dir)
	if len(after) != len(before) {
		t.Fatalf("failed upgrade changed file count %d -> %d", len(before), len(after))
	}
	for p, b := range before {
		if string(after[p]) != string(b) {
			t.Fatalf("failed upgrade modified %s", p)
		}
	}
}

func TestUpgradeRejectsSymlinkEscape(t *testing.T) {
	v1, v2 := buildFixture(t)
	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "secret.txt")
	sentinel := []byte("outside secret\n")
	if err := os.WriteFile(outsideFile, sentinel, 0o644); err != nil {
		t.Fatal(err)
	}

	t.Run("manifest delete", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "site")
		newUpgradeFixtureSite(t, dir, v1)
		if err := os.Symlink(outsideDir, filepath.Join(dir, "escape")); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}
		m, err := sitegen.ReadManifest(dir)
		if err != nil {
			t.Fatal(err)
		}
		m.Files["escape/secret.txt"] = sitegen.FileRecord{
			SHA256: sitegen.HashBytes(sentinel),
			Owner:  sitegen.OwnerTemplate,
		}
		if err := sitegen.WriteManifest(dir, m); err != nil {
			t.Fatal(err)
		}
		for _, check := range []bool{true, false} {
			_, err := upgrade.Run(fixtureUpgradeOptions(dir, upgradeStore(v1, v2), check))
			if err == nil {
				t.Fatalf("upgrade check=%v accepted symlink escape", check)
			}
			if !strings.Contains(err.Error(), "escape/secret.txt") {
				t.Errorf("check=%v error should name path, got %v", check, err)
			}
		}
		data, err := os.ReadFile(outsideFile)
		if err != nil {
			t.Fatalf("outside file missing/deleted: %v", err)
		}
		if string(data) != string(sentinel) {
			t.Errorf("outside file modified: %q", data)
		}
	})

	t.Run("template write", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "site")
		newUpgradeFixtureSite(t, dir, v1)
		if err := os.Symlink(outsideDir, filepath.Join(dir, "escape")); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}
		v2Write := copyFiles(t, v2)
		v2Write["escape/new.txt"] = []byte("pwned\n")
		for _, check := range []bool{true, false} {
			_, err := upgrade.Run(fixtureUpgradeOptions(dir, upgradeStore(v1, v2Write), check))
			if err == nil {
				t.Fatalf("upgrade check=%v wrote through symlink escape", check)
			}
			if !strings.Contains(err.Error(), "escape/new.txt") {
				t.Errorf("check=%v error should name path, got %v", check, err)
			}
		}
		if _, err := os.Stat(filepath.Join(outsideDir, "new.txt")); !os.IsNotExist(err) {
			t.Errorf("outside new.txt created: stat err=%v", err)
		}
		data, err := os.ReadFile(outsideFile)
		if err != nil || string(data) != string(sentinel) {
			t.Errorf("outside secret changed: err=%v data=%q", err, data)
		}
	})
}
