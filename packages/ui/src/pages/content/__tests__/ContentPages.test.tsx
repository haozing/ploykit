import '@testing-library/jest-dom/vitest'
import { render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, describe, expect, it } from 'vitest'
import { RouterTestHarness } from '../../../router'
import { ContentIndex, ContentIndexLang, ContentIndexLangPaged, ContentIndexPaged } from '../ContentIndex'
import { ContentEntry, ContentEntryLang } from '../ContentEntry'
import { ContentTag, ContentTagLang } from '../ContentTag'

function renderAt(path: string, node: React.ReactNode) {
  return render(
    <RouterTestHarness initialEntries={[path]}>{node}</RouterTestHarness>,
  )
}

function clearHead() {
  document.head
    .querySelectorAll(
      'meta[name="robots"],meta[name="description"],meta[name="keywords"],meta[property^="og:"],meta[property^="article:"],meta[name^="twitter:"],link[rel="canonical"],link[data-content-seo="alternate"],link[data-content-seo="pagination"],script[type="application/ld+json"]',
    )
    .forEach((el) => el.remove())
  document.documentElement.lang = ''
  document.title = ''
}

afterEach(clearHead)

const CARDS = [
  {
    slug: 'first',
    title: 'First Entry',
    excerpt: 'First excerpt',
    cover_url: '/uploads/first.jpg',
    tags: ['guides', 'sizing'],
    lang: 'en',
    published_at: '2026-12-06T08:00:00Z',
  },
  {
    slug: 'second',
    title: 'Second Entry',
    excerpt: '',
    cover_url: '',
    tags: [],
    lang: 'en',
    published_at: null,
  },
]

describe('ContentIndex', () => {
  it('renders cards, pagination links, language switch and head metadata', async () => {
    renderAt(
      '/guides/lang/en/page/2',
      <ContentIndex
        collection="guides"
        entries={CARDS}
        page={2}
        totalPages={3}
        lang="en"
        defaultLang="zh-CN"
        siteLang="zh-CN"
        siteURL="https://example.com"
        languages={['zh-CN', 'en']}
        basePath="/guides"
        siteName="BeadSize"
        description="Field guides for bead sizing."
      />,
    )
    await screen.findByRole('heading', { name: 'Guides' })

    expect(screen.getByText('Field guides for bead sizing.')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'First Entry' })).toHaveAttribute(
      'href',
      '/guides/lang/en/first',
    )
    expect(screen.getByText('First excerpt')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Second Entry' })).toHaveAttribute(
      'href',
      '/guides/lang/en/second',
    )
    expect(screen.getAllByRole('link', { name: 'guides' })[0]).toHaveAttribute(
      'href',
      '/guides/lang/en/tag/guides',
    )

    // Page 2 links back to the index (page 1 is never /page/1).
    expect(screen.getByRole('link', { name: '← Newer' })).toHaveAttribute('href', '/guides/lang/en')
    expect(screen.getByRole('link', { name: 'Older →' })).toHaveAttribute(
      'href',
      '/guides/lang/en/page/3',
    )
    expect(screen.getByText('Page 2 of 3')).toBeInTheDocument()

    const languages = screen.getByRole('navigation', { name: 'Languages' })
    expect(within(languages).getByRole('link', { name: 'zh-CN' })).toHaveAttribute('href', '/guides')
    expect(within(languages).getByRole('link', { name: 'en' })).toHaveAttribute(
      'href',
      '/guides/lang/en',
    )
    expect(within(languages).getByRole('link', { name: 'en' })).toHaveClass('font-semibold')

    expect(document.title).toBe('Guides — Page 2 (en) | BeadSize')
    expect(document.head.querySelector('link[rel="canonical"]')).toHaveAttribute(
      'href',
      '/guides/lang/en/page/2',
    )
    expect(document.head.querySelector('meta[name="robots"]')).toHaveAttribute(
      'content',
      'index, follow',
    )
    expect(document.head.querySelector('meta[name="description"]')).toHaveAttribute(
      'content',
      'Field guides for bead sizing — Page 2 · en.',
    )
  })

  it('uses the index canonical on page 1 and an empty state when there are no entries', async () => {
    renderAt(
      '/guides',
      <ContentIndex
        collection="guides"
        entries={[]}
        page={1}
        totalPages={1}
        lang="zh-CN"
        defaultLang="zh-CN"
        basePath="/guides"
        emptyText="Nothing here yet."
      />,
    )
    await screen.findByRole('heading', { name: 'Guides' })
    expect(screen.getByText('Nothing here yet.')).toBeInTheDocument()
    expect(document.head.querySelector('link[rel="canonical"]')).toHaveAttribute('href', '/guides')
    expect(document.title).toBe('Guides')
  })

  it('replaces sticky JSON-LD from a previous entry with CollectionPage on list pages', async () => {
    const script = document.createElement('script')
    script.type = 'application/ld+json'
    script.textContent = '{"@type":"BlogPosting"}'
    document.head.appendChild(script)

    renderAt(
      '/guides',
      <ContentIndex
        collection="guides"
        entries={[]}
        page={1}
        totalPages={1}
        lang="zh-CN"
        defaultLang="zh-CN"
        basePath="/guides"
      />,
    )
    await screen.findByRole('heading', { name: 'Guides' })
    await waitFor(() => {
      const el = document.head.querySelector('script[type="application/ld+json"]')
      expect(el).not.toBeNull()
      const data = JSON.parse(el?.textContent || '{}')
      expect(data['@type']).toBe('CollectionPage')
      expect(data.mainEntity?.['@type']).toBe('ItemList')
    })
  })

  it('exports distinct components for each route pageId', () => {
    for (const component of [ContentIndex, ContentIndexPaged, ContentIndexLang, ContentIndexLangPaged]) {
      expect(typeof component).toBe('function')
    }
    expect(ContentIndexPaged).not.toBe(ContentIndex)
    expect(ContentIndexLang).not.toBe(ContentIndex)
    expect(ContentIndexLangPaged).not.toBe(ContentIndexLang)
  })
})

