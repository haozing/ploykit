import '@testing-library/jest-dom/vitest'
import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { describe, it, expect, vi, beforeEach, beforeAll } from 'vitest'
import type { ReactNode } from 'react'
import { SignInForm } from '../SignInForm'
import { __resetTurnstileForTests } from '../TurnstileWidget'
import { KitLabelsProvider } from '../../labels/kit-labels'



// 与 LoginPage.test 同款相对深度 mock（src/<dir>/__tests__ → packages/hooks/src）：
// 打在 hooks 源文件上，@ploykit/hooks 的 re-export 随之生效。
const loginMock = vi.hoisted(() => ({ submit: vi.fn(async () => ({ ok: true })) }))
vi.mock('../../../../hooks/src/hooks/useLogin', () => ({
  useLogin: () => ({
    sendCode: vi.fn(),
    submit: loginMock.submit,
    loading: false,
    error: null,
  }),
}))
const mockedPost = vi.hoisted(() => vi.fn())
vi.mock('../../../../hooks/src/hooks/useApi', () => ({
  useApi: () => ({ post: mockedPost, get: vi.fn(), put: vi.fn(), patch: vi.fn(), delete: vi.fn() }),
}))
// Turnstile 接线后发码走 lib/turnstile → apiFetch（X-Turnstile-Token 头通道；
// 密码登录仍走 api.post）。ApiError 等保留真实实现。
const mockedApiFetch = vi.hoisted(() => vi.fn())
vi.mock('@ploykit/client', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@ploykit/client')>()
  return { ...actual, apiFetch: mockedApiFetch }
})
// useSignInFlow 读 /config 判断是否要求 Turnstile token（默认未配置 → 零感知）
const siteCfgState = vi.hoisted(() => ({
  data: undefined as { turnstile_site_key?: string } | undefined,
  isPending: undefined as boolean | undefined,
  isError: undefined as boolean | undefined,
}))
const siteCfgRefetch = vi.hoisted(() => vi.fn())
vi.mock('../../../../hooks/src/hooks/useSiteConfig', () => ({
  useSiteConfig: () => ({
    data: siteCfgState.data,
    isPending: siteCfgState.isPending,
    isError: siteCfgState.isError,
    refetch: siteCfgRefetch,
  }),
}))
const mockedRefresh = vi.hoisted(() => vi.fn())
vi.mock('../../../../hooks/src/hooks/useAuth', () => ({
  useAuth: () => ({ refresh: mockedRefresh, user: null, workspaces: [], loading: false, logout: vi.fn() }),
}))

const locState = vi.hoisted(() => ({ state: null as unknown }))
vi.mock('../../router', () => ({
  useLocation: () => ({ state: locState.state }),
}))

// 被测组件的动态 import（tabs / 确认弹窗）在全量并行下可能被调度挤到 10s 之外，
// 而失败信息是"找不到元素"——看起来像功能坏了。这里先预热同一个模块缓存，
// 组件的 import() 随后立即命中；测试因此只验证行为，不验证打包器的调度速度。
beforeAll(async () => {
  await import('../SignInFormTabs')
})

beforeEach(() => {
  loginMock.submit.mockReset().mockResolvedValue({ ok: true })
  mockedPost.mockReset().mockResolvedValue({ user: { id: 'u1' }, expires_at: '2026-01-01T00:00:00Z' })
  mockedApiFetch.mockReset().mockResolvedValue(undefined)
  mockedRefresh.mockReset().mockResolvedValue(undefined)
  locState.state = null
  siteCfgState.data = undefined
  siteCfgState.isPending = undefined
  siteCfgState.isError = undefined
  siteCfgRefetch.mockReset()
  delete window.turnstile
  document.querySelectorAll('script').forEach((s) => s.remove())
})

function renderForm(props: Parameters<typeof SignInForm>[0], wrapper?: (n: ReactNode) => ReactNode) {
  return render(wrapper ? wrapper(<SignInForm {...props} />) : <SignInForm {...props} />)
}

