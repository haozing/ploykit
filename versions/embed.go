// Package versions exposes the single version manifest (repository-root
// versions.json) so the template version, the published Go module version and
// the @ploykit/* npm ranges cannot drift apart.
//
// versions.json lives at the repository root (the single source of truth).
// Because //go:embed cannot reference a parent directory, its contents are
// compiled into embeddedManifest (versions/manifest_gen.go) by
// tools/sync_versions.py; versions_test.go fails the build if the generated
// copy drifts from the root manifest.
package versions

import (
	"encoding/json"
	"fmt"
)

//go:generate python ../tools/sync_versions.py

// Manifest is the single source of version truth for site generation.
type Manifest struct {
	// Template is the current templates/site version (semver).
	Template string `json:"template"`
	// GoModule is the published framework module version (e.g. v0.38.0).
	GoModule string `json:"goModule"`
	// NPM maps workspace package names to the caret range written into
	// generated web/package.json files.
	NPM map[string]string `json:"npm"`
}

// Raw returns a copy of the embedded versions.json bytes.
func Raw() []byte {
	return []byte(embeddedManifest)
}

// Load parses the embedded manifest.
func Load() (Manifest, error) {
	var m Manifest
	if err := json.Unmarshal([]byte(embeddedManifest), &m); err != nil {
		return Manifest{}, fmt.Errorf("versions: parse embedded versions.json: %w", err)
	}
	if m.Template == "" || m.GoModule == "" || len(m.NPM) == 0 {
		return Manifest{}, fmt.Errorf("versions: embedded manifest is incomplete (template=%q goModule=%q npm=%d)", m.Template, m.GoModule, len(m.NPM))
	}
	return m, nil
}

// MustLoad is Load for callers that treat a malformed manifest as fatal; the
// consistency test guards the file at build time.
func MustLoad() Manifest {
	m, err := Load()
	if err != nil {
		panic(err)
	}
	return m
}
