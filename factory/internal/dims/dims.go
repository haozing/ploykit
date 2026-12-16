// Package dims normalizes the optional Search Console dimensions
// (country, device) and builds the canonical dimension_key used in the
// gsc_daily primary key.
package dims

import (
	"fmt"
	"strings"
)

// CanonicalOrder is the fixed order in which optional dimensions appear in
// dimension_key. Requesting dimensions in this order guarantees API keys and
// dimension_key align.
var CanonicalOrder = []string{"country", "device"}

var allowed = map[string]struct{}{
	"country": {},
	"device":  {},
}

// Normalize validates optional dimension names, lowercases them, removes
// duplicates and returns them in CanonicalOrder. Empty input yields an empty
// slice.
func Normalize(in []string) ([]string, error) {
	seen := make(map[string]struct{}, len(in))
	for _, raw := range in {
		name := strings.ToLower(strings.TrimSpace(raw))
		if name == "" {
			continue
		}
		if _, ok := allowed[name]; !ok {
			return nil, fmt.Errorf("unknown dimension %q (allowed: country, device)", raw)
		}
		seen[name] = struct{}{}
	}
	out := make([]string, 0, len(seen))
	for _, name := range CanonicalOrder {
		if _, ok := seen[name]; ok {
			out = append(out, name)
		}
	}
	return out, nil
}

// NormalizeValue uppercases and trims a dimension value (e.g. "usa" -> "USA").
func NormalizeValue(v string) string {
	return strings.ToUpper(strings.TrimSpace(v))
}

// Key builds the canonical dimension_key for the enabled dimensions.
//
// Enabled dimensions are emitted in CanonicalOrder as "name=VALUE" joined by
// "|"; disabled dimensions are omitted entirely, and no dimensions enabled
// yields the empty string. Because all enabled dimensions always appear (even
// with an empty value, e.g. "country=|device="), two different dimension sets
// can never collide.
//
// Examples:
//
//	enabled=[]               -> ""
//	enabled=[country]        -> "country=USA"
//	enabled=[device,country] -> "country=USA|device=DESKTOP"
func Key(enabled []string, values map[string]string) string {
	on := make(map[string]struct{}, len(enabled))
	for _, raw := range enabled {
		on[strings.ToLower(strings.TrimSpace(raw))] = struct{}{}
	}
	parts := make([]string, 0, len(CanonicalOrder))
	for _, name := range CanonicalOrder {
		if _, ok := on[name]; !ok {
			continue
		}
		parts = append(parts, name+"="+NormalizeValue(values[name]))
	}
	return strings.Join(parts, "|")
}
