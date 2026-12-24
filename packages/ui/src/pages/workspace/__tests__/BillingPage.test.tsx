import '@testing-library/jest-dom/vitest'
import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { RouterTestHarness, useSearchParamsCompat } from '../../../router'
import { describe, it, expect, vi, beforeEach } from 'vitest'
import { BillingPage } from '../BillingPage'

const billingMocks = vi.hoisted(() => ({ useBilling: vi.fn() }))
vi.mock('../../../../../hooks/src/hooks/useBilling', () => ({ useBilling: billingMocks.useBilling }))

vi.mock('../../../../../hooks/src/hooks/useWorkspace', () => ({
  useWorkspace: () => ({
    current: { id: 'ws-1', name: 'Acme', slug: 'acme', plan_code: 'free', role: 'owner' },
    switchTo: vi.fn(),
    clear: vi.fn(),
  }),
}))

const apiMocks = vi.hoisted(() => ({
  get: vi.fn(), post: vi.fn(), put: vi.fn(), patch: vi.fn(), delete: vi.fn(),
}))
vi.mock('../../../../../hooks/src/hooks/useApi', () => ({ useApi: () => apiMocks }))




const clientGet = vi.hoisted(() => vi.fn())
vi.mock('@ploykit/client', () => {
  class ApiError extends Error {
    status: number
    code: string
    constructor(status: number, code: string, message: string) {
      super(message)
      this.status = status
      this.code = code
    }
  }
  return {
    api: { get: clientGet, post: vi.fn() },
    ApiError,
    setWorkspaceIdProvider: vi.fn(),
  }
})

const toastMocks = vi.hoisted(() => ({
  success: vi.fn(), error: vi.fn(), info: vi.fn(),
}))
vi.mock('../../../components/toast', () => ({ toast: toastMocks }))


const confirmSpy = vi.hoisted(() => vi.fn(async () => true))
vi.mock('../../../components/ConfirmDialog', () => ({ useConfirm: () => confirmSpy }))

type TestPlan = {
  code: string
  name: string
  limits: Record<string, number>
  sort_no: number
  currency?: string
  monthly?: number
  yearly?: number
  one_time?: number
  features?: string[]
  refund_note?: string
  sellable_intervals?: string[]
}

const plans: TestPlan[] = [
  { code: 'free', name: 'Free', limits: { tasks_monthly: 100, price_monthly_cents: 0, price_yearly_cents: 0 }, sort_no: 1 },
  { code: 'pro', name: 'Pro', limits: { tasks_monthly: 10000, price_monthly_cents: 990, price_yearly_cents: 9900 }, sort_no: 2 },
]
const orders = [
  { id: 'o-1', plan_code: 'pro', interval: 'yearly', amount_cents: 990, currency: 'usd', status: 'pending', created_at: '2026-10-01T00:00:00Z' },
  { id: 'o-2', plan_code: 'starter', interval: 'yearly', amount_cents: 4900, currency: 'usd', status: 'paid', created_at: '2026-09-01T00:00:00Z' },
]


function SearchProbe() {
  const [sp] = useSearchParamsCompat()
  return <span data-testid="search-params">{sp.toString()}</span>
}

// RouterTestHarness 底下的 tanstack RouterProvider 首帧为 pending（初始 load 异步
// 完成）——渲染后等页面挂载再返回，断言/交互即可同步写。
async function renderPage(initialUrl = '/billing', plansOverride?: TestPlan[], extra?: Record<string, unknown>) {
  billingMocks.useBilling.mockReturnValue({
    subscription: { plan_code: 'free', orders },
    plans: plansOverride ?? plans,
    loading: false,
    refresh: vi.fn(),
    ...extra,
  })
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const result = render(
    <QueryClientProvider client={qc}>
      <RouterTestHarness initialEntries={[initialUrl]}>
        <BillingPage />
        <SearchProbe />
      </RouterTestHarness>
    </QueryClientProvider>,
  )
  await waitFor(() => expect(screen.queryByTestId('search-params')).not.toBeNull())
  return result
}

