package renderx

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	xhtml "golang.org/x/net/html"
)

// Issue kinds reported by AuditRoutes. They are stable string identifiers so
// build scripts (cmd/render, local audit tools) can filter without matching on
// human-readable Detail text.
const (
	AuditKindMissingTitle         = "missing_title"
	AuditKindMissingDescription   = "missing_description"
	AuditKindMissingCanonical     = "missing_canonical"
	AuditKindDuplicateCanonical   = "duplicate_canonical"
	AuditKindInvalidJSONLD        = "invalid_jsonld"
	AuditKindDuplicateJSONLD      = "duplicate_jsonld"
	AuditKindMissingOGTitle       = "missing_og_title"
	AuditKindMissingOGImage       = "missing_og_image"
	AuditKindNoindex              = "noindex"
	AuditKindDuplicateTitle       = "duplicate_title"
	AuditKindDuplicateDescription = "duplicate_description"
	AuditKindRenderError          = "render_error"
	AuditKindThinBody             = "thin_body"
	AuditKindMissingRequiredText  = "missing_required_text"
)

// Severity levels carried on RouteAuditIssue.Level for issues produced by
// PageChecks. Existing SEO issue kinds leave Level empty; their failure policy
// stays with the caller (app.Prerender's StrictSEO handling).
const (
	AuditLevelWarn = "warn"
	AuditLevelFail = "fail"
)

// PageCheck declares a per-route content audit. Zero-valued MinBodyChars and
// nil RequiredTexts disable the respective check; no global threshold is
// applied to routes that are not matched by a PageCheck.
type PageCheck struct {
	// Pattern selects the routes covered by this check. It is matched against
	// RouteSpec.Path exactly, and against each concrete page location via
	// Match, so a parameterized pattern such as "/blog/:slug" covers every
	// enumerated instance. Must start with "/".
	Pattern string

	// MinBodyChars, when > 0, reports thin_body when the rendered visible body
	// text has fewer than this many characters (Unicode code points).
	MinBodyChars int

	// RequiredTexts derives the text snippets that must be visible in the
	// rendered page body. props is the route's raw Loader props JSON ("{}"
	// when the route has no Loader). It is called per page instance so
	// Loader-backed facts (prices, plan names, catalog entries) stay in sync
	// with the data source. Matching is case-insensitive after whitespace
	// normalization. Blank snippets are ignored.
	RequiredTexts func(props json.RawMessage) []string

	// Level is "warn" (default when empty) or "fail". It is recorded on the
	// RouteAuditIssue.Level of issues produced by this check so callers can
	// apply their build failure policy.
	Level string
}

// AuditRoutesDeps configures AuditRoutes. It mirrors the render-related subset
// of PrerenderDeps so the same wiring values can be passed to both.
type AuditRoutesDeps struct {
	Renderer Renderer
	Routes   []RouteSpec
	Registry *Registry

	// BuildID is accepted for symmetry with PrerenderDeps. AuditRoutes renders
	// in memory and writes no manifest, so the value is not used.
	BuildID string

	Assets  ViteAssets
	Lang    string
	LangFor func(path string) string

	// PageChecks configures optional per-route content checks (visible body
	// length and dynamic required texts). Invalid check configuration is a
	// setup error.
	PageChecks []PageCheck

	// Warn receives per-page render failures (which are also reported as
	// render_error issues). nil silences the log side.
	Warn func(format string, args ...any)
}

// RouteAuditIssue is one finding produced by AuditRoutes.
type RouteAuditIssue struct {
	// Path is the root-relative page location ("/blog/hello").
	Path string
	// Kind is one of the AuditKind* constants.
	Kind string
	// Detail is a human-readable explanation (not part of the stable API).
	Detail string
	// Level is the configured severity for PageChecks issues ("warn" or
	// "fail"); it is empty for the built-in SEO issue kinds whose policy is
	// owned by the caller.
	Level string
}

// RouteAuditReport is the deterministic result of AuditRoutes: Issues is
// sorted by Path, then Kind, then Detail.
type RouteAuditReport struct {
	// Pages is the number of static page locations enumerated for audit,
	// including pages that failed to render (reported as render_error issues).
	Pages  int
	Issues []RouteAuditIssue
}

