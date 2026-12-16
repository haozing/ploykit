package content

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseFrontMatter(t *testing.T) {
	body := []byte(`---
title: "How to Choose Bead Sizes"
slug: "how-to-choose-bead-sizes"
excerpt: "A practical guide"
tags: [Guides, "Bead Sizing"]
seo_title: "Bead Sizing"
keywords: "beads, sizing"
description: "Measure the wrist"
cover: "/uploads/blog/assets/cover.jpg"
lang: "en"
translation_key: "bead-sizing"
external_id: "ai-42-en"
redirect_from: ["old-sizing"]
template: "comparison"
data:
  price: 12
  nested:
    b: 2
    a: 1
---

## Heading

Body with a horizontal rule:

---
after
`)
	f, content, err := ParseIngest("text/markdown", body)
	require.NoError(t, err)
	assert.Equal(t, "How to Choose Bead Sizes", f.Title)
	assert.Equal(t, "how-to-choose-bead-sizes", f.Slug)
	assert.Equal(t, []string{"Guides", "Bead Sizing"}, []string(f.Tags))
	assert.Equal(t, "en", f.Lang)
	assert.Equal(t, []string{"old-sizing"}, []string(f.RedirectFrom))
	assert.Equal(t, "comparison", f.Template)
	assert.Equal(t, map[string]any{"price": 12, "nested": map[string]any{"a": 1, "b": 2}}, f.Data)
	assert.Contains(t, content, "## Heading")
	assert.Contains(t, content, "\n---\nafter")
}

func TestParseFrontMatterToleratesCRLFAndBOM(t *testing.T) {
	body := []byte("\xEF\xBB\xBF---\r\ntitle: T\r\ntags: a, b\r\n---\r\n\r\nBody")
	f, content, err := ParseIngest("", body)
	require.NoError(t, err)
	assert.Equal(t, "T", f.Title)
	assert.Equal(t, []string{"a", "b"}, []string(f.Tags))
	assert.Equal(t, "Body", content)
}

func TestParseFrontMatterErrors(t *testing.T) {
	cases := []struct {
		name string
		in   string
	}{
		{"missing opener", "title: T\n---\nBody"},
		{"missing closer", "---\ntitle: T\nBody"},
		{"invalid yaml", "---\ntitle: [unclosed\n---\nBody"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, _, err := ParseIngest("text/markdown", []byte(c.in))
			require.Error(t, err)
		})
	}
}

// The collection always comes from the request path; a collection key in the
// front matter is ignored (Front has no such field).
func TestParseFrontMatterCollectionIsIgnored(t *testing.T) {
	body := []byte("---\ntitle: T\nslug: t\ncollection: evil\n---\n\nBody")
	f, content, err := ParseIngest("text/markdown", body)
	require.NoError(t, err)
	assert.Equal(t, "T", f.Title)
	assert.Equal(t, "Body", content)
}

func TestParseJSONIngest(t *testing.T) {
	f, content, err := ParseIngest("application/json", []byte(`{
		"front": {"title":"T","slug":"t","tags":"a, b","template":"item","data":{"k":1}},
		"content":"# H\n"
	}`))
	require.NoError(t, err)
	assert.Equal(t, "T", f.Title)
	assert.Equal(t, []string{"a", "b"}, []string(f.Tags))
	assert.Equal(t, "item", f.Template)
	assert.Equal(t, map[string]any{"k": float64(1)}, f.Data)
	assert.Equal(t, "# H\n", content)
}

func TestSlugify(t *testing.T) {
	assert.Equal(t, "hello-renderx", Slugify("Hello, RenderX!"))
	assert.Equal(t, "a-b-c", Slugify("  A  B..C  "))
	assert.Equal(t, "quickjs", Slugify("单二进制里的 QuickJS"))
	assert.Equal(t, "", Slugify("中文标题"))
}

func TestNormalizeTags(t *testing.T) {
	got, err := NormalizeTags([]string{"Guides", "Bead Sizing", "guides", "#SEO"})
	require.NoError(t, err)
	assert.Equal(t, []string{"guides", "bead-sizing", "seo"}, got)

	_, err = NormalizeTags([]string{"中文标签"})
	require.Error(t, err)

	_, err = NormalizeTags([]string{"a", "b", "c", "d", "e", "f", "g", "h", "i"})
	require.Error(t, err)
}

