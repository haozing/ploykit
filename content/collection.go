package content

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

// DefaultPageSize is the list page size when Collection.PageSize is unset.
const DefaultPageSize = 12

// MaxCollectionKeyRunes caps collection keys (they also appear in URL paths).
const MaxCollectionKeyRunes = 64

var (
	collectionKeyRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)
	// BasePath segments are URL path segments: letters/digits plus - _ . ~ and
	// internal slashes, no whitespace or query/fragment characters.
	basePathRE = regexp.MustCompile(`^/[A-Za-z0-9][A-Za-z0-9._~-]*(/[A-Za-z0-9][A-Za-z0-9._~-]*)*$`)
)

// Collection declares one content collection (from the product's site.yaml
// generated config):
//
//	Key      "guides"   stable identifier used in URLs/DB/API paths
//	BasePath "/guides"  URL prefix for the public routes
//	PageSize 12         entries per public list page (default 12)
//	Tags     true       enable /tag/:tag pages; false keeps the route
//	                    registered (so Go/TS route tables reconcile) but the
//	                    tag loader returns 404 and the Paths function returns
//	                    an empty list.
type Collection struct {
	Key      string // "guides"
	BasePath string // "/guides"
	PageSize int    // default 12
	Tags     bool   // whether /tag/:tag is enabled
}

// NormalizeCollection trims, applies defaults and validates one collection.
func NormalizeCollection(c Collection) (Collection, error) {
	c.Key = strings.TrimSpace(c.Key)
	if c.Key == "" {
		return Collection{}, fmt.Errorf("%w: key is required", ErrInvalidCollection)
	}
	if utf8.RuneCountInString(c.Key) > MaxCollectionKeyRunes || !collectionKeyRE.MatchString(c.Key) {
		return Collection{}, fmt.Errorf("%w: key %q must be lowercase a-z/0-9/-/_ and at most %d characters",
			ErrInvalidCollection, c.Key, MaxCollectionKeyRunes)
	}
	c.BasePath = strings.TrimSpace(c.BasePath)
	if c.BasePath == "" {
		c.BasePath = "/" + c.Key
	}
	c.BasePath = strings.TrimSuffix(c.BasePath, "/")
	if c.BasePath == "" || c.BasePath == "/" {
		return Collection{}, fmt.Errorf("%w: base path must be a non-root path like /guides", ErrInvalidCollection)
	}
	if !strings.HasPrefix(c.BasePath, "/") {
		c.BasePath = "/" + c.BasePath
	}
	if !basePathRE.MatchString(c.BasePath) {
		return Collection{}, fmt.Errorf("%w: base path %q must look like /guides or /docs/guides", ErrInvalidCollection, c.BasePath)
	}
	if c.PageSize < 1 {
		c.PageSize = DefaultPageSize
	}
	return c, nil
}

// NormalizeCollections normalizes every collection and rejects duplicate keys
// or overlapping base paths. Overlap covers both exact duplicates and segment
// prefixes ("/docs" vs "/docs/guides"): the public route surface puts each
// collection's detail slug ({<base>/:slug}) in the same URL namespace as
// another collection's static prefixes, so an overlapping base path would
// silently shadow detail pages or make route precedence depend on config
// order.
func NormalizeCollections(cols []Collection) ([]Collection, error) {
	out := make([]Collection, 0, len(cols))
	seenKey := map[string]bool{}
	seenBase := map[string]bool{}
	for _, c := range cols {
		n, err := NormalizeCollection(c)
		if err != nil {
			return nil, err
		}
		if seenKey[n.Key] {
			return nil, fmt.Errorf("%w: duplicate collection key %q", ErrInvalidCollection, n.Key)
		}
		if seenBase[n.BasePath] {
			return nil, fmt.Errorf("%w: duplicate base path %q", ErrInvalidCollection, n.BasePath)
		}
		for _, prev := range out {
			if basePathsOverlap(prev.BasePath, n.BasePath) {
				return nil, fmt.Errorf("%w: base path %q (collection %q) overlaps %q (collection %q)",
					ErrInvalidCollection, n.BasePath, n.Key, prev.BasePath, prev.Key)
			}
		}
		seenKey[n.Key] = true
		seenBase[n.BasePath] = true
		out = append(out, n)
	}
	return out, nil
}

// basePathsOverlap reports whether a and b are equal or one is a segment
// prefix of the other ("/docs" and "/docs/guides").
func basePathsOverlap(a, b string) bool {
	return a == b || strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/")
}

// ResolveCollection finds a collection by key in an unnormalized list. It
// returns the normalized collection. Used by HTTP/MCP handlers so every
// request path shares one lookup rule.
func ResolveCollection(cols []Collection, key string) (Collection, error) {
	key = strings.TrimSpace(key)
	for _, c := range cols {
		n, err := NormalizeCollection(c)
		if err != nil {
			continue
		}
		if n.Key == key {
			return n, nil
		}
	}
	return Collection{}, fmt.Errorf("%w: %q", ErrUnknownCollection, key)
}

// ValidCollectionKey reports whether s is a well-formed normalized key.
func ValidCollectionKey(s string) bool {
	return s != "" && utf8.RuneCountInString(s) <= MaxCollectionKeyRunes && collectionKeyRE.MatchString(s)
}
