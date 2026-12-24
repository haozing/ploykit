import '@testing-library/jest-dom/vitest'
import { StrictMode, useState } from 'react'
import { act, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it } from 'vitest'
import { UiLangProvider, useT } from '../lang'
import { currentLang, setUiLang } from '../t'

// Module-level language is global: every case starts from and returns to 'en'.
afterEach(() => setUiLang('en'))

function Probe() {
  const t = useT()
  return <span>{t('ui.reauth.cancel')}</span>
}

describe('UiLangProvider module-language sync', () => {
  it('StrictMode simulated remount keeps the module-level language aligned with the provider', () => {
    // example/web mounts the app in <StrictMode>: React runs the unmount
    // cleanup once right after mount, so a naive "restore on unmount" leaves
    // the module-level t() (api-error toasts, validation copy) in the outer
    // language while the context says zh.
    render(
      <StrictMode>
        <UiLangProvider lang="zh">
          <Probe />
        </UiLangProvider>
      </StrictMode>,
    )
    expect(screen.getByText('取消')).toBeInTheDocument()
    expect(currentLang()).toBe('zh')
  })

  it('nested provider: the inner language wins and unmounting it restores the outer one', () => {
    function Harness() {
      const [inner, setInner] = useState(true)
      return (
        <UiLangProvider lang="zh">
          <button type="button" onClick={() => setInner(false)}>drop-inner</button>
          {inner && (
            <UiLangProvider lang="en">
              <Probe />
            </UiLangProvider>
          )}
        </UiLangProvider>
      )
    }
    render(<Harness />)
    expect(currentLang()).toBe('en')
    expect(screen.getByText('Cancel')).toBeInTheDocument()

    act(() => {
      screen.getByText('drop-inner').click()
    })
    expect(currentLang()).toBe('zh')
  })

  it('keeps document.documentElement.lang in sync for screen readers', () => {
    const { unmount } = render(
      <UiLangProvider lang="zh">
        <Probe />
      </UiLangProvider>,
    )
    expect(document.documentElement.lang).toBe('zh-CN')
    unmount()
    expect(currentLang()).toBe('en')
  })
})
