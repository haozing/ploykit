import '@testing-library/jest-dom/vitest'
import { render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, describe, expect, it } from 'vitest'
import { RouterTestHarness } from '../../../router'
import { ContentEntry } from '../ContentEntry'
import { ContentIndex } from '../ContentIndex'
import { ContentTag } from '../ContentTag'

function renderAt(path: string, node: React.ReactNode) {
  return render(<RouterTestHarness initialEntries={[path]}>{node}</RouterTestHarness>)
}

function headLinks(kind: 'alternate' | 'pagination') {
  return Array.from(document.head.querySelectorAll(`link[data-content-seo="${kind}"]`))
}

function linkPairs(kind: 'alternate' | 'pagination', attr: 'hreflang' | 'rel') {
  return headLinks(kind).map((l) => [l.getAttribute(attr), l.getAttribute('href')])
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

const ENTRY = {
  collection: 'guides',
  slug: 'hello',
  title: 'Hello Entry',
  excerpt: 'Short excerpt',
  content_html: '<p>Body</p>',
  seo_title: '',
  keywords: '',
  description: '',
  cover_url: '',
  tags: ['guides'],
  lang: 'zh-CN',
  template: 'article',
  data: {},
  published_at: '2026-12-06T08:00:00Z',
  updated_at: '2026-12-07T08:00:00Z',
}

describe('ContentEntry internal links', () => {
  it('renders breadcrumbs, related entries and prev/next links', async () => {
    renderAt(
      '/guides/hello',
      <ContentEntry
        collection="guides"
        basePath="/guides"
        lang="zh-CN"
        defaultLang="zh-CN"
        siteURL="https://example.com"
        entry={ENTRY}
        breadcrumbs={[
          { name: 'Home', url: '/' },
          { name: 'Guides', url: '/guides' },
          { name: 'Hello Entry', url: '/guides/hello' },
        ]}
        related={[
          {
            slug: 'other',
            title: 'Other Entry',
            excerpt: 'Other excerpt',
            cover_url: '',
            tags: [],
            lang: 'zh-CN',
            published_at: null,
          },
          {
            slug: 'english',
            title: 'English Entry',
            excerpt: '',
            cover_url: '',
            tags: [],
            lang: 'en',
            published_at: null,
          },
        ]}
        prev={{ slug: 'older', title: 'Older Post', excerpt: '', cover_url: '', tags: [], lang: 'zh-CN', published_at: null }}
        next={{ slug: 'newer', title: 'Newer Post', excerpt: '', cover_url: '', tags: [], lang: 'zh-CN', published_at: null }}
      />,
    )
    await screen.findByRole('heading', { name: 'Hello Entry' })

    const crumbs = screen.getByRole('navigation', { name: 'Breadcrumb' })
    expect(within(crumbs).getByRole('link', { name: 'Home' })).toHaveAttribute('href', '/')
    expect(within(crumbs).getByRole('link', { name: 'Guides' })).toHaveAttribute('href', '/guides')
    expect(within(crumbs).getByText('Hello Entry')).toHaveAttribute('aria-current', 'page')

    const related = screen.getByRole('region', { name: 'Related' })
    expect(within(related).getByRole('link', { name: /Other Entry/ })).toHaveAttribute(
      'href',
      '/guides/other',
    )
    expect(within(related).getByRole('link', { name: 'English Entry' })).toHaveAttribute(
      'href',
      '/guides/lang/en/english',
    )
    expect(within(related).getByText('Other excerpt')).toBeInTheDocument()

    const adjacent = screen.getByRole('navigation', { name: 'Adjacent entries' })
    expect(within(adjacent).getByRole('link', { name: '← Older Post' })).toHaveAttribute(
      'href',
      '/guides/older',
    )
    expect(within(adjacent).getByRole('link', { name: 'Newer Post →' })).toHaveAttribute(
      'href',
      '/guides/newer',
    )

    // The JSON-LD BreadcrumbList follows the loader-provided trail.
    await waitFor(() =>
      expect(document.head.querySelector('script[type="application/ld+json"]')).not.toBeNull(),
    )
    const jsonLd = JSON.parse(
      document.head.querySelector('script[type="application/ld+json"]')!.textContent ?? 'null',
    ) as Record<string, unknown>[]
    const breadcrumb = jsonLd.find((n) => n['@type'] === 'BreadcrumbList')!
    expect(breadcrumb.itemListElement).toEqual([
      { '@type': 'ListItem', position: 1, name: 'Home', item: 'https://example.com/' },
      { '@type': 'ListItem', position: 2, name: 'Guides', item: 'https://example.com/guides' },
      {
        '@type': 'ListItem',
        position: 3,
        name: 'Hello Entry',
        item: 'https://example.com/guides/hello',
      },
    ])
  })

  it('omits the internal-links block when no data is present', async () => {
    renderAt(
      '/guides/hello',
      <ContentEntry
        collection="guides"
        basePath="/guides"
        lang="zh-CN"
        defaultLang="zh-CN"
        entry={ENTRY}
      />,
    )
    await screen.findByRole('heading', { name: 'Hello Entry' })
    expect(screen.queryByRole('navigation', { name: 'Breadcrumb' })).toBeNull()
    expect(screen.queryByRole('region', { name: 'Related' })).toBeNull()
    expect(screen.queryByRole('navigation', { name: 'Adjacent entries' })).toBeNull()
  })

  it('renders only the neighbors that exist', async () => {
    renderAt(
      '/guides/hello',
      <ContentEntry
        collection="guides"
        basePath="/guides"
        lang="zh-CN"
        defaultLang="zh-CN"
        entry={ENTRY}
        related={[]}
        prev={null}
        next={{ slug: 'newer', title: 'Newer Post', excerpt: '', cover_url: '', tags: [], lang: 'zh-CN', published_at: null }}
        breadcrumbs={[]}
      />,
    )
    await screen.findByRole('heading', { name: 'Hello Entry' })
    expect(screen.queryByRole('region', { name: 'Related' })).toBeNull()
    expect(screen.queryByRole('navigation', { name: 'Breadcrumb' })).toBeNull()
    const adjacent = screen.getByRole('navigation', { name: 'Adjacent entries' })
    expect(within(adjacent).getByRole('link', { name: 'Newer Post →' })).toHaveAttribute(
      'href',
      '/guides/newer',
    )
    expect(within(adjacent).queryByText(/Older/)).toBeNull()
  })
})

const baseListProps = {
  collection: 'guides',
  entries: [],
  lang: 'en',
  defaultLang: 'zh-CN',
  siteLang: 'zh-CN',
  siteURL: 'https://example.com',
  languages: ['zh-CN', 'en'],
  basePath: '/guides',
}

describe('ContentIndex head links', () => {
  it('emits rel prev/next and hreflang alternates on paged lists, and cleans up', async () => {
    const view = renderAt(
      '/guides/lang/en/page/2',
      <ContentIndex {...baseListProps} page={2} totalPages={3} />,
    )
    await screen.findByRole('heading', { name: 'Guides' })

    await waitFor(() =>
      expect(linkPairs('pagination', 'rel')).toEqual([
        ['prev', 'https://example.com/guides/lang/en'],
        ['next', 'https://example.com/guides/lang/en/page/3'],
      ]),
    )
    expect(linkPairs('alternate', 'hreflang')).toEqual([
      ['zh-CN', 'https://example.com/guides/page/2'],
      ['en', 'https://example.com/guides/lang/en/page/2'],
      ['x-default', 'https://example.com/guides/page/2'],
    ])

    view.unmount()
    expect(headLinks('pagination')).toHaveLength(0)
    expect(headLinks('alternate')).toHaveLength(0)
  })

  it('emits only rel next on page 1 and only rel prev on the last page', async () => {
    const first = renderAt(
      '/guides',
      <ContentIndex {...baseListProps} lang="zh-CN" page={1} totalPages={2} />,
    )
    await screen.findByRole('heading', { name: 'Guides' })
    await waitFor(() =>
      expect(linkPairs('pagination', 'rel')).toEqual([
        ['next', 'https://example.com/guides/page/2'],
      ]),
    )
    expect(linkPairs('alternate', 'hreflang')).toEqual([
      ['zh-CN', 'https://example.com/guides'],
      ['en', 'https://example.com/guides/lang/en'],
      ['x-default', 'https://example.com/guides'],
    ])
    first.unmount()

    renderAt(
      '/guides/page/2',
      <ContentIndex {...baseListProps} lang="zh-CN" page={2} totalPages={2} />,
    )
    await screen.findByRole('heading', { name: 'Guides' })
    await waitFor(() =>
      expect(linkPairs('pagination', 'rel')).toEqual([
        ['prev', 'https://example.com/guides'],
      ]),
    )
  })

  it('emits no pagination links on a single-page list and clears stale ones', async () => {
    const stale = document.createElement('link')
    stale.setAttribute('rel', 'next')
    stale.setAttribute('href', '/guides/page/2')
    stale.setAttribute('data-content-seo', 'pagination')
    stale.setAttribute('data-content-page', '/guides/page/2')
    document.head.appendChild(stale)

    renderAt(
      '/guides',
      <ContentIndex {...baseListProps} lang="zh-CN" page={1} totalPages={1} />,
    )
    await screen.findByRole('heading', { name: 'Guides' })
    await waitFor(() => expect(headLinks('pagination')).toHaveLength(0))
  })
})

describe('ContentTag head links', () => {
  it('emits hreflang alternates for tag pages and cleans up on unmount', async () => {
    const view = renderAt(
      '/guides/lang/en/tag/sizing',
      <ContentTag
        collection="guides"
        tag="sizing"
        entries={[]}
        count={0}
        lang="en"
        defaultLang="zh-CN"
        siteURL="https://example.com"
        languages={['zh-CN', 'en']}
        basePath="/guides"
      />,
    )
    await screen.findByRole('heading', { name: 'Tag: sizing' })
    await waitFor(() =>
      expect(linkPairs('alternate', 'hreflang')).toEqual([
        ['zh-CN', 'https://example.com/guides/tag/sizing'],
        ['en', 'https://example.com/guides/lang/en/tag/sizing'],
        ['x-default', 'https://example.com/guides/tag/sizing'],
      ]),
    )
    view.unmount()
    expect(headLinks('alternate')).toHaveLength(0)
  })
})
