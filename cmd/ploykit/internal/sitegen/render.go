package sitegen

import (
	"fmt"
	"go/format"
	"html"
	"io/fs"
	"strconv"
	"strings"
	"unicode"
)

// Generated file paths owned by answers (re-rendered on every generation /
// upgrade; local edits are drift and backed up to .ploykit-local).
const (
	PathSiteYAML    = "site.yaml"
	PathSiteGo      = "internal/site/site.go"
	PathSiteConfig  = "web/src/lib/site-config.ts"
	PathRoutesTable = "web/src/routes-table.tsx"
	PathWebIndex    = "web/index.html"
	PathLlmsTxt     = "web/public/llms.txt"
)

// AnswersFiles lists the files owned by answers. site.yaml is the input; the
// other files are rendered from it. llms.txt is optional: it is rendered when
// site.yaml enables integrations.llms_txt.
var AnswersFiles = []string{PathSiteYAML, PathSiteGo, PathSiteConfig, PathRoutesTable, PathWebIndex, PathLlmsTxt}

// RenderGenerated renders the answers-owned generated files from site.yaml
// answers. templateFS supplies the routes-table.tsx base around the generated
// collection block (so template edits outside the block flow through).
func RenderGenerated(a Answers, templateFS fs.FS) (map[string][]byte, error) {
	norm, err := NormalizeAnswers(a)
	if err != nil {
		return nil, err
	}
	siteGo, err := RenderSiteGo(norm)
	if err != nil {
		return nil, err
	}
	routesBase, err := fs.ReadFile(templateFS, PathRoutesTable)
	if err != nil {
		return nil, fmt.Errorf("template %s: %w", PathRoutesTable, err)
	}
	routes, err := RenderRoutesTable(routesBase, norm)
	if err != nil {
		return nil, err
	}
	indexBase, err := fs.ReadFile(templateFS, PathWebIndex)
	if err != nil {
		return nil, fmt.Errorf("template %s: %w", PathWebIndex, err)
	}
	index, err := RenderIndexHTML(indexBase, norm)
	if err != nil {
		return nil, err
	}
	out := map[string][]byte{
		PathSiteGo:      siteGo,
		PathSiteConfig:  RenderSiteConfig(norm),
		PathRoutesTable: routes,
		PathWebIndex:    index,
	}
	if norm.Integrations.LlmsTxt {
		out[PathLlmsTxt] = RenderLlmsTxt(norm)
	}
	return out, nil
}

// RenderLlmsTxt renders web/public/llms.txt from the site.yaml answers only:
// site name/description plus the declared page and collection links. It is a
// static, deterministic llmstxt.org-style index — no dynamic or private data.
func RenderLlmsTxt(a Answers) []byte {
	name := llmsSingleLine(a.Name)
	desc := llmsSingleLine(a.Description)
	if desc == "" {
		desc = fmt.Sprintf("%s — practical guides, comparisons and tools at %s.", name, llmsSingleLine(a.Domain))
	}
	origin := "https://" + strings.TrimSpace(a.Domain)
	var sb strings.Builder
	sb.WriteString("# " + name + "\n\n")
	sb.WriteString("> " + desc + "\n\n")
	if len(a.Pages) > 0 {
		sb.WriteString("## Pages\n\n")
		for _, page := range a.Pages {
			label, note := llmsPageMeta(page)
			sb.WriteString("- [" + label + "](" + origin + PagePath(page) + ")")
			if note != "" {
				sb.WriteString(": " + note)
			}
			sb.WriteString("\n")
		}
		sb.WriteString("\n")
	}
	sb.WriteString("## Collections\n\n")
	for _, c := range a.Collections {
		label := CollectionLabel(c.Key)
		sb.WriteString("- [" + label + "](" + origin + c.Base + "): " + label + " collection")
		if len(c.Templates) > 0 {
			sb.WriteString(" (templates: " + strings.Join(c.Templates, ", ") + ")")
		}
		sb.WriteString("\n")
	}
	return []byte(sb.String())
}

// PagePath maps a site.yaml `pages` entry to its public route path (home ->
// root, other names -> /<name>).
func PagePath(page string) string {
	p := strings.TrimSpace(page)
	if p == "" || strings.EqualFold(p, "home") || p == "/" {
		return "/"
	}
	if strings.HasPrefix(p, "/") {
		return p
	}
	return "/" + p
}

