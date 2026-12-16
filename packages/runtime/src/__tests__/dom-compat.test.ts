import { afterEach, describe, expect, it, vi } from 'vitest'
import { installDomCompatGuard } from '../dom-compat'

afterEach(() => {
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

describe('installDomCompatGuard', () => {
  it('幂等安装，正常 removeChild / insertBefore 行为不变', () => {
    installDomCompatGuard()
    installDomCompatGuard()

    const parent = document.createElement('div')
    const a = document.createElement('span')
    const b = document.createElement('em')
    parent.appendChild(a)
    expect(parent.insertBefore(b, a)).toBe(b)
    expect(parent.children[0]).toBe(b)
    expect(parent.removeChild(b)).toBe(b)
    expect(parent.contains(b)).toBe(false)
  })

  it('removeChild：child 已被浏览器翻译移走时返回 child 而非抛 NotFoundError', () => {
    installDomCompatGuard()
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => {})

    const parent = document.createElement('div')
    const child = document.createElement('span')
    parent.appendChild(child)
    const elsewhere = document.createElement('div')
    elsewhere.appendChild(child)

    expect(() => parent.removeChild(child)).not.toThrow()
    expect(parent.removeChild(child)).toBe(child)
    expect(child.parentNode).toBe(elsewhere)
    expect(warn).toHaveBeenCalledTimes(1)
  })

  it('insertBefore：referenceNode 不再属于 this 时返回 newNode 而非抛 NotFoundError', () => {
    installDomCompatGuard()
    vi.spyOn(console, 'warn').mockImplementation(() => {})

    const parent = document.createElement('div')
    const node = document.createElement('em')
    const foreignRef = document.createElement('span')

    expect(() => parent.insertBefore(node, foreignRef)).not.toThrow()
    expect(parent.insertBefore(node, foreignRef)).toBe(node)
    expect(parent.children).toHaveLength(0)
  })

  it('SSR / 无 Node 环境静默返回', () => {
    vi.stubGlobal('Node', undefined)
    expect(() => installDomCompatGuard()).not.toThrow()
  })
})