func TestValidateFront(t *testing.T) {
	f := Front{
		Title:        "  Title  ",
		Slug:         "current",
		Tags:         StringList{"Guides", "bead sizing"},
		Lang:         "en",
		Cover:        "/uploads/blog/assets/x.jpg",
		RedirectFrom: StringList{"old", "old", "current"},
	}
	require.NoError(t, ValidateFront(&f, DefaultLang))
	assert.Equal(t, "Title", f.Title)
	assert.Equal(t, "current", f.Slug)
	assert.Equal(t, []string{"guides", "bead-sizing"}, []string(f.Tags))
	assert.Equal(t, []string{"old"}, []string(f.RedirectFrom))
	assert.Equal(t, "en", f.Lang)
	assert.Equal(t, DefaultTemplate, f.Template, "template defaults to article")
	assert.Empty(t, f.Data)
}

func TestValidateFrontDefaultsAndErrors(t *testing.T) {
	f := Front{Title: "Hello!"}
	require.NoError(t, ValidateFront(&f, ""))
	assert.Equal(t, "hello", f.Slug)
	assert.Equal(t, DefaultLang, f.Lang)

	_, err := NormalizeTags([]string{"ok"})
	require.NoError(t, err)

	bad := Front{Title: "Title", Slug: "Not_Slug"}
	require.Error(t, ValidateFront(&bad, DefaultLang))

	bad = Front{Title: "中文标题"}
	require.Error(t, ValidateFront(&bad, DefaultLang))

	bad = Front{Title: "T", Cover: "javascript:alert(1)"}
	require.Error(t, ValidateFront(&bad, DefaultLang))

	bad = Front{Title: "T", BodyFormat: "rtf"}
	require.Error(t, ValidateFront(&bad, DefaultLang))

	bad = Front{Title: "T", Template: "Bad Template"}
	require.Error(t, ValidateFront(&bad, DefaultLang))

	longTemplate := Front{Title: "T", Template: strings.Repeat("a", MaxTemplateRunes+1)}
	require.Error(t, ValidateFront(&longTemplate, DefaultLang))

	badData := Front{Title: "T", Data: map[string]any{"fn": func() {}}}
	err = ValidateFront(&badData, DefaultLang)
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "func", "validation errors must not leak Go type names")
}

func TestCanonicalHashStable(t *testing.T) {
	a := Front{Title: "T", Slug: "t", Lang: "en", Tags: StringList{"b", "a"}, RedirectFrom: StringList{"z", "y"}}
	b := Front{Title: "T", Slug: "t", Lang: "en", Tags: StringList{"a", "b"}, RedirectFrom: StringList{"y", "z"}}
	assert.Equal(t, CanonicalHash(a, "body"), CanonicalHash(b, "body"))
	assert.NotEqual(t, CanonicalHash(a, "body"), CanonicalHash(a, "body2"))
	// Hashing must not reorder the caller's slices.
	assert.Equal(t, StringList{"b", "a"}, a.Tags)
	assert.Equal(t, StringList{"z", "y"}, a.RedirectFrom)
}

func TestCanonicalHashTreatsNilAsEmpty(t *testing.T) {
	absent := Front{Title: "T", Slug: "t", Lang: "en"}
	explicit := Front{Title: "T", Slug: "t", Lang: "en", Tags: StringList{}, RedirectFrom: StringList{}}
	// json encodes nil as null and []string{} as []; an absent list and an
	// explicit [] must still be one delivery, or a no-op re-send looks changed.
	assert.Equal(t, CanonicalHash(absent, "body"), CanonicalHash(explicit, "body"))

	withNilData := Front{Title: "T", Slug: "t", Lang: "en"}
	withEmptyData := Front{Title: "T", Slug: "t", Lang: "en", Data: map[string]any{}}
	assert.Equal(t, CanonicalHash(withNilData, "body"), CanonicalHash(withEmptyData, "body"))
}

func TestCanonicalHashIncludesDataAndTemplate(t *testing.T) {
	base := Front{Title: "T", Slug: "t", Lang: "en", Tags: StringList{"a"}, Template: "article",
		Data: map[string]any{"a": 1, "nested": map[string]any{"x": "y", "z": 2}}}
	h0 := CanonicalHash(base, "body")

	// Only-data change must change the hash (an idempotent ingest that ignores
	// data would leave the page stale).
	dataChanged := base
	dataChanged.Data = map[string]any{"a": 2, "nested": map[string]any{"x": "y", "z": 2}}
	assert.NotEqual(t, h0, CanonicalHash(dataChanged, "body"))

	// Only-template change must change the hash.
	templateChanged := base
	templateChanged.Template = "comparison"
	assert.NotEqual(t, h0, CanonicalHash(templateChanged, "body"))

	// Default/empty template hashes like the explicit default.
	emptyTemplate := base
	emptyTemplate.Template = ""
	explicitDefault := base
	explicitDefault.Template = DefaultTemplate
	assert.Equal(t, CanonicalHash(emptyTemplate, "body"), CanonicalHash(explicitDefault, "body"))

	// Key order inside data (including nested maps) must not change the hash.
	keyOrderA := Front{Title: "T", Slug: "t", Lang: "en", Template: "article",
		Data: map[string]any{"b": 2, "a": 1, "nested": map[string]any{"z": 2, "x": "y"}}}
	keyOrderB := Front{Title: "T", Slug: "t", Lang: "en", Template: "article",
		Data: map[string]any{"a": 1, "b": 2, "nested": map[string]any{"x": "y", "z": 2}}}
	assert.Equal(t, CanonicalHash(keyOrderA, "body"), CanonicalHash(keyOrderB, "body"))
}

