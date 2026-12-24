import { describe, it, expect, afterEach } from 'vitest'
import { setUiLang } from '../../i18n'
import {
  browserTzLabel,
  formatDate,
  formatDateTime,
  formatDateTimeTz,
  statusLabel,
  ROLE_LABEL,
  DIM_LABEL,
  dimLabel,
} from '../utils'


describe('时区口径标注（B1）', () => {
  it('browserTzLabel 恒有非空标签（shortOffset→short→"Local timezone"逐档兜底）', () => {
    const label = browserTzLabel()
    expect(label.length).toBeGreaterThan(0)

    expect(label).toMatch(/^(GMT|UTC|Local timezone)/)
  })

  it('formatDateTimeTz = 本地时间 + " (标签)" 口径后缀', () => {
    const iso = '2026-10-12T01:00:00Z'
    expect(formatDateTimeTz(iso)).toBe(`${formatDateTime(iso)} (${browserTzLabel()})`)
  })

  it('非法时间不抛异常（与 formatDateTime 同一容错口径）', () => {
    expect(typeof formatDateTimeTz('not-a-date')).toBe('string')
  })

  it('date-only 按本地日历日格式化；非法日期返回空串而不是 "Invalid Date"', () => {
    expect(formatDate('2026-10-01')).toBe('10/01/2026')
    expect(formatDate('not-a-date')).toBe('')
    expect(formatDateTime('not-a-date')).toBe('')
  })
})

describe('标签映射 i18n（B 方案：默认 en，zh 随 setUiLang 切换）', () => {
  afterEach(() => setUiLang('en'))

  it('statusLabel 默认 en；未知状态透传原键', () => {
    expect(statusLabel('PAID')).toBe('Paid')
    expect(statusLabel('dead')).toBe('Dead letter / delivery failed')
    expect(statusLabel('unknown-status')).toBe('unknown-status')
  })

  it('原型键不命中标签表（回退原始状态，不返回函数/对象）', () => {
    expect(statusLabel('__proto__')).toBe('__proto__')
    expect(statusLabel('constructor')).toBe('constructor')
    expect(dimLabel('__proto__')).toBe('__proto__')
  })

  it('ROLE_LABEL / DIM_LABEL 索引访问即取词（getter 惰性翻译）；未知键 undefined', () => {
    expect(ROLE_LABEL.owner).toBe('Owner')
    expect(DIM_LABEL.tasks_monthly).toBe('Tasks (this month)')
    expect(dimLabel('webhooks')).toBe('Webhook subscriptions')
    expect(ROLE_LABEL['nope']).toBeUndefined()
  })

  it('setUiLang("zh") 后映射即时切中文（无需重导模块）', () => {
    setUiLang('zh')
    expect(statusLabel('paid')).toBe('已支付')
    expect(ROLE_LABEL.admin).toBe('管理员')
    expect(dimLabel('seats')).toBe('成员席位')
  })
})
