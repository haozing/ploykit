package fidelity

// Prerender fidelity gate: the SSR bundle must render through the REAL
// renderx QuickJS engine with the product's actual provider stack.
//
// This lane exists because of a real escape (2026-10-19): the TanStack router
// adapter's rawParseSearch used URLSearchParams.forEach, which exists in
// browsers and Node but NOT in the renderx QuickJS prelude shim — every test
// passed, CI was green, `go build` was green, and the example's prerender died
// with "not a function" the moment it ran inside the sandbox. The cold-boot
// lane covers HTTP/registration/provisioning; it never renders SSR pages, so
// the whole SSR bundle class was ungated.
//
// What this test does: build the example's real SSR bundle (same
// BuildSSRBundle call the product uses, same aliases including the TanStack
// isServer alias), boot the real engine pool with the product prelude, ask it
// for routes, and render pages — the home page (the original escape) and the
// generic content pages — asserting non-empty HTML with expected content.
//
// It needs no database: the home page is loader-free (it renders from its
// route table), and the content pages touch the database only through their
// loaders, which this test replaces with hand-written props shaped exactly
// like content's loader output (content/routes.go loadList/loadDetail/loadTag).
// Build-time prerender skips loader pages, so without this lane the content
// pages would first meet the sandbox in production. It runs in any CI
// environment with node_modules.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/haozing/ploykit/platform/renderx"
)

