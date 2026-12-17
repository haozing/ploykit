package sitegen

import (
	"bytes"
	"io/fs"
	"strings"
	"testing"

	"github.com/haozing/ploykit/templates"
)

func TestRenderGeneratedMatchesTemplateDefault(t *testing.T) {
	siteFS := templates.SiteFS()
	siteYAML, err := fs.ReadFile(siteFS, PathSiteYAML)
	if err != nil {
		t.Fatal(err)
	}
	answers, err := ParseAnswers(siteYAML)
	if err != nil {
		t.Fatalf("ParseAnswers: %v", err)
	}
	rendered, err := RenderGenerated(answers, siteFS)
	if err != nil {
		t.Fatalf("RenderGenerated: %v", err)
	}
	for _, p := range []string{PathSiteGo, PathSiteConfig, PathRoutesTable, PathWebIndex} {
		want, err := fs.ReadFile(siteFS, p)
		if err != nil {
			t.Fatalf("read template %s: %v", p, err)
		}
		if got := rendered[p]; !bytes.Equal(got, want) {
			t.Errorf("%s differs from template source", p)
			diffLines(t, string(want), string(got))
		}
	}
}

func TestRenderGeneratedCustomAnswers(t *testing.T) {
	siteFS := templates.SiteFS()
	base, err := fs.ReadFile(siteFS, PathRoutesTable)
	if err != nil {
		t.Fatal(err)
	}
	a := Answers{
		Name:        "Bead Size",
		Domain:      "beadsize.com",
		Lang:        "zh-CN",
		DefaultLang: "",
		Theme:       "default",
		Collections: []Collection{
			{Key: "guides", Base: "/guides/", PageSize: 0, Tags: true, Templates: []string{"article", "comparison"}},
			{Key: "buy-guides", Base: "/buy", PageSize: 8, Tags: false, Templates: []string{"article"}},
		},
		Integrations: Integrations{GA4: "G-ABC123", IndexNow: true, GSCVerification: "verify-token"},
		Pages:        []string{"home", "about"},
	}
	norm, err := NormalizeAnswers(a)
	if err != nil {
		t.Fatal(err)
	}
	if norm.DefaultLang != "zh-CN" || norm.Collections[0].Base != "/guides" || norm.Collections[0].PageSize != 12 {
		t.Fatalf("normalize: %+v", norm)
	}
	indexBase, err := fs.ReadFile(siteFS, PathWebIndex)
	if err != nil {
		t.Fatal(err)
	}
	indexHTML, err := RenderIndexHTML(indexBase, norm)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(indexHTML); !strings.Contains(got, "<title>Bead Size</title>") {
		t.Errorf("rendered index.html missing site-name title:\n%s", got)
	}
	if got := string(indexHTML); !strings.Contains(got, `<html lang="zh-CN">`) {
		t.Errorf("rendered index.html missing site language:\n%s", got)
	}
	siteGo, err := RenderSiteGo(norm)
	if err != nil {
		t.Fatal(err)
	}
	gs := string(siteGo)
	for _, want := range []string{
		`Name:        "Bead Size"`,
		`DefaultLang: "zh-CN"`,
		`Key:      "guides"`,
		`Key:      "buy-guides"`,
		`BasePath: "/buy"`,
		`PageSize: 8`,
		`Tags:     false`,
		`GA4:             "G-ABC123"`,
		`GSCVerification: "verify-token"`,
		`"buy-guides": {"article"}`,
	} {
		if !strings.Contains(gs, want) {
			t.Errorf("site.go missing %q\n%s", want, gs)
		}
	}
	cfg := string(RenderSiteConfig(norm))
	for _, want := range []string{
		"export const SITE_NAME = 'Bead Size'",
		"export const SITE_LANG = 'zh-CN'",
		"export const SITE_DEFAULT_LANG = 'zh-CN'",
		"export const OG_LOCALE = 'zh_CN'",
		"{ key: 'buy-guides', base: '/buy', pageSize: 8, tags: false, label: 'Buy Guides' },",
	} {
		if !strings.Contains(cfg, want) {
			t.Errorf("site-config.ts missing %q\n%s", want, cfg)
		}
	}
	routes, err := RenderRoutesTable(base, norm)
	if err != nil {
		t.Fatal(err)
	}
	rs := string(routes)
	if !strings.Contains(rs, `'/buy/lang/:lang/tag/:tag': { component: SiteContentTagLang, render: 'static' },`) {
		t.Errorf("routes-table missing buy-guides lang tag route")
	}
	if strings.Count(rs, "component: SiteContentIndex,") != 2 {
		t.Errorf("expected 2 collection index routes, got %d", strings.Count(rs, "component: SiteContentIndex,"))
	}
	if !bytes.Contains(routes, []byte("'/guides/tag/:tag': { component: SiteContentTag, render: 'static' },")) {
		t.Errorf("guides tag route missing")
	}
}

func TestOGLocale(t *testing.T) {
	cases := map[string]string{"en": "en_US", "en-US": "en_US", "zh": "zh_CN", "zh-CN": "zh_CN", "ja": "ja_JP", "fr-CA": "fr_CA"}
	for in, want := range cases {
		if got := OGLocale(in); got != want {
			t.Errorf("OGLocale(%q)=%q want %q", in, got, want)
		}
	}
}

func TestRenderRoutesTableMissingMarkers(t *testing.T) {
	a, _ := ParseAnswers([]byte("name: X\ndomain: x.com\nlang: en\ncollections:\n  - key: guides\n"))
	if _, err := RenderRoutesTable([]byte("no markers here\n"), a); err == nil {
		t.Fatal("expected missing marker error")
	}
}

func diffLines(t *testing.T, want, got string) {
	t.Helper()
	wl := strings.Split(want, "\n")
	gl := strings.Split(got, "\n")
	for i := 0; i < len(wl) || i < len(gl); i++ {
		var w, g string
		if i < len(wl) {
			w = wl[i]
		}
		if i < len(gl) {
			g = gl[i]
		}
		if w != g {
			t.Fatalf("line %d:\n want: %q\n  got: %q", i+1, w, g)
		}
	}
}
