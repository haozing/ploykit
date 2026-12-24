import '@testing-library/jest-dom/vitest'
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { describe, it, expect, vi, beforeEach } from 'vitest'
import { AdminSignInPage } from '../AdminSignInPage'
import { __resetTurnstileForTests } from '../../../auth/TurnstileWidget'

// 与 SignInForm/SignInModal 测试同款 hooks mock（打在 hooks 源文件上，
// @ploykit/hooks 的 re-export 随之生效；注意本目录比 src/auth/__tests__
// 深一层 → 五级相对路径）。
const loginMock = vi.hoisted(() => ({ submit: vi.fn(async () => ({ ok: true })) }))
vi.mock('../../../../../hooks/src/hooks/useLogin', () => ({
  useLogin: () => ({
    sendCode: vi.fn(),
    submit: loginMock.submit,
    loading: false,
    error: null,
  }),
}))
const mockedPost = vi.hoisted(() => vi.fn())
vi.mock('../../../../../hooks/src/hooks/useApi', () => ({
  useApi: () => ({ post: mockedPost, get: vi.fn(), put: vi.fn(), patch: vi.fn(), delete: vi.fn() }),
}))
const mockedRefresh = vi.hoisted(() => vi.fn())
vi.mock('../../../../../hooks/src/hooks/useAuth', () => ({
  useAuth: () => ({ refresh: mockedRefresh, user: null, workspaces: [], loading: false, logout: vi.fn() }),
}))
// useSignInFlow 读 /config 判断是否要求 Turnstile token（默认未配置 → 零感知）
const siteCfgState = vi.hoisted(() => ({
  data: undefined as { turnstile_site_key?: string } | undefined,
}))
vi.mock('../../../../../hooks/src/hooks/useSiteConfig', () => ({
  useSiteConfig: () => ({ data: siteCfgState.data }),
}))

const locState = vi.hoisted(() => ({ state: null as unknown }))
vi.mock('../../../router', () => ({
  useLocation: () => ({ state: locState.state }),
}))

// 整页硬跳转收口在 hard-navigate 模块（#24，同 SignInModal）——mock 该模块
// 观察成功后的跳转目标，避免 jsdom LegacyUnforgeable location。
const hardNavigateMock = vi.hoisted(() => vi.fn())
vi.mock('../../../auth/hard-navigate', () => ({ hardNavigate: hardNavigateMock }))

beforeEach(() => {
  loginMock.submit.mockReset().mockResolvedValue({ ok: true })
  mockedPost.mockReset().mockResolvedValue({ user: { id: 'u1' }, expires_at: '2026-01-01T00:00:00Z' })
  mockedRefresh.mockReset().mockResolvedValue(undefined)
  locState.state = null
  hardNavigateMock.mockReset()
  siteCfgState.data = undefined
  delete window.turnstile
  document.querySelectorAll('script').forEach((s) => s.remove())
})

function renderPage(props: Parameters<typeof AdminSignInPage>[0] = {}) {
  return render(<AdminSignInPage {...props} />)
}

async function submitPassword() {
  fireEvent.change(screen.getByLabelText('Email'), { target: { value: 'root@example.com' } })
  fireEvent.change(screen.getByLabelText('Password'), { target: { value: 'secret-password' } })
  fireEvent.click(screen.getByRole('button', { name: 'Sign in' }))
  await waitFor(() => expect(mockedRefresh).toHaveBeenCalledTimes(1))
}

