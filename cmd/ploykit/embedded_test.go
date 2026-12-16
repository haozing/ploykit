package main

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/haozing/ploykit/cmd/ploykit/internal/sitegen"
	"github.com/haozing/ploykit/templates"
	"github.com/haozing/ploykit/versions"
)

func readFilesFrom(t *testing.T, fsys fs.FS) map[string][]byte {
	t.Helper()
	files, err := sitegen.ReadTemplateFiles(fsys)
	if err != nil {
		t.Fatalf("read template files: %v", err)
	}
	return files
}

func assertSameTree(t *testing.T, label string, got, want map[string][]byte) {
	t.Helper()
	for p, w := range want {
		g, ok := got[p]
		if !ok {
			t.Errorf("%s: missing file %s", label, p)
			continue
		}
		if !bytes.Equal(g, w) {
			t.Errorf("%s: %s differs from templates/site", label, p)
		}
	}
	for p := range got {
		if _, ok := want[p]; !ok {
			t.Errorf("%s: unexpected file %s", label, p)
		}
	}
}

func TestEmbeddedTemplateMatchesSource(t *testing.T) {
	// Raw embedded Site exposes subtree paths site/...; go.mod is stored as
	// go.mod.tmpl and normalized by SiteFS.
	if _, err := fs.Stat(templates.Site, "site/site.yaml"); err != nil {
		t.Fatalf("templates.Site missing site/site.yaml: %v", err)
	}
	if _, err := fs.Stat(templates.Site, "site/go.mod.tmpl"); err != nil {
		t.Fatalf("templates.Site missing site/go.mod.tmpl: %v", err)
	}
	diskMod, err := os.ReadFile(filepath.Join("..", "..", "templates", "site", "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	embeddedMod, err := fs.ReadFile(templates.SiteFS(), "go.mod")
	if err != nil {
		t.Fatalf("SiteFS go.mod not normalized: %v", err)
	}
	if !bytes.Equal(diskMod, embeddedMod) {
		t.Fatal("SiteFS go.mod differs from templates/site/go.mod")
	}

	diskFiles := readFilesFrom(t, os.DirFS(filepath.Join("..", "..", "templates", "site")))
	embeddedFiles := readFilesFrom(t, templates.SiteFS())
	assertSameTree(t, "embedded live template", embeddedFiles, diskFiles)
}

func TestEmbeddedHistorySnapshotMatchesTemplate(t *testing.T) {
	man, err := versions.Load()
	if err != nil {
		t.Fatal(err)
	}
	diskFiles := readFilesFrom(t, os.DirFS(filepath.Join("..", "..", "templates", "site")))

	// Exact on-disk snapshot directory (includes go.mod so Go treats it as a
	// nested module and skips it in ./...).
	historyDir := filepath.Join("embedded", "history", man.Template)
	info, err := os.Stat(historyDir)
	if err != nil || !info.IsDir() {
		t.Fatalf("history snapshot dir missing for template %s: %v", man.Template, err)
	}
	dirFiles := readFilesFrom(t, os.DirFS(historyDir))
	assertSameTree(t, "on-disk history "+man.Template, dirFiles, diskFiles)

	// Embedded history archive used at runtime by site upgrade.
	store, err := newTemplateStore(man.Template)
	if err != nil {
		t.Fatalf("newTemplateStore: %v", err)
	}
	hfs, ok := store.history[man.Template]
	if !ok {
		t.Fatalf("embedded history for %s not loaded (have %v)", man.Template, store.Versions())
	}
	histFiles := readFilesFrom(t, hfs)
	assertSameTree(t, "embedded history "+man.Template, histFiles, diskFiles)

	// Current template is served through the current store as well.
	curFS, ok := store.Load(man.Template)
	if !ok {
		t.Fatal("store.Load(current) failed")
	}
	assertSameTree(t, "current store template", readFilesFrom(t, curFS), diskFiles)
}
