import { describe, expect, it } from 'vitest'
import {
  absoluteURL,
  alternatesFromPayload,
  detailPath,
  formatBlogDate,
  indexPath,
  ogLocale,
  pagePath,
  postFromPayload,
  summariesFromPayload,
  tagPath,
} from './blog'

describe('blog path helpers', () => {
  it('keeps the default language unprefixed and prefixes the rest', () => {
    expect(detailPath('zh-CN', 'hello', 'zh-CN')).toBe('/blog/hello')
    expect(detailPath('en', 'hello', 'zh-CN')).toBe('/blog/lang/en/hello')
    expect(indexPath('zh-CN', 'zh-CN')).toBe('/blog')
    expect(indexPath('en', 'zh-CN')).toBe('/blog/lang/en')
    expect(pagePath('zh-CN', 2, 'zh-CN')).toBe('/blog/page/2')
    expect(pagePath('en', 2, 'zh-CN')).toBe('/blog/lang/en/page/2')
    expect(tagPath('zh-CN', 'guides', 'zh-CN')).toBe('/blog/tag/guides')
    expect(tagPath('en', 'guides', 'zh-CN')).toBe('/blog/lang/en/tag/guides')
  })
})

describe('formatBlogDate', () => {
  it('is deterministic UTC YYYY-MM-DD', () => {
    expect(formatBlogDate('2026-12-06T23:30:00Z')).toBe('2026-12-06')
    expect(formatBlogDate(null)).toBe('')
    expect(formatBlogDate('not-a-date')).toBe('')
  })
})

describe('payload normalizers', () => {
  it('drops rows without slug/title and keeps tags', () => {
    expect(summariesFromPayload([
      { slug: 'a', title: 'A', tags: ['x', 1, ''], published_at: '2026-12-06T00:00:00Z' },
      { slug: '', title: 'bad' },
      { slug: 'b' },
      null,
    ])).toEqual([
      {
        slug: 'a', title: 'A', excerpt: '', cover_url: '', tags: ['x'],
        lang: '', published_at: '2026-12-06T00:00:00Z',
      },
    ])
  })

  it('normalizes a detail payload', () => {
    const p = postFromPayload({
      slug: 'a', title: 'A', excerpt: 'e', cover_url: '/uploads/x.jpg',
      tags: ['x'], lang: 'en', published_at: '2026-12-06T00:00:00Z',
      content_html: '<p>hi</p>', seo_title: 'S', keywords: 'k', description: 'd',
      updated_at: '2026-12-07T00:00:00Z',
    })
    expect(p?.content_html).toBe('<p>hi</p>')
    expect(p?.lang).toBe('en')
    expect(p?.updated_at).toBe('2026-12-07T00:00:00Z')
    expect(postFromPayload({ title: 'no slug' })).toBeNull()
  })

  it('filters malformed alternates', () => {
    expect(alternatesFromPayload([
      { lang: 'en', url: '/blog/lang/en/a' },
      { lang: '', url: '/x' },
      { lang: 'fr', url: '' },
      null,
    ])).toEqual([{ lang: 'en', url: '/blog/lang/en/a' }])
  })
})

describe('absoluteURL / ogLocale', () => {
  it('prefixes only relative values', () => {
    expect(absoluteURL('/a', 'https://example.com')).toBe('https://example.com/a')
    expect(absoluteURL('https://cdn.test/a', 'https://example.com')).toBe('https://cdn.test/a')
    expect(absoluteURL('/a', '')).toBe('/a')
  })

  it('maps common locales', () => {
    expect(ogLocale('zh-CN')).toBe('zh_CN')
    expect(ogLocale('en')).toBe('en_US')
    expect(ogLocale('pt-BR')).toBe('pt_BR')
  })
})
