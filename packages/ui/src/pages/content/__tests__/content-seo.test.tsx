import { render } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import {
  ContentAlternateLinks,
  ContentPaginationLinks,
  alternatesForLanguages,
  contentBreadcrumbJsonLd,
  contentFaqJsonLd,
  contentJsonLdNodes,
  contentPostingJsonLd,
  useContentHead,
} from '../content-seo'
import type { ContentAlternate } from '../content-props'

afterEach(() => {
  document.head
    .querySelectorAll(
      'meta[name="robots"],meta[name="description"],meta[name="keywords"],meta[property^="og:"],meta[property^="article:"],meta[name^="twitter:"],link[rel="canonical"],link[data-content-seo="alternate"],link[data-content-seo="pagination"],script[type="application/ld+json"]',
    )
    .forEach((el) => el.remove())
  document.documentElement.lang = ''
})

function HeadProbe(props: Parameters<typeof useContentHead>[0]) {
  useContentHead(props)
  return null
}

describe('useContentHead', () => {
  it('restores the explicit site language on unmount', () => {
    document.documentElement.lang = 'en'
    const view = render(
      <HeadProbe
        title="A"
        canonical="/blog/lang/en/a"
        robots="index, follow"
        lang="en"
        siteLang="zh-CN"
      />,
    )
    expect(document.documentElement.lang).toBe('en')
    view.unmount()
    expect(document.documentElement.lang).toBe('zh-CN')
  })

  it('clears sticky optional tags when values are absent', () => {
    const view = render(
      <HeadProbe
        title="Not found"
        canonical=""
        robots="noindex, follow"
        lang="en"
        article
      />,
    )
    expect(document.head.querySelector('meta[name="description"]')).toHaveAttribute('content', '')
    expect(document.head.querySelector('meta[property="og:description"]')).toHaveAttribute('content', '')
    expect(document.head.querySelector('meta[name="twitter:description"]')).toHaveAttribute('content', '')
    expect(document.head.querySelector('meta[property="article:published_time"]')).toHaveAttribute('content', '')
    expect(document.head.querySelector('meta[property="article:modified_time"]')).toHaveAttribute('content', '')
    expect(document.head.querySelector('link[rel="canonical"]')).toBeNull()

    // Navigating to a list page (article=false) removes the article:* tags.
    view.rerender(
      <HeadProbe
        title="Index"
        canonical="/blog"
        robots="index, follow"
        lang="en"
        article={false}
      />,
    )
    expect(document.head.querySelector('meta[property^="article:"]')).toBeNull()
    expect(document.head.querySelector('link[rel="canonical"]')).toHaveAttribute('href', '/blog')
  })

  it('emits parameterized siteName/og fields without a hardcoded product name', () => {
    render(
      <HeadProbe
        title="Post"
        description="Desc"
        canonical="/guides/a"
        robots="index, follow"
        lang="en"
        siteURL="https://example.com"
        siteName="BeadSize"
        ogImage="/uploads/c.jpg"
        keywords="beads, sizing"
        article
        publishedTime="2026-12-06T00:00:00Z"
        modifiedTime="2026-12-07T00:00:00Z"
      />,
    )
    expect(document.head.querySelector('meta[property="og:site_name"]')).toHaveAttribute('content', 'BeadSize')
    expect(document.head.querySelector('meta[property="og:locale"]')).toHaveAttribute('content', 'en_US')
    expect(document.head.querySelector('meta[property="og:type"]')).toHaveAttribute('content', 'article')
    expect(document.head.querySelector('meta[property="og:url"]')).toHaveAttribute(
      'content',
      'https://example.com/guides/a',
    )
    expect(document.head.querySelector('meta[property="og:image"]')).toHaveAttribute(
      'content',
      'https://example.com/uploads/c.jpg',
    )
    expect(document.head.querySelector('meta[name="keywords"]')).toHaveAttribute('content', 'beads, sizing')
    expect(document.head.querySelector('meta[property="article:published_time"]')).toHaveAttribute(
      'content',
      '2026-12-06T00:00:00Z',
    )
    expect(document.head.textContent).not.toContain('MyProduct')
  })
})