describe('SignInForm flow="tabs"（老形态，显式启用）', () => {
  it('展示验证码登录 Tab，可切到密码登录并提交 /auth/login', async () => {
    renderForm({ flow: 'tabs' })
    // tabs 子模块是动态 import（不为不用它的形态付 Base UI 的字节）
    expect(await screen.findByRole('tab', { name: 'Sign in with code' })).toHaveAttribute('aria-selected', 'true')
    expect(screen.getByRole('tab', { name: 'Sign in with password' })).toBeInTheDocument()

    fireEvent.click(screen.getByRole('tab', { name: 'Sign in with password' }))
    fireEvent.change(await screen.findByLabelText('Email'), { target: { value: 'user@example.com' } })
    fireEvent.change(screen.getByLabelText('Password'), { target: { value: 'secret-password' } })
    fireEvent.click(screen.getByRole('button', { name: 'Sign in' }))

    await waitFor(() =>
      expect(mockedPost).toHaveBeenCalledWith('/auth/login', {
        email: 'user@example.com',
        password: 'secret-password',
      }),
    )
    await waitFor(() => expect(mockedRefresh).toHaveBeenCalledTimes(1))
  })

  it('验证码模式：发送成功 → 重发倒计时，提交走 useLogin().submit', async () => {
    const onSuccess = vi.fn()
    renderForm({ onSuccess })

    fireEvent.change(screen.getByLabelText('Email'), { target: { value: 'user@example.com' } })
    fireEvent.click(screen.getByRole('button', { name: 'Send code' }))
    await waitFor(() =>
      expect(mockedApiFetch).toHaveBeenCalledWith('/auth/send-code', {
        method: 'POST',
        body: { email: 'user@example.com' },
      }),
    )
    expect(await screen.findByRole('button', { name: /Resend in 60s/ })).toBeDisabled()

    fireEvent.change(screen.getByLabelText('Verification code'), { target: { value: '123456' } })
    fireEvent.click(screen.getByRole('button', { name: 'Sign in' }))
    await waitFor(() => expect(loginMock.submit).toHaveBeenCalledWith('user@example.com', '123456'))
    await waitFor(() => expect(onSuccess).toHaveBeenCalledTimes(1))
  })

  it('不带壳：不渲染 AuthShell 布局（消费方自行包壳）', () => {
    const { container } = renderForm({})
    // AuthShell 特征：min-h-svh 全屏容器
    expect(container.querySelector('.min-h-svh')).toBeNull()
  })
})

describe('SignInForm passwordOnly', () => {
  it('无验证码 Tab/发送按钮，密码表单直出', () => {
    renderForm({ passwordOnly: true })
    expect(screen.queryByRole('tab', { name: 'Sign in with code' })).toBeNull()
    expect(screen.queryByRole('button', { name: 'Send code' })).toBeNull()
    expect(screen.getByLabelText('Email')).toBeInTheDocument()
    expect(screen.getByLabelText('Password')).toBeInTheDocument()
  })
})

describe('SignInForm email-first（渐进披露）', () => {
  it('发送成功前只有邮箱 + 发送按钮，验证码输入框不出现', () => {
    renderForm({ flow: 'email-first' })
    expect(screen.queryByRole('tab', { name: 'Sign in with code' })).toBeNull()
    expect(screen.getByLabelText('Email')).toBeInTheDocument()
    expect(screen.queryByLabelText('Verification code')).toBeNull()
    expect(screen.getByRole('button', { name: 'Send code' })).toBeInTheDocument()
  })

  it('发送成功后验证码输入框才出现，可输入并提交登录', async () => {
    renderForm({ flow: 'email-first', onSuccess: vi.fn() })
    fireEvent.change(screen.getByLabelText('Email'), { target: { value: 'user@example.com' } })
    fireEvent.click(screen.getByRole('button', { name: 'Send code' }))

    await waitFor(() =>
      expect(mockedApiFetch).toHaveBeenCalledWith('/auth/send-code', {
        method: 'POST',
        body: { email: 'user@example.com' },
      }),
    )
    const codeInput = await screen.findByLabelText('Verification code')
    fireEvent.change(codeInput, { target: { value: '654321' } })
    fireEvent.click(screen.getByRole('button', { name: 'Sign in' }))

    await waitFor(() => expect(loginMock.submit).toHaveBeenCalledWith('user@example.com', '654321'))
  })
})

