import '@testing-library/jest-dom/vitest'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { RouterTestHarness, useLocation } from '../../../router'
import { describe, it, expect, vi, beforeEach } from 'vitest'
import { ApiError } from '@ploykit/client'
import { MembersPage } from '../MembersPage'



const apiMocks = vi.hoisted(() => ({
  get: vi.fn(),
  post: vi.fn(),
  put: vi.fn(),
  patch: vi.fn(),
  delete: vi.fn(),
}))
vi.mock('../../../../../hooks/src/hooks/useApi', () => ({ useApi: () => apiMocks }))

const wsMocks = vi.hoisted(() => ({ role: 'owner' as string }))
vi.mock('../../../../../hooks/src/hooks/useWorkspace', () => ({
  useWorkspace: () => ({
    current: { id: 'ws-1', name: 'Acme', slug: 'acme', plan_code: 'free', role: wsMocks.role },
    switchTo: vi.fn(),
    clear: vi.fn(),
  }),
}))

const toastMocks = vi.hoisted(() => ({
  success: vi.fn(), error: vi.fn(), info: vi.fn(),
}))
vi.mock('../../../components/toast', () => ({ toast: toastMocks }))

vi.mock('../../../components/ConfirmDialog', () => ({
  useConfirm: () => async () => true,
}))


const locationLog: string[] = []
function LocationProbe() {
  const loc = useLocation()
  locationLog.push(`${loc.pathname}${loc.search}`)
  return null
}

function renderPage(initialEntries?: string[]) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(
    <QueryClientProvider client={qc}>
      <RouterTestHarness initialEntries={initialEntries}>
        <LocationProbe />
        <MembersPage />
      </RouterTestHarness>
    </QueryClientProvider>,
  )
}

const member = {
  user_id: 'u-1', email: 'owner@example.com', display_name: 'Owner',
  role: 'owner', created_at: '2026-01-01T00:00:00Z',
}
const admin = {
  user_id: 'u-2', email: 'admin@example.com', display_name: 'Admin',
  role: 'admin', created_at: '2026-02-01T00:00:00Z',
}
const invitation = {
  id: 'inv-1', workspace_id: 'ws-1', email: 'new@example.com', role: 'member',
  status: 'pending', expires_at: '2026-12-01T00:00:00Z', created_at: '2026-06-01T00:00:00Z',
}
const shareLink = {
  id: 'link-1', code_prefix: 'abcd', role: 'member', max_uses: 10, uses: 2,
  expires_at: '2026-12-01T00:00:00Z', created_at: '2026-06-01T00:00:00Z',
}

beforeEach(() => {
  vi.clearAllMocks()
  locationLog.length = 0
  wsMocks.role = 'owner'
  
  apiMocks.get.mockImplementation(async (path: string) => {
    if (path.startsWith('/api/workspaces/ws-1/members')) {
      return { items: [member, admin], total: 2 }
    }
    if (path.startsWith('/api/workspaces/ws-1/invitations')) {
      return { items: [invitation], total: 1 }
    }
    if (path.startsWith('/api/workspaces/ws-1/share-links')) {
      return { items: [shareLink], total: 1 }
    }
    throw new Error('unexpected GET ' + path)
  })
  apiMocks.post.mockResolvedValue({})
  apiMocks.patch.mockResolvedValue({})
  apiMocks.delete.mockResolvedValue({})
})