describe('AdminSignInPage 专用门形态（#31 recipe）', () => {
  it('passwordOnly 直出：无验证码 Tab/发送按钮，无 OAuth/企业登录槽', () => {
    const { container } = renderPage()
    expect(screen.queryByRole('tab', { name: 'Sign in with code' })).toBeNull()
    expect(screen.queryByRole('tab', { name: 'Sign in with password' })).toBeNull()
    expect(screen.queryByRole('button', { name: 'Send code' })).toBeNull()
    expect(container.querySelector('a[href^="/auth/oauth/"]')).toBeNull()
    expect(container.querySelector('form[action="/auth/fed/start"]')).toBeNull()
    expect(screen.getByLabelText('Email')).toBeInTheDocument()
    expect(screen.getByLabelText('Password')).toBeInTheDocument()
  })

  it('默认无「创建账号」注册入口、无「忘记密码？」（registerPath 被压掉、resetPath 默认不传）', () => {
    renderPage()
    expect(screen.queryByTestId('register-link')).toBeNull()
    expect(screen.queryByRole('link', { name: 'Forgot password?' })).toBeNull()
  })

  it('传入 resetPath 才渲染「忘记密码？」', () => {
    renderPage({ resetPath: '/admin/reset' })
    expect(screen.getByRole('link', { name: 'Forgot password?' })).toHaveAttribute('href', '/admin/reset')
    expect(screen.queryByTestId('register-link')).toBeNull()
  })

  it('默认标题/描述为 sober 文案（i18n en：Admin Console · Authorized personnel only），可被 prop 覆盖', () => {
    const { rerender } = render(<AdminSignInPage />)
    expect(screen.getByRole('heading', { level: 1 })).toHaveTextContent('Admin Console')
    expect(screen.getByText('Authorized personnel only')).toBeInTheDocument()

    rerender(<AdminSignInPage title="Ops Console" description="Staff only" />)
    expect(screen.getByRole('heading', { level: 1 })).toHaveTextContent('Ops Console')
    expect(screen.getByText('Staff only')).toBeInTheDocument()
  })

  it('无营销壳：整页居中布局但不渲染 AuthShell 的 brand/footer 插槽 DOM', () => {
    // AuthShell 自身按需渲染 brand/footer；这里守的是本页不引入 AuthShell ——
    // 结构特征：单一 max-w-sm 容器 + 全屏 flex 居中。
    const { container } = renderPage()
    expect(container.querySelector('.min-h-svh')).not.toBeNull()
    expect(container.querySelector('.max-w-sm')).not.toBeNull()
  })
})

describe('AdminSignInPage 成功跳转（#24：整页硬跳转）', () => {
  it('深链 state.from 合法 → hardNavigate 回深链（AdminShell 带来的 from 优先）', async () => {
    locState.state = { from: '/admin/users' }
    renderPage()
    await submitPassword()
    await waitFor(() => expect(hardNavigateMock).toHaveBeenCalledWith('/admin/users'))
  })

  it('无深链 → 落 adminPath 默认 /admin（而非 SignInForm 的 /app）', async () => {
    renderPage()
    await submitPassword()
    await waitFor(() => expect(hardNavigateMock).toHaveBeenCalledWith('/admin'))
  })

  it('adminPath prop 覆盖兜底落点；站外深链被守卫拒绝后同样落 adminPath', async () => {
    locState.state = { from: 'https://evil.example.com' }
    renderPage({ adminPath: '/ops' })
    await submitPassword()
    await waitFor(() => expect(hardNavigateMock).toHaveBeenCalledWith('/ops'))
  })

  it('提交走 /auth/login（同一身份体系，只是换了门脸）', async () => {
    renderPage()
    await submitPassword()
    await waitFor(() =>
      expect(mockedPost).toHaveBeenCalledWith('/auth/login', {
        email: 'root@example.com',
        password: 'secret-password',
      }),
    )
  })
})

describe('AdminSignInPage × Turnstile（turnstileOnPassword 透传）', () => {
  it('默认关闭：site key 已配置也不挂 widget，登录不带 token 头', async () => {
    siteCfgState.data = { turnstile_site_key: '1x00000000000000000000AA' }
    renderPage()
    expect(screen.queryByTestId('turnstile-widget')).toBeNull()
    await submitPassword()
    expect(mockedPost).toHaveBeenCalledWith('/auth/login', {
      email: 'root@example.com',
      password: 'secret-password',
    })
  })

  it('打开后：管理端密码表单挂 widget，挑战通过前不能提交', async () => {
    siteCfgState.data = { turnstile_site_key: '1x00000000000000000000AA' }
    __resetTurnstileForTests()
    const api = { render: vi.fn(() => 'w-admin'), reset: vi.fn(), remove: vi.fn() }
    window.turnstile = api
    renderPage({ turnstileOnPassword: true })

    expect(screen.getByTestId('turnstile-widget')).toBeInTheDocument()
    await waitFor(() => expect(api.render).toHaveBeenCalledTimes(1))

    fireEvent.change(screen.getByLabelText('Email'), { target: { value: 'root@example.com' } })
    fireEvent.change(screen.getByLabelText('Password'), { target: { value: 'secret-password' } })
    expect(screen.getByRole('button', { name: 'Sign in' })).toBeDisabled()
    expect(mockedPost).not.toHaveBeenCalled()

    act(() => api.render.mock.calls[0][1].callback('tok-admin-1'))
    expect(screen.getByRole('button', { name: 'Sign in' })).toBeEnabled()
  })
})
