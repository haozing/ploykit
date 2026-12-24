package snapshot

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestExtractStandardPage(t *testing.T) {
	html := `<!doctype html>
<html><head>
<title>  Bead &amp; Size Guide  </title>
<meta name="description" content="Find the right bead size.">
<meta name="keywords" content="Beads, Jewelry, beads">
<link rel="canonical" href="https://beadsize.com/guides/bead-size">
</head><body>
<h1>Welcome to <span>Bead Size</span></h1>
<script>var secret = "script text";</script>
<style>.x { color: red; }</style>
<p>How to choose the right bead size for your bracelet.</p>
<h1>Second heading</h1>
</body></html>`
	ex := Extract([]byte(html))
	if ex.Title != "Bead & Size Guide" {
		t.Fatalf("title = %q", ex.Title)
	}
	if ex.Description != "Find the right bead size." {
		t.Fatalf("description = %q", ex.Description)
	}
	if ex.H1 != "Welcome to Bead Size" {
		t.Fatalf("h1 = %q", ex.H1)
	}
	if ex.CanonicalURL != "https://beadsize.com/guides/bead-size" {
		t.Fatalf("canonical = %q", ex.CanonicalURL)
	}
	wantKeys := []string{"beads", "jewelry"}
	if len(ex.Keywords) != len(wantKeys) || ex.Keywords[0] != wantKeys[0] || ex.Keywords[1] != wantKeys[1] {
		t.Fatalf("keywords = %v, want %v", ex.Keywords, wantKeys)
	}
	if !strings.Contains(ex.TextSnippet, "How to choose the right bead size") {
		t.Fatalf("snippet = %q", ex.TextSnippet)
	}
	if strings.Contains(ex.TextSnippet, "script text") || strings.Contains(ex.TextSnippet, "color: red") {
		t.Fatalf("snippet leaked script/style content: %q", ex.TextSnippet)
	}
	if !strings.Contains(ex.TextSnippet, "Second heading") {
		t.Fatalf("snippet should include body headings: %q", ex.TextSnippet)
	}
}

func TestExtractEdgeCases(t *testing.T) {
	cases := []struct {
		name string
		html string
		want Extracted
	}{
		{
			name: "og description fallback",
			html: `<html><head><meta property="og:description" content="OG desc"></head></html>`,
			want: Extracted{Description: "OG desc"},
		},
		{
			name: "reversed attribute order",
			html: `<html><head><meta content="Desc A" name="description"></head></html>`,
			want: Extracted{Description: "Desc A"},
		},
		{
			name: "single quoted attributes",
			html: `<html><head><meta name='description' content='Single quoted desc'></head></html>`,
			want: Extracted{Description: "Single quoted desc"},
		},
		{
			name: "unquoted attributes",
			html: `<html><head><meta name=description content=PlainDesc></head></html>`,
			want: Extracted{Description: "PlainDesc"},
		},
		{
			name: "no title or h1",
			html: `<html><body><p>just text</p></body></html>`,
			want: Extracted{TextSnippet: "just text"},
		},
		{
			name: "duplicate meta descriptions keeps first",
			html: `<html><head><meta name="description" content="First"><meta name="description" content="Second"></head></html>`,
			want: Extracted{Description: "First"},
		},
		{
			name: "entities decoded once",
			html: `<html><head><title>A &amp; B</title><meta name="description" content="X &amp; Y"></head></html>`,
			want: Extracted{Title: "A & B", Description: "X & Y"},
		},
		{
			name: "canonical rel with extra tokens",
			html: `<html><head><link rel="alternate canonical" href="/target"></head></html>`,
			want: Extracted{CanonicalURL: "/target"},
		},
		{
			name: "first h1 only",
			html: `<h1>One</h1><h1>Two</h1>`,
			want: Extracted{H1: "One", TextSnippet: "One Two"},
		},
		{
			name: "blank title",
			html: `<html><head><title>   </title></head></html>`,
			want: Extracted{},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Extract([]byte(tc.html))
			if got.Title != tc.want.Title || got.Description != tc.want.Description || got.H1 != tc.want.H1 || got.CanonicalURL != tc.want.CanonicalURL {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
			if tc.want.TextSnippet != "" && got.TextSnippet != tc.want.TextSnippet {
				t.Fatalf("snippet = %q, want %q", got.TextSnippet, tc.want.TextSnippet)
			}
			if tc.want.TextSnippet == "" && tc.name == "no title or h1" {
				t.Fatalf("unexpected snippet %q", got.TextSnippet)
			}
		})
	}
}

func TestExtractTruncatesSnippet(t *testing.T) {
	body := strings.Repeat("word ", 200)
	ex := Extract([]byte("<html><body><p>" + body + "</p></body></html>"))
	if !strings.HasSuffix(ex.TextSnippet, "...") {
		t.Fatalf("snippet not truncated: %q", ex.TextSnippet)
	}
	if got := utf8.RuneCountInString(ex.TextSnippet); got != snippetRunes+3 {
		t.Fatalf("snippet rune length = %d, want %d", got, snippetRunes+3)
	}
}

func TestExtractIgnoresMarkupInScriptAndComments(t *testing.T) {
	html := `<html><head>
<script>const tpl = "<title>Loading...</title>";</script>
<script>const h = "<h1>Fake H1</h1>";</script>
<title>Bead Size Guide</title>
<!-- <meta name="description" content="Old desc"> -->
<template><h1>Placeholder</h1></template>
<meta name="description" content="Real desc">
<link rel="canonical" href="https://beadsize.com/real">
</head><body><h1>Real H1</h1><p>Real body text</p></body></html>`
	ex := Extract([]byte(html))
	if ex.Title != "Bead Size Guide" {
		t.Fatalf("title = %q, want Bead Size Guide", ex.Title)
	}
	if ex.Description != "Real desc" {
		t.Fatalf("description = %q, want Real desc", ex.Description)
	}
	if ex.H1 != "Real H1" {
		t.Fatalf("h1 = %q, want Real H1", ex.H1)
	}
	if ex.CanonicalURL != "https://beadsize.com/real" {
		t.Fatalf("canonical = %q", ex.CanonicalURL)
	}
	for _, leaked := range []string{"Loading", "Fake H1", "Old desc", "Placeholder"} {
		if strings.Contains(ex.TextSnippet, leaked) {
			t.Fatalf("text snippet leaked %q: %q", leaked, ex.TextSnippet)
		}
	}
	if !strings.Contains(ex.TextSnippet, "Real body text") {
		t.Fatalf("snippet = %q", ex.TextSnippet)
	}
}

func TestExtractMetaContentWithAngleBracket(t *testing.T) {
	html := `<html><head><meta name="description" content="a > b &amp; c"><link rel="canonical" href="https://x.test/p?a=1&b=2"></head></html>`
	ex := Extract([]byte(html))
	if ex.Description != "a > b & c" {
		t.Fatalf("description = %q, want %q", ex.Description, "a > b & c")
	}
	if ex.CanonicalURL != "https://x.test/p?a=1&b=2" {
		t.Fatalf("canonical = %q", ex.CanonicalURL)
	}
}

func TestExtractMalformedHTMLDoesNotPanic(t *testing.T) {
	inputs := []string{"", "<", "<title>unclosed", "<meta name=\"description\" content=\"x\"", "\x00\xff<html>"}
	for _, in := range inputs {
		_ = Extract([]byte(in))
	}
}
