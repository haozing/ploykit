// Package snapshot crawls a site's public sitemap and HTML pages to build the
// content snapshot used by the content-gap opportunity rule. It is read-only
// and polite: bounded concurrency, per-request timeout, a descriptive
// User-Agent and a body size cap.
package snapshot

import (
	"html"
	"regexp"
	"strings"
	"unicode/utf8"
)

var (
	reTitle       = regexp.MustCompile(`(?is)<title\b[^>]*>(.*?)</title\s*>`)
	reH1          = regexp.MustCompile(`(?is)<h1\b[^>]*>(.*?)</h1\s*>`)
	reMeta        = regexp.MustCompile(`(?is)<meta\b(?:[^>"']|"[^"]*"|'[^']*')*>`)
	reLink        = regexp.MustCompile(`(?is)<link\b(?:[^>"']|"[^"]*"|'[^']*')*>`)
	reAttr        = regexp.MustCompile(`(?is)([a-zA-Z_:][-a-zA-Z0-9_:.]*)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s"'=<>` + "`" + `]+))`)
	reTagStrip    = regexp.MustCompile(`(?is)<(?:[^>"']|"[^"]*"|'[^']*')*>`)
	reHTMLComment = regexp.MustCompile(`(?s)<!--.*?-->`)
	reAllSpaces   = regexp.MustCompile(`\s+`)
	reDropTags    = func() []*regexp.Regexp {
		tags := []string{"script", "style", "noscript", "svg", "template"}
		out := make([]*regexp.Regexp, 0, len(tags))
		for _, tag := range tags {
			out = append(out, regexp.MustCompile(`(?is)<`+tag+`\b[^>]*>.*?</`+tag+`\s*>`))
		}
		return out
	}()
)

// Extracted is the subset of an HTML page the factory cares about.
type Extracted struct {
	Title        string
	Description  string
	H1           string
	CanonicalURL string
	Keywords     []string
	TextSnippet  string
}

const snippetRunes = 300

// Extract parses title, meta description, first h1, canonical link, meta
// keywords and a plain-text snippet from an HTML document. It is intentionally
// tolerant of malformed markup and uses stdlib regexes instead of a DOM parser.
// HTML comments and script/style/noscript/svg/template blocks are removed
// before metadata extraction so markup inside them cannot shadow real tags.
func Extract(body []byte) Extracted {
	raw := stripCommentsAndNonContent(string(body))
	var out Extracted

	if m := reTitle.FindStringSubmatch(raw); len(m) > 1 {
		out.Title = cleanText(m[1])
	}
	if m := reH1.FindStringSubmatch(raw); len(m) > 1 {
		out.H1 = cleanText(m[1])
	}
	for _, tag := range reMeta.FindAllString(raw, -1) {
		attrs := parseAttrs(tag)
		name := strings.ToLower(strings.TrimSpace(attrs["name"]))
		prop := strings.ToLower(strings.TrimSpace(attrs["property"]))
		content := cleanText(attrs["content"])
		switch {
		case name == "description" && out.Description == "":
			out.Description = content
		case prop == "og:description" && out.Description == "":
			out.Description = content
		case name == "keywords":
			for _, kw := range strings.Split(html.UnescapeString(attrs["content"]), ",") {
				kw = strings.ToLower(strings.TrimSpace(kw))
				if kw != "" {
					out.Keywords = appendUnique(out.Keywords, kw)
				}
			}
		}
	}
	for _, tag := range reLink.FindAllString(raw, -1) {
		attrs := parseAttrs(tag)
		rel := strings.ToLower(attrs["rel"])
		if rel == "canonical" || strings.Contains(" "+rel+" ", " canonical ") {
			out.CanonicalURL = strings.TrimSpace(html.UnescapeString(attrs["href"]))
			if out.CanonicalURL != "" {
				break
			}
		}
	}

	text := reTagStrip.ReplaceAllString(raw, " ")
	text = collapseSpace(html.UnescapeString(text))
	out.TextSnippet = truncateRunes(text, snippetRunes)
	return out
}

func stripCommentsAndNonContent(raw string) string {
	text := reHTMLComment.ReplaceAllString(raw, " ")
	for _, re := range reDropTags {
		text = re.ReplaceAllString(text, " ")
	}
	return text
}

func parseAttrs(tag string) map[string]string {
	out := make(map[string]string)
	for _, m := range reAttr.FindAllStringSubmatch(tag, -1) {
		name := strings.ToLower(m[1])
		val := m[2]
		if val == "" {
			val = m[3]
		}
		if val == "" {
			val = m[4]
		}
		out[name] = val
	}
	return out
}

func cleanText(s string) string {
	s = reTagStrip.ReplaceAllString(s, " ")
	return collapseSpace(html.UnescapeString(s))
}

func collapseSpace(s string) string {
	return strings.TrimSpace(reAllSpaces.ReplaceAllString(s, " "))
}

func truncateRunes(s string, max int) string {
	if max <= 0 || utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)
	return string(r[:max]) + "..."
}

func appendUnique(list []string, v string) []string {
	for _, x := range list {
		if x == v {
			return list
		}
	}
	return append(list, v)
}