// ssrEngine builds the example's real SSR bundle and boots an engine pool with
// the product prelude — the path the running product takes.
func ssrEngine(t *testing.T) *renderx.EnginePool {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	// example/internal/fidelity -> example
	exampleDir := filepath.Clean(filepath.Join(wd, "..", ".."))
	web := filepath.Join(exampleDir, "web")
	if _, err := os.Stat(filepath.Join(web, "node_modules")); err != nil {
		t.Skip("web/node_modules missing — run npm install at the repo root first")
	}

	aliases := renderx.AppendTanstackAliases(
		renderx.DefaultSSRAliases(web, filepath.Join(exampleDir, "..", "packages")), web)
	bundle, err := renderx.BuildSSRBundle(renderx.BuildOptions{
		EntryPoints:   []string{filepath.Join("src", "entry-server.tsx")},
		AbsWorkingDir: web,
		NodePaths:     []string{filepath.Join(web, "node_modules")},
		Alias:         aliases,
	})
	if err != nil {
		t.Fatalf("SSR bundle build: %v", err)
	}
	t.Logf("ssr bundle %d bytes", len(bundle))

	pool, err := renderx.NewEnginePool(bundle, renderx.PoolOptions{
		Prelude:       renderx.TanstackPrelude(),
		RenderTimeout: 30 * time.Second,
	})
	if err != nil {
		t.Fatalf("engine pool: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func renderPage(t *testing.T, pool *renderx.EnginePool, pageID, location, props string) renderx.RenderResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	res, err := pool.Render(ctx, pageID, location, json.RawMessage(props))
	if err != nil {
		t.Fatalf("render %s (this is the escape class: SSR bundle + sandbox): %v", location, err)
	}
	return res
}

func TestPrerenderProductionFidelity(t *testing.T) {
	pool := ssrEngine(t)

	routes, err := pool.Routes(context.Background())
	if err != nil {
		t.Fatalf("route table: %v", err)
	}
	if len(routes) < 10 {
		t.Fatalf("route table has %d routes, expected the full example app", len(routes))
	}
	byPath := make(map[string]string, len(routes))
	for _, r := range routes {
		byPath[r.Path] = r.PageID
	}
	pageID := func(t *testing.T, path string) string {
		t.Helper()
		id, ok := byPath[path]
		if !ok {
			t.Fatalf("route table has no %q — is the route still registered in routes-table.tsx?", path)
		}
		return id
	}

	// The home page is the exact page that died in the escape: TanStack router
	// creation runs rawParseSearch inside the sandbox at render time.
	t.Run("home", func(t *testing.T) {
		res := renderPage(t, pool, "product", "/", `{}`)
		if len(res.HTML) < 1000 {
			t.Fatalf("home rendered suspiciously little HTML (%d bytes)", len(res.HTML))
		}
		for _, want := range []string{"min-h-screen", "bg-card"} {
			if !strings.Contains(res.HTML, want) {
				t.Errorf("home HTML missing %q — the provider stack did not render", want)
			}
		}
		t.Logf("home render %d bytes", len(res.HTML))
	})

	for _, tc := range contentPageCases() {
		t.Run(tc.name, func(t *testing.T) {
			res := renderPage(t, pool, pageID(t, tc.path), tc.location, tc.props)
			if len(res.HTML) < 200 {
				t.Fatalf("%s rendered suspiciously little HTML (%d bytes)", tc.location, len(res.HTML))
			}
			// React separates adjacent text nodes with <!-- --> ("Page {n} of
			// {total}" renders as "Page <!-- -->1<!-- --> of <!-- -->3").
			html := strings.ReplaceAll(res.HTML, "<!-- -->", "")
			for _, want := range tc.wantHTML {
				if !strings.Contains(html, want) {
					t.Errorf("%s: HTML missing %q", tc.location, want)
				}
			}
			for _, absent := range tc.noHTML {
				if strings.Contains(html, absent) {
					t.Errorf("%s: HTML must not contain %q", tc.location, absent)
				}
			}
			entries, err := renderx.HeadEntries(res.Sink.Directives())
			if err != nil {
				t.Fatalf("%s: head directives: %v", tc.location, err)
			}
			for _, want := range tc.wantHead {
				if !hasHead(entries, want) {
					t.Errorf("%s: head is missing %+v (got %+v)", tc.location, want, entries)
				}
			}
			for _, unwanted := range tc.noHead {
				if hasHead(entries, unwanted) {
					t.Errorf("%s: head must not carry %+v", tc.location, unwanted)
				}
			}
			for _, want := range tc.wantJSONLD {
				body, ok := jsonLdBody(entries)
				if !ok {
					t.Errorf("%s: head is missing an application/ld+json script (got %+v)", tc.location, entries)
					break
				}
				if !strings.Contains(body, want) {
					t.Errorf("%s: JSON-LD missing %q (got %s)", tc.location, want, body)
				}
			}
			if len(tc.wantJSONLD) > 0 {
				if strings.Contains(html, `<script type="application/ld+json"`) {
					t.Errorf("%s: JSON-LD must live in <head> via useJsonLd, not the body", tc.location)
				}
			}
			for _, want := range tc.noJSONLD {
				body, _ := jsonLdBody(entries)
				if strings.Contains(body, want) {
					t.Errorf("%s: JSON-LD must not contain %q (got %s)", tc.location, want, body)
				}
			}
		})
	}
}

// hasHead reports whether entries contain an entry with the same tag, every
// attr of want, and — when want carries one — the same text content.
func hasHead(entries []renderx.HeadEntry, want renderx.HeadEntry) bool {
	for _, e := range entries {
		if e.Tag != want.Tag || (want.Children != "" && e.Children != want.Children) {
			continue
		}
		matched := true
		for k, v := range want.Attrs {
			if e.Attrs[k] != v {
				matched = false
				break
			}
		}
		if matched {
			return true
		}
	}
	return false
}

func jsonLdBody(entries []renderx.HeadEntry) (string, bool) {
	for _, e := range entries {
		if e.Tag == "script" && e.Attrs["type"] == "application/ld+json" {
			return e.Children, true
		}
	}
	return "", false
}

func meta(name, content string) renderx.HeadEntry {
	return renderx.HeadEntry{Tag: "meta", Attrs: map[string]string{"name": name, "content": content}}
}

func prop(name, content string) renderx.HeadEntry {
	return renderx.HeadEntry{Tag: "meta", Attrs: map[string]string{"property": name, "content": content}}
}

func link(attrs map[string]string) renderx.HeadEntry {
	return renderx.HeadEntry{Tag: "link", Attrs: attrs}
}

func title(text string) renderx.HeadEntry {
	return renderx.HeadEntry{Tag: "title", Children: text}
}

// Fixtures mirror content's loader props (content/props.go CardJSON /
// DetailJSON / Alternates / Languages). ASCII only: expected strings are
// matched against React's HTML output byte for byte.
const (
	contentCardA = `{"slug":"hello-renderx","title":"Hello renderx","excerpt":"SSR without the reload",` +
		`"cover_url":"/uploads/content/blog/assets/cover.jpg","tags":["renderx","ssr"],"lang":"zh-CN",` +
		`"published_at":"2026-12-06T23:30:00Z"}`
	contentCardB = `{"slug":"quickjs-inside","title":"QuickJS inside","excerpt":"A sandbox in the loop",` +
		`"cover_url":"","tags":["renderx","quickjs"],"lang":"zh-CN","published_at":"2026-11-01T08:00:00Z"}`
	contentCardEn = `{"slug":"hello-renderx","title":"Hello renderx","excerpt":"e","cover_url":"",` +
		`"tags":["renderx"],"lang":"en","published_at":"2026-12-06T23:30:00Z"}`
	contentDetail = `{"collection":"blog","slug":"hello-renderx","title":"Hello renderx","excerpt":"SSR without the reload",` +
		`"content_html":"<h2>Body</h2><p>Rendered <strong>Markdown</strong>.</p>","seo_title":"Hello renderx - SEO",` +
		`"keywords":"renderx,ssr","description":"meta description","cover_url":"","tags":["renderx"],` +
		`"lang":"zh-CN","template":"article","data":{},"published_at":"2026-12-06T23:30:00Z","updated_at":"2026-12-07T00:00:00Z"}`
	contentAlternates = `[{"lang":"zh-CN","url":"/blog/hello-renderx"},` +
		`{"lang":"en","url":"/blog/lang/en/hello-renderx"}]`
	contentLanguages = `["zh-CN","en"]`
)

type contentPageCase struct {
	name       string
	path       string // route pattern, resolved to its pageId through the route table
	location   string
	props      string
	wantHTML   []string
	noHTML     []string
	wantHead   []renderx.HeadEntry
	noHead     []renderx.HeadEntry
	wantJSONLD []string
	noJSONLD   []string
}

func contentPageCases() []contentPageCase {
	cases := []contentPageCase{
		{
			name: "index", path: "/blog", location: "/blog",
			props: `{"collection":"blog","basePath":"/blog","entries":[` + contentCardA + `,` + contentCardB + `],"page":1,"totalPages":3,"lang":"zh-CN",` +
				`"defaultLang":"zh-CN","siteLang":"zh-CN","siteURL":"https://example.com","languages":` + contentLanguages + `}`,
			wantHTML: []string{
				`<h1 class="mt-3 text-3xl font-bold tracking-tight text-foreground md:text-5xl">Blog</h1>`,
				`href="/blog/hello-renderx"`, `href="/blog/quickjs-inside"`, `href="/blog/tag/renderx"`,
				`Page 1 of 3`, `href="/blog/page/2"`, `href="/blog/lang/en"`,
				`<time dateTime="2026-12-06T23:30:00Z">2026-12-06</time>`,
			},
			noHTML: []string{`Newer`},
			wantHead: []renderx.HeadEntry{
				title("Blog | MyProduct"),
				link(map[string]string{"rel": "canonical", "href": "/blog"}),
				prop("og:locale", "zh_CN"),
			},
		},
		{
			name: "index page 2", path: "/blog/page/:n", location: "/blog/page/2",
			props: `{"collection":"blog","basePath":"/blog","entries":[` + contentCardA + `],"page":2,"totalPages":3,"lang":"zh-CN",` +
				`"defaultLang":"zh-CN","siteURL":"https://example.com","languages":["zh-CN"]}`,
			wantHTML: []string{`Page 2 of 3`, `Newer`, `Older`, `href="/blog/page/3"`},
			// Page 2 links back to the canonical index, never to /blog/page/1.
			noHTML:   []string{`href="/blog/page/1"`},
			wantHead: []renderx.HeadEntry{link(map[string]string{"rel": "canonical", "href": "/blog/page/2"})},
		},
		{
			name: "index, language variant", path: "/blog/lang/:lang", location: "/blog/lang/en",
			props: `{"collection":"blog","basePath":"/blog","entries":[` + contentCardEn + `],"page":1,"totalPages":1,"lang":"en","defaultLang":"zh-CN",` +
				`"siteURL":"https://example.com","languages":` + contentLanguages + `}`,
			wantHTML: []string{
				`href="/blog/lang/en/hello-renderx"`, `href="/blog/lang/en/tag/renderx"`,
				`href="/blog"`, // the language switch back to the default language
			},
			// Every content link on a language-prefixed page stays prefixed.
			noHTML: []string{`href="/blog/hello-renderx"`, `href="/blog/tag/renderx"`},
			wantHead: []renderx.HeadEntry{
				link(map[string]string{"rel": "canonical", "href": "/blog/lang/en"}),
				prop("og:locale", "en_US"),
			},
		},
		{
			name: "detail", path: "/blog/:slug", location: "/blog/hello-renderx",
			props: `{"collection":"blog","basePath":"/blog","entry":` + contentDetail + `,"alternates":` + contentAlternates + `,"lang":"zh-CN",` +
				`"defaultLang":"zh-CN","siteURL":"https://example.com"}`,
			wantHTML: []string{
				`<h1 class="mt-4 text-3xl font-bold leading-[1.15] tracking-tight text-foreground md:text-[2.75rem]">Hello renderx</h1>`,
				// content_html is server-sanitized Markdown; the page injects it as HTML.
				`<h2>Body</h2><p>Rendered <strong>Markdown</strong>.</p>`,
				`href="/blog/tag/renderx"`, `href="/blog/lang/en/hello-renderx"`,
			},
			wantHead: []renderx.HeadEntry{
				title("Hello renderx - SEO"),
				meta("keywords", "renderx,ssr"),
				meta("description", "meta description"),
				prop("og:type", "article"),
				link(map[string]string{"rel": "canonical", "href": "/blog/hello-renderx"}),
				link(map[string]string{"rel": "alternate", "hreflang": "en", "href": "https://example.com/blog/lang/en/hello-renderx"}),
				link(map[string]string{"rel": "alternate", "hreflang": "x-default", "href": "https://example.com/blog/hello-renderx"}),
			},
			wantJSONLD: []string{`"@type":"BlogPosting"`, `"inLanguage":"zh-CN"`, `"@type":"BreadcrumbList"`},
		},
		{
			name: "detail without translations", path: "/blog/:slug", location: "/blog/hello-renderx",
			props:    `{"collection":"blog","basePath":"/blog","entry":` + contentDetail + `,"lang":"zh-CN","defaultLang":"zh-CN"}`,
			wantHTML: []string{`Hello renderx`, `<h2>Body</h2>`},
			// hreflang must be absolute; without a site URL none are emitted.
			noHead: []renderx.HeadEntry{link(map[string]string{"rel": "alternate"})},
		},
		{
			name: "detail, language variant", path: "/blog/lang/:lang/:slug", location: "/blog/lang/en/hello-renderx",
			props: `{"collection":"blog","basePath":"/blog","entry":{"collection":"blog","slug":"hello-renderx","title":"Hello renderx","excerpt":"e",` +
				`"content_html":"<p>Body</p>","tags":["renderx"],"lang":"en","template":"article","data":{},` +
				`"published_at":"2026-12-06T23:30:00Z"},"alternates":` + contentAlternates + `,"lang":"en",` +
				`"defaultLang":"zh-CN","siteURL":"https://example.com"}`,
			wantHTML: []string{
				`<p>Body</p>`, `href="/blog/lang/en/tag/renderx"`, `href="/blog/lang/en"`, `href="/blog/hello-renderx"`,
			},
			wantHead: []renderx.HeadEntry{link(map[string]string{"rel": "canonical", "href": "/blog/lang/en/hello-renderx"})},
		},
		{
			name: "detail escapes JSON-LD", path: "/blog/:slug", location: "/blog/angle-brackets",
			props: `{"collection":"blog","basePath":"/blog","entry":{"collection":"blog","slug":"angle-brackets","title":"A <b>bold</b> claim","excerpt":"e",` +
				`"content_html":"<p>ok</p>","tags":[],"lang":"zh-CN","template":"article","data":{}},"lang":"zh-CN","defaultLang":"zh-CN"}`,
			// "<" is the only character that can close the JSON-LD script body;
			// the heading escapes it as HTML and the head script escapes it for
			// JSON (`\u003c`).
			wantHTML:   []string{`A &lt;b&gt;bold&lt;/b&gt; claim`},
			noHTML:     []string{`<b>bold</b>`},
			wantJSONLD: []string{`A \u003cb>bold\u003c/b> claim`},
			noJSONLD:   []string{`<b>bold</b>`},
		},
		{
			name: "detail without seo text", path: "/blog/:slug", location: "/blog/plain",
			props: `{"collection":"blog","basePath":"/blog","entry":{"collection":"blog","slug":"plain","title":"Plain post","excerpt":"",` +
				`"content_html":"<p>x</p>","tags":[],"lang":"zh-CN","template":"article","data":{},"published_at":null,"updated_at":null},` +
				`"lang":"zh-CN","defaultLang":"zh-CN","siteLang":"zh-CN"}`,
			wantHTML: []string{`Plain post`},
			// Empty values must be emitted, not omitted: meta upserts are
			// sticky, so omitting them inherits the previous article's text.
			wantHead: []renderx.HeadEntry{
				meta("description", ""),
				prop("og:description", ""),
				meta("twitter:description", ""),
				prop("article:published_time", ""),
				prop("article:modified_time", ""),
			},
		},
		{
			name: "tag archive", path: "/blog/tag/:tag", location: "/blog/tag/renderx",
			props: `{"collection":"blog","basePath":"/blog","tag":"renderx","entries":[` + contentCardA + `,` + contentCardB + `],"count":2,"lang":"zh-CN",` +
				`"defaultLang":"zh-CN","siteURL":"https://example.com"}`,
			wantHTML: []string{`Tag: renderx`, `2 posts`, `href="/blog/hello-renderx"`, `href="/blog"`},
			wantHead: []renderx.HeadEntry{
				link(map[string]string{"rel": "canonical", "href": "/blog/tag/renderx"}),
				meta("robots", "index, follow"),
			},
		},
		{
			name: "thin tag archive", path: "/blog/tag/:tag", location: "/blog/tag/quickjs",
			props:    `{"collection":"blog","basePath":"/blog","tag":"quickjs","entries":[` + contentCardB + `],"count":1,"lang":"zh-CN","defaultLang":"zh-CN"}`,
			wantHTML: []string{`1 post`},
			wantHead: []renderx.HeadEntry{meta("robots", "noindex, follow")},
		},
	}

	// Empty props are what a loader failure or a stale props-on-navigation
	// payload delivers: every content page must degrade, never throw.
	empty := []contentPageCase{
		{
			name: "index with empty props", path: "/blog", location: "/blog", props: `{}`,
			wantHTML: []string{`No entries yet`}, noHTML: []string{`NaN`, `undefined`},
		},
		{
			name: "index page 2 with empty props", path: "/blog/page/:n", location: "/blog/page/2", props: `{}`,
			wantHTML: []string{`No entries yet`}, noHTML: []string{`NaN`, `undefined`},
		},
		{
			name: "language index with empty props", path: "/blog/lang/:lang", location: "/blog/lang/en", props: `{}`,
			wantHTML: []string{`No entries yet`}, noHTML: []string{`NaN`, `undefined`},
		},
		{
			name: "detail with empty props", path: "/blog/:slug", location: "/blog/gone", props: `{}`,
			wantHTML: []string{`Not found`, `Back to`},
			// No canonical: og:url must be blanked rather than keep the last entry's.
			wantHead: []renderx.HeadEntry{prop("og:url", "")},
		},
		{
			name: "language detail with empty props", path: "/blog/lang/:lang/:slug", location: "/blog/lang/en/gone", props: `{}`,
			wantHTML: []string{`Not found`},
		},
		{
			name: "tag with empty props", path: "/blog/tag/:tag", location: "/blog/tag/unknown", props: `{}`,
			wantHTML: []string{`No entries with this tag yet.`},
		},
		{
			name: "language tag with empty props", path: "/blog/lang/:lang/tag/:tag", location: "/blog/lang/en/tag/unknown", props: `{}`,
			wantHTML: []string{`No entries with this tag yet.`},
		},
	}
	return append(cases, empty...)
}