func TestLangNormalizationAndLimits(t *testing.T) {
	assert.Equal(t, "zh-CN", NormalizeLang("zh-cn"))
	assert.Equal(t, "zh-CN", NormalizeLang(" zh_CN "))
	assert.Equal(t, "en", NormalizeLang("EN"))
	assert.False(t, ValidateLang("zh-cn"), "a non-normalized tag is not valid at the boundary")
	assert.True(t, ValidateLang("zh-CN"))

	f := Front{Title: "T", Slug: "ok", Lang: "zh-cn"}
	require.NoError(t, ValidateFront(&f, DefaultLang))
	assert.Equal(t, "zh-CN", f.Lang, "ValidateFront canonicalizes rather than rejecting")

	for _, slug := range []string{"page", "tag", "lang"} {
		bad := Front{Title: "T", Slug: slug, Lang: "en"}
		require.Error(t, ValidateFront(&bad, DefaultLang), slug)
	}

	cover := Front{Title: "T", Slug: "cover-http", Cover: "http://example.com/a.png", Lang: "en"}
	require.Error(t, ValidateFront(&cover, DefaultLang), "http images are blocked by the CSP")
	cover.Cover = "https://example.com/a.png"
	require.NoError(t, ValidateFront(&cover, DefaultLang))

	tooMany := Front{Title: "T", Slug: "many-redirects", Lang: "en"}
	for i := 0; i <= MaxRedirects; i++ {
		tooMany.RedirectFrom = append(tooMany.RedirectFrom, fmt.Sprintf("old-%d", i))
	}
	require.Error(t, ValidateFront(&tooMany, DefaultLang))

	reservedRedirect := Front{Title: "T", Slug: "ok-slug", RedirectFrom: []string{"page"}, Lang: "en"}
	require.Error(t, ValidateFront(&reservedRedirect, DefaultLang))

	long := Front{Title: "T", Slug: strings.Repeat("a", MaxSlugRunes+1), Lang: "en"}
	require.Error(t, ValidateFront(&long, DefaultLang))
	long.Slug = strings.Repeat("a", MaxSlugRunes)
	require.NoError(t, ValidateFront(&long, DefaultLang))
}

func TestRenderBudgetRejectsOversizedHTML(t *testing.T) {
	// Direct guard test: ValidateContent rejects such a body earlier on the
	// real path, and with a 64KB source cap no Markdown expansion reaches
	// 448KB today. The check stays as the last line of defence before the
	// renderx props budget (512KB) is exceeded.
	body := strings.Repeat("<p>x</p>", (MaxRenderedHTMLBytes/8)+16)
	err := CheckRenderBudget(body, "html")
	require.ErrorIs(t, err, ErrContentTooLarge)
}

func TestValidateEntryInput(t *testing.T) {
	in := EntryInput{
		Title:          "  Entry  ",
		Slug:           "entry-slug",
		Excerpt:        "  excerpt ",
		Content:        "## body",
		Tags:           []string{"Guides"},
		Lang:           "en",
		Template:       " comparison ",
		Data:           map[string]any{"a": 1},
		RedirectFrom:   []string{"old"},
		TranslationKey: " tk ",
	}
	require.NoError(t, ValidateEntryInput(&in, DefaultLang))
	assert.Equal(t, "Entry", in.Title)
	assert.Equal(t, "excerpt", in.Excerpt)
	assert.Equal(t, []string{"guides"}, in.Tags)
	assert.Equal(t, "markdown", in.BodyFormat)
	assert.Equal(t, "comparison", in.Template)
	assert.Equal(t, "tk", in.TranslationKey)
	assert.Equal(t, []string{"old"}, in.RedirectFrom)
	assert.Equal(t, map[string]any{"a": 1}, in.Data)
}
