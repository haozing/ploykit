import { describe, expect, it } from 'vitest'
import {
  absoluteURL,
  alternatesFromPayload,
  asBasePath,
  asCount,
  asData,
  asFaqs,
  asKeyFacts,
  asLanguages,
  asLang,
  asLastVerified,
  asPage,
  asTag,
  asTemplate,
  asTotalPages,
  breadcrumbsFromPayload,
  cardsFromPayload,
  collectionLabel,
  detailFromPayload,
  entriesFromPayload,
  entryExtrasFromData,
  entryFromPayload,
  formatContentDate,
  neighborFromPayload,
  ogLocale,
  relatedFromPayload,
} from '../content-props'

describe('entry card normalizers', () => {
  it('drops rows without slug/title and keeps valid tags/dates', () => {
    expect(
      entriesFromPayload([
        {
          slug: 'a',
          title: 'A',
          excerpt: 'e',
          cover_url: '/c.jpg',
          tags: ['x', 1, ''],
          lang: 'zh-CN',
          published_at: '2026-12-06T00:00:00Z',
        },
        { slug: '', title: 'bad' },
        { slug: 'b' },
        null,
        'nope',
      ]),
    ).toEqual([
      {
        slug: 'a',
        title: 'A',
        excerpt: 'e',
        cover_url: '/c.jpg',
        tags: ['x'],
        lang: 'zh-CN',
        published_at: '2026-12-06T00:00:00Z',
      },
    ])
  })

  it('returns [] for non-array input and has a cards alias', () => {
    expect(entriesFromPayload(undefined)).toEqual([])
    expect(cardsFromPayload('nope')).toEqual([])
  })
})

describe('entry detail normalizer', () => {
  it('normalizes the public DetailJSON contract', () => {
    const entry = entryFromPayload({
      collection: 'guides',
      slug: 'a',
      title: 'A',
      excerpt: 'e',
      cover_url: '/uploads/x.jpg',
      tags: ['x'],
      lang: 'en',
      published_at: '2026-12-06T00:00:00Z',
      updated_at: '2026-12-07T00:00:00Z',
      content_html: '<p>hi</p>',
      seo_title: 'S',
      keywords: 'k',
      description: 'd',
      template: 'comparison',
      data: { k: 'v' },
    })
    expect(entry).toMatchObject({
      collection: 'guides',
      slug: 'a',
      content_html: '<p>hi</p>',
      seo_title: 'S',
      keywords: 'k',
      description: 'd',
      template: 'comparison',
      data: { k: 'v' },
      updated_at: '2026-12-07T00:00:00Z',
    })
    expect(detailFromPayload(entry)).toEqual(entry)
    expect(entryFromPayload({ title: 'no slug' })).toBeNull()
  })

  it('coerces non-object data to {} and keeps missing optional strings empty', () => {
    const entry = entryFromPayload({
      slug: 'a',
      title: 'A',
      data: ['not', 'an', 'object'],
    })
    expect(entry?.data).toEqual({})
    expect(entry?.content_html).toBe('')
    expect(entry?.template).toBe('')
    expect(entry?.published_at).toBeNull()
  })
})

describe('alternates normalizer', () => {
  it('filters malformed alternates', () => {
    expect(
      alternatesFromPayload([
        { lang: 'en', url: '/blog/lang/en/a' },
        { lang: '', url: '/x' },
        { lang: 'fr', url: '' },
        null,
      ]),
    ).toEqual([{ lang: 'en', url: '/blog/lang/en/a' }])
  })
})

describe('internal link normalizers', () => {
  it('filters breadcrumbs and neighbor cards', () => {
    expect(
      breadcrumbsFromPayload([
        { name: 'Home', url: '/' },
        { name: 'Guides', url: '/guides' },
        { name: '', url: '/bad' },
        { name: 'No URL', url: '' },
        null,
        'nope',
      ]),
    ).toEqual([
      { name: 'Home', url: '/' },
      { name: 'Guides', url: '/guides' },
    ])
    expect(breadcrumbsFromPayload(undefined)).toEqual([])
    expect(neighborFromPayload({ slug: 'older', title: 'Older' })).toMatchObject({
      slug: 'older',
      title: 'Older',
      tags: [],
      published_at: null,
    })
    expect(neighborFromPayload(null)).toBeNull()
    expect(neighborFromPayload({ slug: 'no-title' })).toBeNull()
    expect(relatedFromPayload([{ slug: 'r', title: 'R' }])).toHaveLength(1)
    expect(relatedFromPayload(undefined)).toEqual([])
  })
})