describe('ContentEntry', () => {
  const ENTRY = {
    collection: 'guides',
    slug: 'hello',
    title: 'Hello Entry',
    excerpt: 'Short excerpt',
    content_html: '<h2>Body</h2><p>Rendered body</p>',
    seo_title: 'SEO Hello',
    keywords: 'beads, sizing',
    description: 'SEO description',
    cover_url: '/uploads/cover.jpg',
    tags: ['guides'],
    lang: 'en',
    template: 'comparison',
    data: {},
    published_at: '2026-12-06T08:00:00Z',
    updated_at: '2026-12-07T09:00:00Z',
  }

  it('renders content_html, tags, dates, alternates, head and JSON-LD', async () => {
    const view = renderAt(
      '/guides/lang/en/hello',
      <ContentEntry
        collection="guides"
        entry={ENTRY}
        basePath="/guides"
        lang="en"
        defaultLang="zh-CN"
        siteLang="zh-CN"
        siteURL="https://example.com"
        siteName="BeadSize"
        alternates={[
          { lang: 'zh-CN', url: '/guides/hello' },
          { lang: 'en', url: '/guides/lang/en/hello' },
        ]}
      />,
    )
    await screen.findByRole('heading', { name: 'Hello Entry' })

    expect(screen.getByRole('link', { name: '← Guides' })).toHaveAttribute(
      'href',
      '/guides/lang/en',
    )
    expect(screen.getByRole('link', { name: 'guides' })).toHaveAttribute(
      'href',
      '/guides/lang/en/tag/guides',
    )
    expect(screen.getByText('2026-12-06')).toBeInTheDocument()
    expect(view.container.querySelector('.content-article')?.innerHTML).toContain(
      '<h2>Body</h2><p>Rendered body</p>',
    )
    expect(view.container.querySelector('style')?.textContent).toContain('.content-article h2')
    expect(view.container.querySelector('main')).toHaveAttribute('data-template', 'comparison')

    // Language switch built from alternates.
    const languages = screen.getByRole('navigation', { name: 'Languages' })
    expect(within(languages).getByRole('link', { name: 'zh-CN' })).toHaveAttribute(
      'href',
      '/guides/hello',
    )
    expect(within(languages).getByRole('link', { name: 'en' })).toHaveClass('font-semibold')

    await waitFor(() =>
      expect(document.head.querySelector('link[rel="canonical"]')).toHaveAttribute(
        'href',
        '/guides/lang/en/hello',
      ),
    )
    expect(document.title).toBe('SEO Hello')
    expect(document.head.querySelector('meta[name="robots"]')).toHaveAttribute(
      'content',
      'index, follow',
    )
    expect(document.head.querySelector('meta[name="description"]')).toHaveAttribute(
      'content',
      'SEO description',
    )
    expect(document.head.querySelector('meta[name="keywords"]')).toHaveAttribute(
      'content',
      'beads, sizing',
    )
    expect(document.head.querySelector('meta[property="og:image"]')).toHaveAttribute(
      'content',
      'https://example.com/uploads/cover.jpg',
    )
    expect(document.head.querySelector('meta[property="og:site_name"]')).toHaveAttribute(
      'content',
      'BeadSize',
    )
    expect(document.head.querySelector('meta[property="article:published_time"]')).toHaveAttribute(
      'content',
      '2026-12-06T08:00:00Z',
    )

    // hreflang alternates are emitted as absolute URLs plus x-default.
    await waitFor(() => {
      const links = Array.from(
        document.head.querySelectorAll('link[data-content-seo="alternate"]'),
      )
      expect(links.map((l) => [l.getAttribute('hreflang'), l.getAttribute('href')])).toEqual([
        ['zh-CN', 'https://example.com/guides/hello'],
        ['en', 'https://example.com/guides/lang/en/hello'],
        ['x-default', 'https://example.com/guides/hello'],
      ])
    })

    // JSON-LD goes through useJsonLd (head script, not a body <script>).
    await waitFor(() => expect(document.head.querySelector('script[type="application/ld+json"]')).not.toBeNull())
    const jsonLd = JSON.parse(
      document.head.querySelector('script[type="application/ld+json"]')!.textContent ?? 'null',
    ) as Record<string, unknown>[]
    const posting = jsonLd.find((n) => n['@type'] === 'BlogPosting')!
    expect(posting.headline).toBe('SEO Hello')
    expect(posting.description).toBe('SEO description')
    expect(posting.mainEntityOfPage).toEqual({
      '@type': 'WebPage',
      '@id': 'https://example.com/guides/lang/en/hello',
    })
    expect(posting.image).toEqual(['https://example.com/uploads/cover.jpg'])
    expect(posting.inLanguage).toBe('en')
    expect(posting.publisher).toEqual({ '@type': 'Organization', name: 'BeadSize' })
    const breadcrumb = jsonLd.find((n) => n['@type'] === 'BreadcrumbList')!
    expect(breadcrumb.itemListElement).toEqual([
      { '@type': 'ListItem', position: 1, name: 'Home', item: 'https://example.com/' },
      { '@type': 'ListItem', position: 2, name: 'Guides', item: 'https://example.com/guides/lang/en' },
      { '@type': 'ListItem', position: 3, name: 'SEO Hello', item: 'https://example.com/guides/lang/en/hello' },
    ])
    expect(view.container.querySelectorAll('main script[type="application/ld+json"]')).toHaveLength(0)

    view.unmount()
    expect(document.head.querySelectorAll('link[data-content-seo="alternate"]')).toHaveLength(0)
  })

  it('renders the not-found view with noindex and a cleared canonical', async () => {
    renderAt(
      '/guides/lang/en/missing',
      <ContentEntry
        collection="guides"
        entry={null}
        basePath="/guides"
        lang="en"
        defaultLang="zh-CN"
      />,
    )
    await screen.findByRole('heading', { name: 'Not found' })
    expect(screen.getByRole('link', { name: 'Back to Guides' })).toHaveAttribute(
      'href',
      '/guides/lang/en',
    )
    expect(document.head.querySelector('meta[name="robots"]')).toHaveAttribute(
      'content',
      'noindex, follow',
    )
    expect(document.head.querySelector('link[rel="canonical"]')).toBeNull()
    expect(document.head.querySelector('script[type="application/ld+json"]')).toBeNull()
  })

  it('data.schema overrides/supplements default JSON-LD nodes', async () => {
    const view = renderAt(
      '/guides/hello',
      <ContentEntry
        collection="guides"
        basePath="/guides"
        lang="zh-CN"
        defaultLang="zh-CN"
        entry={{
          ...ENTRY,
          lang: 'zh-CN',
          seo_title: '',
          data: {
            schema: [
              { '@type': 'BlogPosting', headline: 'Custom Headline' },
              { '@type': 'FAQPage', mainEntity: [] },
            ],
          },
        }}
      />,
    )
    await screen.findByRole('heading', { name: 'Hello Entry' })
    await waitFor(() => expect(document.head.querySelector('script[type="application/ld+json"]')).not.toBeNull())
    const jsonLd = JSON.parse(
      document.head.querySelector('script[type="application/ld+json"]')!.textContent ?? 'null',
    ) as Record<string, unknown>[]
    expect(jsonLd).toHaveLength(3)
    expect(jsonLd.find((n) => n['@type'] === 'BlogPosting')!.headline).toBe('Custom Headline')
    expect(jsonLd.find((n) => n['@type'] === 'BreadcrumbList')).toBeTruthy()
    expect(jsonLd.find((n) => n['@type'] === 'FAQPage')).toBeTruthy()
    view.unmount()
  })

  it('emits one FAQPage JSON-LD node from data.faqs and lets data.schema override it', async () => {
    const view = renderAt(
      '/guides/hello',
      <ContentEntry
        collection="guides"
        basePath="/guides"
        lang="en"
        defaultLang="en"
        entry={{
          ...ENTRY,
          seo_title: '',
          lang: 'en',
          data: {
            faqs: [
              { question: 'Is it free?', answer: 'Yes.' },
              { question: 'Is it fast?', answer: 'Yes, it runs locally.' },
            ],
          },
        }}
      />,
    )
    await screen.findByRole('heading', { name: 'Hello Entry' })
    await waitFor(() =>
      expect(document.head.querySelector('script[type="application/ld+json"]')).not.toBeNull(),
    )
    const scripts = document.head.querySelectorAll('script[type="application/ld+json"]')
    expect(scripts).toHaveLength(1)
    const jsonLd = JSON.parse(scripts[0].textContent ?? 'null') as Record<string, unknown>[]
    const faqNodes = jsonLd.filter((n) => n['@type'] === 'FAQPage')
    expect(faqNodes).toHaveLength(1)
    expect(faqNodes[0].mainEntity).toEqual([
      {
        '@type': 'Question',
        name: 'Is it free?',
        acceptedAnswer: { '@type': 'Answer', text: 'Yes.' },
      },
      {
        '@type': 'Question',
        name: 'Is it fast?',
        acceptedAnswer: { '@type': 'Answer', text: 'Yes, it runs locally.' },
      },
    ])
    expect(scripts[0].textContent).not.toMatch(/aggregateRating|reviewCount|ratingValue/)
    expect(view.container.querySelectorAll('main script[type="application/ld+json"]')).toHaveLength(0)
    view.unmount()

    // Explicit data.schema FAQPage replaces the automatic node (no duplicate).
    renderAt(
      '/guides/hello',
      <ContentEntry
        collection="guides"
        basePath="/guides"
        lang="en"
        defaultLang="en"
        entry={{
          ...ENTRY,
          seo_title: '',
          lang: 'en',
          data: {
            faqs: [{ question: 'Auto', answer: 'Auto answer.' }],
            schema: {
              '@type': 'FAQPage',
              mainEntity: [
                {
                  '@type': 'Question',
                  name: 'Custom',
                  acceptedAnswer: { '@type': 'Answer', text: 'Custom answer.' },
                },
              ],
            },
          },
        }}
      />,
    )
    await screen.findByRole('heading', { name: 'Hello Entry' })
    await waitFor(() => {
      const nodes = JSON.parse(
        document.head.querySelector('script[type="application/ld+json"]')!.textContent ?? '[]',
      ) as Record<string, unknown>[]
      const faq = nodes.filter((n) => n['@type'] === 'FAQPage')
      expect(faq).toHaveLength(1)
      expect((faq[0].mainEntity as Array<Record<string, unknown>>)[0].name).toBe('Custom')
    })
  })

  it('exports distinct components for each route pageId', () => {
    expect(ContentEntryLang).not.toBe(ContentEntry)
  })
})