describe('MembersPage', () => {
  it('加载后渲染成员表（邮箱/角色 + 分页底栏总数来自信封 total）', async () => {
    renderPage()
    expect(await screen.findByText('owner@example.com')).toBeInTheDocument()
    expect(screen.getByText('admin@example.com')).toBeInTheDocument()
    // 角色徽章 en 'Owner' 与 fixture display_name 'Owner' 同名——断言至少渲染（角色列走 ROLE_LABEL）
    expect(screen.getAllByText('Owner').length).toBeGreaterThan(0)

    // 分页底栏整行由 paginationTotal 渲染为单个文本节点（kit 文案可整体覆盖），
    // 信封 total=2 体现在行文案里。
    expect(await screen.findByText('2 items · page 1 of 1')).toBeInTheDocument()
  })

  it('邀请成员：提交正确的 path 与 payload', async () => {
    renderPage()
    fireEvent.click(await screen.findByRole('button', { name: /Invite member/ }))

    const emailInput = await screen.findByLabelText('Email')
    fireEvent.change(emailInput, { target: { value: 'new@example.com' } })
    fireEvent.click(screen.getByRole('button', { name: 'Send invitation' }))

    await waitFor(() =>
      expect(apiMocks.post).toHaveBeenCalledWith(
        '/api/workspaces/ws-1/invitations',
        { email: 'new@example.com', role: 'member' },
      ),
    )
    await waitFor(() => expect(toastMocks.success).toHaveBeenCalled())
  })

  it('移除成员 409（last owner）→ 透出冲突文案', async () => {
    apiMocks.delete.mockRejectedValue(
      new ApiError(409, 'E_CONFLICT', 'cannot remove the last owner'),
    )
    renderPage()
    await screen.findByText('admin@example.com')

    fireEvent.click(screen.getByRole('button', { name: /More actions/ }))
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Remove member' }))
    await waitFor(() => expect(toastMocks.error).toHaveBeenCalled())
    expect(toastMocks.error.mock.calls[0][0]).toContain('transfer ownership or delete the workspace first')
  })

  it('角色变更 Select 走 PATCH members/{userId} {role}', async () => {
    renderPage()
    const trigger = await screen.findByRole('combobox', { name: /Change role for admin@example.com/ })
    fireEvent.click(trigger)
    const option = await screen.findByRole('option', { name: 'Member' })

    
    fireEvent.pointerDown(option, { button: 0, pointerType: 'mouse' })
    fireEvent.pointerUp(option, { button: 0, pointerType: 'mouse' })
    fireEvent.click(option)

    await waitFor(() =>
      expect(apiMocks.patch).toHaveBeenCalledWith(
        '/api/workspaces/ws-1/members/u-2',
        { role: 'member' },
      ),
    )
  })

  
  it('owner：member/admin 行出现"转让所有权"→ ImpactConfirmation 勾选后 POST transfer-ownership', async () => {
    renderPage()
    await screen.findByText('admin@example.com')


    fireEvent.click(screen.getByRole('button', { name: /More actions/ }))
    const transferItem = screen.getByRole('menuitem', { name: 'Transfer ownership' })
    expect(screen.getAllByRole('menuitem', { name: 'Transfer ownership' })).toHaveLength(1)
    fireEvent.click(transferItem)


    expect(await screen.findByText('Transfer ownership to admin@example.com')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('checkbox', { name: 'I understand and accept the impacts above' }))
    fireEvent.click(screen.getByRole('button', { name: 'Confirm transfer' }))

    await waitFor(() =>
      expect(apiMocks.post).toHaveBeenCalledWith(
        '/api/workspaces/ws-1/transfer-ownership',
        { user_id: 'u-2' },
      ),
    )
    await waitFor(() => expect(toastMocks.success).toHaveBeenCalled())
  })

  it('转让所有权 409（目标已是 owner/钩子拦截）→ toast 透出本地化语义', async () => {
    apiMocks.post.mockRejectedValue(
      new ApiError(409, 'E_CONFLICT', 'target is already an owner'),
    )
    renderPage()
    await screen.findByText('admin@example.com')

    fireEvent.click(screen.getByRole('button', { name: /More actions/ }))
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Transfer ownership' }))
    fireEvent.click(await screen.findByRole('checkbox', { name: 'I understand and accept the impacts above' }))
    fireEvent.click(screen.getByRole('button', { name: 'Confirm transfer' }))

    await waitFor(() => expect(toastMocks.error).toHaveBeenCalled())
    
    
    expect(toastMocks.error.mock.calls[0][0]).toContain('already an owner')
  })

  it('转让所有权遇 403 E_REAUTH_REQUIRED → 弹 ReauthDialog → 确认密码后自动重试成功', async () => {
    let transferAttempts = 0
    apiMocks.post.mockImplementation(async (path: string) => {
      if (path === '/api/workspaces/ws-1/transfer-ownership') {
        transferAttempts += 1
        if (transferAttempts === 1) {
          throw new ApiError(403, 'E_REAUTH_REQUIRED', 'step-up authentication required', {
            max_age_seconds: 900, factor: 'password',
          })
        }
        return {}
      }
      if (path === '/auth/confirm-password') return { password_confirmed_at: '2026-12-24T00:00:00Z' }
      return {}
    })
    renderPage()
    await screen.findByText('admin@example.com')

    fireEvent.click(screen.getByRole('button', { name: /More actions/ }))
    fireEvent.click(await screen.findByRole('menuitem', { name: 'Transfer ownership' }))
    fireEvent.click(await screen.findByRole('checkbox', { name: 'I understand and accept the impacts above' }))
    fireEvent.click(screen.getByRole('button', { name: 'Confirm transfer' }))

    fireEvent.change(await screen.findByLabelText('Current password'), { target: { value: 'pw' } })
    fireEvent.click(screen.getByRole('button', { name: 'Verify and continue' }))

    await waitFor(() =>
      expect(apiMocks.post).toHaveBeenCalledWith('/auth/confirm-password', { password: 'pw' }),
    )
    await waitFor(() => expect(transferAttempts).toBe(2))
    await waitFor(() => expect(toastMocks.success).toHaveBeenCalled())
  })
})

