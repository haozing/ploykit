package sitegen

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// Template manifest constants.
const (
	TemplateName  = "site"
	ManifestFile  = ".ploykit-template.json"
	SchemaVersion = 1
	OwnerTemplate = "template"
	OwnerSite     = "site"
	OwnerAnswers  = "answers"
)

// FileRecord is one entry in .ploykit-template.json files.
type FileRecord struct {
	SHA256 string `json:"sha256"`
	Owner  string `json:"owner"`
}

// Manifest is .ploykit-template.json: the per-site template ownership record.
type Manifest struct {
	Template      string                `json:"template"`
	Version       string                `json:"version"`
	GeneratedFrom string                `json:"generated_from"`
	SchemaVersion int                   `json:"schema_version"`
	Answers       Answers               `json:"answers"`
	Files         map[string]FileRecord `json:"files"`
}

// HashBytes returns the lowercase hex sha256 of b.
func HashBytes(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// ClassifyOwner classifies a site-relative slash path into its upgrade owner:
//
//   - answers: site.yaml + the files rendered from it (site.go, site-config.ts,
//     index.html, optional llms.txt, and the whole routes-table.tsx file —
//     re-rendered from the new template base plus the generated collection
//     block; local edits are backed up as .ploykit-local).
//   - site: theme.css, pages/** and templates/** — site-owned customization
//     points; upgrades never touch them.
//   - template: everything else — tracked against the template version and
//     updated/conflict-reported by upgrade.
func ClassifyOwner(rel string) string {
	rel = path.Clean(strings.TrimPrefix(strings.ReplaceAll(rel, "\\", "/"), "./"))
	switch rel {
	case PathSiteYAML, PathSiteGo, PathSiteConfig, PathRoutesTable, PathWebIndex, PathLlmsTxt:
		return OwnerAnswers
	case "web/src/theme.css":
		return OwnerSite
	}
	if strings.HasPrefix(rel, "web/src/pages/") || strings.HasPrefix(rel, "web/src/templates/") {
		return OwnerSite
	}
	return OwnerTemplate
}

// ValidateManifestPath reports whether rel is a safe site-relative path for a
// manifest file key. The path must be non-empty, slash-separated and relative
// (no leading slash, no Windows drive/UNC prefix, no backslashes), contain no
// NUL bytes, and already be in clean form (no "." or ".." elements, no
// duplicate or trailing slashes, no escaping ".." prefix).
func ValidateManifestPath(rel string) error {
	if rel == "" {
		return fmt.Errorf("path is empty")
	}
	if strings.ContainsRune(rel, 0) {
		return fmt.Errorf("path contains NUL byte")
	}
	if strings.Contains(rel, "\\") {
		return fmt.Errorf("path contains backslash")
	}
	if strings.HasPrefix(rel, "/") {
		return fmt.Errorf("path is absolute")
	}
	if hasWindowsDrivePrefix(rel) {
		return fmt.Errorf("path has a Windows drive prefix")
	}
	if rel == "." || rel == ".." {
		return fmt.Errorf("path is not a file path")
	}
	if strings.HasPrefix(rel, "../") {
		return fmt.Errorf("path escapes the site directory")
	}
	if path.Clean(rel) != rel {
		return fmt.Errorf("path is not a clean relative path")
	}
	for _, elem := range strings.Split(rel, "/") {
		if elem == "" || elem == "." || elem == ".." {
			return fmt.Errorf("path contains invalid segment %q", elem)
		}
	}
	return nil
}

func hasWindowsDrivePrefix(rel string) bool {
	if len(rel) < 2 || rel[1] != ':' {
		return false
	}
	c := rel[0]
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// ValidateManifest checks the path-bearing fields of a manifest.
func ValidateManifest(m Manifest) error {
	for _, rel := range SortedKeys(m.Files) {
		if err := ValidateManifestPath(rel); err != nil {
			return fmt.Errorf("%s: invalid file path %q: %w", ManifestFile, rel, err)
		}
	}
	return nil
}

// ReadManifest loads .ploykit-template.json from dir.
func ReadManifest(dir string) (Manifest, error) {
	full := filepath.Join(dir, ManifestFile)
	data, err := os.ReadFile(full)
	if err != nil {
		if os.IsNotExist(err) {
			return Manifest{}, fmt.Errorf("%s not found in %s (not a ploykit-generated site?)", ManifestFile, dir)
		}
		return Manifest{}, fmt.Errorf("read %s: %w", ManifestFile, err)
	}
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return Manifest{}, fmt.Errorf("parse %s: %w", ManifestFile, err)
	}
	if m.Files == nil {
		m.Files = map[string]FileRecord{}
	}
	if m.SchemaVersion == 0 {
		m.SchemaVersion = SchemaVersion
	}
	if err := ValidateManifest(m); err != nil {
		return Manifest{}, err
	}
	return m, nil
}

// WriteManifest writes .ploykit-template.json to dir (2-space JSON + newline).
func WriteManifest(dir string, m Manifest) error {
	if m.Files == nil {
		m.Files = map[string]FileRecord{}
	}
	if err := ValidateManifest(m); err != nil {
		return err
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return fmt.Errorf("encode %s: %w", ManifestFile, err)
	}
	data = append(data, '\n')
	full := filepath.Join(dir, ManifestFile)
	if err := os.WriteFile(full, data, 0o644); err != nil {
		return fmt.Errorf("write %s: %w", ManifestFile, err)
	}
	return nil
}
