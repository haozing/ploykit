import '@testing-library/jest-dom/vitest'
import { act, render, screen, waitFor } from '@testing-library/react'
import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { BillingSuccessPage } from '../BillingSuccessPage'

let queryData: unknown = null
let queryStamp = 0
let queryError: unknown = null
let queryIsError = false
const queryRefetch = vi.fn(async () => {})

let cacheData: unknown = null
vi.mock('@tanstack/react-query', () => ({
  useQuery: () => ({
    data: queryData,
    dataUpdatedAt: queryStamp,
    isPending: false,
    error: queryError,
    isError: queryIsError,
    refetch: queryRefetch,
  }),
  useQueryClient: () => ({ getQueryData: () => cacheData }),
}))

const wsMocks = vi.hoisted(() => ({ id: 'ws-1' }))
vi.mock('../../../../../hooks/src/hooks/useWorkspace', () => ({
  useWorkspace: () => ({
    current: { id: wsMocks.id, name: 'Acme', slug: 'acme', plan_code: 'free', role: 'owner' },
    switchTo: vi.fn(),
    clear: vi.fn(),
  }),
}))

const navMocks = vi.hoisted(() => ({ navigate: vi.fn(async () => {}) }))
vi.mock('../../../router', () => ({
  useNavigate: () => navMocks.navigate,
}))

const apiMocks = vi.hoisted(() => ({
  get: vi.fn(), post: vi.fn(), put: vi.fn(), patch: vi.fn(), delete: vi.fn(),
}))
vi.mock('../../../../../hooks/src/hooks/useApi', () => ({ useApi: () => apiMocks }))

const toastMocks = vi.hoisted(() => ({
  success: vi.fn(), error: vi.fn(), info: vi.fn(),
}))
vi.mock('../../../components/toast', () => ({ toast: toastMocks }))

const PAID_SUB = {
  plan_code: 'pro',
  orders: [
    { id: 'o-paid', plan_code: 'pro', interval: 'monthly', amount_cents: 990, currency: 'usd', status: 'paid', created_at: '2026-10-05T00:00:00Z' },
  ],
}

function renderPage() {
  return render(<BillingSuccessPage />)
}

function rerenderPage(rerender: (node: React.ReactNode) => void) {
  rerender(<BillingSuccessPage />)
}

beforeEach(() => {
  vi.clearAllMocks()
  queryData = null
  queryStamp = 0
  queryError = null
  queryIsError = false
  cacheData = null
  wsMocks.id = 'ws-1'
  sessionStorage.clear()
  window.history.replaceState({}, '', '/billing/success')
})

afterEach(() => {
  vi.useRealTimers()
})

