package content

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	stdhtml "html"
	"net/url"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
	xhtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// markdown is safe to reuse across goroutines: goldmark's Markdown value has
// no per-conversion mutable state. Raw HTML stays disabled (the default), so
// Markdown input cannot smuggle a script tag; SanitizeHTML is the second fence
// for body_format=html imports and for anything goldmark does emit.
var markdown = goldmark.New(
	goldmark.WithExtensions(extension.Table, extension.Strikethrough, extension.Linkify),
)

// RenderHTML converts the stored body into sanitized HTML. The public loader
// and the admin preview both call this function, which is what makes "preview
// equals the published entry" structural rather than a convention.
func RenderHTML(content, bodyFormat string) (string, error) {
	switch bodyFormat {
	case "", "markdown":
		var buf bytes.Buffer
		if err := markdown.Convert([]byte(content), &buf); err != nil {
			return "", fmt.Errorf("markdown: %w", err)
		}
		return SanitizeHTML(buf.String())
	case "html":
		return SanitizeHTML(content)
	default:
		return "", fmt.Errorf("unsupported body_format %q", bodyFormat)
	}
}

var allowedTags = map[string]bool{
	"p": true, "h1": true, "h2": true, "h3": true, "h4": true,
	"ul": true, "ol": true, "li": true, "a": true, "img": true,
	"table": true, "thead": true, "tbody": true, "tfoot": true,
	"tr": true, "td": true, "th": true, "pre": true, "code": true,
	"blockquote": true, "strong": true, "em": true, "br": true, "hr": true,
	"figure": true, "figcaption": true, "del": true, "sup": true, "sub": true,
}

var dropTags = map[string]bool{
	"script": true, "style": true, "iframe": true, "object": true,
	"embed": true, "form": true, "input": true, "button": true,
	"textarea": true, "select": true, "option": true, "link": true,
	"meta": true, "base": true, "frame": true, "applet": true,
}

var voidTags = map[string]bool{"img": true, "br": true, "hr": true}

var allowedAttrs = map[string][]string{
	"a":    {"href", "title", "target", "rel"},
	"img":  {"src", "alt", "title", "width", "height", "loading"},
	"td":   {"colspan", "rowspan"},
	"th":   {"colspan", "rowspan"},
	"code": {"class"},
	"pre":  {"class"},
}

const maxDepth = 128

// SanitizeHTML rebuilds the fragment with an allowlist. Unknown tags are
// unwrapped (their children survive), script/style-family tags are dropped
// with their subtree, and every URL-bearing attribute goes through a scheme
// check. Text is always escaped.
func SanitizeHTML(input string) (string, error) {
	body := &xhtml.Node{Type: xhtml.ElementNode, DataAtom: atom.Body, Data: "body"}
	nodes, err := xhtml.ParseFragment(strings.NewReader(input), body)
	if err != nil {
		return "", fmt.Errorf("html parse: %w", err)
	}
	var b strings.Builder
	for _, n := range nodes {
		if err := renderNode(&b, n, 0); err != nil {
			return "", err
		}
	}
	return b.String(), nil
}

func renderNode(b *strings.Builder, n *xhtml.Node, depth int) error {
	if depth > maxDepth {
		return fmt.Errorf("html nesting exceeds %d levels", maxDepth)
	}
	switch n.Type {
	case xhtml.TextNode:
		b.WriteString(stdhtml.EscapeString(n.Data))
		return nil
	case xhtml.ElementNode:
		// continue below
	default:
		return nil // comments/doctype discarded
	}
	tag := strings.ToLower(n.Data)
	if dropTags[tag] {
		return nil
	}
	if !allowedTags[tag] {
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if err := renderNode(b, c, depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	// An img whose src is unsafe renders as a broken image; drop the element.
	if tag == "img" {
		src := attrValue(n, "src")
		if safeURL(src, true) == "" {
			return nil
		}
	}
	b.WriteString("<" + tag)
	for _, a := range n.Attr {
		key := strings.ToLower(a.Key)
		if !contains(allowedAttrs[tag], key) {
			continue
		}
		val := a.Val
		switch key {
		case "href":
			if safeURL(val, false) == "" {
				continue
			}
		case "src":
			if safeURL(val, true) == "" {
				continue
			}
		case "target":
			if val != "_blank" && val != "_self" {
				continue
			}
		case "rel":
			// rel is only emitted by the target=_blank rewrite below.
			continue
		}
		b.WriteString(` ` + key + `="` + stdhtml.EscapeString(val) + `"`)
	}
	if tag == "a" && attrValue(n, "target") == "_blank" {
		// A raw-HTML import can carry target=_blank without rel; the sanitizer
		// owns the safe default.
		b.WriteString(` rel="noopener noreferrer"`)
	}
	b.WriteString(">")
	if voidTags[tag] {
		return nil
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if err := renderNode(b, c, depth+1); err != nil {
			return err
		}
	}
	b.WriteString("</" + tag + ">")
	return nil
}

func attrValue(n *xhtml.Node, key string) string {
	for _, a := range n.Attr {
		if strings.EqualFold(a.Key, key) {
			return a.Val
		}
	}
	return ""
}

func contains(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

// safeURL allows http(s), mailto (links only), protocol-relative, and
// root-relative URLs. Everything else — notably javascript: and data: — is
// rejected. Empty is rejected for images and allowed as a no-op for anchors.
func safeURL(raw string, image bool) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		if image {
			return ""
		}
		return raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	switch u.Scheme {
	case "http", "https":
		return raw
	case "":
		return raw // relative or protocol-relative
	case "mailto":
		if image {
			return ""
		}
		return raw
	default:
		return ""
	}
}

// MaxRenderedHTMLBytes reserves room for JSON escaping and metadata inside
// renderx's 512KB props budget.
const MaxRenderedHTMLBytes = 448 << 10

var (
	ErrContentTooLarge = errors.New("content: rendered HTML exceeds the props budget")
	ErrInvalidContent  = errors.New("content: content cannot be rendered")
)

// CheckRenderBudget verifies the body renders cleanly and the sanitized HTML
// fits inside the renderx props budget. Both the ingest path and the admin
// write path use it so an oversized entry cannot be stored. The metadata half
// of the props budget (`data`) is bounded separately by ValidateFront
// (MaxDataBytes) and jointly by CheckRenderBudgetWithData.
func CheckRenderBudget(content, bodyFormat string) error {
	return CheckRenderBudgetWithData(content, bodyFormat, nil)
}

// CheckRenderBudgetWithData is CheckRenderBudget plus the entry's data object.
// The detail page props carry data twice (inside entry and at the top-level
// shell) alongside related/breadcrumb metadata, so the rendered body plus
// twice the serialized data must still fit MaxRenderedHTMLBytes; without this
// check an entry whose body and data are each valid can still be storable but
// fail to render (renderx ErrPropsTooLarge -> public 500).
func CheckRenderBudgetWithData(content, bodyFormat string, data map[string]any) error {
	html, err := RenderHTML(content, bodyFormat)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidContent, err)
	}
	if len(html) > MaxRenderedHTMLBytes {
		return ErrContentTooLarge
	}
	if len(data) > 0 {
		dataJSON, err := json.Marshal(data)
		if err == nil && len(html)+2*len(dataJSON) > MaxRenderedHTMLBytes {
			return ErrContentTooLarge
		}
	}
	return nil
}