describe('MembersPage 角色门控（member 只读）', () => {
  beforeEach(() => {
    wsMocks.role = 'member'
  })

  it('member：无邀请/加入码/更多操作菜单/撤销/角色变更控件，列表只读展示', async () => {
    renderPage()
    expect(await screen.findByText('owner@example.com')).toBeInTheDocument()

    expect(screen.queryByRole('button', { name: /Invite member/ })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /Create join code/ })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /More actions/ })).not.toBeInTheDocument()
    expect(screen.queryByRole('menuitem', { name: 'Remove member' })).not.toBeInTheDocument()
    expect(screen.queryByRole('menuitem', { name: 'Transfer ownership' })).not.toBeInTheDocument()

    expect(screen.queryByRole('combobox', { name: /Change role for admin@example.com/ })).not.toBeInTheDocument()
    expect(screen.getAllByText('Admin').length).toBeGreaterThan(0)
  })

  it('member：邀请/加入码两个 tab 无撤销按钮（只读）', async () => {
    renderPage()
    await screen.findByText('owner@example.com')
    fireEvent.click(screen.getByRole('tab', { name: /Invitations/ }))
    expect(await screen.findByText('new@example.com')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Revoke' })).not.toBeInTheDocument()

    fireEvent.click(screen.getByRole('tab', { name: /Join codes/ }))
    expect(await screen.findByText(/abcd/)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Revoke' })).not.toBeInTheDocument()
  })
})

describe('MembersPage 角色门控（admin 可管理但不可转让所有权）', () => {
  beforeEach(() => {
    wsMocks.role = 'admin'
  })

  it('admin：可见移除但无转让所有权（发起方必须是 owner，守卫在 workspace 域）', async () => {
    renderPage()
    await screen.findByText('admin@example.com')

    fireEvent.click(await screen.findByRole('button', { name: /More actions/ }))
    expect(screen.getByRole('menuitem', { name: 'Remove member' })).toBeInTheDocument()
    expect(screen.queryByRole('menuitem', { name: 'Transfer ownership' })).not.toBeInTheDocument()
  })
})

describe('MembersPage B7：邀请邮箱语义 type=email（zod 兜底保留）', () => {
  it('输入框 type=email + autoComplete；非法邮箱仍由 zod 拦截（不发请求）', async () => {
    renderPage()
    fireEvent.click(await screen.findByRole('button', { name: /Invite member/ }))

    const emailInput = await screen.findByLabelText('Email')
    expect(emailInput).toHaveAttribute('type', 'email')
    expect(emailInput).toHaveAttribute('autocomplete', 'email')

    expect(emailInput.closest('form')).toHaveAttribute('novalidate')

    fireEvent.change(emailInput, { target: { value: 'not-an-email' } })
    fireEvent.click(screen.getByRole('button', { name: 'Send invitation' }))
    expect(await screen.findByText('Invalid email address')).toBeInTheDocument()
    expect(apiMocks.post).not.toHaveBeenCalled()
  })
})

