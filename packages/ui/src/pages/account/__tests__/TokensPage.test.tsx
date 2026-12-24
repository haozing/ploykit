import '@testing-library/jest-dom/vitest'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { describe, it, expect, vi, beforeEach } from 'vitest'
import { ApiError } from '@ploykit/client'
import { TokensPage } from '../TokensPage'

const mocks = vi.hoisted(() => ({
  tokens: [] as Array<Record<string, unknown>>,
  loading: false,
  create: vi.fn(),
  revoke: vi.fn(),
  confirm: vi.fn(),
}))
vi.mock('../../../../../hooks/src/hooks/useTokens', () => ({
  useTokens: () => ({ tokens: mocks.tokens, loading: mocks.loading, error: null, refetch: vi.fn() }),
  useCreateToken: () => ({ create: mocks.create, loading: false, error: null }),
  useRevokeToken: () => ({ revoke: mocks.revoke, loading: false, error: null }),
}))
const apiMocks = vi.hoisted(() => ({
  get: vi.fn(), post: vi.fn(), put: vi.fn(), patch: vi.fn(), delete: vi.fn(),
}))
vi.mock('../../../../../hooks/src/hooks/useApi', () => ({ useApi: () => apiMocks }))
vi.mock('../../../components/ConfirmDialog', () => ({
  useConfirm: () => mocks.confirm,
}))

function pat(over: Record<string, unknown> = {}) {
  return {
    id: 'p-1', name: 'ci-deploy', prefix: 'tk_ab12cd',
    created_at: '2026-10-01T00:00:00Z', ...over,
  }
}

beforeEach(() => {
  mocks.create.mockReset().mockResolvedValue({ pat: pat(), token: 'tk_plainvalue123' })
  mocks.revoke.mockReset().mockResolvedValue(undefined)
  mocks.confirm.mockReset().mockResolvedValue(true)
  apiMocks.get.mockReset().mockResolvedValue({ enabled: true, pending: false })
  apiMocks.post.mockReset().mockResolvedValue({})
  mocks.loading = false
  mocks.tokens = []
})

