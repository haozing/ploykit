import '@testing-library/jest-dom/vitest'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { RouterTestHarness } from '../../../router'
import { UiLangProvider } from '../../../i18n'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { describe, it, expect, vi, beforeEach } from 'vitest'

const mockedGet = vi.hoisted(() => vi.fn())
const mockedPut = vi.hoisted(() => vi.fn())
const mockedPost = vi.hoisted(() => vi.fn())
const mockedPatch = vi.hoisted(() => vi.fn())
const mockedDelete = vi.hoisted(() => vi.fn())
const toastMocks = vi.hoisted(() => ({
  success: vi.fn(),
  error: vi.fn(),
  info: vi.fn(),
}))
const confirmMock = vi.hoisted(() => vi.fn())

vi.mock('@ploykit/client', () => ({
  api: {
    get: mockedGet,
    put: mockedPut,
    post: mockedPost,
    patch: mockedPatch,
    delete: mockedDelete,
  },
  apiFetch: vi.fn(),
  isApiError: vi.fn(() => false),
  WsClient: class WsClient {},
  ApiError: class ApiError extends Error {
    status: number
    code: string
    constructor(status: number, code: string, message: string) {
      super(message)
      this.status = status
      this.code = code
    }
  },
}))
vi.mock('../../../components/toast', () => ({ toast: toastMocks }))
vi.mock('../../../components/ConfirmDialog', () => ({
  useConfirm: () => confirmMock,
}))

import {
  ContentAdminEditor,
  ContentAdminList,
  ContentAdminNew,
} from '../ContentAdminPage'

const ENTRY_ID = '11111111-1111-1111-1111-111111111111'

const ENTRY = {
  id: ENTRY_ID,
  collection: 'guides',
  slug: 'hello',
  title: 'Hello Entry',
  excerpt: 'Excerpt',
  content: '## body',
  body_format: 'markdown',
  status: 'published',
  seo_title: 'SEO Hello',
  keywords: 'k1',
  description: 'Desc',
  cover_url: '/uploads/c.jpg',
  tags: ['guides'],
  template: 'comparison',
  data: { k: 'v' },
  lang: 'zh-CN',
  translation_key: 'tk-1',
  source: 'admin:u1',
  external_id: 'ext-1',
  content_hash: 'abcdef0123456789',
  redirect_from: ['old-one'],
  published_at: '2026-12-06T08:00:00Z',
  created_at: '2026-12-05T08:00:00Z',
  updated_at: '2026-12-07T09:00:00Z',
}

const ROW = {
  id: ENTRY_ID,
  collection: 'guides',
  slug: 'hello',
  title: 'Hello Entry',
  status: 'draft',
  lang: 'zh-CN',
  tags: ['guides'],
  source: 'admin:u1',
  template: 'article',
  translation_key: 'tk-1',
  published_at: null,
  updated_at: '2026-12-07T09:00:00Z',
}

const CONFIG = {
  collection: 'guides',
  basePath: '/guides',
  pageSize: 12,
  tags: true,
  defaultLang: 'zh-CN',
  languages: ['zh-CN', 'en'],
}

function renderWithProviders(path: string, node: React.ReactNode) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(
    <UiLangProvider lang="zh">
      <RouterTestHarness initialEntries={[path]}>
        <QueryClientProvider client={qc}>{node}</QueryClientProvider>
      </RouterTestHarness>
    </UiLangProvider>,
  )
}

beforeEach(() => {
  mockedGet.mockReset()
  mockedPut.mockReset()
  mockedPost.mockReset()
  mockedPatch.mockReset()
  mockedDelete.mockReset()
  toastMocks.success.mockReset()
  toastMocks.error.mockReset()
  toastMocks.info.mockReset()
  confirmMock.mockReset().mockResolvedValue(true)
})