describe('MembersPage B9：加入码/邀请空态 hint 说明自助路径（同构）', () => {
  beforeEach(() => {
    apiMocks.get.mockImplementation(async (path: string) => {
      if (path.startsWith('/api/workspaces/ws-1/members')) {
        return { items: [member], total: 1 }
      }
      if (path.startsWith('/api/workspaces/ws-1/invitations')) {
        return { items: [], total: 0 }
      }
      if (path.startsWith('/api/workspaces/ws-1/share-links')) {
        return { items: [], total: 0 }
      }
      throw new Error('unexpected GET ' + path)
    })
  })

  it('加入码空态 hint 说明凭码自助加入；邀请空态 hint 说明定向邀请与加入码', async () => {
    renderPage()
    await screen.findByText('owner@example.com')

    fireEvent.click(screen.getByRole('tab', { name: /Join codes/ }))
    expect(
      await screen.findByText(/Join codes let multiple people join the workspace on their own/),
    ).toBeInTheDocument()


    fireEvent.click(screen.getByRole('tab', { name: /Invitations/ }))
    expect(
      await screen.findByText(/Direct invitations are delivered one-to-one by email/),
    ).toBeInTheDocument()
  })
})

describe('MembersPage K5：tab/分页状态进 URL（searchParams）', () => {
  it('默认无参数 → 成员 Tab；默认值不写入地址栏', async () => {
    renderPage()
    expect(await screen.findByText('owner@example.com')).toBeInTheDocument()
    expect(locationLog.at(-1)).toBe('/')
  })

  it('URL ?tab=share-links 直达加入码 Tab（刷新不回默认）', async () => {
    renderPage(['/?tab=share-links'])
    expect(await screen.findByText(/abcd/)).toBeInTheDocument()
  })

  it('非法 tab 参数回落成员 Tab；点击 Tab 写入地址栏', async () => {
    renderPage(['/?tab=bogus'])
    expect(await screen.findByText('owner@example.com')).toBeInTheDocument()
    
    expect(screen.queryByText('new@example.com')).not.toBeInTheDocument()

    fireEvent.click(screen.getByRole('tab', { name: /Invitations/ }))
    expect(await screen.findByText('new@example.com')).toBeInTheDocument()

    expect(locationLog.at(-1)).toBe('/?tab=invitations')
  })

  it('翻页写入页码参数（total 120 > 50/页 → 下一页可用）', async () => {
    apiMocks.get.mockImplementation(async (path: string) => {
      if (path.startsWith('/api/workspaces/ws-1/members')) {
        return { items: [member, admin], total: 120 }
      }
      if (path.startsWith('/api/workspaces/ws-1/invitations')) {
        return { items: [invitation], total: 1 }
      }
      if (path.startsWith('/api/workspaces/ws-1/share-links')) {
        return { items: [shareLink], total: 1 }
      }
      throw new Error('unexpected GET ' + path)
    })
    await renderPage()
    await screen.findByText('owner@example.com')

    fireEvent.click(screen.getByRole('button', { name: 'Next page' }))
    // 序列化器契约已由适配层修复（rawStringifySearch/rawParseSearch，
    // 数字参数不再被 JSON 引号包裹——RR 语义 ?mpage=2）。
    await waitFor(() => expect(locationLog.at(-1)).toBe('/?mpage=2'))
  })

  it('URL 直达 ?mpage=2 → 请求带 page=2 且分页栏显示第 2 页', async () => {
    renderPage(['/?mpage=2'])
    await screen.findByText('owner@example.com')
    await waitFor(() =>
      expect(apiMocks.get).toHaveBeenCalledWith(
        '/api/workspaces/ws-1/members?page=2&page_size=50',
      ),
    )
  })
})