describe('SignInForm 默认形态 = email-first（前台推荐）', () => {
  it('不传 flow 时首屏无 Tab、只有邮箱 + 主按钮', () => {
    renderForm({})
    expect(screen.queryByRole('tab')).toBeNull()
    expect(screen.getByLabelText('Email')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Send code' })).toBeInTheDocument()
  })

  it('「使用密码登录」切到密码表单，可切回验证码（不占首屏权重）', async () => {
    renderForm({})
    expect(screen.queryByLabelText('Password')).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: 'Use password' }))
    expect(await screen.findByLabelText('Password')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Use a verification code instead' }))
    expect(await screen.findByRole('button', { name: 'Send code' })).toBeInTheDocument()
  })

  it('密码登录经切换后仍走 POST /auth/login', async () => {
    mockedPost.mockClear()
    renderForm({})
    fireEvent.click(screen.getByRole('button', { name: 'Use password' }))
    fireEvent.change(await screen.findByLabelText('Email'), { target: { value: 'a@b.co' } })
    fireEvent.change(screen.getByLabelText('Password'), { target: { value: 'pw-123456' } })
    fireEvent.click(screen.getByRole('button', { name: 'Sign in' }))
    await waitFor(() =>
      expect(mockedPost).toHaveBeenCalledWith('/auth/login', { email: 'a@b.co', password: 'pw-123456' }),
    )
  })
})

describe('SignInForm OAuth 置于表单之上（业界惯例）', () => {
  it('providers 存在时，OAuth 块在表单之前，并有"或使用邮箱"分隔', () => {
    renderForm({ oauthProviders: [{ id: 'google', label: 'Google' }] })
    const oauth = screen.getByTestId('oauth-providers')
    const emailInput = screen.getByLabelText('Email')
    // compareDocumentPosition: 4 = oauth 在 emailInput 之后?
    // 用 DOCUMENT_POSITION_FOLLOWING (4) 判断 emailInput 是否在 oauth 之后
    const rel = oauth.compareDocumentPosition(emailInput)
    expect(rel & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
    expect(screen.getByText('Or continue with email')).toBeInTheDocument()
  })

  // email-first 没有 Tab 概念，"或使用邮箱"是给邮箱表单做分隔；切到密码表单后
  // 分隔行必须让位（否则同一句话在两个表单上方重复出现）。
  it('切到密码表单后不再显示"或使用邮箱"分隔', async () => {
    renderForm({ oauthProviders: [{ id: 'google', label: 'Google' }] })
    expect(screen.getByText('Or continue with email')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: 'Use password' }))
    await screen.findByLabelText('Password')
    expect(screen.queryByText('Or continue with email')).toBeNull()
  })

  // passwordOnly 是整页唯一形态，没有"邮箱表单是备选"这层语义，
  // 因此不应出现"或使用邮箱"分隔；但第三方按钮本身仍要在。
  it('passwordOnly 下不渲染"或使用邮箱"分隔，OAuth 按钮仍在', () => {
    renderForm({ passwordOnly: true, oauthProviders: [{ id: 'github', label: 'GitHub' }] })
    expect(screen.queryByText('Or continue with email')).toBeNull()
    expect(screen.getByRole('link', { name: /GitHub/ })).toBeInTheDocument()
  })
})