describe('ContentAdminList', () => {
  beforeEach(() => {
    mockedGet.mockImplementation(async (path: string) => {
      if (path.startsWith('/api/content/guides/admin/entries?')) {
        return {
          items: [ROW],
          page: 1,
          totalPages: 2,
          defaultLang: 'zh-CN',
          collection: 'guides',
        }
      }
      throw new Error('unexpected GET ' + path)
    })
  })

  it('loads the collection list and links to new/edit routes', async () => {
    renderWithProviders('/admin/content/guides', <ContentAdminList collection="guides" />)
    await screen.findByText('Hello Entry')

    expect(mockedGet).toHaveBeenCalledWith(
      '/api/content/guides/admin/entries?status=draft&lang=&page=1',
    )
    expect(screen.getByRole('link', { name: '新建内容' })).toHaveAttribute(
      'href',
      '/admin/content/guides/new',
    )
    expect(screen.getByRole('link', { name: '编辑' })).toHaveAttribute(
      'href',
      `/admin/content/guides/edit/${ENTRY_ID}`,
    )
    expect(screen.queryByText('comparison')).toBeNull()
    expect(screen.getByText('article')).toBeInTheDocument()
    expect(screen.getByText('guides')).toBeInTheDocument()
    expect(screen.getByRole('heading', { name: 'Guides' })).toBeInTheDocument()
    expect(screen.getByText(/\/api\/content\/guides\/ingest/)).toBeInTheDocument()
  })

  it('refetches with status/page filters and supports a custom adminPath', async () => {
    renderWithProviders(
      '/admin/guides-content',
      <ContentAdminList collection="guides" adminPath="/admin/guides-content" />,
    )
    await screen.findByText('Hello Entry')
    expect(screen.getByRole('link', { name: '新建内容' })).toHaveAttribute(
      'href',
      '/admin/guides-content/new',
    )

    fireEvent.click(screen.getByRole('button', { name: '已发布' }))
    await waitFor(() =>
      expect(mockedGet).toHaveBeenCalledWith(
        '/api/content/guides/admin/entries?status=published&lang=&page=1',
      ),
    )

    fireEvent.click(await screen.findByRole('button', { name: '下一页' }))
    await waitFor(() =>
      expect(mockedGet).toHaveBeenCalledWith(
        '/api/content/guides/admin/entries?status=published&lang=&page=2',
      ),
    )
    await waitFor(() =>
      expect(screen.getByText((_, el) => el?.textContent === '第 2 / 2 页')).toBeInTheDocument(),
    )
  })

  it('shows an empty state when the collection has no entries', async () => {
    mockedGet.mockResolvedValue({
      items: [],
      page: 1,
      totalPages: 0,
      defaultLang: 'zh-CN',
      collection: 'guides',
    })
    renderWithProviders('/admin/content/guides', <ContentAdminList collection="guides" />)
    await screen.findByText('没有内容')
    expect(screen.getByText(/等待 AI 投递第一篇 Markdown/)).toBeInTheDocument()
  })

  it('shows an error state with retry when the list request fails', async () => {
    mockedGet.mockRejectedValue(new Error('boom'))
    renderWithProviders('/admin/content/guides', <ContentAdminList collection="guides" />)
    await screen.findByText('内容列表加载失败：boom')
  })
})