describe('TokensPage', () => {
  it('加载中渲染 Skeleton 行', () => {
    mocks.loading = true
    render(<TokensPage />)
    expect(document.querySelectorAll('[data-slot="skeleton"]').length).toBeGreaterThan(0)
  })

  it('空列表渲染空态', () => {
    render(<TokensPage />)
    expect(screen.getByText('No tokens yet')).toBeInTheDocument()
  })

  it('渲染令牌行：名称/前缀/未用过提示/永不过期徽标', () => {
    mocks.tokens = [pat()]
    render(<TokensPage />)
    expect(screen.getByText('ci-deploy')).toBeInTheDocument()
    expect(screen.getByText('tk_ab12cd…')).toBeInTheDocument()
    expect(screen.getByText('Never used')).toBeInTheDocument()
    expect(screen.getByText('Never expires')).toBeInTheDocument()
  })

  it('创建令牌：对话框填 name/ttl → create 携带正确参数 → SecretModal 展示明文', async () => {
    render(<TokensPage />)
    fireEvent.click(screen.getByRole('button', { name: 'Create token' }))

    const nameInput = await screen.findByLabelText('Name')
    fireEvent.change(nameInput, { target: { value: 'ci-deploy' } })
    fireEvent.change(screen.getByLabelText('Expiration (hours, optional)'), { target: { value: '72' } })
    fireEvent.click(screen.getByRole('button', { name: 'Create' }))

    await waitFor(() => expect(mocks.create).toHaveBeenCalledWith('ci-deploy', 72))
    
    expect(await screen.findByText('Personal access token created successfully')).toBeInTheDocument()
    expect(screen.getByDisplayValue('tk_plainvalue123')).toBeInTheDocument()
  })

  it('吊销令牌：确认后 revoke(id)', async () => {
    mocks.confirm.mockResolvedValueOnce(true)
    mocks.tokens = [pat({ id: 'p-9' })]
    render(<TokensPage />)

    fireEvent.click(screen.getByRole('button', { name: 'Revoke token ci-deploy' }))
    await waitFor(() => expect(mocks.revoke).toHaveBeenCalledWith('p-9'))
  })

  it('P2-1：TTL 为 0 → 拒绝创建并提示，不静默创建永不过期凭证', async () => {
    render(<TokensPage />)
    fireEvent.click(screen.getByRole('button', { name: 'Create token' }))

    const nameInput = await screen.findByLabelText('Name')
    fireEvent.change(nameInput, { target: { value: 'ci-deploy' } })
    fireEvent.change(screen.getByLabelText('Expiration (hours, optional)'), { target: { value: '0' } })
    fireEvent.click(screen.getByRole('button', { name: 'Create' }))

    expect(await screen.findByText(/Expiration must be a positive integer/)).toBeInTheDocument()
    expect(mocks.create).not.toHaveBeenCalled()
  })

  it('P2-1：TTL 为负数 → 拒绝创建', async () => {
    render(<TokensPage />)
    fireEvent.click(screen.getByRole('button', { name: 'Create token' }))

    const nameInput = await screen.findByLabelText('Name')
    fireEvent.change(nameInput, { target: { value: 'ci-deploy' } })
    fireEvent.change(screen.getByLabelText('Expiration (hours, optional)'), { target: { value: '-5' } })
    fireEvent.click(screen.getByRole('button', { name: 'Create' }))

    expect(await screen.findByText(/Expiration must be a positive integer/)).toBeInTheDocument()
    expect(mocks.create).not.toHaveBeenCalled()
  })

  it('P2-1：TTL 为非数字 → 拒绝创建', async () => {
    render(<TokensPage />)
    fireEvent.click(screen.getByRole('button', { name: 'Create token' }))

    const nameInput = await screen.findByLabelText('Name')
    fireEvent.change(nameInput, { target: { value: 'ci-deploy' } })
    fireEvent.change(screen.getByLabelText('Expiration (hours, optional)'), { target: { value: 'abc' } })
    fireEvent.click(screen.getByRole('button', { name: 'Create' }))

    expect(await screen.findByText(/Expiration must be a positive integer/)).toBeInTheDocument()
    expect(mocks.create).not.toHaveBeenCalled()
  })

  it('P2-1：TTL 留空 → 不传过期时间（显式永不过期）', async () => {
    render(<TokensPage />)
    fireEvent.click(screen.getByRole('button', { name: 'Create token' }))

    const nameInput = await screen.findByLabelText('Name')
    fireEvent.change(nameInput, { target: { value: 'ci-deploy' } })
    fireEvent.click(screen.getByRole('button', { name: 'Create' }))

    await waitFor(() => expect(mocks.create).toHaveBeenCalledWith('ci-deploy', undefined))
  })

  it('B2：TTL placeholder 明示"不建议"——0 与留空的语义不再含混', async () => {
    render(<TokensPage />)
    fireEvent.click(screen.getByRole('button', { name: 'Create token' }))
    const ttlInput = await screen.findByLabelText('Expiration (hours, optional)')
    expect(ttlInput).toHaveAttribute('placeholder', 'Leave empty = never expires (not recommended)')
  })

  it('B3：名称 22 个汉字（66 字节）超服务端 64 字节上限 → 前端拒绝并按字节提示', async () => {
    render(<TokensPage />)
    fireEvent.click(screen.getByRole('button', { name: 'Create token' }))

    const nameInput = await screen.findByLabelText('Name')
    fireEvent.change(nameInput, { target: { value: '汉'.repeat(22) } }) 
    fireEvent.change(screen.getByLabelText('Expiration (hours, optional)'), { target: { value: '72' } })
    fireEvent.click(screen.getByRole('button', { name: 'Create' }))

    expect(await screen.findByText(/cannot exceed 64 bytes/)).toBeInTheDocument()
    expect(screen.getByText(/currently 66 bytes/)).toBeInTheDocument()
    expect(mocks.create).not.toHaveBeenCalled()
  })

  it('B3：名称 21 个汉字（63 字节）恰在服务端上限内 → 正常提交（字节口径对齐）', async () => {
    const name = '汉'.repeat(21) 
    render(<TokensPage />)
    fireEvent.click(screen.getByRole('button', { name: 'Create token' }))

    const nameInput = await screen.findByLabelText('Name')
    fireEvent.change(nameInput, { target: { value: name } })
    fireEvent.click(screen.getByRole('button', { name: 'Create' }))

    await waitFor(() => expect(mocks.create).toHaveBeenCalledWith(name, undefined))
  })

  it('B3：名称输入带 maxLength=64 粗预约束（ASCII 直拦，CJK 由字节校验兜底）', async () => {
    render(<TokensPage />)
    fireEvent.click(screen.getByRole('button', { name: 'Create token' }))
    const nameInput = await screen.findByLabelText('Name')
    expect(nameInput).toHaveAttribute('maxlength', '64')
  })

  it('B1：名称单元格 truncate + title 全文——超长名不再撑宽表格（滚动层在 DataTable）', () => {
    const longName = 'a'.repeat(60)
    mocks.tokens = [pat({ name: longName })]
    render(<TokensPage />)
    const cell = screen.getByText(longName)
    expect(cell.className).toContain('truncate')
    expect(cell).toHaveAttribute('title', longName)
  })

  it('创建遇 403 E_REAUTH_REQUIRED（password）→ 确认密码 → 自动重试并展示明文', async () => {
    mocks.create
      .mockRejectedValueOnce(
        new ApiError(403, 'E_REAUTH_REQUIRED', 'password confirmation required', {
          max_age_seconds: 900, factor: 'password',
        }),
      )
      .mockResolvedValueOnce({ pat: pat(), token: 'tk_after_reauth' })
    apiMocks.post.mockResolvedValue({ password_confirmed_at: '2026-12-24T00:00:00Z' })
    render(<TokensPage />)
    fireEvent.click(screen.getByRole('button', { name: 'Create token' }))
    fireEvent.change(await screen.findByLabelText('Name'), { target: { value: 'ci-deploy' } })
    fireEvent.click(screen.getByRole('button', { name: 'Create' }))

    fireEvent.change(await screen.findByLabelText('Current password'), { target: { value: 's3cret' } })
    fireEvent.click(screen.getByRole('button', { name: 'Verify and continue' }))

    await waitFor(() =>
      expect(apiMocks.post).toHaveBeenCalledWith('/auth/confirm-password', { password: 's3cret' }),
    )
    await waitFor(() => expect(mocks.create).toHaveBeenCalledTimes(2))
    expect(await screen.findByDisplayValue('tk_after_reauth')).toBeInTheDocument()
  })

  it('强档 PAT 创建 factor=mfa（已绑定）→ 输入 TOTP → POST /auth/verify-mfa → 自动重试成功', async () => {
    mocks.create
      .mockRejectedValueOnce(
        new ApiError(403, 'E_REAUTH_REQUIRED', 'reauthentication required', {
          factor: 'mfa', max_age_seconds: 900, required_assurance: 'aal2', target_operation: 'token.create',
        }),
      )
      .mockResolvedValueOnce({ pat: pat(), token: 'tk_after_mfa' })
    apiMocks.get.mockResolvedValue({ enabled: true, pending: false })
    apiMocks.post.mockImplementation(async (path: string) =>
      path === '/auth/verify-mfa' ? { mfa_confirmed_at: '2026-12-24T00:00:00Z' } : {},
    )
    render(<TokensPage />)
    fireEvent.click(screen.getByRole('button', { name: 'Create token' }))
    fireEvent.change(await screen.findByLabelText('Name'), { target: { value: 'ci-deploy' } })
    fireEvent.click(screen.getByRole('button', { name: 'Create' }))

    const codeInput = await screen.findByLabelText('Verification code')
    fireEvent.change(codeInput, { target: { value: '123456' } })
    fireEvent.click(screen.getByRole('button', { name: 'Verify and continue' }))

    await waitFor(() =>
      expect(apiMocks.post).toHaveBeenCalledWith('/auth/verify-mfa', { code: '123456' }),
    )
    await waitFor(() => expect(mocks.create).toHaveBeenCalledTimes(2))
    expect(await screen.findByDisplayValue('tk_after_mfa')).toBeInTheDocument()
  })

  it('强档两段式挑战：password 段确认后重试遇 mfa 段 → 留在同一对话框完成 verify-mfa → 重试成功', async () => {
    mocks.create
      .mockRejectedValueOnce(
        new ApiError(403, 'E_REAUTH_REQUIRED', 'reauthentication required', {
          factor: 'password', max_age_seconds: 900, required_assurance: 'aal1', target_operation: 'token.create',
        }),
      )
      .mockRejectedValueOnce(
        new ApiError(403, 'E_REAUTH_REQUIRED', 'reauthentication required', {
          factor: 'mfa', max_age_seconds: 900, required_assurance: 'aal2', target_operation: 'token.create',
        }),
      )
      .mockResolvedValueOnce({ pat: pat(), token: 'tk_two_leg' })
    apiMocks.get.mockResolvedValue({ enabled: true, pending: false })
    apiMocks.post.mockImplementation(async (path: string) => {
      if (path === '/auth/confirm-password') return { password_confirmed_at: '2026-12-24T00:00:00Z' }
      if (path === '/auth/verify-mfa') return { mfa_confirmed_at: '2026-12-24T00:00:00Z' }
      return {}
    })
    render(<TokensPage />)
    fireEvent.click(screen.getByRole('button', { name: 'Create token' }))
    fireEvent.change(await screen.findByLabelText('Name'), { target: { value: 'ci-deploy' } })
    fireEvent.click(screen.getByRole('button', { name: 'Create' }))

    fireEvent.change(await screen.findByLabelText('Current password'), { target: { value: 'pw' } })
    fireEvent.click(screen.getByRole('button', { name: 'Verify and continue' }))
    await waitFor(() =>
      expect(apiMocks.post).toHaveBeenCalledWith('/auth/confirm-password', { password: 'pw' }),
    )

    const codeInput = await screen.findByLabelText('Verification code')
    fireEvent.change(codeInput, { target: { value: '654321' } })
    fireEvent.click(screen.getByRole('button', { name: 'Verify and continue' }))
    await waitFor(() =>
      expect(apiMocks.post).toHaveBeenCalledWith('/auth/verify-mfa', { code: '654321' }),
    )
    await waitFor(() => expect(mocks.create).toHaveBeenCalledTimes(3))
    expect(await screen.findByDisplayValue('tk_two_leg')).toBeInTheDocument()
  })

  it('强档 PAT 创建 factor=mfa（未绑定）→ 对话框内 enroll→enable→展示备份码→继续并重试创建', async () => {
    mocks.create
      .mockRejectedValueOnce(
        new ApiError(403, 'E_REAUTH_REQUIRED', 'reauthentication required', {
          factor: 'mfa', max_age_seconds: 900, required_assurance: 'aal2',
        }),
      )
      .mockResolvedValueOnce({ pat: pat(), token: 'tk_after_enroll' })
    apiMocks.get.mockResolvedValue({ enabled: false, pending: false })
    apiMocks.post.mockImplementation(async (path: string) => {
      if (path === '/auth/mfa/enroll') {
        return { secret: 'JBSWY3DPEHPK3PXP', otpauth_uri: 'otpauth://totp/x', issuer: 'x' }
      }
      if (path === '/auth/mfa/enable') return { backup_codes: ['AAAA-BBBB', 'CCCC-DDDD'] }
      return {}
    })
    render(<TokensPage />)
    fireEvent.click(screen.getByRole('button', { name: 'Create token' }))
    fireEvent.change(await screen.findByLabelText('Name'), { target: { value: 'ci-deploy' } })
    fireEvent.click(screen.getByRole('button', { name: 'Create' }))

    expect(await screen.findByDisplayValue('JBSWY3DPEHPK3PXP')).toBeInTheDocument()
    fireEvent.change(screen.getByLabelText('Verification code'), { target: { value: '654321' } })
    fireEvent.click(screen.getByRole('button', { name: 'Enable and continue' }))

    await waitFor(() =>
      expect(apiMocks.post).toHaveBeenCalledWith('/auth/mfa/enable', { code: '654321' }),
    )
    expect(await screen.findByText('AAAA-BBBB')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'I saved them, continue' }))

    await waitFor(() => expect(mocks.create).toHaveBeenCalledTimes(2))
    expect(await screen.findByDisplayValue('tk_after_enroll')).toBeInTheDocument()
  })
})
