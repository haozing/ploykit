package renderx

import (
	"bytes"
	"context"
	stdhtml "html"
	"net/http"
	"regexp"
	"strings"
)

// headInjectionEntry is one validated ExtraHead entry prepared for injection
// into a response. html carries the rendered tag with its "\n  " indentation
// (matching renderShellMeta's layout); key is the identity key used to honor
// page-owned head entries ("" when the entry has no identifying attribute).
type headInjectionEntry struct {
	key  string
	html string
}

var (
	headOpenRE      = regexp.MustCompile(`(?is)<head\b[^>]*>`)
	headTitleOpenRE = regexp.MustCompile(`(?i)<title\b`)
)

// prepareExtraHead invokes HandlerDeps.ExtraHead for one response path and
// runs the returned entries through the same head fence as page directives
// (renderHeadEntry). A malformed dynamic entry never panics the request: it
// is skipped and reported through Warn. Clear markers are dropped (the same
// way RenderDocument drops them from inherited shell entries). Duplicates
// within the ExtraHead list keep the first entry. Collisions with the
// response's existing head entries (page head, shell HTML, ShellMeta for SPA
// shells) are resolved later, when the response head is known.
func (h *handler) prepareExtraHead(ctx context.Context, path string) []headInjectionEntry {
	if h.deps.ExtraHead == nil {
		return nil
	}
	entries := h.deps.ExtraHead(ctx, path)
	if len(entries) == 0 {
		return nil
	}
	var out []headInjectionEntry
	var seen map[string]bool
	for _, e := range entries {
		if isCanonicalClear(e) || isJsonLdClear(e) {
			continue
		}
		rendered, err := renderHeadEntry(e)
		if err != nil {
			h.deps.Warn("renderx: HandlerDeps.ExtraHead skipped invalid entry (path=%q tag=%q): %v", path, e.Tag, err)
			continue
		}
		key := ""
		if k, ok := extraHeadKey(e); ok {
			if seen[k] {
				continue
			}
			key = k
			if seen == nil {
				seen = map[string]bool{}
			}
			seen[key] = true
		}
		out = append(out, headInjectionEntry{key: key, html: "\n  " + rendered})
	}
	return out
}

// extraHeadKey returns the identity key of a head entry using headKey's
// (tag, rel/name/property) rule — the same rule InheritHead collisions use —
// plus the obvious singletons the head fence allows: meta[charset] and title.
// Attribute names are lowercased for matching because HTML attribute names are
// case-insensitive while headKey looks them up literally.
func extraHeadKey(e HeadEntry) (string, bool) {
	if len(e.Attrs) > 0 {
		lower := make(map[string]string, len(e.Attrs))
		for k, v := range e.Attrs {
			lk := strings.ToLower(strings.TrimSpace(k))
			if _, dup := lower[lk]; !dup {
				lower[lk] = v
			}
		}
		e.Attrs = lower
	}
	if k, ok := headKey(e); ok {
		return k, true
	}
	switch strings.ToLower(strings.TrimSpace(e.Tag)) {
	case "meta":
		if _, ok := e.Attrs["charset"]; ok {
			return "meta charset", true
		}
	case "title":
		return "title", true
	}
	return "", false
}

// headEntryKeys collects the identity keys of a static entry list (ShellMeta).
func headEntryKeys(entries []HeadEntry) map[string]bool {
	var out map[string]bool
	for _, e := range entries {
		if isCanonicalClear(e) || isJsonLdClear(e) {
			continue
		}
		if k, ok := extraHeadKey(e); ok {
			if out == nil {
				out = map[string]bool{}
			}
			out[k] = true
		}
	}
	return out
}

