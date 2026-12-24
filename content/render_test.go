package content

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRenderMarkdown(t *testing.T) {
	html, err := RenderHTML("## Title\n\n- a\n- b\n\n| h | h |\n|---|---|\n| 1 | 2 |\n\n`code`\n\n[link](https://example.com) ![alt](/uploads/blog/assets/x.jpg)", "markdown")
	require.NoError(t, err)
	for _, want := range []string{"<h2>Title</h2>", "<ul>", "<table>", "<code>code</code>", `<a href="https://example.com">link</a>`, `<img src="/uploads/blog/assets/x.jpg" alt="alt">`} {
		assert.Contains(t, html, want)
	}
}

func TestRenderHTMLSanitizesXSS(t *testing.T) {
	cases := []struct {
		name string
		in   string
		bad  []string
	}{
		{
			name: "script tag",
			in:   `<script>alert(1)</script><p>ok</p>`,
			bad:  []string{"<script", "alert(1)"},
		},
		{
			name: "img onerror",
			in:   `<img src="x" onerror="alert(1)">`,
			bad:  []string{"onerror", "alert(1)"},
		},
		{
			name: "javascript href",
			in:   `<a href="javascript:alert(1)">x</a>`,
			bad:  []string{"javascript:", "alert(1)"},
		},
		{
			name: "data href",
			in:   `<a href="data:text/html;base64,PHNjcmlwdD4=">x</a>`,
			bad:  []string{"data:", "text/html"},
		},
		{
			name: "svg onload",
			in:   `<svg onload="alert(1)"></svg>`,
			bad:  []string{"<svg", "onload", "alert(1)"},
		},
		{
			name: "iframe",
			in:   `<iframe src="https://evil.test"></iframe>`,
			bad:  []string{"<iframe", "evil.test"},
		},
		{
			name: "svg foreignObject img onerror",
			in:   `<svg><foreignObject><img src="x" onerror="alert(1)"></foreignObject></svg>`,
			bad:  []string{"<svg", "<foreignObject", "onerror", "alert(1)"},
		},
		{
			name: "math mtext img onerror",
			in:   `<math><mtext><img src="x" onerror="alert(1)"></mtext></math>`,
			bad:  []string{"<math", "<mtext", "onerror", "alert(1)"},
		},
		{
			name: "uppercase attribute names",
			in:   `<IMG SRC="x" ONERROR="alert(1)">`,
			bad:  []string{"ONERROR", "onerror", "alert(1)"},
		},
		{
			name: "duplicate href keeps only safe value",
			in:   `<a href="https://example.com" href="javascript:alert(1)">x</a>`,
			bad:  []string{"javascript:", "alert(1)"},
		},
		{
			name: "entity and tab obfuscated javascript scheme",
			in:   `<a href="java&#9;script:alert(1)">x</a><a href="java&#x0A;script:alert(1)">y</a><a href="JaVaScRiPt:alert(1)">z</a>`,
			bad:  []string{"javascript:", "JaVaScRiPt:", "alert(1)"},
		},
		{
			name: "noscript raw text payload",
			in:   `<noscript><p title="</noscript><img src=x onerror=alert(1)>">ok</p></noscript>`,
			bad:  []string{"onerror", "alert(1)", "<noscript"},
		},
		{
			name: "vbscript scheme",
			in:   `<a href="vbscript:msgbox(1)">x</a>`,
			bad:  []string{"vbscript", "msgbox"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			html, err := SanitizeHTML(c.in)
			require.NoError(t, err)
			for _, b := range c.bad {
				assert.NotContains(t, html, b)
			}
		})
	}
}

func TestRenderMarkdownRawHTMLEscaped(t *testing.T) {
	html, err := RenderHTML("<script>alert(1)</script>", "markdown")
	require.NoError(t, err)
	assert.NotContains(t, html, "<script")
	// goldmark drops raw HTML blocks rather than escaping them; either shape
	// is safe, the assertion that matters is that no script element survives.
	assert.NotContains(t, html, "alert(1)")
}

func TestRenderMarkdownJavascriptLink(t *testing.T) {
	html, err := RenderHTML("[x](javascript:alert(1))", "markdown")
	require.NoError(t, err)
	assert.NotContains(t, html, "javascript:")
	assert.Contains(t, html, "<a>x</a>")
}

func TestRenderHTMLImages(t *testing.T) {
	html, err := RenderHTML(`![x](data:image/png;base64,AAAA)`, "markdown")
	require.NoError(t, err)
	assert.NotContains(t, html, "<img")

	html, err = SanitizeHTML(`<img src="data:image/png;base64,AAAA">`)
	require.NoError(t, err)
	assert.NotContains(t, html, "<img")
}

func TestRenderHTMLLinkRel(t *testing.T) {
	html, err := SanitizeHTML(`<a href="https://example.com" target="_blank">x</a>`)
	require.NoError(t, err)
	assert.Contains(t, html, `rel="noopener noreferrer"`)
}

func TestRenderHTMLUnwrapsUnknownTags(t *testing.T) {
	html, err := SanitizeHTML(`<div class="x"><p>hello</p></div>`)
	require.NoError(t, err)
	assert.NotContains(t, html, "<div")
	assert.Contains(t, html, "<p>hello</p>")
}

func TestRenderHTMLMaxDepth(t *testing.T) {
	deep := strings.Repeat("<div>", maxDepth+5) + "x" + strings.Repeat("</div>", maxDepth+5)
	_, err := SanitizeHTML(deep)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "nesting")

	// Exactly at the ceiling is still accepted.
	ok := strings.Repeat("<div>", maxDepth) + "x" + strings.Repeat("</div>", maxDepth)
	_, err = SanitizeHTML(ok)
	require.NoError(t, err)
}

func TestRenderHTMLSafeURLBoundaries(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
		bad  string
	}{
		{"protocol relative link allowed", `<a href="//cdn.example.com/x">x</a>`, `href="//cdn.example.com/x"`, ""},
		{"mailto link allowed", `<a href="mailto:hi@example.com">x</a>`, `href="mailto:hi@example.com"`, ""},
		{"mailto image rejected", `<img src="mailto:hi@example.com">`, "", "<img"},
		{"ftp link rejected", `<a href="ftp://example.com/x">x</a>`, "", "ftp://"},
		{"protocol relative image allowed", `<img src="//cdn.example.com/i.png" alt="i">`, `src="//cdn.example.com/i.png"`, ""},
		{"empty link href allowed no-op", `<a href="">x</a>`, `<a>x</a>`, ""},
		{"empty image src dropped", `<img src="">`, "", "<img"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			html, err := SanitizeHTML(tc.in)
			require.NoError(t, err)
			if tc.want != "" {
				assert.Contains(t, html, tc.want)
			}
			if tc.bad != "" {
				assert.NotContains(t, html, tc.bad)
			}
		})
	}
}

func TestRenderHTMLInvalidFormat(t *testing.T) {
	_, err := RenderHTML("x", "rtf")
	require.Error(t, err)
}

func TestRenderHTMLEmpty(t *testing.T) {
	html, err := RenderHTML("", "markdown")
	require.NoError(t, err)
	assert.Equal(t, "", strings.TrimSpace(html))
}