describe('SignInForm 法律声明槽位', () => {
  it('termsUrl+privacyUrl 齐备 → 自动渲染「登录即同意 服务条款 与 隐私政策」', () => {
    renderForm({ termsUrl: 'https://e.com/terms', privacyUrl: 'https://e.com/privacy' })
    const terms = screen.getByRole('link', { name: 'Terms of Service' })
    expect(terms).toHaveAttribute('href', 'https://e.com/terms')
    const privacy = screen.getByRole('link', { name: 'Privacy Policy' })
    expect(privacy).toHaveAttribute('href', 'https://e.com/privacy')
    expect(screen.getByText(/By signing in, you agree/)).toBeInTheDocument()
  })

  it('仅设置单个 URL → 不渲染法律行', () => {
    renderForm({ termsUrl: 'https://e.com/terms' })
    expect(screen.queryByRole('link', { name: 'Terms of Service' })).toBeNull()
  })

  it('legalNote 传入即胜出（整行替换自动法律行）', () => {
    renderForm({
      legalNote: <span>自定义法律文案</span>,
      termsUrl: 'https://e.com/terms',
      privacyUrl: 'https://e.com/privacy',
    })
    expect(screen.getByText('自定义法律文案')).toBeInTheDocument()
    expect(screen.queryByRole('link', { name: 'Terms of Service' })).toBeNull()
    expect(screen.queryByRole('link', { name: 'Privacy Policy' })).toBeNull()
  })
})

describe('SignInForm OAuth 槽位', () => {
  it('传入 providers 渲染第三方登录按钮（href 指向 /auth/oauth/{id}/start）', () => {
    renderForm({ oauthProviders: [{ id: 'github', label: 'GitHub' }] })
    expect(screen.getByRole('link', { name: /GitHub/ })).toHaveAttribute(
      'href',
      '/auth/oauth/github/start',
    )
  })

  it('不传 providers 不渲染第三方登录区块', () => {
    const { container } = renderForm({})
    expect(container.querySelector('a[href^="/auth/oauth/"]')).toBeNull()
  })
})

describe('SignInForm × Turnstile（验证码发码路径，密码路径不挂）', () => {
  /** 安装 window.turnstile mock 并让已注入的 api.js「加载完成」。 */
  function bootTurnstile() {
    let seq = 0
    const api = {
      render: vi.fn(() => `w${++seq}`),
      reset: vi.fn(),
      remove: vi.fn(),
    }
    window.turnstile = api
    const script = document.getElementById('ploykit-turnstile-api') as HTMLScriptElement
    act(() => {
      script.dispatchEvent(new Event('load'))
    })
    return api
  }

  it('site key 存在：token 未就绪禁用发送；拿到 token 后发码带 X-Turnstile-Token 头', async () => {
    siteCfgState.data = { turnstile_site_key: '1x00000000000000000000AA' }
    renderForm({})

    // widget 挂载 + api.js 注入，但用户尚未完成挑战 → 发送禁用
    expect(screen.getByTestId('turnstile-widget')).toBeInTheDocument()
    fireEvent.change(screen.getByLabelText('Email'), { target: { value: 'user@example.com' } })
    expect(screen.getByRole('button', { name: 'Send code' })).toBeDisabled()

    // 挑战通过 → 解禁 → 发码带一次性 token 头
    const turnstile = bootTurnstile()
    await waitFor(() => expect(turnstile.render).toHaveBeenCalled())
    act(() => turnstile.render.mock.calls[0][1].callback('tok-send-1'))
    fireEvent.click(screen.getByRole('button', { name: 'Send code' }))
    await waitFor(() =>
      expect(mockedApiFetch).toHaveBeenCalledWith('/auth/send-code', {
        method: 'POST',
        body: { email: 'user@example.com' },
        headers: { 'X-Turnstile-Token': 'tok-send-1' },
      }),
    )
    // 发码成功即消费 token：widget 重置、重发按钮回到禁用（等新挑战）
    await waitFor(() => expect(turnstile.reset).toHaveBeenCalledTimes(1))
    expect(await screen.findByRole('button', { name: /Resend in 60s/ })).toBeDisabled()
  })

  it('未配置 site key：无 widget、发送行为与接线前一致（不带 token 头）', async () => {
    siteCfgState.data = {}
    renderForm({})
    expect(screen.queryByTestId('turnstile-widget')).toBeNull()

    fireEvent.change(screen.getByLabelText('Email'), { target: { value: 'user@example.com' } })
    fireEvent.click(screen.getByRole('button', { name: 'Send code' }))
    await waitFor(() =>
      expect(mockedApiFetch).toHaveBeenCalledWith('/auth/send-code', {
        method: 'POST',
        body: { email: 'user@example.com' },
      }),
    )
    expect(mockedApiFetch.mock.calls[0][1].headers).toBeUndefined()
  })

  it('密码路径不挂 widget：切换到密码表单后 widget 卸载，登录不带 token 头', async () => {
    siteCfgState.data = { turnstile_site_key: 'sk' }
    renderForm({})
    expect(screen.getByTestId('turnstile-widget')).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'Use password' }))
    await screen.findByLabelText('Password')
    expect(screen.queryByTestId('turnstile-widget')).toBeNull()

    fireEvent.change(screen.getByLabelText('Email'), { target: { value: 'a@b.co' } })
    fireEvent.change(screen.getByLabelText('Password'), { target: { value: 'pw-123456' } })
    fireEvent.click(screen.getByRole('button', { name: 'Sign in' }))
    await waitFor(() =>
      expect(mockedPost).toHaveBeenCalledWith('/auth/login', { email: 'a@b.co', password: 'pw-123456' }),
    )
    expect(mockedApiFetch).not.toHaveBeenCalled()
  })
})

