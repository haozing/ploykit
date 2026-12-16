// @vitest-environment node
import { describe, expect, it } from 'vitest'
import { installDomCompatGuard } from '../dom-compat'

describe('installDomCompatGuard（node/SSR 环境）', () => {
  it('没有 Node 全局时是无操作，不抛错', () => {
    expect(() => installDomCompatGuard()).not.toThrow()
  })
})