func llmsPageMeta(page string) (label, note string) {
	p := strings.TrimSpace(page)
	switch strings.ToLower(p) {
	case "home":
		return "Home", "Start page with site overview"
	case "tool":
		return "Tool", "Interactive browser-based tool"
	case "pricing":
		return "Pricing", "Plans and pricing"
	case "about":
		return "About", "About the site and contact details"
	case "docs":
		return "Docs", "Editor and developer quick start"
	}
	label = CollectionLabel(p)
	return label, "Key page"
}

func llmsSingleLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// RenderIndexHTML rewrites the template shell's placeholder title and language
// to the generated site answers. The shell is answers-owned so an upgrade
// refreshes the browser-tab title (admin CSR routes otherwise keep the
// template placeholder) and keeps SPA-shell routes on the declared language.
func RenderIndexHTML(base []byte, a Answers) ([]byte, error) {
	const titlePlaceholder = "<title>MySite</title>"
	const langPlaceholder = `<html lang="en">`
	src := string(base)
	if !strings.Contains(src, titlePlaceholder) {
		return nil, fmt.Errorf("%s: missing %s placeholder", PathWebIndex, titlePlaceholder)
	}
	if !strings.Contains(src, langPlaceholder) {
		return nil, fmt.Errorf("%s: missing %s placeholder", PathWebIndex, langPlaceholder)
	}
	title := "<title>" + html.EscapeString(a.Name) + "</title>"
	lang := `<html lang="` + html.EscapeString(a.Lang) + `">`
	out := strings.Replace(src, titlePlaceholder, title, 1)
	out = strings.Replace(out, langPlaceholder, lang, 1)
	return []byte(out), nil
}

// RenderSiteGo renders internal/site/site.go. The output is gofmt'd so it is
// byte-identical to the template's checked-in generated file for the default
// site.yaml.
func RenderSiteGo(a Answers) ([]byte, error) {
	var sb strings.Builder
	sb.WriteString("// Code generated from site.yaml by ploykit. DO NOT EDIT.\n")
	sb.WriteString("//\n")
	sb.WriteString("// This file is the compiled site declaration: the runtime never parses yaml\n")
	sb.WriteString("// (one source of truth). Edit ../../site.yaml and run `ploykit site render`\n")
	sb.WriteString("// (or `ploykit site upgrade` when the template version changes); local\n")
	sb.WriteString("// edits to this file are detected by the hash check and backed up to\n")
	sb.WriteString("// site.go.ploykit-local.\n")
	sb.WriteString("package site\n\n")
	sb.WriteString("import (\n")
	sb.WriteString("\t\"github.com/haozing/ploykit/app\"\n")
	sb.WriteString("\t\"github.com/haozing/ploykit/content\"\n")
	sb.WriteString(")\n\n")
	sb.WriteString("// CollectionTemplates mirrors site.yaml collections[].templates. It is kept\n")
	sb.WriteString("// for content-template tooling (Phase 5); the runtime collection declaration\n")
	sb.WriteString("// below is the authoritative route/loader input.\n")
	sb.WriteString("var CollectionTemplates = map[string][]string{\n")
	for _, c := range a.Collections {
		sb.WriteString("\t" + strconv.Quote(c.Key) + ": {")
		for i, tpl := range c.Templates {
			if i > 0 {
				sb.WriteString(", ")
			}
			sb.WriteString(strconv.Quote(tpl))
		}
		sb.WriteString("},\n")
	}
	sb.WriteString("}\n\n")
	sb.WriteString("// Config returns the site declaration rendered from site.yaml.\n")
	sb.WriteString("//\n")
	sb.WriteString("// MultiLang is true: the /lang/:lang/... route family is registered for every\n")
	sb.WriteString("// collection alongside the default-language routes (the generator can derive\n")
	sb.WriteString("// this from site.yaml in a later schema revision).\n")
	sb.WriteString("func Config() app.SiteConfig {\n")
	sb.WriteString("\treturn app.SiteConfig{\n")
	sb.WriteString("\t\tName: " + strconv.Quote(a.Name) + ",\n")
	sb.WriteString("\t\tDomain: " + strconv.Quote(a.Domain) + ",\n")
	sb.WriteString("\t\tLang: " + strconv.Quote(a.Lang) + ",\n")
	sb.WriteString("\t\tDefaultLang: " + strconv.Quote(a.DefaultLang) + ",\n")
	sb.WriteString("\t\tMultiLang: true,\n")
	sb.WriteString("\t\tCollections: []content.Collection{\n")
	for _, c := range a.Collections {
		sb.WriteString("\t\t\t{\n")
		sb.WriteString("\t\t\t\tKey: " + strconv.Quote(c.Key) + ",\n")
		sb.WriteString("\t\t\t\tBasePath: " + strconv.Quote(c.Base) + ",\n")
		sb.WriteString("\t\t\t\tPageSize: " + strconv.Itoa(c.PageSize) + ",\n")
		sb.WriteString("\t\t\t\tTags: " + strconv.FormatBool(c.Tags) + ",\n")
		sb.WriteString("\t\t\t},\n")
	}
	sb.WriteString("\t\t},\n")
	sb.WriteString("\t\tIntegrations: app.Integrations{\n")
	sb.WriteString("\t\t\tGA4: " + strconv.Quote(a.Integrations.GA4) + ",\n")
	sb.WriteString("\t\t\tIndexNow: " + strconv.FormatBool(a.Integrations.IndexNow) + ",\n")
	sb.WriteString("\t\t\tGSCVerification: " + strconv.Quote(a.Integrations.GSCVerification) + ",\n")
	sb.WriteString("\t\t},\n")
	sb.WriteString("\t}\n")
	sb.WriteString("}\n")

	out, err := format.Source([]byte(sb.String()))
	if err != nil {
		return nil, fmt.Errorf("format generated %s: %w", PathSiteGo, err)
	}
	return out, nil
}