describe('SignInForm 文案覆盖（KitLabelsProvider）', () => {
  it('Provider 覆盖 Tab 文案与链接文案', async () => {
    renderForm(
      { flow: 'tabs' },
      (node) => (
        <KitLabelsProvider
          labels={{
            signInPasswordTab: '密码方式',
            signInCreateAccount: '注册新号',
            sendCode: '发验证码',
          }}
        >
          {node}
        </KitLabelsProvider>
      ),
    )
    expect(await screen.findByRole('tab', { name: '密码方式' })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: '注册新号' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: '发验证码' })).toBeInTheDocument()
    // 未覆盖键落回默认值
    expect(screen.getByRole('tab', { name: 'Sign in with code' })).toBeInTheDocument()
  })

  it('resendWithCooldown 函数值键生效', async () => {
    renderForm(
      {},
      (node) => (
        <KitLabelsProvider labels={{ resendWithCooldown: (s) => `请等待 ${s} 秒` }}>
          {node}
        </KitLabelsProvider>
      ),
    )
    fireEvent.change(screen.getByLabelText('Email'), { target: { value: 'user@example.com' } })
    fireEvent.click(screen.getByRole('button', { name: 'Send code' }))
    expect(await screen.findByRole('button', { name: '请等待 60 秒' })).toBeInTheDocument()
  })
})