beforeEach(() => {
  vi.clearAllMocks()
  apiMocks.post.mockResolvedValue({ action_url: 'https://checkout.example.com/s/1' })
  
  
  apiMocks.get.mockImplementation(async (url: string) => {
    if (url === '/api/billing/subscription') return { plan_code: 'free', orders: [] }
    if (url === '/api/billing/plans') return []
    if (url === '/api/usage') return { workspace_id: 'ws-1', plan_code: 'free', period: '2026-12', items: [], wallet: {} }
    throw new Error('unexpected GET ' + url)
  })
  
  clientGet.mockResolvedValue({})
})

describe('BillingPage', () => {
  it('渲染当前套餐卡、套餐卡与订单表', async () => {
    await renderPage()
    expect(screen.getByText('Current subscription')).toBeInTheDocument()
    expect(screen.getByText(/, 2 orders in total \(1 pending\)\./)).toBeInTheDocument()
    // Free 档价格 0 → 价格位也渲染 'Free'（与套餐名同词，断言计数不断言唯一）
    expect(screen.getAllByText('Free').length).toBeGreaterThanOrEqual(2)
    expect(screen.getByText('Pro')).toBeInTheDocument()

    expect(screen.getAllByText('¥9.90').length).toBe(1)
    expect(screen.getByText(/USD 9\.90/)).toBeInTheDocument()
    expect(screen.getByText(/USD 49\.00/)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Current plan' })).toBeDisabled()

    expect(screen.getAllByText('pro').length).toBeGreaterThan(0)
    expect(screen.getByRole('button', { name: 'Cancel' })).toBeInTheDocument()
  })

  it('B9：价格单位"/月"两侧空格平衡（此前"¥999/月"失衡）', async () => {
    await renderPage()
    expect(
      screen.getByText((_, el) => el?.tagName === 'SPAN' && el.textContent === ' / month'),
    ).toBeInTheDocument()
  })

  it('P2-6：订阅/套餐加载失败 → PageError 错误态（不再静默空页谎报空数据）', async () => {
    await renderPage('/billing', undefined, { error: new Error('网络连接失败') })

    const alert = await screen.findByRole('alert')
    expect(alert).toHaveTextContent('网络连接失败')
    expect(screen.queryByText('Choose a plan')).not.toBeInTheDocument()

    expect(screen.queryByText('No orders yet')).not.toBeInTheDocument()
    expect(screen.queryByText(/\d+ orders in total/)).not.toBeInTheDocument()
  })

  it('P2-6 补强：仅套餐失败（订阅正常）→ 仍进错误态，不按空套餐渲染', async () => {
    await renderPage('/billing', undefined, { error: new Error('套餐接口 500') })
    const alert = await screen.findByRole('alert')
    expect(alert).toHaveTextContent('套餐接口 500')
    expect(screen.queryByText('Choose a plan')).not.toBeInTheDocument()
  })

  it('升级 CTA 提交 POST /api/billing/checkout 并跳转 action_url', async () => {
    await renderPage()
    fireEvent.click(screen.getByRole('button', { name: 'Upgrade' }))
    await waitFor(() =>
      expect(apiMocks.post).toHaveBeenCalledWith('/api/billing/checkout', {
        plan_code: 'pro', interval: 'monthly', channel: 'stripe',
      }),
    )
  })

  it('整页跳转前把 checkout 的 order_id 写进 sessionStorage（供 /billing/success 冷缓存确认）', async () => {
    sessionStorage.clear()
    apiMocks.post.mockResolvedValueOnce({
      action_url: 'https://checkout.example.com/s/9',
      order_id: 'order-abc-123',
    })
    await renderPage()
    fireEvent.click(screen.getByRole('button', { name: 'Upgrade' }))
    await waitFor(() => {
      const raw = sessionStorage.getItem('ploykit:billing:pendingCheckout')
      expect(raw).toBeTruthy()
      expect(JSON.parse(raw!)).toMatchObject({ orderId: 'order-abc-123', wsId: 'ws-1' })
    })
  })

  it('B7：Stripe 专属跳回文案仅在 Stripe 渠道下显示', async () => {
    await renderPage()
    expect(
      screen.getByText('Upgrades take effect immediately; you will be redirected back once Stripe checkout completes.'),
    ).toBeInTheDocument()
  })

  it('interval 切换到按年 → 价格取 price_yearly_cents', async () => {
    await renderPage()
    fireEvent.click(screen.getByRole('button', { name: 'Yearly' }))
    await waitFor(() => expect(screen.getByText('¥99.00')).toBeInTheDocument())
    fireEvent.click(screen.getByRole('button', { name: 'Upgrade' }))
    await waitFor(() =>
      expect(apiMocks.post).toHaveBeenCalledWith(
        '/api/billing/checkout',
        expect.objectContaining({ interval: 'yearly' }),
      ),
    )
  })

  it('B6：周期选择写入 URL searchParams', async () => {
    await renderPage('/billing')
    expect(screen.getByTestId('search-params').textContent).toBe('')
    fireEvent.click(screen.getByRole('button', { name: 'Yearly' }))
    await waitFor(() =>
      expect(screen.getByTestId('search-params').textContent).toBe('interval=yearly'),
    )
  })

  it('B6：渠道选择写入 URL searchParams', async () => {
    clientGet.mockResolvedValue({ billing_channels: ['stripe', 'alipay', 'manual'] })
    await renderPage('/billing')
    fireEvent.click(await screen.findByRole('combobox', { name: 'Payment channel' }))
    const option = await screen.findByRole('option', { name: 'Alipay' })
    fireEvent.pointerDown(option, { button: 0, pointerType: 'mouse' })
    fireEvent.pointerUp(option, { button: 0, pointerType: 'mouse' })
    fireEvent.click(option)
    await waitFor(() =>
      expect(screen.getByTestId('search-params').textContent).toContain('channel=alipay'),
    )
  })

  it('B6：URL 带参进入 → 周期/渠道按参数初始化', async () => {
    clientGet.mockResolvedValue({ billing_channels: ['stripe', 'manual'] })
    await renderPage('/billing?interval=yearly&channel=manual')
    await waitFor(() => expect(screen.getByText('¥99.00')).toBeInTheDocument())
    fireEvent.click(screen.getByRole('button', { name: 'Upgrade' }))
    await waitFor(() =>
      expect(apiMocks.post).toHaveBeenCalledWith('/api/billing/checkout', {
        plan_code: 'pro', interval: 'yearly', channel: 'manual',
      }),
    )
  })

  it('取消 pending 订单 → POST orders/{id}/cancel；B8：确认框周期文案、术语"待处理"', async () => {
    await renderPage()
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }))
    expect(confirmSpy).toHaveBeenCalledWith(
      expect.objectContaining({ description: 'Cancel the pending order for pro (Yearly)?' }),
    )
    await waitFor(() =>
      expect(apiMocks.post).toHaveBeenCalledWith('/api/billing/orders/o-1/cancel'),
    )
    await waitFor(() => expect(toastMocks.success).toHaveBeenCalled())
  })

  it('B8：订单卡文案与徽章术语统一（"待处理"），不再"待支付"', async () => {
    await renderPage()
    expect(screen.getByText(/\(1 pending\)/)).toBeInTheDocument()
    expect(screen.queryByText(/awaiting payment/)).not.toBeInTheDocument()
  })
})

