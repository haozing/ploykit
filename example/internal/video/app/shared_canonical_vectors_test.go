package videoapp

// Cross-repo contract vectors (stage 3 de-duplication, 2026-11-25).
//
// The TypeScript node-compiler owns the canonical-JSON contract; the Go
// canonicaliser in node_canonical.go is a second implementation that must agree
// byte-for-byte, because the semantic bundle hash is what authenticates a node
// package. These tests feed BOTH sides the same vector file so a drift on
// either side fails here instead of surfacing as a rejected bundle in
// production.
//
// The vector file is GENERATED, never hand-edited:
//
//	cd D:/code/tovideo/node-compiler && node agent-surface/generate-vectors.mjs
//
// then copy agent-surface/vectors/*.json into this directory. Expected values
// come from the TypeScript implementation; this test only asserts.

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

//go:embed testvectors/canonical-vectors.json
var canonicalVectorFS embed.FS

type canonicalVector struct {
	Name      string `json:"name"`
	Input     string `json:"input"`
	Canonical string `json:"canonical"`
	SHA256    string `json:"sha256"`
}

type canonicalVectorFile struct {
	Vectors []canonicalVector `json:"vectors"`
}

func loadCanonicalVectors(t *testing.T) canonicalVectorFile {
	t.Helper()
	raw, err := canonicalVectorFS.ReadFile("testvectors/canonical-vectors.json")
	require.NoError(t, err)
	var file canonicalVectorFile
	require.NoError(t, json.Unmarshal(raw, &file))
	require.NotEmpty(t, file.Vectors, "canonical vector file must not be empty")
	return file
}

// Every vector: the Go canonicaliser must reproduce the TypeScript canonical
// text exactly AND the sha256 the TS side recorded.
func TestSharedCanonicalVectors_GoMatchesTypeScript(t *testing.T) {
	file := loadCanonicalVectors(t)

	// Collect every mismatch so one report shows the whole drift, not just the
	// first failing case.
	type mismatch struct {
		name           string
		input          string
		expected       string
		actual         string
		expectedSHA    string
		actualSHA      string
		canonicalError error
	}
	var mismatches []mismatch

	for _, vector := range file.Vectors {
		canonical, err := CanonicalBundleJSON([]byte(vector.Input))
		if err != nil {
			mismatches = append(mismatches, mismatch{
				name: vector.Name, input: vector.Input, expected: vector.Canonical,
				expectedSHA: vector.SHA256, canonicalError: err,
			})
			continue
		}
		sum := sha256.Sum256([]byte(canonical))
		actualSHA := hex.EncodeToString(sum[:])
		if canonical != vector.Canonical || actualSHA != vector.SHA256 {
			mismatches = append(mismatches, mismatch{
				name: vector.Name, input: vector.Input,
				expected: vector.Canonical, actual: canonical,
				expectedSHA: vector.SHA256, actualSHA: actualSHA,
			})
		}
	}

	for _, m := range mismatches {
		if m.canonicalError != nil {
			t.Errorf("[%s] canonicaliser error: %v\n    input: %s", m.name, m.canonicalError, m.input)
			continue
		}
		t.Errorf("[%s] DRIFT\n    input:    %s\n    TS:       %s\n    Go:       %s\n    sha TS=%s Go=%s",
			m.name, m.input, m.expected, m.actual, m.expectedSHA[:12], m.actualSHA[:12])
	}
	require.Empty(t, mismatches, "Go canonical JSON drifted from the TypeScript contract in %d vector(s)", len(mismatches))
}

// Guards the generator: the vector set must keep covering the cases that are
// most likely to split two serialisers. If a case is renamed or dropped this
// fails, so coverage cannot silently shrink.
func TestSharedCanonicalVectors_CoverageIsIntact(t *testing.T) {
	file := loadCanonicalVectors(t)
	have := map[string]bool{}
	for _, vector := range file.Vectors {
		have[vector.Name] = true
	}
	required := []string{
		"negative-zero",
		"float-noise",
		"float-precision",
		"large-integer-beyond-safe",
		"exponent-form",
		"negative-exponent-form",
		"object-key-order",
		"numeric-like-keys-sort-as-strings",
		"string-emoji",
		"string-combining-character",
		"string-control-chars",
		"string-key-needs-escaping",
		"string-surrogate-pair",
		"realistic-motion-track",
	}
	for _, name := range required {
		require.Truef(t, have[name], "required canonical vector %q is missing from the shared vector file", name)
	}
	require.GreaterOrEqual(t, len(file.Vectors), 40, "canonical vector set shrank")
}