describe('SignInForm × Turnstile × 密码登录（turnstileOnPassword，对应服务端 Deps.LoginGuard）', () => {
  /**
   * 渲染**之前**安装 window.turnstile 并清掉模块级加载闸门：组件挂载时
   * loadTurnstileApi 看到 window.turnstile 已就绪会立刻过闸并 render，不必再
   * 手动派发 script load（多个用例连续用时，上一例留下的已 resolve 闸门会让
   * 本例的 widget 等不到 render）。
   */
  function installTurnstile() {
    __resetTurnstileForTests()
    const api = {
      render: vi.fn(() => 'w-pw'),
      reset: vi.fn(),
      remove: vi.fn(),
    }
    window.turnstile = api
    return api
  }

  it('默认关闭：site key 已配置，passwordOnly 表单也不挂 widget，登录不带 token 头', async () => {
    siteCfgState.data = { turnstile_site_key: '1x00000000000000000000AA' }
    renderForm({ passwordOnly: true })
    expect(screen.queryByTestId('turnstile-widget')).toBeNull()

    fireEvent.change(screen.getByLabelText('Email'), { target: { value: 'a@b.co' } })
    fireEvent.change(screen.getByLabelText('Password'), { target: { value: 'pw-123456' } })
    fireEvent.click(screen.getByRole('button', { name: 'Sign in' }))
    await waitFor(() =>
      expect(mockedPost).toHaveBeenCalledWith('/auth/login', { email: 'a@b.co', password: 'pw-123456' }),
    )
    expect(mockedApiFetch).not.toHaveBeenCalled()
  })

  it('打开后：密码表单自带 widget，token 未就绪禁用提交，登录带 X-Turnstile-Token 头', async () => {
    siteCfgState.data = { turnstile_site_key: '1x00000000000000000000AA' }
    const turnstile = installTurnstile()
    renderForm({ passwordOnly: true, turnstileOnPassword: true })
    expect(screen.getByTestId('turnstile-widget')).toBeInTheDocument()
    await waitFor(() => expect(turnstile.render).toHaveBeenCalledTimes(1))

    fireEvent.change(screen.getByLabelText('Email'), { target: { value: 'a@b.co' } })
    fireEvent.change(screen.getByLabelText('Password'), { target: { value: 'pw-123456' } })
    // 表单填齐但挑战未过：提交仍禁用
    expect(screen.getByRole('button', { name: 'Sign in' })).toBeDisabled()

    act(() => turnstile.render.mock.calls[0][1].callback('tok-pw-1'))
    expect(screen.getByRole('button', { name: 'Sign in' })).toBeEnabled()

    fireEvent.click(screen.getByRole('button', { name: 'Sign in' }))
    await waitFor(() =>
      expect(mockedApiFetch).toHaveBeenCalledWith('/auth/login', {
        method: 'POST',
        body: { email: 'a@b.co', password: 'pw-123456' },
        headers: { 'X-Turnstile-Token': 'tok-pw-1' },
      }),
    )
    expect(mockedPost).not.toHaveBeenCalled()
    await waitFor(() => expect(mockedRefresh).toHaveBeenCalledTimes(1))
  })

  it('打开后登录失败：一次性 token 作废 → widget 重置、提交回到禁用、错误可见', async () => {
    siteCfgState.data = { turnstile_site_key: 'sk' }
    const turnstile = installTurnstile()
    mockedApiFetch.mockRejectedValueOnce(new Error('invalid credentials'))
    renderForm({ passwordOnly: true, turnstileOnPassword: true })
    await waitFor(() => expect(turnstile.render).toHaveBeenCalledTimes(1))
    act(() => turnstile.render.mock.calls[0][1].callback('tok-pw-1'))

    fireEvent.change(screen.getByLabelText('Email'), { target: { value: 'a@b.co' } })
    fireEvent.change(screen.getByLabelText('Password'), { target: { value: 'wrong' } })
    fireEvent.click(screen.getByRole('button', { name: 'Sign in' }))

    await waitFor(() => expect(screen.getByRole('alert')).toBeInTheDocument())
    expect(turnstile.reset).toHaveBeenCalledTimes(1)
    expect(screen.getByRole('button', { name: 'Sign in' })).toBeDisabled()
    expect(mockedRefresh).not.toHaveBeenCalled()
  })

  it('打开但 /config 未下发 site key：零感知（无 widget、不带 token 头）', async () => {
    siteCfgState.data = {}
    renderForm({ passwordOnly: true, turnstileOnPassword: true })
    expect(screen.queryByTestId('turnstile-widget')).toBeNull()

    fireEvent.change(screen.getByLabelText('Email'), { target: { value: 'a@b.co' } })
    fireEvent.change(screen.getByLabelText('Password'), { target: { value: 'pw-123456' } })
    fireEvent.click(screen.getByRole('button', { name: 'Sign in' }))
    await waitFor(() =>
      expect(mockedPost).toHaveBeenCalledWith('/auth/login', { email: 'a@b.co', password: 'pw-123456' }),
    )
  })

  it('打开后 email-first 形态切到密码表单：发码侧 widget 卸载，密码侧 widget 接上（同屏恒一个）', async () => {
    siteCfgState.data = { turnstile_site_key: 'sk' }
    renderForm({ turnstileOnPassword: true })
    expect(screen.getAllByTestId('turnstile-widget')).toHaveLength(1)

    fireEvent.click(screen.getByRole('button', { name: 'Use password' }))
    await screen.findByLabelText('Password')
    expect(screen.getAllByTestId('turnstile-widget')).toHaveLength(1)
  })

  it('tabs 形态：切到密码 Tab 提交，token 来自密码侧 widget 并进 /auth/login', async () => {
    siteCfgState.data = { turnstile_site_key: 'sk' }
    const turnstile = installTurnstile()
    renderForm({ flow: 'tabs', turnstileOnPassword: true })

    fireEvent.click(await screen.findByRole('tab', { name: 'Sign in with password' }))
    await screen.findByLabelText('Password')
    await waitFor(() => expect(turnstile.render).toHaveBeenCalled())

    // 密码表单填齐但挑战未过：提交禁用
    fireEvent.change(screen.getByLabelText('Email'), { target: { value: 'a@b.co' } })
    fireEvent.change(screen.getByLabelText('Password'), { target: { value: 'pw-123456' } })
    expect(screen.getByRole('button', { name: 'Sign in' })).toBeDisabled()

    // 用**最后一个** render 调用的回调发 token（密码侧 widget 在切 Tab 后挂载）
    act(() => turnstile.render.mock.calls.at(-1)![1].callback('tok-pw-tabs'))
    fireEvent.click(screen.getByRole('button', { name: 'Sign in' }))
    await waitFor(() =>
      expect(mockedApiFetch).toHaveBeenCalledWith('/auth/login', {
        method: 'POST',
        body: { email: 'a@b.co', password: 'pw-123456' },
        headers: { 'X-Turnstile-Token': 'tok-pw-tabs' },
      }),
    )
    // 发码侧那条通道没有被误用
    expect(mockedApiFetch).not.toHaveBeenCalledWith('/auth/send-code', expect.anything())
  })
})

