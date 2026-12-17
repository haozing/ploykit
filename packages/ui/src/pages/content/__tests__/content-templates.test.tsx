import '@testing-library/jest-dom/vitest'
import { render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { RouterTestHarness } from '../../../router'
import { ContentEntry } from '../ContentEntry'
import {
  ArticleTemplate,
  getContentTemplate,
  listContentTemplates,
  registerContentTemplate,
  resolveContentTemplate,
  unregisterContentTemplate,
  type ContentEntryTemplateProps,
} from '../templates'

function renderAt(path: string, node: React.ReactNode) {
  return render(<RouterTestHarness initialEntries={[path]}>{node}</RouterTestHarness>)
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

const registered: string[] = []

afterEach(() => {
  for (const name of registered.splice(0)) unregisterContentTemplate(name)
  clearHead()
})

const ENTRY = {
  collection: 'guides',
  slug: 'hello',
  title: 'Hello Entry',
  excerpt: 'Short excerpt',
  content_html: '<h2>Body</h2><p>Rendered body</p>',
  seo_title: '',
  keywords: '',
  description: '',
  cover_url: '',
  tags: [],
  lang: 'zh-CN',
  template: 'article',
  data: {},
  published_at: '2026-12-06T08:00:00Z',
  updated_at: '2026-12-07T08:00:00Z',
}

describe('content entry templates', () => {
  it('renders the default article template unchanged', async () => {
    const view = renderAt(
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
    expect(view.container.querySelector('main')).toHaveAttribute('data-template', 'article')
    expect(view.container.querySelector('.content-article')?.innerHTML).toContain(
      '<h2>Body</h2><p>Rendered body</p>',
    )
    expect(view.container.querySelector('style')?.textContent).toContain('.content-article h2')
  })

  it('renders a registered custom template with the loader props', async () => {
    function ComparisonTemplate(props: ContentEntryTemplateProps) {
      return (
        <article data-testid="comparison-template">
          <h1>{props.entry.title}</h1>
          <p data-testid="comparison-price">{String(props.data.price ?? 'n/a')}</p>
          <span data-testid="comparison-prev">{props.prev?.title ?? 'none'}</span>
          <span data-testid="comparison-crumbs">{props.breadcrumbs.length}</span>
        </article>
      )
    }
    registerContentTemplate('comparison', ComparisonTemplate)
    registered.push('comparison')

    const view = renderAt(
      '/guides/compare',
      <ContentEntry
        collection="guides"
        basePath="/guides"
        lang="zh-CN"
        defaultLang="zh-CN"
        template="comparison"
        data={{ price: 12 }}
        entry={{ ...ENTRY, slug: 'compare', template: 'comparison' }}
        prev={{ slug: 'older', title: 'Older Post', excerpt: '', cover_url: '', tags: [], lang: 'zh-CN', published_at: null }}
        breadcrumbs={[
          { name: 'Home', url: '/' },
          { name: 'Guides', url: '/guides' },
          { name: 'Hello Entry', url: '/guides/compare' },
        ]}
      />,
    )
    expect(await screen.findByTestId('comparison-template')).toBeInTheDocument()
    expect(screen.getByRole('heading', { name: 'Hello Entry' })).toBeInTheDocument()
    expect(screen.getByTestId('comparison-price')).toHaveTextContent('12')
    expect(screen.getByTestId('comparison-prev')).toHaveTextContent('Older Post')
    expect(screen.getByTestId('comparison-crumbs')).toHaveTextContent('3')
    expect(view.container.querySelector('main')).toHaveAttribute('data-template', 'comparison')
    expect(view.container.querySelector('.content-article')).toBeNull()
  })

  it('renders key facts, last verified and FAQs from Entry.Data', async () => {
    const view = renderAt(
      '/guides/answer',
      <ContentEntry
        collection="guides"
        basePath="/guides"
        lang="en"
        defaultLang="en"
        entry={{
          ...ENTRY,
          slug: 'answer',
          title: 'Answer Entry',
          lang: 'en',
          data: {
            last_verified: '2026-12-01',
            key_facts: [
              { label: 'Starting price', value: '$9/month' },
              'Works in your browser',
            ],
            faqs: [
              { question: 'Is there a free plan?', answer: 'Yes, the public tool is free.' },
              { question: 'Can I cancel anytime?', answer: 'Yes, cancel from the admin console.' },
            ],
          },
        }}
      />,
    )
    await screen.findByRole('heading', { name: 'Answer Entry' })
    expect(screen.getByText(/Last verified:/)).toBeInTheDocument()
    expect(view.container.querySelector('[data-content-last-verified] time')).toHaveAttribute(
      'dateTime',
      '2026-12-01',
    )
    expect(screen.getByRole('region', { name: 'Key facts' })).toBeInTheDocument()
    expect(screen.getByText('Starting price')).toBeInTheDocument()
    expect(screen.getByText('$9/month')).toBeInTheDocument()
    expect(screen.getByText('Works in your browser')).toBeInTheDocument()
    expect(screen.getByRole('region', { name: 'Frequently asked questions' })).toBeInTheDocument()
    expect(screen.getByRole('heading', { name: 'Is there a free plan?' })).toBeInTheDocument()
    expect(screen.getByText('Yes, the public tool is free.')).toBeInTheDocument()
    // The visible content_html stays intact alongside the extra sections.
    expect(view.container.querySelector('.content-article')?.innerHTML).toContain(
      '<h2>Body</h2><p>Rendered body</p>',
    )
  })

  it('omits answer-style sections when Entry.Data carries no extras', async () => {
    const view = renderAt(
      '/guides/plain',
      <ContentEntry
        collection="guides"
        basePath="/guides"
        lang="en"
        defaultLang="en"
        entry={{ ...ENTRY, slug: 'plain', data: { unrelated: true } }}
      />,
    )
    await screen.findByRole('heading', { name: 'Hello Entry' })
    expect(view.container.querySelector('[data-content-last-verified]')).toBeNull()
    expect(view.container.querySelector('[data-content-key-facts]')).toBeNull()
    expect(view.container.querySelector('[data-content-faq]')).toBeNull()
  })

  it('falls back to article for unknown templates and warns once per name', async () => {
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})
    try {
      const props = {
        collection: 'guides',
        basePath: '/guides',
        lang: 'zh-CN',
        defaultLang: 'zh-CN',
        template: 'mystery-widget',
        entry: { ...ENTRY, template: 'mystery-widget' },
      }
      const view = renderAt('/guides/mystery', <ContentEntry {...props} />)
      await screen.findByRole('heading', { name: 'Hello Entry' })
      expect(view.container.querySelector('.content-article')).not.toBeNull()
      expect(view.container.querySelector('main')).toHaveAttribute('data-template', 'mystery-widget')
      expect(warn).toHaveBeenCalledTimes(1)
      expect(String(warn.mock.calls[0][0])).toContain('mystery-widget')
      expect(String(warn.mock.calls[0][0])).toContain('article')
      view.unmount()

      const view2 = renderAt('/guides/mystery', <ContentEntry {...props} />)
      await screen.findByRole('heading', { name: 'Hello Entry' })
      expect(view2.container.querySelector('.content-article')).not.toBeNull()
      expect(warn).toHaveBeenCalledTimes(1)
    } finally {
      warn.mockRestore()
    }
  })

  it('applies per-site templates prop overrides over the registry', async () => {
    function OverrideTemplate() {
      return <div data-testid="override-template">override</div>
    }
    const view = renderAt(
      '/guides/override',
      <ContentEntry
        collection="guides"
        basePath="/guides"
        lang="zh-CN"
        defaultLang="zh-CN"
        template="comparison"
        templates={{ comparison: OverrideTemplate }}
        entry={{ ...ENTRY, template: 'comparison' }}
      />,
    )
    expect(await screen.findByTestId('override-template')).toBeInTheDocument()
    expect(view.container.querySelector('.content-article')).toBeNull()
  })

  it('exposes registry APIs', () => {
    expect(typeof ArticleTemplate).toBe('function')
    expect(listContentTemplates()).toContain('article')
    const Item = () => null
    registerContentTemplate('item', Item)
    registered.push('item')
    expect(getContentTemplate('item')).toBe(Item)
    expect(resolveContentTemplate('item')).toBe(Item)
    expect(resolveContentTemplate(undefined)).toBe(ArticleTemplate)
    expect(listContentTemplates()).toContain('item')
    expect(unregisterContentTemplate('item')).toBe(true)
    expect(listContentTemplates()).not.toContain('item')
    expect(unregisterContentTemplate('article')).toBe(false)
    expect(() => registerContentTemplate('  ', Item)).toThrow()
  })
})
