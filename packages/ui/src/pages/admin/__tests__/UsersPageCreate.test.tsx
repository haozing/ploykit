
import '@testing-library/jest-dom/vitest'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { RouterTestHarness } from '../../../router'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { describe, it, expect, vi, beforeEach } from 'vitest'

const mockedGet = vi.hoisted(() => vi.fn())
const mockedPost = vi.hoisted(() => vi.fn())
const mockedPatch = vi.hoisted(() => vi.fn())
const toastMocks = vi.hoisted(() => ({
  success: vi.fn(),
  error: vi.fn(),
  info: vi.fn(),
}))
const confirmMock = vi.hoisted(() => vi.fn())
const ApiErrorClass = vi.hoisted(
  () =>
    class ApiError extends Error {
      status: number
      code: string
      constructor(status: number, code: string, message: string) {
        super(message)
        this.status = status
        this.code = code
      }
    },
)
vi.mock('@ploykit/client', () => ({
  api: {
    get: mockedGet,
    put: vi.fn(),
    post: mockedPost,
    patch: mockedPatch,
    delete: vi.fn(),
  },
  ApiError: ApiErrorClass,
}))
vi.mock('../../../../../hooks/src/hooks/useApi', () => ({
  useApi: () => ({
    get: mockedGet,
    put: vi.fn(),
    post: mockedPost,
    patch: mockedPatch,
    delete: vi.fn(),
  }),
  ApiError: ApiErrorClass,
}))
vi.mock('../../../../../hooks/src/hooks/useAuth', () => ({
  useAuth: () => ({
    user: { id: 'me-1', email: 'admin@audit.local', is_platform_admin: true },
    loading: false,
    refresh: vi.fn(),
    logout: vi.fn(),
    workspaces: [],
  }),
}))
vi.mock('../../../components/ConfirmDialog', () => ({
  useConfirm: () => confirmMock,
}))
vi.mock('../../../components/toast', () => ({ toast: toastMocks }))

import { UsersPage } from '../UsersPage'

const ME = {
  id: 'me-1',
  email: 'admin@audit.local',
  display_name: 'Admin',
  status: 'active',
  is_platform_admin: true,
  email_verified: true,
  created_at: '2026-09-01T00:00:00Z',
}

function renderPage() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(
    <RouterTestHarness initialEntries={['/admin/users']}>
      <QueryClientProvider client={qc}>
        <UsersPage />
      </QueryClientProvider>
    </RouterTestHarness>,
  )
}

beforeEach(() => {
  mockedGet.mockReset().mockResolvedValue({ items: [ME], total: 1 })
  mockedPost.mockReset()
  mockedPatch.mockReset().mockResolvedValue({})
  toastMocks.success.mockReset()
  toastMocks.error.mockReset()
  confirmMock.mockReset().mockResolvedValue(true)
})

describe('UsersPage 新建用户', () => {
  it('点击“New user”打开 Dialog，提交 POST /api/admin/users 成功 → toast + 关闭 + 失效列表', async () => {
    mockedPost.mockResolvedValueOnce({
      id: 'u-new',
      email: 'new@example.com',
      display_name: 'New Person',
      status: 'active',
      is_platform_admin: false,
      email_verified: false,
      created_at: '2026-12-16T00:00:00Z',
    })
    renderPage()
    await screen.findAllByText('admin@audit.local')

    fireEvent.click(screen.getByRole('button', { name: /New user/ }))
    const emailInput = await screen.findByLabelText(/Email/)
    fireEvent.change(emailInput, { target: { value: ' new@example.com ' } })
    fireEvent.change(screen.getByLabelText(/Display name/), { target: { value: ' New Person ' } })
    fireEvent.change(screen.getByLabelText(/Initial password/), {
      target: { value: 'StrongPass123!' },
    })
    fireEvent.click(screen.getByRole('button', { name: 'Create user' }))

    await waitFor(() =>
      expect(mockedPost).toHaveBeenCalledWith('/api/admin/users', {
        email: 'new@example.com',
        password: 'StrongPass123!',
        display_name: 'New Person',
      }),
    )
    await waitFor(() =>
      expect(toastMocks.success).toHaveBeenCalledWith('User new@example.com created'),
    )
    await waitFor(() => expect(screen.queryByLabelText(/Initial password/)).not.toBeInTheDocument())
    await waitFor(() => expect(mockedGet.mock.calls.length).toBeGreaterThan(1))
  })

  it('服务端错误（ApiError 409）→ toast.error(apiErrorMessage)，Dialog 保持打开', async () => {
    mockedPost.mockRejectedValueOnce(new ApiErrorClass(409, 'E_CONFLICT', 'email already registered'))
    renderPage()
    await screen.findAllByText('admin@audit.local')

    fireEvent.click(screen.getByRole('button', { name: /New user/ }))
    fireEvent.change(await screen.findByLabelText(/Email/), { target: { value: 'dup@example.com' } })
    fireEvent.change(screen.getByLabelText(/Display name/), { target: { value: 'Dup' } })
    fireEvent.change(screen.getByLabelText(/Initial password/), {
      target: { value: 'StrongPass123!' },
    })
    fireEvent.click(screen.getByRole('button', { name: 'Create user' }))

    await waitFor(() =>
      expect(toastMocks.error).toHaveBeenCalledWith(
        'This email is already registered. Sign in directly or try another email',
      ),
    )
    expect(toastMocks.success).not.toHaveBeenCalled()
    expect(screen.getByLabelText(/Initial password/)).toBeInTheDocument()
  })

  it('必填项为空 → 不调用 API 并提示错误', async () => {
    renderPage()
    await screen.findAllByText('admin@audit.local')

    fireEvent.click(screen.getByRole('button', { name: /New user/ }))
    await screen.findByLabelText(/Email/)
    fireEvent.click(screen.getByRole('button', { name: 'Create user' }))

    await waitFor(() =>
      expect(toastMocks.error).toHaveBeenCalledWith('Email, display name and password are required'),
    )
    expect(mockedPost).not.toHaveBeenCalled()
  })
})
