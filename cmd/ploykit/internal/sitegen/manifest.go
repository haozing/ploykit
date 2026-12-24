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

// Pending merge kinds recorded in Manifest.PendingMerges. They identify why a
// conflict sidecar (.ploykit-new) was left behind for manual merging.
const (
	PendingMergeTemplateChanged  = "template-changed"
	PendingMergeNewFileCollision = "new-file-collision"
	PendingMergeDeletedLocally   = "deleted-locally"
)

// Manifest is .ploykit-template.json: the per-site template ownership record.
type Manifest struct {
	Template      string                `json:"template"`
	Version       string                `json:"version"`
	GeneratedFrom string                `json:"generated_from"`
	SchemaVersion int                   `json:"schema_version"`
	Answers       Answers               `json:"answers"`
	Files         map[string]FileRecord `json:"files"`
	// PendingMerges maps a conflicted site-relative path to the conflict kind
	// (PendingMerge*) whose new-template copy is waiting in <path>.ploykit-new.
	// An unresolved entry keeps the site out of "up to date" (site upgrade
	// --check exits non-zero and fleet status reports pending/conflicts) until
	// the sidecar is removed after manual merging.
	PendingMerges map[string]string `json:"pending_merges,omitempty"`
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
	for _, rel := range SortedKeys(m.PendingMerges) {
		if err := ValidateManifestPath(rel); err != nil {
			return fmt.Errorf("%s: invalid pending_merges path %q: %w", ManifestFile, rel, err)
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
	if len(m.PendingMerges) == 0 {
		m.PendingMerges = nil
	}
	if m.SchemaVersion == 0 {
		m.SchemaVersion = SchemaVersion
	}
	if err := ValidateManifest(m); err != nil {
		return Manifest{}, err
	}
	return m, nil
}

// EncodeManifest validates m and encodes it as .ploykit-template.json bytes
// (2-space JSON + newline). Callers that commit a manifest together with other
// files use it to preflight encoding before touching the filesystem.
func EncodeManifest(m Manifest) ([]byte, error) {
	if m.Files == nil {
		m.Files = map[string]FileRecord{}
	}
	if len(m.PendingMerges) == 0 {
		m.PendingMerges = nil
	}
	if err := ValidateManifest(m); err != nil {
		return nil, err
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode %s: %w", ManifestFile, err)
	}
	return append(data, '\n'), nil
}

// WriteManifest writes .ploykit-template.json to dir (2-space JSON + newline)
// via a same-directory temporary file and rename so a crash never leaves a
// truncated manifest behind.
func WriteManifest(dir string, m Manifest) error {
	data, err := EncodeManifest(m)
	if err != nil {
		return err
	}
	return WriteManifestBytes(dir, data)
}

// WriteManifestBytes atomically replaces .ploykit-template.json with data
// (already encoded by EncodeManifest).
func WriteManifestBytes(dir string, data []byte) error {
	full := filepath.Join(dir, ManifestFile)
	tmp, err := os.CreateTemp(dir, ManifestFile+".tmp-*")
	if err != nil {
		return fmt.Errorf("create temporary %s: %w", ManifestFile, err)
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("write %s: %w", ManifestFile, err)
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("chmod %s: %w", ManifestFile, err)
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return fmt.Errorf("close %s: %w", ManifestFile, err)
	}
	if err := os.Rename(tmpName, full); err != nil {
		cleanup()
		return fmt.Errorf("replace %s: %w", ManifestFile, err)
	}
	return nil
}