// headKeysFromFragment extracts the identity keys of every link/meta/title
// tag in an HTML fragment (a shell's head or a rendered document's head).
// Comments are ignored the same way ParseShellHead ignores them. The scan is
// deliberately tolerant: it only needs to recognize our own generated head
// tags so page-owned entries win over ExtraHead collisions.
func headKeysFromFragment(fragment string) map[string]bool {
	clean := shellCommentRE.ReplaceAllString(fragment, "")
	var out map[string]bool
	add := func(k string) {
		if out == nil {
			out = map[string]bool{}
		}
		out[k] = true
	}
	for _, m := range shellHeadTagRE.FindAllStringSubmatch(clean, -1) {
		attrs, _ := parseShellAttrs(m[2])
		for k, v := range attrs {
			attrs[k] = stdhtml.UnescapeString(v)
		}
		e := HeadEntry{Tag: strings.ToLower(m[1]), Attrs: attrs}
		if k, ok := extraHeadKey(e); ok {
			add(k)
		}
	}
	if headTitleOpenRE.MatchString(clean) {
		add("title")
	}
	return out
}

// headKeysFromHTML extracts existing head entry keys from a complete HTML
// document. When the document has a recognizable head block only that head is
// scanned; otherwise the whole document is scanned (best effort for malformed
// shells/fallback insertion).
func headKeysFromHTML(raw []byte) map[string]bool {
	if len(raw) == 0 {
		return nil
	}
	s := string(raw)
	if m := shellHeadBlockRE.FindStringSubmatch(s); m != nil {
		return headKeysFromFragment(m[1])
	}
	if loc := headOpenRE.FindStringIndex(s); loc != nil {
		return headKeysFromFragment(s[loc[1]:])
	}
	return headKeysFromFragment(s)
}

// joinHeadInjection composes the injection string for one response: the
// pre-rendered ShellMeta base (SPA shells only) followed by ExtraHead entries
// whose identity keys do not appear in existing (page/shell-owned) keys.
func joinHeadInjection(base string, extra []headInjectionEntry, existing map[string]bool) string {
	if base == "" && len(extra) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(base)
	for _, e := range extra {
		if e.key != "" && existing[e.key] {
			continue
		}
		b.WriteString(e.html)
	}
	return b.String()
}

// injectHeadHTML inserts inject before the first </head> (case-insensitive).
// When no </head> exists it applies the same fallback ladder as
// shellMetaWriter.finish: after the <head>, <html>, or <!doctype> open tag.
// raw is never mutated; a modified copy is returned with ok=true.
func injectHeadHTML(raw []byte, inject string) ([]byte, bool) {
	if inject == "" || len(raw) == 0 {
		return raw, false
	}
	if i := indexFold(raw, headCloseTag); i >= 0 {
		out := make([]byte, 0, len(raw)+len(inject))
		out = append(out, raw[:i]...)
		out = append(out, inject...)
		out = append(out, raw[i:]...)
		return out, true
	}
	for _, opener := range [...][]byte{[]byte("<head"), []byte("<html"), []byte("<!doctype")} {
		i := indexFold(raw, opener)
		if i < 0 {
			continue
		}
		if end := bytes.IndexByte(raw[i:], '>'); end >= 0 {
			at := i + end + 1
			out := make([]byte, 0, len(raw)+len(inject))
			out = append(out, raw[:at]...)
			out = append(out, inject...)
			out = append(out, raw[at:]...)
			return out, true
		}
	}
	return raw, false
}

// stripConditionalHeaders removes the request's conditional validators on a
// shallow request clone so the SPA handler serves a fresh 200 shell when we
// inject response-time head entries. Without this a shell's own ETag /
// Last-Modified would answer 304 and bypass injection entirely, keeping a
// stale head after ExtraHead changes.
func stripConditionalHeaders(r *http.Request) *http.Request {
	if r.Header.Get("If-None-Match") == "" && r.Header.Get("If-Modified-Since") == "" {
		return r
	}
	r2 := r.Clone(r.Context())
	r2.Header.Del("If-None-Match")
	r2.Header.Del("If-Modified-Since")
	return r2
}

// assetLikePath reports whether a path looks like a static asset (last path
// segment contains a dot). SPA conditional-request handling stays untouched
// for these paths so js/css/images keep their normal 304 behavior.
func assetLikePath(p string) bool {
	i := strings.LastIndexByte(p, '/')
	return strings.Contains(p[i+1:], ".")
}