// RenderSiteConfig renders web/src/lib/site-config.ts.
func RenderSiteConfig(a Answers) []byte {
	var sb strings.Builder
	sb.WriteString("// Code generated from site.yaml by ploykit. DO NOT EDIT.\n")
	sb.WriteString("// Site-owned presentation constants live in pages/ and theme.css; the\n")
	sb.WriteString("// generator rewrites this file when site.yaml answers change.\n\n")
	sb.WriteString("export const SITE_NAME = " + jsSingleQuote(a.Name) + "\n")
	sb.WriteString("export const SITE_DOMAIN = " + jsSingleQuote(a.Domain) + "\n")
	sb.WriteString("export const SITE_LANG = " + jsSingleQuote(a.Lang) + "\n")
	sb.WriteString("export const SITE_DEFAULT_LANG = " + jsSingleQuote(a.DefaultLang) + "\n")
	sb.WriteString("export const OG_LOCALE = " + jsSingleQuote(OGLocale(a.DefaultLang)) + "\n\n")
	sb.WriteString("/** Collections rendered into the public routes (mirrors internal/site/site.go). */\n")
	sb.WriteString("export const SITE_COLLECTIONS = [\n")
	for _, c := range a.Collections {
		sb.WriteString("  { key: " + jsSingleQuote(c.Key) +
			", base: " + jsSingleQuote(c.Base) +
			", pageSize: " + strconv.Itoa(c.PageSize) +
			", tags: " + strconv.FormatBool(c.Tags) +
			", label: " + jsSingleQuote(CollectionLabel(c.Key)) + " },\n")
	}
	sb.WriteString("] as const\n")
	return []byte(sb.String())
}