// AuditRoutes performs a runtime SEO audit over the route table. It renders
// every static route in memory — parameterless routes plus parameterized
// instances enumerated from the Registry's Paths enumerators (so Loader-backed
// content that is never embedded, e.g. published blog/content pages, is
// covered) — and audits the produced documents with AuditSEO plus additional
// content signals: JSON-LD validity/uniqueness, og:title/og:image presence,
// robots noindex markers, missing title/description/canonical, duplicate
// canonical links, site-wide duplicate titles/descriptions, per-page render
// failures, and configured PageChecks (visible body length / dynamic required
// texts derived from Loader props).
//
// Unlike Prerender it never writes to disk or an embedded PrerenderFS, never
// touches the LayeredCache, and never mutates Registry state. Rendering uses
// the same in-memory path (Loader -> RenderOnce -> RenderDocument) as runtime
// misses. Loader-backed parameterized routes are always included (there is no
// --warm filter).
//
// Failure model: setup problems (nil Renderer, invalid PageChecks, a static
// parameterized route with no Paths enumerator, a Paths enumeration error,
// invalid enumerated params, or an unexpandable path) return an error. A
// single page whose Loader or render fails does not abort the audit: it is
// recorded as a render_error issue and the remaining pages are audited.
func AuditRoutes(ctx context.Context, deps AuditRoutesDeps) (RouteAuditReport, error) {
	if deps.Renderer == nil {
		return RouteAuditReport{}, errors.New("renderx: AuditRoutes requires a Renderer")
	}
	checks, err := normalizePageChecks(deps.PageChecks)
	if err != nil {
		return RouteAuditReport{}, err
	}
	reg := deps.Registry
	if reg == nil {
		reg = defaultRegistry.Load()
	}

	type auditTask struct {
		route  RouteSpec
		params Params
	}
	var tasks []auditTask
	for _, rt := range deps.Routes {
		if rt.Render != ModeStatic {
			continue
		}
		if !hasParams(rt.Path) {
			tasks = append(tasks, auditTask{route: rt})
			continue
		}
		pathsFn, err := reg.LookupPaths(rt.Path)
		if err != nil {
			return RouteAuditReport{}, fmt.Errorf("%w: route %q (pageId=%s) audit requires a Paths enumerator", ErrMissingPaths, rt.Path, rt.PageID)
		}
		instances, err := pathsFn(ctx)
		if err != nil {
			return RouteAuditReport{}, fmt.Errorf("renderx: route %q Paths enumeration failed: %w", rt.Path, err)
		}
		for _, pp := range instances {
			if err := ValidateParams(pp.Params); err != nil {
				return RouteAuditReport{}, fmt.Errorf("route %q enumerated an invalid param instance: %w", rt.Path, err)
			}
			tasks = append(tasks, auditTask{route: rt, params: pp.Params})
		}
	}

	report := RouteAuditReport{Pages: len(tasks)}
	var issues []RouteAuditIssue
	titles := map[string][]string{}
	descriptions := map[string][]string{}

	for _, t := range tasks {
		location, ok := ExpandPath(t.route.Path, t.params)
		if !ok {
			return RouteAuditReport{}, fmt.Errorf("renderx: route %q failed to expand params %v", t.route.Path, t.params)
		}
		warn := func(err error) {
			if deps.Warn != nil {
				deps.Warn("renderx: AuditRoutes failed to render page %s: %v", location, err)
			}
		}
		props, err := propsForRoute(ctx, reg, t.route.Path, t.params)
		if err != nil {
			err = fmt.Errorf("page %s (pageId=%s) props: %w", location, t.route.PageID, err)
			warn(err)
			issues = append(issues, RouteAuditIssue{Path: location, Kind: AuditKindRenderError, Detail: err.Error()})
			continue
		}
		ent, rawHead, err := renderOnceDetailed(ctx, deps.Renderer, t.route.PageID, location, props,
			chooseLang(deps.Lang, deps.LangFor, location), deps.Assets, t.route.Hydrate)
		if err != nil {
			warn(err)
			issues = append(issues, RouteAuditIssue{Path: location, Kind: AuditKindRenderError, Detail: err.Error()})
			continue
		}
		pageIssues, signals := auditPageDocument(location, ent.HTML)
		// RenderDocument collapses page JSON-LD directives to the browser
		// runtime's singleton (last non-clear entry wins); audit the raw
		// directives so a product emitting two blocks still gets flagged.
		rawJSONLD := 0
		for _, e := range rawHead {
			if isJsonLdEntry(e) && !isJsonLdClear(e) {
				rawJSONLD++
			}
		}
		if rawJSONLD > 1 {
			if docJSONLD, _ := auditJSONLDBlocks(ent.HTML); docJSONLD <= 1 {
				pageIssues = append(pageIssues, RouteAuditIssue{
					Path:   location,
					Kind:   AuditKindDuplicateJSONLD,
					Detail: fmt.Sprintf("%d JSON-LD blocks (at most one expected)", rawJSONLD),
				})
			}
		}
		issues = append(issues, pageIssues...)
		if matched := matchedPageChecks(checks, t.route.Path, location); len(matched) > 0 {
			issues = append(issues, auditPageChecks(location, ent.HTML, matched, props)...)
		}
		if signals.title != "" {
			titles[signals.title] = append(titles[signals.title], location)
		}
		if signals.description != "" {
			descriptions[signals.description] = append(descriptions[signals.description], location)
		}
	}

	issues = append(issues, auditDuplicateIssues(AuditKindDuplicateTitle, "title", titles)...)
	issues = append(issues, auditDuplicateIssues(AuditKindDuplicateDescription, "description", descriptions)...)

	sort.Slice(issues, func(i, j int) bool {
		if issues[i].Path != issues[j].Path {
			return issues[i].Path < issues[j].Path
		}
		if issues[i].Kind != issues[j].Kind {
			return issues[i].Kind < issues[j].Kind
		}
		if issues[i].Detail != issues[j].Detail {
			return issues[i].Detail < issues[j].Detail
		}
		return issues[i].Level < issues[j].Level
	})
	report.Issues = issues
	return report, nil
}

