import { render } from '@testing-library/react'
import { afterEach, describe, expect, it } from 'vitest'
import { Pricing, type PricingPlanProp, type PricingProps } from './StaticPages'
import { buildRouteTable } from '../routes-table'

afterEach(() => {
  document.head.querySelectorAll('script[type="application/ld+json"]').forEach((el) => el.remove())
})

const fixture: PricingProps = {
  plans: [
    {
      code: 'free',
      name: 'Free',
      currency: 'USD',
      trial_days: 0,
      monthly: -1,
      yearly: -1,
      one_time: -1,
      monthly_display: '',
      yearly_display: '',
      one_time_display: '',
      features: ['1 个工作区'],
      refund_note: '免费版不产生费用，无需退款。',
      limits: [
        { key: 'tasks_monthly', value: 50, display: '50' },
        { key: 'workspaces', value: 1, display: '1' },
      ],
      sellable_intervals: [],
    },
    {
      code: 'pro',
      name: 'Pro',
      currency: 'USD',
      trial_days: 14,
      monthly: 9900,
      yearly: 99900,
      one_time: -1,
      monthly_display: '$99.00',
      yearly_display: '$999.00',
      one_time_display: '',
      features: ['无限工作区', '无限任务'],
      refund_note: '订阅期内可随时取消。',
      limits: [
        { key: 'tasks_monthly', value: -1, display: '不限' },
        { key: 'workspaces', value: -1, display: '不限' },
      ],
      sellable_intervals: ['monthly', 'yearly'],
    },
  ],
  offers: [],
}

describe('StaticPages pricing from loader props', () => {
  it('renders plan names, prices, currency and limits from props (no hard-coded ¥99)', () => {
    const { container } = render(<Pricing {...fixture} />)
    const text = container.textContent ?? ''
    expect(text).toContain('Free')
    expect(text).toContain('Pro')
    expect(text).toContain('$99.00')
    expect(text).toContain('$999.00')
    expect(text).toContain('USD')
    expect(text).toContain('tasks_monthly')
    expect(text).toContain('50')
    expect(text).not.toContain('¥99')
    expect(text).not.toContain('最多 5 名成员')

    const pro = container.querySelector('[data-plan-code="pro"]')
    expect(pro).not.toBeNull()
    expect(pro?.getAttribute('data-currency')).toBe('USD')
    expect(pro?.getAttribute('data-monthly')).toBe('9900')
    expect(pro?.getAttribute('data-yearly')).toBe('99900')
    const limit = pro?.querySelector('[data-limit-key="tasks_monthly"]')
    expect(limit?.getAttribute('data-limit-value')).toBe('-1')
  })

  it('emits FAQPage structured data mirroring the visible FAQ', () => {
    render(<Pricing {...fixture} />)
    const script = document.head.querySelector('script[type="application/ld+json"]')
    expect(script).not.toBeNull()
    const data = JSON.parse(script?.textContent ?? '')
    expect(data['@type']).toBe('FAQPage')
    expect(data.mainEntity).toHaveLength(2)
    expect(document.body.textContent).toContain(data.mainEntity[0].name)
  })

  it('empty props degrade to an explicit unavailable state, never fabricated prices', () => {
    const { container } = render(<Pricing />)
    expect(container.querySelector('[data-pricing-empty="true"]')).not.toBeNull()
    expect(container.textContent).not.toContain('¥99')
    expect(container.textContent).not.toContain('$99.00')
  })

  it('pricing route stays static+hydrated so GA4 collection remains active', () => {
    const table = buildRouteTable({
      login: { component: () => null },
      register: { component: () => null },
    })
    const pages = JSON.parse(table.toJSON()) as Array<{
      path: string
      render: string
      hydrate: string
    }>
    const pricing = pages.find((p) => p.path === '/pricing')
    expect(pricing).toBeDefined()
    expect(pricing?.render).toBe('static')
    expect(pricing?.hydrate).toBe('load')
  })

  it('links paid plans and one-time offers to the real billing purchase flow', () => {
    const offer: PricingPlanProp = {
      code: 'pack_450',
      name: '450 任务积分包',
      currency: 'USD',
      trial_days: 0,
      monthly: -1,
      yearly: -1,
      one_time: 1900,
      monthly_display: '',
      yearly_display: '',
      one_time_display: '$19.00',
      features: ['450 次任务额度，跨月有效'],
      refund_note: '未使用的积分可在退款后回收；已使用部分不追回。',
      limits: [{ key: 'tasks_monthly', value: 450, display: '450' }],
      sellable_intervals: ['one_time'],
    }
    const { container } = render(<Pricing plans={fixture.plans} offers={[offer]} />)

    const freeCard = container.querySelector('[data-plan-code="free"]')
    const freeCta = freeCard?.querySelector('a')
    expect(freeCta?.getAttribute('href')).toBe('/register')
    expect(freeCta?.textContent).toBe('免费开始')

    const proCard = container.querySelector('[data-plan-code="pro"]')
    const proCta = proCard?.querySelector('a')
    expect(proCta?.getAttribute('href')).toBe('/settings/workspace/billing?plan=pro&interval=monthly')
    expect(proCta?.getAttribute('href')).not.toBe('/about')
    expect(proCta?.textContent).toBe('升级套餐')

    const offerCard = container.querySelector('[data-plan-code="pack_450"]')
    expect(offerCard).not.toBeNull()
    expect(offerCard?.textContent).toContain('$19.00')
    expect(offerCard?.textContent).toContain('450 次任务额度，跨月有效')
    expect(offerCard?.textContent).toContain('未使用的积分可在退款后回收；已使用部分不追回。')
    const offerCta = offerCard?.querySelector('a')
    expect(offerCta?.getAttribute('href')).toBe('/settings/workspace/billing?plan=pack_450&interval=one_time')
    expect(offerCta?.getAttribute('href')).not.toBe('/about')
    expect(offerCta?.textContent).toBe('立即购买')
    expect(offerCta?.getAttribute('data-cta')).toBe('buy-offer')

    for (const card of container.querySelectorAll('article')) {
      expect(card.querySelector('a')?.getAttribute('href')).not.toBe('/about')
    }
  })

  it('uses a yearly-only sellable interval hint when the plan is not monthly-sellable', () => {
    const yearlyOnly: PricingPlanProp = {
      ...fixture.plans![1],
      code: 'pro_yearly',
      name: 'Pro Yearly',
      monthly: -1,
      monthly_display: '',
      sellable_intervals: ['yearly'],
    }
    const { container } = render(<Pricing plans={[yearlyOnly]} offers={[]} />)
    const card = container.querySelector('[data-plan-code="pro_yearly"]')
    expect(card?.querySelector('a')?.getAttribute('href')).toBe(
      '/settings/workspace/billing?plan=pro_yearly&interval=yearly',
    )
  })
})
