import '@testing-library/jest-dom/vitest'
import { render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it } from 'vitest'
import { RouterTestHarness } from '../../../router'
import { ContentEntry } from '../ContentEntry'
// Side-effect import: registers the site-owned comparison/alternative/item
// templates so the starter content data shapes render through the same
// ContentEntry + @ploykit/ui paths used by generated sites.
import '../../../../../../templates/site/web/src/templates/index'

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

afterEach(clearHead)

const BASE_ENTRY = {
  collection: 'guides',
  slug: 'starter',
  title: 'Starter Entry',
  excerpt: 'Starter excerpt',
  content_html: '<p>Starter body</p>',
  seo_title: '',
  keywords: '',
  description: '',
  cover_url: '',
  tags: ['example'],
  lang: 'en',
  data: {},
  published_at: '2026-12-06T08:00:00Z',
  updated_at: '2026-12-07T08:00:00Z',
}

const SHARED_DATA = {
  last_verified: '2026-12-01',
  key_facts: [
    { label: 'Pricing', value: 'The public tool is free' },
    'Reviewed on a schedule',
  ],
  faqs: [
    { question: 'Can I cancel anytime?', answer: 'Yes, from the admin console.' },
  ],
}

describe('site-owned starter templates render Entry.Data', () => {
  it('renders the comparison starter data (table + shared GEO sections)', async () => {
    const view = renderAt(
      '/guides/comparison-example',
      <ContentEntry
        collection="guides"
        basePath="/guides"
        lang="en"
        defaultLang="en"
        template="comparison"
        entry={{
          ...BASE_ENTRY,
          slug: 'comparison-example',
          template: 'comparison',
          data: {
            ...SHARED_DATA,
            columns: ['Manual workflow', 'Agent workflow'],
            rows: [{ label: 'Setup time', values: ['Minutes', 'One API token'] }],
          },
        }}
      />,
    )
    await screen.findByRole('heading', { name: 'Starter Entry' })
    expect(view.container.querySelector('main')).toHaveAttribute('data-template', 'comparison')
    expect(screen.getByRole('region', { name: 'Comparison' })).toBeInTheDocument()
    expect(screen.getByText('Agent workflow')).toBeInTheDocument()
    expect(screen.getByText('One API token')).toBeInTheDocument()
    expect(screen.getByRole('region', { name: 'Key facts' })).toBeInTheDocument()
    expect(screen.getByText('The public tool is free')).toBeInTheDocument()
    expect(screen.getByRole('region', { name: 'Frequently asked questions' })).toBeInTheDocument()
    expect(screen.getByText(/Last verified:/)).toBeInTheDocument()
    expect(view.container.querySelector('.content-article')?.innerHTML).toContain('Starter body')

    await waitFor(() =>
      expect(document.head.querySelector('script[type="application/ld+json"]')).not.toBeNull(),
    )
    const nodes = JSON.parse(
      document.head.querySelector('script[type="application/ld+json"]')!.textContent ?? '[]',
    ) as Record<string, unknown>[]
    expect(nodes.filter((n) => n['@type'] === 'FAQPage')).toHaveLength(1)
  })

  it('renders the alternative starter data (overview, fit lists, extras)', async () => {
    renderAt(
      '/guides/alternative-example',
      <ContentEntry
        collection="guides"
        basePath="/guides"
        lang="en"
        defaultLang="en"
        template="alternative"
        entry={{
          ...BASE_ENTRY,
          slug: 'alternative-example',
          template: 'alternative',
          data: {
            ...SHARED_DATA,
            alternative_to: 'Spreadsheet checklist',
            summary: 'A browser-based workflow for repeatable checks.',
            columns: ['This site', 'Spreadsheet checklist'],
            rows: [{ label: 'Access', values: ['Open in the browser', 'Shared file'] }],
            best_for: ['One-off tasks that stay on the device'],
            considerations: ['No account sync between devices'],
          },
        }}
      />,
    )
    await screen.findByRole('heading', { name: 'Starter Entry' })
    expect(screen.getByText('Alternative to Spreadsheet checklist')).toBeInTheDocument()
    expect(screen.getByText('A browser-based workflow for repeatable checks.')).toBeInTheDocument()
    expect(screen.getByRole('heading', { name: 'Best for' })).toBeInTheDocument()
    expect(screen.getByText('One-off tasks that stay on the device')).toBeInTheDocument()
    expect(screen.getByRole('heading', { name: 'Considerations' })).toBeInTheDocument()
    expect(screen.getByText('No account sync between devices')).toBeInTheDocument()
    expect(screen.getByRole('region', { name: 'Key facts' })).toBeInTheDocument()
    expect(screen.getByRole('region', { name: 'Frequently asked questions' })).toBeInTheDocument()
  })
})