describe('ContentAdminEditor', () => {
  beforeEach(() => {
    mockedGet.mockImplementation(async (path: string) => {
      if (path === '/api/content/guides/admin/config') return CONFIG
      if (path === `/api/content/guides/admin/entries/${ENTRY_ID}`) {
        return {
          entry: ENTRY,
          translations: [
            { lang: 'zh-CN', slug: 'hello' },
            { lang: 'en', slug: 'hello-en' },
          ],
        }
      }
      throw new Error('unexpected GET ' + path)
    })
    mockedPut.mockImplementation(async (_path: string, body: Record<string, unknown>) => ({
      entry: { ...ENTRY, title: String(body.title), slug: String(body.slug) },
    }))
    mockedPost.mockImplementation(async (path: string, body?: unknown) => {
      if (path.endsWith('/config')) return CONFIG
      if (path === '/api/content/guides/admin/preview') {
        return { html: '<p>previewed</p>' }
      }
      if (path === '/api/content/guides/admin/assets') {
        return { key: 'k', url: '/uploads/content/guides/assets/c.png', size: 1 }
      }
      if (path.endsWith('/publish')) {
        return { entry: { ...ENTRY, status: 'published' } }
      }
      if (path.endsWith('/unpublish')) {
        return { entry: { ...ENTRY, status: 'draft' } }
      }
      if (path === '/api/content/guides/admin/entries') {
        const b = (body ?? {}) as Record<string, unknown>
        return {
          entry: {
            ...ENTRY,
            id: 'new-uuid',
            title: String(b.title),
            slug: String(b.slug),
            status: 'draft',
            lang: String(b.lang),
          },
        }
      }
      throw new Error('unexpected POST ' + path)
    })
    mockedDelete.mockResolvedValue(undefined)
  })

  it('hydrates the form from the entry detail and translation group', async () => {
    renderWithProviders(
      `/admin/content/guides/edit/${ENTRY_ID}`,
      <ContentAdminEditor collection="guides" entryId={ENTRY_ID} />,
    )
    const titleInput = await screen.findByDisplayValue('Hello Entry')
    expect(titleInput).toHaveValue('Hello Entry')
    expect(screen.getByLabelText('Slug')).toHaveValue('hello')
    expect(screen.getByLabelText('标签（逗号分隔，ASCII slug）')).toHaveValue('guides')
    expect(screen.getByLabelText('模板（template）')).toHaveValue('comparison')
    expect(screen.getByLabelText('模板数据（JSON）')).toHaveValue(JSON.stringify({ k: 'v' }, null, 2))
    expect(screen.getByLabelText('语言')).toHaveValue('zh-CN')
    expect(screen.getByLabelText('语言')).toBeDisabled()
    expect(screen.getByLabelText('旧 slug（逗号分隔，发布后 301）')).toHaveValue('old-one')
    expect(screen.getByText(/translation_key=tk-1/)).toBeInTheDocument()
    expect(screen.getByText('en · hello-en')).toBeInTheDocument()
  })

  it('saves via PUT with the full EntryInput payload including template/data', async () => {
    renderWithProviders(
      `/admin/content/guides/edit/${ENTRY_ID}`,
      <ContentAdminEditor collection="guides" entryId={ENTRY_ID} />,
    )
    await screen.findByDisplayValue('Hello Entry')
    fireEvent.change(screen.getByLabelText('标题'), { target: { value: 'Updated Entry' } })
    fireEvent.click(screen.getByRole('button', { name: '保存' }))

    await waitFor(() => expect(mockedPut).toHaveBeenCalledTimes(1))
    expect(mockedPut).toHaveBeenCalledWith(
      `/api/content/guides/admin/entries/${ENTRY_ID}`,
      {
        title: 'Updated Entry',
        slug: 'hello',
        excerpt: 'Excerpt',
        content: '## body',
        body_format: 'markdown',
        seo_title: 'SEO Hello',
        keywords: 'k1',
        description: 'Desc',
        cover_url: '/uploads/c.jpg',
        tags: ['guides'],
        lang: 'zh-CN',
        translation_key: 'tk-1',
        redirect_from: ['old-one'],
        template: 'comparison',
        data: { k: 'v' },
      },
    )
    await waitFor(() => expect(toastMocks.success).toHaveBeenCalledWith('已保存'))
  })

  it('publishes by saving first and then posting to /publish', async () => {
    renderWithProviders(
      `/admin/content/guides/edit/${ENTRY_ID}`,
      <ContentAdminEditor collection="guides" entryId={ENTRY_ID} />,
    )
    await screen.findByDisplayValue('Hello Entry')
    fireEvent.click(screen.getByRole('button', { name: '发布' }))

    await waitFor(() =>
      expect(mockedPut).toHaveBeenCalledTimes(1),
    )
    await waitFor(() =>
      expect(mockedPost).toHaveBeenCalledWith(
        `/api/content/guides/admin/entries/${ENTRY_ID}/publish`,
        undefined,
      ),
    )
    expect(toastMocks.success).toHaveBeenCalledWith('已发布（缓存已失效）')
  })

  it('unpublishes and deletes by UUID', async () => {
    renderWithProviders(
      `/admin/content/guides/edit/${ENTRY_ID}`,
      <ContentAdminEditor collection="guides" entryId={ENTRY_ID} />,
    )
    await screen.findByDisplayValue('Hello Entry')

    fireEvent.click(screen.getByRole('button', { name: '下架' }))
    await waitFor(() =>
      expect(mockedPost).toHaveBeenCalledWith(
        `/api/content/guides/admin/entries/${ENTRY_ID}/unpublish`,
        undefined,
      ),
    )
    expect(toastMocks.success).toHaveBeenCalledWith('已下架（公开页 404，缓存已失效）')

    fireEvent.click(screen.getByRole('button', { name: '删除' }))
    await waitFor(() => expect(confirmMock).toHaveBeenCalled())
    await waitFor(() =>
      expect(mockedDelete).toHaveBeenCalledWith(
        `/api/content/guides/admin/entries/${ENTRY_ID}`,
        undefined,
      ),
    )
    expect(toastMocks.success).toHaveBeenCalledWith('已删除')
  })

  it('renders a sanitized preview via POST /preview', async () => {
    const view = renderWithProviders(
      `/admin/content/guides/edit/${ENTRY_ID}`,
      <ContentAdminEditor collection="guides" entryId={ENTRY_ID} />,
    )
    await screen.findByDisplayValue('Hello Entry')
    fireEvent.click(screen.getByRole('button', { name: '渲染预览' }))

    await waitFor(() =>
      expect(mockedPost).toHaveBeenCalledWith('/api/content/guides/admin/preview', {
        content: '## body',
        body_format: 'markdown',
      }),
    )
    await waitFor(() => {
      const preview = view.container.querySelector('.content-article')
      expect(preview?.innerHTML).toContain('<p>previewed</p>')
    })
  })

  it('uploads a cover asset through POST /assets and fills cover_url', async () => {
    const view = renderWithProviders(
      `/admin/content/guides/edit/${ENTRY_ID}`,
      <ContentAdminEditor collection="guides" entryId={ENTRY_ID} />,
    )
    await screen.findByDisplayValue('Hello Entry')
    const file = new File(['img'], 'cover.png', { type: 'image/png' })
    fireEvent.change(screen.getByLabelText(/或上传图片/), {
      target: { files: [file] },
    })

    await waitFor(() =>
      expect(mockedPost).toHaveBeenCalledWith(
        '/api/content/guides/admin/assets',
        expect.any(FormData),
      ),
    )
    const [, fd] = mockedPost.mock.calls.find(
      (c) => c[0] === '/api/content/guides/admin/assets',
    )!
    expect((fd as FormData).get('file')).toBeInstanceOf(File)
    await waitFor(() =>
      expect(view.getByLabelText('封面 URL')).toHaveValue(
        '/uploads/content/guides/assets/c.png',
      ),
    )
    expect(toastMocks.success).toHaveBeenCalledWith('封面已上传，保存后生效')
  })

  it('shows a load error when the entry request fails', async () => {
    mockedGet.mockImplementation(async (path: string) => {
      if (path === '/api/content/guides/admin/config') return CONFIG
      throw new Error('missing')
    })
    renderWithProviders(
      `/admin/content/guides/edit/${ENTRY_ID}`,
      <ContentAdminEditor collection="guides" entryId={ENTRY_ID} />,
    )
    await screen.findByText('内容加载失败：missing')
  })
})

