import { Component, Suspense, act, createElement, type ReactNode } from 'react'
import { createRoot } from 'react-dom/client'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { lazyPage } from '../lazy'

;(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true

class ErrorBoundary extends Component<{ children: ReactNode }, { failed: boolean }> {
  state = { failed: false }
  static getDerivedStateFromError() {
    return { failed: true }
  }
  render() {
    if (this.state.failed) {
      return createElement(
        'div',
        null,
        createElement('p', null, 'boundary-fallback'),
        createElement('button', { onClick: () => this.setState({ failed: false }) }, 'retry'),
      )
    }
    return this.props.children
  }
}

async function flush(ms = 20) {
  await act(async () => {
    await new Promise((r) => setTimeout(r, ms))
  })
}

afterEach(() => {
  document.body.innerHTML = ''
})

describe('lazyPage 渲染失败后的重试（React.lazy 拒绝缓存不再锁死）', () => {
  it('首次渲染 reject → 错误边界 fallback → 重试后重新 load 并渲染成功', async () => {
    let calls = 0
    const Page = lazyPage('Flaky', () => {
      calls += 1
      return calls === 1
        ? Promise.reject(new Error('network'))
        : Promise.resolve({ default: () => createElement('p', null, 'loaded-after-retry') })
    })
    const errSpy = vi.spyOn(console, 'error').mockImplementation(() => {})
    const el = document.createElement('div')
    document.body.appendChild(el)
    const root = createRoot(el)
    try {
      await act(async () => {
        root.render(
          createElement(
            ErrorBoundary,
            null,
            createElement(Suspense, { fallback: createElement('p', null, 'loading') }, createElement(Page)),
          ),
        )
      })
      await flush()
      expect(el.textContent).toContain('boundary-fallback')
      expect(calls).toBe(1)

      await act(async () => {
        el.querySelector('button')?.dispatchEvent(new MouseEvent('click', { bubbles: true }))
      })
      await flush()
      expect(calls).toBe(2)
      expect(el.textContent).toContain('loaded-after-retry')
    } finally {
      root.unmount()
      el.remove()
      errSpy.mockRestore()
    }
  })

  it('preload() 失败不毒化下一次渲染：渲染时重新 load，而不是回放缓存的 preload 错误', async () => {
    let calls = 0
    const Page = lazyPage('Blip', () => {
      calls += 1
      return calls === 1
        ? Promise.reject(new Error('network'))
        : Promise.resolve({ default: () => createElement('p', null, 'loaded-after-preload-blip') })
    })
    const errSpy = vi.spyOn(console, 'error').mockImplementation(() => {})
    const el = document.createElement('div')
    document.body.appendChild(el)
    const root = createRoot(el)
    try {
      // Hover/intent preload hits a blip: best-effort, swallowed.
      await expect(Page.preload()).resolves.toBeUndefined()
      expect(calls).toBe(1)

      await act(async () => {
        root.render(
          createElement(
            ErrorBoundary,
            null,
            createElement(Suspense, { fallback: createElement('p', null, 'loading') }, createElement(Page)),
          ),
        )
      })
      await flush()
      // The click that follows must load afresh, not surface the preload error.
      expect(calls).toBe(2)
      expect(el.textContent).toContain('loaded-after-preload-blip')
      expect(el.textContent).not.toContain('boundary-fallback')
    } finally {
      root.unmount()
      el.remove()
      errSpy.mockRestore()
    }
  })
})
