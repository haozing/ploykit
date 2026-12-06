import '@testing-library/jest-dom/vitest'
import { render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { ConfirmProvider } from '@ploykit/ui'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { BlogAdminEditor } from './BlogAdmin'

/**
 * The editor route is reused when a translation link switches lang/slug.
 * Regression (audit 2026-12-06): the form was hydrated once, so opening A,
 * switching to B and saving wrote A's fields to B's URL — overwriting B.
 */

const h = vi.hoisted(() => ({
  params: { lang: 'zh-CN', slug: 'one' } as { lang?: string; slug?: string },
  puts: [] as { url: string; body: any }[],
}))

vi.mock('@tanstack/react-router', async () => {
  const React = await import('react')
  return {
    useParams: () => h.params,
    useNavigate: () => async () => {},
    Link: ({ to, children, ...rest }: any) =>
      React.createElement('a', { href: String(to), ...rest }, children),
  }
})

const postA = {
  slug: 'one', title: 'A title', excerpt: 'a', content: 'A body', body_format: 'markdown',
  status: 'draft', seo_title: '', keywords: '', description: '', cover_url: '',
  tags: [], lang: 'zh-CN', translation_key: 'group', source: 'admin:u', external_id: '',
  content_hash: 'h', redirect_from: [], published_at: null,
  created_at: '2026-01-01T00:00:00Z', updated_at: '2026-01-01T00:00:00Z',
}
const postB = { ...postA, slug: 'two', title: 'B title', content: 'B body', lang: 'en' }

const api = vi.hoisted(() => ({
  get: vi.fn(async (url: string) => {
    if (url.includes('/api/admin/blog/config')) {
      return { defaultLang: 'zh-CN', languages: ['zh-CN', 'en'] }
    }
    if (url.includes('/posts/two')) {
      return { post: postB, translations: [{ lang: 'zh-CN', slug: 'one' }, { lang: 'en', slug: 'two' }] }
    }
    return { post: postA, translations: [{ lang: 'zh-CN', slug: 'one' }, { lang: 'en', slug: 'two' }] }
  }),
  put: vi.fn(async (url: string, body: unknown) => {
    h.puts.push({ url, body })
    return { post: { ...postB, ...(body as object) } }
  }),
  post: vi.fn(async () => ({ post: postB })),
  delete: vi.fn(async () => undefined),
}))

vi.mock('@ploykit/hooks', async (orig) => {
  const actual = await orig<typeof import('@ploykit/hooks')>()
  return { ...actual, useApi: () => api }
})

function tree(qc: QueryClient) {
  return (
    <QueryClientProvider client={qc}>
      <ConfirmProvider>
        <BlogAdminEditor />
      </ConfirmProvider>
    </QueryClientProvider>
  )
}

function mount() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false, gcTime: 0 } } })
  return { qc, ...render(tree(qc)) }
}

afterEach(() => {
  h.params = { lang: 'zh-CN', slug: 'one' }
  h.puts.length = 0
  api.put.mockClear()
})

describe('BlogAdminEditor route switching', () => {
  it('re-hydrates the form and saves to the row in the URL after switching translation', async () => {
    const view = mount()
    const title = await screen.findByLabelText('标题')
    await waitFor(() => expect(title).toHaveValue('A title'))
    const body = document.querySelector('textarea.font-mono') as HTMLTextAreaElement
    expect(body).toHaveValue('A body')

    h.params = { lang: 'en', slug: 'two' }
    view.rerender(tree(view.qc))

    await waitFor(() => expect(screen.getByLabelText('标题')).toHaveValue('B title'))
    expect(document.querySelector('textarea.font-mono')).toHaveValue('B body')

    screen.getByRole('button', { name: '保存' }).click()
    await waitFor(() => expect(h.puts).toHaveLength(1))
    expect(h.puts[0].url).toContain('/posts/two?lang=en')
    expect(h.puts[0].body.title).toBe('B title')
    expect(h.puts[0].body.content).toBe('B body')
  })
})