describe('scalar prop normalizers', () => {
  it('falls back for wrong types and clamps pages/counts', () => {
    expect(asLang('en')).toBe('en')
    expect(asLang('')).toBe('zh-CN')
    expect(asLang(undefined, 'en')).toBe('en')
    expect(asPage(2)).toBe(2)
    expect(asPage(2.9)).toBe(2)
    expect(asPage(0)).toBe(1)
    expect(asPage('2')).toBe(1)
    expect(asTotalPages(0)).toBe(1)
    expect(asTotalPages(undefined, 3)).toBe(3)
    expect(asCount(0)).toBe(0)
    expect(asCount(-1, 4)).toBe(4)
    expect(asCount('2')).toBe(0)
    expect(asTag('guides')).toBe('guides')
    expect(asTag(null)).toBe('')
  })

  it('normalizes language lists and dedupes', () => {
    expect(asLanguages(['zh-CN', 'en', 'en', '', 1])).toEqual(['zh-CN', 'en'])
    expect(asLanguages(undefined)).toEqual(['zh-CN'])
    expect(asLanguages([], 'en')).toEqual(['en'])
  })

  it('resolveBasePath prefers the prop and falls back to /<collection>', () => {
    expect(asBasePath('/guides/', 'guides')).toBe('/guides')
    expect(asBasePath(undefined, 'guides')).toBe('/guides')
    expect(asBasePath('', undefined)).toBe('')
    expect(asBasePath(42, 'notes')).toBe('/notes')
  })

  it('normalizes template/data and derives a human collection label', () => {
    expect(asTemplate(' comparison ')).toBe('comparison')
    expect(asTemplate('')).toBe('article')
    expect(asTemplate(undefined)).toBe('article')
    expect(asData({ a: 1 })).toEqual({ a: 1 })
    expect(asData([1])).toEqual({})
    expect(asData(null)).toEqual({})
    expect(collectionLabel('blog')).toBe('Blog')
    expect(collectionLabel('product_guides')).toBe('Product Guides')
    expect(collectionLabel('')).toBe('Content')
  })
})

describe('entry extras normalizers', () => {
  it('normalizes faqs and drops incomplete entries', () => {
    expect(
      asFaqs([
        { question: ' Why? ', answer: ' Because. ' },
        { question: '', answer: 'orphan' },
        { question: 'no answer' },
        null,
        'nope',
      ]),
    ).toEqual([{ question: 'Why?', answer: 'Because.' }])
    expect(asFaqs(undefined)).toEqual([])
  })

  it('normalizes key facts from strings and objects', () => {
    expect(
      asKeyFacts([
        'Works in the browser',
        { label: ' Starting price ', value: ' $9/month ' },
        { text: 'Plain value' },
        { name: 'Named', value: 12 },
        { label: 'missing value' },
        null,
        ['nested'],
      ]),
    ).toEqual([
      { label: '', value: 'Works in the browser' },
      { label: 'Starting price', value: '$9/month' },
      { label: '', value: 'Plain value' },
      { label: 'Named', value: '12' },
    ])
    expect(asKeyFacts('not-an-array')).toEqual([])
  })

  it('validates last_verified dates and reads data extras together', () => {
    expect(asLastVerified('2026-12-01')).toBe('2026-12-01')
    expect(asLastVerified(' 2026-12-01T08:30:00Z ')).toBe('2026-12-01T08:30:00Z')
    expect(asLastVerified('not-a-date')).toBeNull()
    expect(asLastVerified(20261201)).toBeNull()
    expect(
      entryExtrasFromData({
        faqs: [{ question: 'Q', answer: 'A' }],
        key_facts: ['Fact'],
        last_verified: '2026-12-01',
      }),
    ).toEqual({
      faqs: [{ question: 'Q', answer: 'A' }],
      keyFacts: [{ label: '', value: 'Fact' }],
      lastVerified: '2026-12-01',
    })
    expect(entryExtrasFromData(null)).toEqual({ faqs: [], keyFacts: [], lastVerified: null })
  })
})

describe('formatting helpers', () => {
  it('is deterministic UTC YYYY-MM-DD', () => {
    expect(formatContentDate('2026-12-06T23:30:00Z')).toBe('2026-12-06')
    expect(formatContentDate(null)).toBe('')
    expect(formatContentDate('not-a-date')).toBe('')
  })

  it('prefixes only relative URLs', () => {
    expect(absoluteURL('/a', 'https://example.com')).toBe('https://example.com/a')
    expect(absoluteURL('/a', 'https://example.com/')).toBe('https://example.com/a')
    expect(absoluteURL('https://cdn.test/a', 'https://example.com')).toBe('https://cdn.test/a')
    expect(absoluteURL('/a', '')).toBe('/a')
    expect(absoluteURL('', 'https://example.com')).toBe('')
  })

  it('maps common og locales', () => {
    expect(ogLocale('zh-CN')).toBe('zh_CN')
    expect(ogLocale('en')).toBe('en_US')
    expect(ogLocale('pt-BR')).toBe('pt_BR')
  })
})