describe('JSON-LD helpers', () => {
  it('builds a BlogPosting node with optional fields', () => {
    const node = contentPostingJsonLd({
      headline: 'Hello',
      description: 'Desc',
      url: 'https://example.com/h',
      image: 'https://example.com/i.jpg',
      datePublished: '2026-12-06T00:00:00Z',
      dateModified: '2026-12-07T00:00:00Z',
      lang: 'en',
      siteName: 'BeadSize',
    })
    expect(node).toEqual({
      '@context': 'https://schema.org',
      '@type': 'BlogPosting',
      headline: 'Hello',
      description: 'Desc',
      mainEntityOfPage: { '@type': 'WebPage', '@id': 'https://example.com/h' },
      image: ['https://example.com/i.jpg'],
      datePublished: '2026-12-06T00:00:00Z',
      dateModified: '2026-12-07T00:00:00Z',
      inLanguage: 'en',
      publisher: { '@type': 'Organization', name: 'BeadSize' },
    })
    expect(contentPostingJsonLd({ headline: 'H', lang: 'en' })).toEqual({
      '@context': 'https://schema.org',
      '@type': 'BlogPosting',
      headline: 'H',
      inLanguage: 'en',
    })
  })

  it('builds a BreadcrumbList node', () => {
    expect(
      contentBreadcrumbJsonLd([
        { name: 'Home', url: 'https://example.com/' },
        { name: 'Blog', url: 'https://example.com/blog' },
      ]),
    ).toEqual({
      '@context': 'https://schema.org',
      '@type': 'BreadcrumbList',
      itemListElement: [
        { '@type': 'ListItem', position: 1, name: 'Home', item: 'https://example.com/' },
        { '@type': 'ListItem', position: 2, name: 'Blog', item: 'https://example.com/blog' },
      ],
    })
  })

  it('builds a FAQPage node from visible FAQs without ratings or counts', () => {
    const node = contentFaqJsonLd([
      { question: ' Is it free? ', answer: ' Yes. ' },
      { question: '', answer: 'dropped' },
    ])
    expect(node).toEqual({
      '@context': 'https://schema.org',
      '@type': 'FAQPage',
      mainEntity: [
        {
          '@type': 'Question',
          name: 'Is it free?',
          acceptedAnswer: { '@type': 'Answer', text: 'Yes.' },
        },
      ],
    })
    expect(JSON.stringify(node)).not.toMatch(/aggregateRating|reviewCount|ratingValue|userCount/i)
  })

  it('data.schema overrides matching @type nodes and appends the rest', () => {
    const posting = contentPostingJsonLd({ headline: 'Base', lang: 'en' })
    const crumb = contentBreadcrumbJsonLd([{ name: 'Home', url: '/' }])
    const nodes = contentJsonLdNodes([posting, crumb], {
      schema: [
        { '@type': 'BlogPosting', headline: 'Custom' },
        { '@type': 'FAQPage', mainEntity: [] },
      ],
    })
    expect(nodes).toHaveLength(3)
    expect((nodes[0] as Record<string, unknown>).headline).toBe('Custom')
    expect((nodes[0] as Record<string, unknown>)['@context']).toBe('https://schema.org')
    expect((nodes[1] as Record<string, unknown>)['@type']).toBe('BreadcrumbList')
    expect((nodes[2] as Record<string, unknown>)['@type']).toBe('FAQPage')
    // Single object and absent schema both work.
    expect(contentJsonLdNodes([posting], { schema: { '@type': 'WebSite' } })).toHaveLength(2)
    expect(contentJsonLdNodes([posting], undefined)).toEqual([posting])
  })
})

describe('ContentAlternateLinks', () => {
  const alternates: ContentAlternate[] = [
    { lang: 'zh-CN', url: '/guides/hello' },
    { lang: 'en', url: '/guides/lang/en/hello' },
  ]

  it('emits absolute hreflang links plus x-default through the directive channel', () => {
    const view = render(
      <ContentAlternateLinks alternates={alternates} siteURL="https://example.com" defaultLang="zh-CN" />,
    )
    const links = Array.from(
      document.head.querySelectorAll('link[data-content-seo="alternate"]'),
    )
    expect(links.map((l) => [l.getAttribute('hreflang'), l.getAttribute('href')])).toEqual([
      ['zh-CN', 'https://example.com/guides/hello'],
      ['en', 'https://example.com/guides/lang/en/hello'],
      ['x-default', 'https://example.com/guides/hello'],
    ])
    view.unmount()
    expect(document.head.querySelectorAll('link[data-content-seo="alternate"]')).toHaveLength(0)
  })

  it('omits links without siteURL or alternates', () => {
    render(<ContentAlternateLinks alternates={alternates} siteURL="" defaultLang="zh-CN" />)
    expect(document.head.querySelectorAll('link[data-content-seo="alternate"]')).toHaveLength(0)
    render(<ContentAlternateLinks alternates={[]} siteURL="https://example.com" defaultLang="zh-CN" />)
    expect(document.head.querySelectorAll('link[data-content-seo="alternate"]')).toHaveLength(0)
  })
})

describe('alternatesForLanguages', () => {
  it('builds one alternate per language from a path builder', () => {
    expect(
      alternatesForLanguages(['zh-CN', 'en'], (l) =>
        l === 'zh-CN' ? '/guides' : `/guides/lang/${l}`,
      ),
    ).toEqual([
      { lang: 'zh-CN', url: '/guides' },
      { lang: 'en', url: '/guides/lang/en' },
    ])
    expect(alternatesForLanguages([], () => '/x')).toEqual([])
  })
})

describe('ContentPaginationLinks', () => {
  it('emits rel prev/next via the directive channel and cleans up on unmount', () => {
    const view = render(
      <ContentPaginationLinks siteURL="https://example.com" prev="/guides" next="/guides/page/3" />,
    )
    const links = Array.from(document.head.querySelectorAll('link[data-content-seo="pagination"]'))
    expect(links.map((l) => [l.getAttribute('rel'), l.getAttribute('href')])).toEqual([
      ['prev', 'https://example.com/guides'],
      ['next', 'https://example.com/guides/page/3'],
    ])
    view.unmount()
    expect(document.head.querySelectorAll('link[data-content-seo="pagination"]')).toHaveLength(0)
  })

  it('keeps relative hrefs without siteURL and emits nothing with no neighbors', () => {
    const view = render(<ContentPaginationLinks siteURL="" prev="/guides" />)
    expect(document.head.querySelector('link[rel="prev"]')).toHaveAttribute('href', '/guides')
    expect(document.head.querySelector('link[rel="next"]')).toBeNull()
    view.unmount()

    render(<ContentPaginationLinks siteURL="https://example.com" />)
    expect(document.head.querySelectorAll('link[data-content-seo="pagination"]')).toHaveLength(0)
  })
})