describe('BillingSuccessPage', () => {
  it('轮询期间渲染骨架与提示', async () => {
    queryData = { plan_code: 'free', orders: [] }
    queryStamp = 1
    renderPage()
    expect(screen.getByText('Confirming payment result…')).toBeInTheDocument()
    expect(screen.getByText(/Do not close this page/)).toBeInTheDocument()
  })

  it('出现已支付订单 → toast 成功并跳转计费页', async () => {
    queryData = { plan_code: 'free', orders: [] }
    queryStamp = 1
    const { rerender } = renderPage()


    queryData = PAID_SUB
    queryStamp = 2
    rerenderPage(rerender)

    await waitFor(() => expect(toastMocks.success).toHaveBeenCalledWith('Payment successful; your plan is now active'))
    await waitFor(() => expect(navMocks.navigate).toHaveBeenCalledWith('/settings/workspace/billing'))
  })

  it('套餐变化（无新订单）同样判定成功', async () => {
    queryData = { plan_code: 'free', orders: [] }
    queryStamp = 1
    const { rerender } = renderPage()
    queryData = { plan_code: 'pro', orders: [] }
    queryStamp = 2
    rerenderPage(rerender)
    await waitFor(() => expect(toastMocks.success).toHaveBeenCalled())
  })

  it('P1-4：数据无变化轮询（data 引用不变、dataUpdatedAt 前进）→ 达到上限后超时兜底回跳', async () => {
    const unchanged = { plan_code: 'free', orders: [] }
    queryData = unchanged
    queryStamp = 1
    const { rerender } = renderPage()



    for (let i = 2; i <= 14; i++) {
      queryStamp = i
      rerenderPage(rerender)
    }
    await waitFor(() => expect(toastMocks.info).toHaveBeenCalledWith('Payment confirmation timed out; check the billing page later'))
    await waitFor(() => expect(navMocks.navigate).toHaveBeenCalledWith('/settings/workspace/billing'))
    expect(toastMocks.success).not.toHaveBeenCalled()
  })

  it('P1-4：基线来自 query 缓存（支付完成早于首次轮询）→ 首询即判定成功', async () => {

    cacheData = { plan_code: 'free', orders: [] }

    queryData = PAID_SUB
    queryStamp = 1
    renderPage()

    await waitFor(() => expect(toastMocks.success).toHaveBeenCalledWith('Payment successful; your plan is now active'))
    await waitFor(() => expect(navMocks.navigate).toHaveBeenCalledWith('/settings/workspace/billing'))
  })

  it('冷缓存整页回跳：sessionStorage 记住 order_id → 首询即命中已支付订单判成功（不把已支付态当基线）', async () => {
    cacheData = null // 整页跳转后内存 QueryClient 为空
    sessionStorage.setItem('ploykit:billing:pendingCheckout', JSON.stringify({
      orderId: 'o-paid', startedAt: Date.UTC(2026, 9, 5, 0, 0, 0), wsId: 'ws-1',
    }))
    queryData = PAID_SUB
    queryStamp = 1
    renderPage()

    await waitFor(() => expect(toastMocks.success).toHaveBeenCalledWith('Payment successful; your plan is now active'))
    expect(sessionStorage.getItem('ploykit:billing:pendingCheckout')).toBeNull()
  })

  it('checkout 订单失败/取消 → 立即失败提示并回跳（不等到超时）', async () => {
    cacheData = null
    sessionStorage.setItem('ploykit:billing:pendingCheckout', JSON.stringify({
      orderId: 'o-failed', startedAt: Date.UTC(2026, 9, 5), wsId: 'ws-1',
    }))
    queryData = {
      plan_code: 'free',
      orders: [
        { id: 'o-failed', plan_code: 'pro', interval: 'monthly', amount_cents: 990, currency: 'usd', status: 'failed', created_at: '2026-10-05T00:00:00Z' },
      ],
    }
    queryStamp = 1
    renderPage()

    await waitFor(() => expect(toastMocks.error).toHaveBeenCalledWith('Payment failed or was canceled; check the billing page for details'))
    await waitFor(() => expect(navMocks.navigate).toHaveBeenCalled())
    expect(toastMocks.info).not.toHaveBeenCalled()
  })

  it('URL ?order_id= 命中最近订单窗口之外的已支付订单：回退 created_at >= startedAt 判定成功', async () => {
    cacheData = null
    window.history.replaceState({}, '', '/billing/success?order_id=o-old-gone')
    // sessionStorage startedAt before the order created_at
    sessionStorage.setItem('ploykit:billing:pendingCheckout', JSON.stringify({
      orderId: 'o-old-gone', startedAt: Date.UTC(2026, 9, 5), wsId: 'ws-1',
    }))
    queryData = {
      plan_code: 'free',
      orders: [
        { id: 'o-new', plan_code: 'pro', interval: 'monthly', amount_cents: 990, currency: 'usd', status: 'paid', created_at: '2026-10-05T00:00:01Z' },
      ],
    }
    queryStamp = 1
    renderPage()

    await waitFor(() => expect(toastMocks.success).toHaveBeenCalled())
  })

  it('查询持续失败/无数据更新 → 墙钟超时仍触发，不无限转圈', async () => {
    vi.useFakeTimers()
    queryData = null
    queryStamp = 0
    queryIsError = true
    queryError = new Error('boom')
    renderPage()
    expect(screen.getByRole('alert')).toBeInTheDocument()

    await act(async () => {
      await vi.advanceTimersByTimeAsync(60_000)
    })
    expect(toastMocks.info).toHaveBeenCalledWith('Payment confirmation timed out; check the billing page later')
    expect(navMocks.navigate).toHaveBeenCalled()
  })

  it('查询错误态渲染可重试错误', async () => {
    queryIsError = true
    queryError = new Error('boom')
    renderPage()
    expect(screen.getByRole('alert')).toHaveTextContent(/Failed to load subscription status|boom/)
  })

  it('切换工作区 → 重挂载并重置基线，不拿旧工作区基线误报支付成功', async () => {
    queryData = { plan_code: 'free', orders: [] }
    queryStamp = 1
    const { rerender } = renderPage()
    await waitFor(() => expect(screen.getByText('Confirming payment result…')).toBeInTheDocument())

    // 切到另一个工作区：冷缓存下首个响应 plan 与旧基线不同，旧实现会误判成功
    wsMocks.id = 'ws-2'
    cacheData = null
    queryData = { plan_code: 'pro', orders: [] }
    queryStamp = 2
    rerenderPage(rerender)

    await new Promise((r) => setTimeout(r, 20))
    expect(toastMocks.success).not.toHaveBeenCalled()
  })
})
