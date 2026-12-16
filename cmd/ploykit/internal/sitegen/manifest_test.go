package sitegen

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateManifestPath(t *testing.T) {
	valid := []string{
		"cmd/app/main.go",
		".env.example",
		"web/src/x.ts",
		"a/b/c.txt",
		"site.yaml",
	}
	for _, rel := range valid {
		if err := ValidateManifestPath(rel); err != nil {
			t.Errorf("ValidateManifestPath(%q) = %v, want nil", rel, err)
		}
	}

	invalid := []string{
		"",
		"../evil",
		"a/../../evil",
		"/etc/passwd",
		`C:\evil`,
		"C:/evil",
		"C:evil",
		`a\..\b`,
		"./x",
		"foo/../bar",
		"a//b",
		"a/",
		".",
		"..",
		"a/./b",
		"normal/..",
		"//server/share",
		"a/\x00b",
	}
	for _, rel := range invalid {
		if err := ValidateManifestPath(rel); err == nil {
			t.Errorf("ValidateManifestPath(%q) = nil, want error", rel)
		}
	}
}

func TestReadManifestRejectsUnsafeKey(t *testing.T) {
	dir := t.TempDir()
	raw, err := json.MarshalIndent(Manifest{
		Template:      TemplateName,
		Version:       "1.0.0",
		SchemaVersion: SchemaVersion,
		Files: map[string]FileRecord{
			"cmd/app/main.go": {SHA256: strings.Repeat("0", 64), Owner: OwnerTemplate},
			"../outside.txt":  {SHA256: strings.Repeat("1", 64), Owner: OwnerTemplate},
		},
	}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ManifestFile), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = ReadManifest(dir)
	if err == nil {
		t.Fatal("ReadManifest accepted ../outside.txt")
	}
	if !strings.Contains(err.Error(), ManifestFile) || !strings.Contains(err.Error(), "../outside.txt") {
		t.Errorf("error should name manifest and offending key, got %v", err)
	}
}

func TestWriteManifestRejectsUnsafeKey(t *testing.T) {
	dir := t.TempDir()
	err := WriteManifest(dir, Manifest{
		Template:      TemplateName,
		Version:       "1.0.0",
		SchemaVersion: SchemaVersion,
		Files: map[string]FileRecord{
			"a/../../evil": {SHA256: strings.Repeat("0", 64), Owner: OwnerTemplate},
		},
	})
	if err == nil {
		t.Fatal("WriteManifest accepted escaping key")
	}
	if _, statErr := os.Stat(filepath.Join(dir, ManifestFile)); !os.IsNotExist(statErr) {
		t.Errorf("WriteManifest wrote manifest despite invalid key: %v", statErr)
	}
}

func TestReadManifestAcceptsValidKeys(t *testing.T) {
	dir := t.TempDir()
	files := map[string]FileRecord{
		"cmd/app/main.go": {SHA256: strings.Repeat("a", 64), Owner: OwnerTemplate},
		".env.example":    {SHA256: strings.Repeat("b", 64), Owner: OwnerTemplate},
		"web/src/x.ts":    {SHA256: strings.Repeat("c", 64), Owner: OwnerSite},
	}
	if err := WriteManifest(dir, Manifest{
		Template:      TemplateName,
		Version:       "1.0.0",
		SchemaVersion: SchemaVersion,
		Files:         files,
	}); err != nil {
		t.Fatal(err)
	}
	m, err := ReadManifest(dir)
	if err != nil {
		t.Fatalf("ReadManifest: %v", err)
	}
	if len(m.Files) != len(files) {
		t.Errorf("files = %d, want %d", len(m.Files), len(files))
	}
	for rel := range files {
		if _, ok := m.Files[rel]; !ok {
			t.Errorf("missing key %q", rel)
		}
	}
}