type auditPageSignals struct {
	title       string
	description string
}

// normalizePageChecks validates and normalizes PageChecks before rendering.
// Empty Level defaults to warn; min body chars must be non-negative; Pattern
// must be root-relative.
func normalizePageChecks(in []PageCheck) ([]PageCheck, error) {
	if len(in) == 0 {
		return nil, nil
	}
	out := make([]PageCheck, len(in))
	for i, pc := range in {
		if pc.Pattern == "" || !strings.HasPrefix(pc.Pattern, "/") {
			return nil, fmt.Errorf("renderx: PageChecks[%d] has invalid Pattern %q (must start with \"/\")", i, pc.Pattern)
		}
		if pc.MinBodyChars < 0 {
			return nil, fmt.Errorf("renderx: PageChecks[%d] (%s) has negative MinBodyChars %d", i, pc.Pattern, pc.MinBodyChars)
		}
		level := strings.ToLower(strings.TrimSpace(pc.Level))
		switch level {
		case "":
			level = AuditLevelWarn
		case AuditLevelWarn, AuditLevelFail:
		default:
			return nil, fmt.Errorf("renderx: PageChecks[%d] (%s) has invalid Level %q (want %q or %q)", i, pc.Pattern, pc.Level, AuditLevelWarn, AuditLevelFail)
		}
		pc.Level = level
		out[i] = pc
	}
	return out, nil
}

// matchedPageChecks returns the checks that apply to a rendered route
// instance. A check matches when its Pattern equals the route's declared
// pattern (covering parameterized routes) or matches the concrete location
// through Match (covering literal and parameterized patterns).
func matchedPageChecks(checks []PageCheck, routePath, location string) []PageCheck {
	if len(checks) == 0 {
		return nil
	}
	var out []PageCheck
	for _, pc := range checks {
		if pc.Pattern == routePath {
			out = append(out, pc)
			continue
		}
		if _, ok := Match(pc.Pattern, location); ok {
			out = append(out, pc)
		}
	}
	return out
}