// RenderRoutesTable replaces only the generated collection block between the
// BEGIN/END markers in base, preserving the surrounding route table and the
// template's header comments inside the block.
func RenderRoutesTable(base []byte, a Answers) ([]byte, error) {
	lines := strings.SplitAfter(string(base), "\n")
	begin, end := -1, -1
	for i, line := range lines {
		if strings.Contains(line, "// BEGIN generated from site.yaml (collections)") {
			if begin != -1 {
				return nil, fmt.Errorf("%s: multiple BEGIN markers", PathRoutesTable)
			}
			begin = i
		}
		if strings.Contains(line, "// END generated from site.yaml (collections)") {
			if end != -1 {
				return nil, fmt.Errorf("%s: multiple END markers", PathRoutesTable)
			}
			end = i
		}
	}
	if begin == -1 || end == -1 || end <= begin {
		return nil, fmt.Errorf("%s: missing generated block markers (BEGIN/END generated from site.yaml (collections))", PathRoutesTable)
	}
	beginLine := lines[begin]
	indent := beginLine[:len(beginLine)-len(strings.TrimLeft(beginLine, " \t"))]

	var out strings.Builder
	out.WriteString(strings.Join(lines[:begin+1], ""))
	// Preserve the template's header comments (and any blank lines) directly
	// after BEGIN, up to the first route line.
	for i := begin + 1; i < end; i++ {
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == "" || strings.HasPrefix(trimmed, "//") {
			out.WriteString(lines[i])
			continue
		}
		break
	}
	for _, c := range a.Collections {
		type route struct{ pattern, component string }
		basePath := strings.TrimSuffix(c.Base, "/")
		routes := []route{
			{basePath, "SiteContentIndex"},
			{basePath + "/page/:n", "SiteContentIndexPaged"},
			{basePath + "/:slug", "SiteContentEntry"},
			{basePath + "/tag/:tag", "SiteContentTag"},
			{basePath + "/lang/:lang", "SiteContentIndexLang"},
			{basePath + "/lang/:lang/page/:n", "SiteContentIndexLangPaged"},
			{basePath + "/lang/:lang/:slug", "SiteContentEntryLang"},
			{basePath + "/lang/:lang/tag/:tag", "SiteContentTagLang"},
		}
		for _, r := range routes {
			out.WriteString(indent + jsSingleQuote(r.pattern) + ": { component: " + r.component + ", render: 'static' },\n")
		}
	}
	out.WriteString(strings.Join(lines[end:], ""))
	return []byte(out.String()), nil
}

func jsSingleQuote(s string) string {
	var b strings.Builder
	b.WriteByte('\'')
	for _, r := range s {
		switch r {
		case '\\':
			b.WriteString(`\\`)
		case '\'':
			b.WriteString(`\'`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if r < 0x20 {
				b.WriteString(fmt.Sprintf(`\u%04x`, r))
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('\'')
	return b.String()
}

// CollectionLabel turns a collection key into a display label ("guides" ->
// "Guides", "buy-guides" -> "Buy Guides").
func CollectionLabel(key string) string {
	repl := strings.NewReplacer("-", " ", "_", " ")
	fields := strings.Fields(repl.Replace(key))
	for i, f := range fields {
		runes := []rune(f)
		if len(runes) > 0 {
			runes[0] = unicode.ToUpper(runes[0])
			fields[i] = string(runes)
		}
	}
	if len(fields) == 0 {
		return key
	}
	return strings.Join(fields, " ")
}

var defaultOGRegions = map[string]string{
	"en": "US",
	"zh": "CN",
	"ja": "JP",
	"ko": "KR",
	"de": "DE",
	"fr": "FR",
	"es": "ES",
	"pt": "BR",
	"it": "IT",
	"ru": "RU",
	"nl": "NL",
	"sv": "SE",
	"pl": "PL",
	"tr": "TR",
	"vi": "VN",
	"id": "ID",
	"th": "TH",
	"ar": "SA",
	"he": "IL",
	"hi": "IN",
	"cs": "CZ",
	"da": "DK",
	"fi": "FI",
	"nb": "NO",
	"no": "NO",
	"el": "GR",
	"hu": "HU",
	"ro": "RO",
	"uk": "UA",
}

// OGLocale maps a language tag to an Open Graph locale ("en" -> "en_US",
// "zh-CN" -> "zh_CN").
func OGLocale(lang string) string {
	normalized := normalizeLang(lang)
	if normalized == "" {
		return "en_US"
	}
	parts := strings.Split(normalized, "-")
	base := strings.ToLower(parts[0])
	if len(parts) >= 2 {
		return base + "_" + strings.ToUpper(parts[1])
	}
	if region, ok := defaultOGRegions[base]; ok {
		return base + "_" + region
	}
	return base + "_" + strings.ToUpper(base)
}