describe('SignInForm 状态机与 config 门控', () => {
  it('发码后修改邮箱 → 重置验证码步骤，回到发送态', async () => {
    renderForm({ flow: 'email-first', onSuccess: vi.fn() })
    fireEvent.change(screen.getByLabelText('Email'), { target: { value: 'a@x.test' } })
    fireEvent.click(screen.getByRole('button', { name: 'Send code' }))
    expect(await screen.findByLabelText('Verification code')).toBeInTheDocument()

    fireEvent.change(screen.getByLabelText('Email'), { target: { value: 'b@x.test' } })
    await waitFor(() => expect(screen.queryByLabelText('Verification code')).toBeNull())
    expect(screen.getByRole('button', { name: /Resend in 60s/ })).toBeInTheDocument()
  })

  it('/config 加载中 / 失败：提交被禁用，失败时展示重试入口', () => {
    siteCfgState.isPending = true
    const { rerender } = renderForm({ passwordOnly: true })
    fireEvent.change(screen.getByLabelText('Email'), { target: { value: 'a@b.co' } })
    fireEvent.change(screen.getByLabelText('Password'), { target: { value: 'pw-123456' } })
    expect(screen.getByRole('button', { name: 'Sign in' })).toBeDisabled()

    siteCfgState.isPending = false
    siteCfgState.isError = true
    rerender(<SignInForm passwordOnly />)
    expect(screen.getByRole('alert')).toHaveTextContent(/Could not load the site configuration/)
    expect(screen.getByRole('button', { name: 'Sign in' })).toBeDisabled()
    fireEvent.click(screen.getByRole('button', { name: 'Retry' }))
    expect(siteCfgRefetch).toHaveBeenCalledTimes(1)
  })

  it('passwordOnly 默认不渲染“忘记密码 / 创建账号”链接（显式传路径仍可显示）', () => {
    const { rerender } = renderForm({ passwordOnly: true })
    expect(screen.queryByRole('link', { name: 'Forgot password?' })).toBeNull()
    expect(screen.queryByTestId('register-link')).toBeNull()
    rerender(<SignInForm passwordOnly resetPath="/reset" registerPath="/register" />)
    expect(screen.getByRole('link', { name: 'Forgot password?' })).toHaveAttribute('href', '/reset')
    expect(screen.getByTestId('register-link')).toBeInTheDocument()
  })
})
