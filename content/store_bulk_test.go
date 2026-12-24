package content

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestBulkSitemapReads exercises the four batched sitemap helper queries
// against a real database: published rows appear, drafts/missing rows do not,
// and translations are grouped in deterministic lang order.
func TestBulkSitemapReads(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	col := testCollection(t, pool)
	svc := NewService(pool, Hooks{})

	create := func(slug, lang string, tags []string, trKey string, publish bool) Entry {
		t.Helper()
		in := EntryInput{
			Title: "Title " + slug, Slug: slug, Excerpt: "excerpt", Content: "## body\n",
			BodyFormat: "markdown", Lang: lang, Tags: tags, TranslationKey: trKey,
		}
		require.NoError(t, ValidateEntryInput(&in, DefaultLang))
		e, err := svc.Create(ctx, col, in, "test")
		require.NoError(t, err)
		if publish {
			e, err = svc.Publish(ctx, col, e.ID)
			require.NoError(t, err)
		}
		return e
	}

	tr := "tk-" + col
	zh := create("hello-zh", "zh-CN", []string{"go", "web"}, tr, true)
	zh2 := create("hello-zh-2", "zh-CN", []string{"go"}, "", true)
	en := create("hello-en", "en", []string{"go"}, tr, true)
	create("hello-fr", "fr", []string{"go"}, tr, false)                     // draft
	create("draft-en", "en", []string{"draft-tag"}, "tk-draft-"+col, false) // draft
	de := create("solo-de", "de", []string{"web", "solo"}, "", true)

	// Empty inputs never query and return empty maps.
	emptyTimes, err := EntriesUpdatedBulk(ctx, pool, col, "en", nil)
	require.NoError(t, err)
	assert.Empty(t, emptyTimes)
	emptyKeys, err := EntriesTranslationKeysBulk(ctx, pool, col, "en", []string{})
	require.NoError(t, err)
	assert.Empty(t, emptyKeys)
	emptyTrs, err := TranslationsBulk(ctx, pool, col, nil)
	require.NoError(t, err)
	assert.Empty(t, emptyTrs)
	emptyTags, err := TagsUpdatedBulk(ctx, pool, col, "en", nil)
	require.NoError(t, err)
	assert.Empty(t, emptyTags)

	// EntriesUpdatedBulk: only published rows in the requested collection/lang.
	enTimes, err := EntriesUpdatedBulk(ctx, pool, col, "en", []string{"hello-en", "draft-en", "missing", "hello-zh"})
	require.NoError(t, err)
	require.Len(t, enTimes, 1)
	assert.True(t, enTimes["hello-en"].Equal(en.UpdatedAt), "got %v want %v", enTimes["hello-en"], en.UpdatedAt)

	zhTimes, err := EntriesUpdatedBulk(ctx, pool, col, "zh-CN", []string{"hello-zh", "hello-zh-2"})
	require.NoError(t, err)
	require.Len(t, zhTimes, 2)
	assert.True(t, zhTimes["hello-zh"].Equal(zh.UpdatedAt))
	assert.True(t, zhTimes["hello-zh-2"].Equal(zh2.UpdatedAt))

	// Draft-only language yields nothing.
	frTimes, err := EntriesUpdatedBulk(ctx, pool, col, "fr", []string{"hello-fr"})
	require.NoError(t, err)
	assert.Empty(t, frTimes)

	// EntriesTranslationKeysBulk: published entries present ("" for ungrouped),
	// drafts absent.
	keys, err := EntriesTranslationKeysBulk(ctx, pool, col, "en", []string{"hello-en", "draft-en", "missing"})
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"hello-en": tr}, keys)

	deKeys, err := EntriesTranslationKeysBulk(ctx, pool, col, "de", []string{"solo-de"})
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"solo-de": ""}, deKeys)

	// TranslationsBulk: published translations only, grouped and lang-ordered.
	trs, err := TranslationsBulk(ctx, pool, col, []string{tr, "tk-draft-" + col, "missing"})
	require.NoError(t, err)
	require.Len(t, trs, 1)
	assert.Equal(t, []Translation{
		{Lang: "en", Slug: "hello-en"},
		{Lang: "zh-CN", Slug: "hello-zh"},
	}, trs[tr], "draft fr must be excluded and languages sorted")

	// TagsUpdatedBulk: tag -> max(updated_at) per language, drafts excluded.
	maxGo := zh.UpdatedAt
	if zh2.UpdatedAt.After(maxGo) {
		maxGo = zh2.UpdatedAt
	}
	zhTags, err := TagsUpdatedBulk(ctx, pool, col, "zh-CN", []string{"go", "web", "missing"})
	require.NoError(t, err)
	require.Len(t, zhTags, 2)
	assert.True(t, zhTags["go"].Equal(maxGo), "go = %v, want %v", zhTags["go"], maxGo)
	assert.True(t, zhTags["web"].Equal(zh.UpdatedAt), "web = %v, want %v", zhTags["web"], zh.UpdatedAt)

	enTags, err := TagsUpdatedBulk(ctx, pool, col, "en", []string{"go", "web", "draft-tag"})
	require.NoError(t, err)
	require.Len(t, enTags, 1, "drafts excluded, other languages excluded")
	assert.True(t, enTags["go"].Equal(en.UpdatedAt))

	deTags, err := TagsUpdatedBulk(ctx, pool, col, "de", []string{"web", "solo"})
	require.NoError(t, err)
	require.Len(t, deTags, 2)
	assert.True(t, deTags["web"].Equal(de.UpdatedAt))
	assert.True(t, deTags["solo"].Equal(de.UpdatedAt))
}