describe('BillingPage UP-8：one_time 套餐过滤（D4 price-key capability，非 code 前缀）', () => {
  const packOnly = { code: 'pack_100', name: '积分包 100', limits: { tasks_monthly: 100, price_one_time_cents: 990 }, sort_no: 2 }

  it('仅含 price_one_time_cents 的 plan 不渲染进订阅网格（capability 判据，不看 code 前缀）', async () => {
    await renderPage('/billing', [
      { code: 'free', name: 'Free', limits: { tasks_monthly: 100, price_monthly_cents: 0, price_yearly_cents: 0 }, sort_no: 1 },
      { code: 'bundle_200', name: 'Bundle 200', limits: { tasks_monthly: 200, price_one_time_cents: 1990 }, sort_no: 3 },
      packOnly,
    ])
    expect(screen.getAllByText('Free').length).toBeGreaterThanOrEqual(2)
    const subGrid = screen.getByTestId('billing-subscription-plans')
    const offers = screen.getByTestId('billing-one-time-offers')
    expect(subGrid).not.toHaveTextContent('积分包 100')
    expect(subGrid).not.toHaveTextContent('Bundle 200')
    expect(offers).toHaveTextContent('积分包 100')
    expect(offers).toHaveTextContent('Bundle 200')
  })

  it('monthly + one_time 双价 plan 照常渲染月付卡（价格取订阅键）', async () => {
    await renderPage('/billing', [
      { code: 'pro', name: 'Pro', limits: { tasks_monthly: 10000, price_monthly_cents: 990, price_yearly_cents: 9900, price_one_time_cents: 499 }, sort_no: 1 },
    ])
    expect(screen.getByText('Pro')).toBeInTheDocument()
    expect(screen.getByText('¥9.90')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Upgrade' })).toBeEnabled()
  })

  it('sellable_intervals 由服务端派生时优先按它过滤（one_time-only offer 不进订阅网格）', async () => {
    await renderPage('/billing', [
      {
        code: 'pack_200',
        name: 'Pack 200',
        limits: { tasks_monthly: 200, price_monthly_cents: 990, price_one_time_cents: 1990 },
        sellable_intervals: ['one_time'],
        sort_no: 1,
      },
      {
        code: 'pro',
        name: 'Pro',
        limits: { tasks_monthly: 10000, price_monthly_cents: 990, price_yearly_cents: 9900 },
        sellable_intervals: ['monthly', 'yearly'],
        sort_no: 2,
      },
    ])
    expect(screen.getByText('Pro')).toBeInTheDocument()
    expect(screen.getByTestId('billing-subscription-plans')).not.toHaveTextContent('Pack 200')
    expect(screen.getByTestId('billing-one-time-offers')).toHaveTextContent('Pack 200')
  })

  it('全部 plan 被过滤（仅 one_time 包）→ 订阅空态成立，积分包进一次性区', async () => {
    await renderPage('/billing', [packOnly])
    expect(screen.getByText('No subscribable plans yet')).toBeInTheDocument()
    expect(screen.getByTestId('billing-subscription-plans')).not.toHaveTextContent('积分包 100')
    expect(screen.getByTestId('billing-one-time-offers')).toHaveTextContent('积分包 100')
  })

  it('套餐卡价格按 plan.currency 渲染（USD → "USD 49.99"，此前漏传币种固定显示 ¥）', async () => {
    await renderPage('/billing', [
      { code: 'pro', name: 'Pro USD', currency: 'USD', limits: { tasks_monthly: 10000, price_monthly_cents: 4999, price_yearly_cents: 9900 }, sort_no: 1 },
    ])
    expect(screen.getByText('Pro USD')).toBeInTheDocument()
    expect(screen.getByText('USD 49.99')).toBeInTheDocument()
  })
})

describe('BillingPage P2-01：免费档与可售 interval 语义', () => {
  const freePlan: TestPlan = {
    code: 'free',
    name: 'Free Tier',
    currency: 'USD',
    monthly: -1,
    yearly: -1,
    one_time: -1,
    limits: { tasks_monthly: 50 },
    sellable_intervals: [],
    sort_no: 1,
  }
  const monthlyOnly: TestPlan = {
    code: 'starter',
    name: 'Starter',
    currency: 'USD',
    monthly: 990,
    yearly: -1,
    one_time: -1,
    limits: { tasks_monthly: 1000, price_monthly_cents: 990 },
    sellable_intervals: ['monthly'],
    sort_no: 1,
  }

  it('免费套餐 sellable_intervals 为空仍按服务端语义渲染为订阅候选', async () => {
    await renderPage('/billing', [
      freePlan,
      {
        code: 'pro',
        name: 'Pro',
        currency: 'USD',
        monthly: 990,
        yearly: 9900,
        one_time: -1,
        limits: { tasks_monthly: 10000, price_monthly_cents: 990, price_yearly_cents: 9900 },
        sellable_intervals: ['monthly', 'yearly'],
        sort_no: 2,
      },
    ])
    const grid = screen.getByTestId('billing-subscription-plans')
    expect(grid).toHaveTextContent('Free Tier')
    expect(grid).toHaveTextContent('Pro')
    const freeCard = grid.querySelector('[data-plan-code="free"]')
    expect(freeCard).not.toBeNull()
    expect(freeCard).toHaveTextContent('Free')
  })

  it('仅月付可售 plan 禁用 Yearly，URL 传入 yearly 也钳制为 monthly 提交', async () => {
    await renderPage('/billing?interval=yearly', [monthlyOnly])
    expect(screen.getByRole('button', { name: 'Yearly' })).toBeDisabled()
    expect(screen.getByRole('button', { name: 'Monthly' })).toBeEnabled()
    const card = document.querySelector('[data-plan-code="starter"]') as HTMLElement
    expect(within(card).getByText('USD 9.90')).toBeInTheDocument()
    fireEvent.click(within(card).getByRole('button', { name: 'Upgrade' }))
    await waitFor(() =>
      expect(apiMocks.post).toHaveBeenCalledWith('/api/billing/checkout', {
        plan_code: 'starter', interval: 'monthly', channel: 'stripe',
      }),
    )
    expect(apiMocks.post).not.toHaveBeenCalledWith(
      '/api/billing/checkout',
      expect.objectContaining({ interval: 'yearly' }),
    )
  })

  it('年付仅对声明可售的 plan 可提交，月付专属 plan 在年付周期下禁用', async () => {
    await renderPage('/billing', [
      monthlyOnly,
      {
        code: 'both',
        name: 'Both',
        currency: 'USD',
        monthly: 990,
        yearly: 9900,
        one_time: -1,
        limits: { tasks_monthly: 10000, price_monthly_cents: 990, price_yearly_cents: 9900 },
        sellable_intervals: ['monthly', 'yearly'],
        sort_no: 2,
      },
    ])
    fireEvent.click(screen.getByRole('button', { name: 'Yearly' }))
    const monthlyCard = document.querySelector('[data-plan-code="starter"]') as HTMLElement
    const bothCard = document.querySelector('[data-plan-code="both"]') as HTMLElement
    expect(within(monthlyCard).getByRole('button', { name: 'Upgrade' })).toBeDisabled()
    expect(within(monthlyCard).getByText('Not available for the selected billing interval.')).toBeInTheDocument()
    expect(within(bothCard).getByRole('button', { name: 'Upgrade' })).toBeEnabled()
    fireEvent.click(within(bothCard).getByRole('button', { name: 'Upgrade' }))
    await waitFor(() =>
      expect(apiMocks.post).toHaveBeenCalledWith('/api/billing/checkout', {
        plan_code: 'both', interval: 'yearly', channel: 'stripe',
      }),
    )
  })
})

describe('BillingPage P1-09：一次性积分包购买 UI', () => {
  const freePlan: TestPlan = {
    code: 'free',
    name: 'Free Tier',
    currency: 'USD',
    monthly: -1,
    yearly: -1,
    one_time: -1,
    limits: { tasks_monthly: 50 },
    sellable_intervals: [],
    sort_no: 1,
  }
  const creditPack: TestPlan = {
    code: 'pack_450',
    name: '450 任务积分包',
    currency: 'USD',
    monthly: -1,
    yearly: -1,
    one_time: 1900,
    limits: { tasks_monthly: 450, price_one_time_cents: 1900 },
    features: ['450 次任务额度，跨月有效', '一次性购买，不改变当前套餐'],
    refund_note: '未使用的积分可在退款后回收；已使用部分不追回。',
    sellable_intervals: ['one_time'],
    sort_no: 3,
  }

  it('独立展示名称/价格/特性/退款说明，Buy 提交 interval=one_time 与所选渠道', async () => {
    clientGet.mockResolvedValue({ billing_channels: ['stripe', 'alipay'] })
    apiMocks.post.mockResolvedValue({ action_url: 'https://checkout.example.com/offer/1' })
    await renderPage('/billing?channel=alipay', [freePlan, creditPack])
    const offers = screen.getByTestId('billing-one-time-offers')
    expect(offers).toHaveTextContent('450 任务积分包')
    expect(offers).toHaveTextContent('USD 19.00')
    expect(offers).toHaveTextContent('450 次任务额度，跨月有效')
    expect(offers).toHaveTextContent('未使用的积分可在退款后回收；已使用部分不追回。')
    const subGrid = screen.getByTestId('billing-subscription-plans')
    expect(subGrid).not.toHaveTextContent('450 任务积分包')
    expect(screen.getByRole('button', { name: 'Monthly' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Yearly' })).toBeInTheDocument()

    fireEvent.click(within(offers).getByRole('button', { name: 'Buy' }))
    await waitFor(() =>
      expect(apiMocks.post).toHaveBeenCalledWith('/api/billing/checkout', {
        plan_code: 'pack_450', interval: 'one_time', channel: 'alipay',
      }),
    )
  })

  it('manual 渠道无 action_url → 渲染线下支付指引并提示订单已创建', async () => {
    clientGet.mockResolvedValue({ billing_channels: ['manual'] })
    apiMocks.post.mockResolvedValue({ action_url: '' })
    await renderPage('/billing?channel=manual', [freePlan, creditPack])
    const offers = screen.getByTestId('billing-one-time-offers')
    fireEvent.click(within(offers).getByRole('button', { name: 'Buy' }))
    const note = await screen.findByRole('alert')
    expect(note).toHaveTextContent('450 任务积分包')
    expect(toastMocks.success).toHaveBeenCalledWith('Order created; please contact the admin to complete the payment')
    expect(toastMocks.error).not.toHaveBeenCalled()
    expect(apiMocks.post).toHaveBeenCalledWith('/api/billing/checkout', {
      plan_code: 'pack_450', interval: 'one_time', channel: 'manual',
    })
  })

  it('进行中按钮禁用并显示跳转态，失败后恢复并 toast 报错', async () => {
    let rejectPost: (err: Error) => void = () => {}
    apiMocks.post.mockReturnValue(new Promise((_, reject) => { rejectPost = reject }))
    await renderPage('/billing', [freePlan, creditPack])
    const offers = screen.getByTestId('billing-one-time-offers')
    fireEvent.click(within(offers).getByRole('button', { name: 'Buy' }))
    const busy = await within(offers).findByRole('button', { name: /Redirecting to checkout/ })
    expect(busy).toBeDisabled()
    rejectPost(new Error('checkout failed'))
    await waitFor(() => expect(toastMocks.error).toHaveBeenCalled())
    expect(within(offers).getByRole('button', { name: 'Buy' })).toBeEnabled()
  })

  it('不可售一次性 offer（未声明 one_time 或价格 0）不渲染，也不进入订阅网格', async () => {
    await renderPage('/billing', [
      {
        code: 'starter',
        name: 'Starter',
        currency: 'USD',
        monthly: 990,
        yearly: -1,
        one_time: -1,
        limits: { tasks_monthly: 1000, price_monthly_cents: 990 },
        sellable_intervals: ['monthly'],
        sort_no: 1,
      },
      {
        code: 'pack_unmapped',
        name: 'Unmapped Pack',
        currency: 'USD',
        monthly: -1,
        yearly: -1,
        one_time: 1900,
        limits: { price_one_time_cents: 1900 },
        sellable_intervals: [],
        sort_no: 2,
      },
      {
        code: 'pack_zero',
        name: 'Zero Pack',
        currency: 'USD',
        monthly: -1,
        yearly: -1,
        one_time: 0,
        limits: { price_one_time_cents: 0 },
        sellable_intervals: ['one_time'],
        sort_no: 3,
      },
    ])
    expect(screen.queryByText('Unmapped Pack')).not.toBeInTheDocument()
    expect(screen.queryByText('Zero Pack')).not.toBeInTheDocument()
    expect(screen.queryByTestId('billing-one-time-offers')).not.toBeInTheDocument()
  })

  it('站点零支付渠道时 Buy 禁用并提示不可购买', async () => {
    clientGet.mockResolvedValue({ billing_channels: [] })
    await renderPage('/billing', [freePlan, creditPack])
    const offers = screen.getByTestId('billing-one-time-offers')
    const buy = within(offers).getByRole('button', { name: 'Buy' })
    await waitFor(() => expect(buy).toBeDisabled())
    expect(await within(offers).findByText('Purchase unavailable: no payment channels are configured on this site. Please contact the admin.')).toBeInTheDocument()
  })
})

describe('BillingPage B1/G4：manual 渠道接线（渠道表动态生成）', () => {
  it('/config 只注册 manual → 渠道表仅含 manual，未注册渠道不出现；升级可用且 POST channel=manual', async () => {
    clientGet.mockResolvedValue({ billing_channels: ['manual'] })
    await renderPage()



    await screen.findByText('Upgrades take effect immediately; after placing the order, contact the admin to complete the offline transfer. The order takes effect once the admin verifies it.')
    expect(screen.queryByText(/redirected back once Stripe checkout/)).not.toBeInTheDocument()

    const trigger = screen.getByRole('combobox', { name: 'Payment channel' })
    expect(trigger).toHaveTextContent('Offline transfer (verified by admin)')
    fireEvent.click(trigger)
    expect(await screen.findByRole('option', { name: 'Offline transfer (verified by admin)' })).toBeInTheDocument()
    expect(screen.queryByRole('option', { name: 'Stripe (card)' })).not.toBeInTheDocument()
    expect(screen.queryByRole('option', { name: 'Alipay' })).not.toBeInTheDocument()
    expect(screen.queryByRole('option', { name: 'WeChat Pay' })).not.toBeInTheDocument()

    const upgrade = screen.getByRole('button', { name: 'Upgrade' })
    expect(upgrade).toBeEnabled()
    fireEvent.click(upgrade)
    await waitFor(() =>
      expect(apiMocks.post).toHaveBeenCalledWith('/api/billing/checkout', {
        plan_code: 'pro', interval: 'monthly', channel: 'manual',
      }),
    )
  })

  it('未知渠道码回退为码本身展示（自定义渠道可选）', async () => {
    clientGet.mockResolvedValue({ billing_channels: ['manual', 'paypal'] })
    await renderPage()
    fireEvent.click(await screen.findByRole('combobox', { name: 'Payment channel' }))
    expect(await screen.findByRole('option', { name: 'Offline transfer (verified by admin)' })).toBeInTheDocument()
    expect(screen.getByRole('option', { name: 'paypal' })).toBeInTheDocument()
  })

  it('manual 空 InfoURL（checkout 201 但无 action_url）→ 渲染线下支付指引，不按错误处理', async () => {
    clientGet.mockResolvedValue({ billing_channels: ['manual'] })
    apiMocks.post.mockResolvedValue({ action_url: '' })
    await renderPage()


    await screen.findByText('Upgrades take effect immediately; after placing the order, contact the admin to complete the offline transfer. The order takes effect once the admin verifies it.')
    fireEvent.click(screen.getByRole('button', { name: 'Upgrade' }))
    // 线下支付指引由 stock Alert 渲染（role="alert"，非原手写 role="note"）
    const note = await screen.findByRole('alert')
    expect(note).toHaveTextContent('Created order for Pro (pending): contact the admin to complete the payment; the order takes effect after the admin verifies it.')
    expect(toastMocks.success).toHaveBeenCalledWith('Order created; please contact the admin to complete the payment')
    expect(toastMocks.error).not.toHaveBeenCalled()
    // manual 有 InfoURL 时 action_url 非空 → 正常跳转指引页（主链路测试已覆盖跳转分支）
  })

  it('/config 报零渠道 → 升级禁用 + 如实说明，不再"请切换支付渠道"式自相矛盾', async () => {
    clientGet.mockResolvedValue({ billing_channels: [] })
    await renderPage()

    const upgrade = await screen.findByRole('button', { name: 'Upgrade' })
    await waitFor(() => expect(upgrade).toBeDisabled())
    expect(screen.getByText('Upgrade unavailable: no payment channels are configured on this site. Please contact the admin.')).toBeInTheDocument()
    expect(screen.queryByText(/switch to another payment channel/)).not.toBeInTheDocument()
  })

  it('/config 失败 → 不放大为整页错误：渠道表回退已知全集不设限', async () => {
    clientGet.mockRejectedValue(new Error('config down'))
    await renderPage()

    expect(await screen.findByRole('button', { name: 'Upgrade' })).toBeEnabled()
    fireEvent.click(screen.getByRole('combobox', { name: 'Payment channel' }))
    expect(await screen.findByRole('option', { name: 'Offline transfer (verified by admin)' })).toBeInTheDocument()
    expect(screen.getByRole('option', { name: 'Stripe (card)' })).toBeInTheDocument()
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  })

  it('P1-09：展示持久积分钱包余额（/api/usage.wallet）', async () => {
    apiMocks.get.mockImplementation(async (url: string) => {
      if (url === '/api/billing/subscription') return { plan_code: 'free', orders: [] }
      if (url === '/api/billing/plans') return []
      if (url === '/api/usage') {
        return {
          workspace_id: 'ws-1', plan_code: 'free', period: '2026-12', items: [],
          wallet: {
            tasks_monthly: {
              workspace_id: 'ws-1', quota_key: 'tasks_monthly', available: 350, debt: 0,
              lots: [], sources: [],
            },
          },
        }
      }
      throw new Error('unexpected GET ' + url)
    })
    await renderPage()
    const wallet = await screen.findByTestId('billing-wallet')
    expect(wallet).toHaveTextContent('350')
    expect(wallet.querySelector('[data-wallet-key="tasks_monthly"]')).not.toBeNull()
  })
})