describe('ContentTag', () => {
  it('noindexes thin tag pages and renders cards', async () => {
    renderAt(
      '/guides/tag/solo',
      <ContentTag
        collection="guides"
        tag="solo"
        entries={[CARDS[0]]}
        count={1}
        lang="en"
        defaultLang="zh-CN"
        siteLang="zh-CN"
        siteURL="https://example.com"
        languages={['zh-CN', 'en']}
        basePath="/guides"
        siteName="BeadSize"
      />,
    )
    await screen.findByRole('heading', { name: 'Tag: solo' })
    expect(screen.getByText('1 post')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'First Entry' })).toHaveAttribute(
      'href',
      '/guides/lang/en/first',
    )
    expect(screen.getByRole('link', { name: '← Guides' })).toHaveAttribute(
      'href',
      '/guides/lang/en',
    )
    expect(document.title).toBe('Tag: solo · Guides (en) | BeadSize')
    expect(document.head.querySelector('meta[name="robots"]')).toHaveAttribute(
      'content',
      'noindex, follow',
    )
    expect(document.head.querySelector('link[rel="canonical"]')).toHaveAttribute(
      'href',
      '/guides/lang/en/tag/solo',
    )
    const languages = screen.getByRole('navigation', { name: 'Languages' })
    expect(within(languages).getByRole('link', { name: 'zh-CN' })).toHaveAttribute(
      'href',
      '/guides/tag/solo',
    )
    expect(within(languages).getByRole('link', { name: 'en' })).toHaveAttribute(
      'href',
      '/guides/lang/en/tag/solo',
    )
    expect(within(languages).getByRole('link', { name: 'en' })).toHaveAttribute(
      'aria-current',
      'page',
    )
  })

  it('indexes tag pages with two or more entries', async () => {
    renderAt(
      '/guides/tag/guides',
      <ContentTag
        collection="guides"
        tag="guides"
        entries={CARDS}
        count={2}
        lang="en"
        defaultLang="zh-CN"
        basePath="/guides"
        siteName="BeadSize"
      />,
    )
    await screen.findByRole('heading', { name: 'Tag: guides' })
    expect(screen.getByText('2 posts')).toBeInTheDocument()
    expect(document.head.querySelector('meta[name="robots"]')).toHaveAttribute(
      'content',
      'index, follow',
    )
    expect(screen.getByRole('link', { name: 'Second Entry' })).toHaveAttribute(
      'href',
      '/guides/lang/en/second',
    )
  })

  it('renders an empty state', async () => {
    renderAt(
      '/guides/tag/none',
      <ContentTag
        collection="guides"
        tag="none"
        entries={[]}
        count={0}
        lang="en"
        defaultLang="en"
        basePath="/guides"
      />,
    )
    await screen.findByRole('heading', { name: 'Tag: none' })
    expect(screen.getByText('No entries with this tag yet.')).toBeInTheDocument()
    expect(document.head.querySelector('meta[name="robots"]')).toHaveAttribute(
      'content',
      'noindex, follow',
    )
  })

  it('exports distinct components for each route pageId', () => {
    expect(ContentTagLang).not.toBe(ContentTag)
  })
})