// auditPageChecks runs the matched PageChecks against the rendered document.
// Only visible body text is inspected (see visibleBodyText), so facts that
// exist only in props, JSON-LD, head metadata or script/style/noscript blocks
// do not satisfy RequiredTexts.
func auditPageChecks(path string, doc []byte, checks []PageCheck, props json.RawMessage) []RouteAuditIssue {
	var issues []RouteAuditIssue
	var bodyNorm string
	bodyChars := 0
	bodyReady := false
	ensureBody := func() {
		if bodyReady {
			return
		}
		body := visibleBodyText(doc)
		bodyChars = utf8.RuneCountInString(body)
		bodyNorm = normalizeAuditText(body)
		bodyReady = true
	}
	for _, pc := range checks {
		level := pc.Level
		if level == "" {
			level = AuditLevelWarn
		}
		if pc.MinBodyChars > 0 {
			ensureBody()
			if bodyChars < pc.MinBodyChars {
				issues = append(issues, RouteAuditIssue{
					Path:   path,
					Kind:   AuditKindThinBody,
					Detail: fmt.Sprintf("visible body text has %d chars, want at least %d", bodyChars, pc.MinBodyChars),
					Level:  level,
				})
			}
		}
		if pc.RequiredTexts != nil {
			required := pc.RequiredTexts(props)
			if len(required) > 0 {
				ensureBody()
				for _, want := range required {
					normWant := normalizeAuditText(want)
					if normWant == "" {
						continue
					}
					if !strings.Contains(bodyNorm, normWant) {
						issues = append(issues, RouteAuditIssue{
							Path:   path,
							Kind:   AuditKindMissingRequiredText,
							Detail: fmt.Sprintf("visible body is missing required text %q", strings.TrimSpace(want)),
							Level:  level,
						})
					}
				}
			}
		}
	}
	return issues
}

func normalizeAuditText(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}