describe('ContentAdminNew', () => {
  beforeEach(() => {
    mockedGet.mockImplementation(async (path: string) => {
      if (path === '/api/content/guides/admin/config') return CONFIG
      throw new Error('unexpected GET ' + path)
    })
    mockedPost.mockImplementation(async (path: string, body?: unknown) => {
      if (path === '/api/content/guides/admin/entries') {
        const b = (body ?? {}) as Record<string, unknown>
        return {
          entry: {
            ...ENTRY,
            id: 'new-uuid',
            title: String(b.title),
            slug: String(b.slug),
            status: 'draft',
            template: String(b.template),
            data: b.data,
            tags: b.tags,
          },
        }
      }
      throw new Error('unexpected POST ' + path)
    })
  })

  it('creates a draft via POST /entries with defaults and disables publish', async () => {
    renderWithProviders('/admin/content/guides/new', <ContentAdminNew collection="guides" />)
    const titleInput = await screen.findByLabelText('标题')
    expect(screen.getByRole('button', { name: '发布' })).toBeDisabled()
    expect(screen.queryByRole('button', { name: '删除' })).toBeNull()

    fireEvent.change(titleInput, { target: { value: 'New Entry' } })
    fireEvent.change(screen.getByLabelText('Slug'), { target: { value: 'new-entry' } })
    fireEvent.click(screen.getByRole('button', { name: '保存' }))

    await waitFor(() =>
      expect(mockedPost).toHaveBeenCalledWith('/api/content/guides/admin/entries', {
        title: 'New Entry',
        slug: 'new-entry',
        excerpt: '',
        content: '',
        body_format: 'markdown',
        seo_title: '',
        keywords: '',
        description: '',
        cover_url: '',
        tags: [],
        lang: 'zh-CN',
        translation_key: '',
        redirect_from: [],
        template: 'article',
        data: {},
      }),
    )
    await waitFor(() => expect(toastMocks.success).toHaveBeenCalledWith('草稿已创建'))
  })

  it('rejects invalid data JSON before posting', async () => {
    renderWithProviders('/admin/content/guides/new', <ContentAdminNew collection="guides" />)
    await screen.findByLabelText('标题')
    fireEvent.change(screen.getByLabelText('模板数据（JSON）'), {
      target: { value: 'not-json' },
    })
    fireEvent.click(screen.getByRole('button', { name: '保存' }))
    await waitFor(() =>
      expect(toastMocks.error).toHaveBeenCalledWith(
        expect.stringContaining('创建失败：data 不是合法 JSON'),
        expect.anything(),
      ),
    )
    expect(mockedPost).not.toHaveBeenCalled()
  })
})
