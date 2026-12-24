import { afterEach, describe, expect, it, vi } from 'vitest'
import { newIdempotencyKey } from './idempotency'

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('newIdempotencyKey', () => {
  it('安全上下文：优先使用 crypto.randomUUID', () => {
    vi.stubGlobal('crypto', { randomUUID: () => 'uuid-1234' })
    expect(newIdempotencyKey()).toBe('uuid-1234')
  })

  it('非安全上下文（randomUUID undefined）：降级 getRandomValues，不抛 TypeError', () => {
    vi.stubGlobal('crypto', {
      getRandomValues: (bytes: Uint8Array) => {
        bytes.fill(0xab)
        return bytes
      },
    })
    const key = newIdempotencyKey('render')
    expect(key).toMatch(/^render-[a-z0-9]+-abababababababababababababababab$/)
    expect(() => newIdempotencyKey()).not.toThrow()
  })

  it('crypto 完全缺失：降级时间戳+随机串', () => {
    vi.stubGlobal('crypto', undefined)
    const key = newIdempotencyKey('render')
    expect(key.startsWith('render-')).toBe(true)
    expect(key.length).toBeGreaterThan('render-'.length + 2)
  })
})