// visibleBodyText extracts the rendered visible body text from a document.
// It parses the document into a DOM and walks only <body>, skipping <head>,
// <script> (JSON-LD and the __PLOYKIT_PROPS__ data block included), <style>,
// <noscript>, <template>, <title>, elements with the hidden attribute, and
// elements hidden via inline display:none / visibility:hidden. Tags are
// stripped, entities decoded by the parser, and whitespace collapsed.
func visibleBodyText(doc []byte) string {
	root, err := xhtml.Parse(bytes.NewReader(doc))
	if err != nil {
		return ""
	}
	body := findAuditBody(root)
	if body == nil {
		return ""
	}
	var b strings.Builder
	var walk func(*xhtml.Node)
	walk = func(n *xhtml.Node) {
		switch n.Type {
		case xhtml.TextNode:
			if s := strings.TrimSpace(n.Data); s != "" {
				b.WriteString(s)
				b.WriteByte(' ')
			}
			return
		case xhtml.ElementNode:
			if auditInvisibleTags[strings.ToLower(n.Data)] || auditHiddenElement(n) {
				return
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(body)
	return strings.Join(strings.Fields(b.String()), " ")
}

var auditInvisibleTags = map[string]bool{
	"head":     true,
	"title":    true,
	"script":   true,
	"style":    true,
	"noscript": true,
	"template": true,
}

func findAuditBody(n *xhtml.Node) *xhtml.Node {
	if n.Type == xhtml.ElementNode && strings.EqualFold(n.Data, "body") {
		return n
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if body := findAuditBody(c); body != nil {
			return body
		}
	}
	return nil
}

func auditHiddenElement(n *xhtml.Node) bool {
	style := ""
	for _, a := range n.Attr {
		switch strings.ToLower(a.Key) {
		case "hidden":
			return true
		case "style":
			style = strings.ToLower(a.Val)
		}
	}
	style = strings.ReplaceAll(style, " ", "")
	return strings.Contains(style, "display:none") || strings.Contains(style, "visibility:hidden")
}

func auditPageDocument(path string, doc []byte) ([]RouteAuditIssue, auditPageSignals) {
	var issues []RouteAuditIssue
	add := func(kind, detail string) {
		issues = append(issues, RouteAuditIssue{Path: path, Kind: kind, Detail: detail})
	}

	seo := AuditSEO(doc)
	if strings.TrimSpace(seo.Title) == "" {
		add(AuditKindMissingTitle, "document has no <title>")
	}
	if strings.TrimSpace(seo.Description) == "" {
		add(AuditKindMissingDescription, `document has no meta[name="description"]`)
	}
	if strings.TrimSpace(seo.Canonical) == "" {
		add(AuditKindMissingCanonical, `document has no link[rel="canonical"]`)
	}
	if seo.CanonicalCount > 1 {
		add(AuditKindDuplicateCanonical, fmt.Sprintf("%d link[rel=canonical] elements", seo.CanonicalCount))
	}

	count, invalid := auditJSONLDBlocks(doc)
	for _, detail := range invalid {
		add(AuditKindInvalidJSONLD, detail)
	}
	if count > 1 {
		add(AuditKindDuplicateJSONLD, fmt.Sprintf("%d JSON-LD blocks (at most one expected)", count))
	}

	var ogTitle, ogImage bool
	var noindexContent string
	for _, tag := range auditMetaRE.FindAll(doc, -1) {
		attrs := auditAttrs(tag)
		name := strings.ToLower(strings.TrimSpace(attrs["name"]))
		prop := strings.ToLower(strings.TrimSpace(attrs["property"]))
		content := strings.TrimSpace(html.UnescapeString(attrs["content"]))
		if content == "" {
			continue
		}
		if name == "og:title" || prop == "og:title" {
			ogTitle = true
		}
		if name == "og:image" || prop == "og:image" {
			ogImage = true
		}
		if name == "robots" && robotsContainsNoindex(content) {
			noindexContent = content
		}
	}
	if !ogTitle {
		add(AuditKindMissingOGTitle, `document has no meta[property="og:title"] with content`)
	}
	if !ogImage {
		add(AuditKindMissingOGImage, `document has no meta[property="og:image"] with content`)
	}
	if noindexContent != "" {
		add(AuditKindNoindex, fmt.Sprintf("meta robots %q contains noindex", noindexContent))
	}

	return issues, auditPageSignals{
		title:       strings.TrimSpace(seo.Title),
		description: strings.TrimSpace(seo.Description),
	}
}

var auditScriptRE = regexp.MustCompile(`(?is)<script\b([^>]*)>(.*?)</script>`)

// auditJSONLDBlocks returns the number of JSON-LD script blocks in doc and one
// detail string per block whose body is not valid JSON. Bodies are raw text
// (the renderer escapes `<` as \u003c, which stays valid JSON).
func auditJSONLDBlocks(doc []byte) (count int, invalid []string) {
	for _, m := range auditScriptRE.FindAllSubmatch(doc, -1) {
		attrs := auditAttrs(m[1])
		if !strings.EqualFold(strings.TrimSpace(attrs["type"]), jsonLdType) {
			continue
		}
		count++
		body := strings.TrimSpace(string(m[2]))
		if json.Valid([]byte(body)) {
			continue
		}
		snippet := strings.Join(strings.Fields(body), " ")
		if len(snippet) > 80 {
			snippet = snippet[:80] + "..."
		}
		invalid = append(invalid, fmt.Sprintf("block %d is not valid JSON: %s", count, snippet))
	}
	return count, invalid
}

func robotsContainsNoindex(content string) bool {
	for _, tok := range strings.FieldsFunc(strings.ToLower(content), func(r rune) bool {
		switch r {
		case ',', ' ', '\t', '\n', '\r':
			return true
		}
		return false
	}) {
		if tok == "noindex" {
			return true
		}
	}
	return false
}

// auditDuplicateIssues turns a value -> page paths map into one issue per
// affected path when a value is shared by more than one page.
func auditDuplicateIssues(kind, label string, groups map[string][]string) []RouteAuditIssue {
	if len(groups) == 0 {
		return nil
	}
	values := make([]string, 0, len(groups))
	for v := range groups {
		values = append(values, v)
	}
	sort.Strings(values)
	var issues []RouteAuditIssue
	for _, v := range values {
		paths := append([]string(nil), groups[v]...)
		sort.Strings(paths)
		uniq := paths[:0]
		for _, p := range paths {
			if len(uniq) == 0 || uniq[len(uniq)-1] != p {
				uniq = append(uniq, p)
			}
		}
		if len(uniq) < 2 {
			continue
		}
		for _, p := range uniq {
			others := make([]string, 0, len(uniq)-1)
			for _, q := range uniq {
				if q != p {
					others = append(others, q)
				}
			}
			issues = append(issues, RouteAuditIssue{
				Path:   p,
				Kind:   kind,
				Detail: fmt.Sprintf("%s %q shared with %s", label, v, strings.Join(others, ", ")),
			})
		}
	}
	return issues
}
