import { render } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { useBlogHead } from './blog-seo'

/**
 * Audit 2026-12-06 #3/#4: <html lang> must return to the explicit SITE_LANG
 * (a direct load of a translation renders lang="en" on the server, so the
 * document cannot be used as the source of the site language), and optional
 * head fields must be cleared with empty values because meta upserts are
 * sticky across SPA navigation.
 */

const emitted = vi.hoisted(() => [] as { kind: string; entries: any[] }[])

vi.mock('@ploykit/runtime', () => ({
  emitDirective: (kind: string, entries: any[]) => emitted.push({ kind, entries }),
}))
vi.mock('@ploykit/hooks', () => ({ useSEO: () => {} }))
vi.mock('@tanstack/react-router', () => ({
  useLocation: () => ({ pathname: '/blog/lang/en/a' }),
}))

function Probe(props: Parameters<typeof useBlogHead>[0]) {
  useBlogHead(props)
  return null
}

const base = {
  title: 'A',
  canonical: '/blog/lang/en/a',
  robots: 'index, follow' as const,
  lang: 'en',
  article: true,
}

afterEach(() => {
  emitted.length = 0
  document.documentElement.lang = ''
})

describe('useBlogHead', () => {
  it('restores the explicit site language on unmount, even when the page rendered another language', () => {
    document.documentElement.lang = 'en' // what LangFor put there for this page
    const view = render(<Probe {...base} siteLang="zh-CN" />)
    expect(document.documentElement.lang).toBe('en')
    view.unmount()
    expect(document.documentElement.lang).toBe('zh-CN')
  })

  it('emits empty values for absent description and article timestamps', () => {
    const view = render(<Probe {...base} siteLang="zh-CN" description="" />)
    view.unmount()
    const entries = emitted.flatMap((e) => e.entries)
    const has = (attrs: Record<string, string>) =>
      entries.some((e) => Object.entries(attrs).every(([k, v]) => e.attrs?.[k] === v))
    expect(has({ name: 'description', content: '' })).toBe(true)
    expect(has({ property: 'og:description', content: '' })).toBe(true)
    expect(has({ name: 'twitter:description', content: '' })).toBe(true)
    expect(has({ property: 'article:published_time', content: '' })).toBe(true)
    expect(has({ property: 'article:modified_time', content: '' })).toBe(true)
  })
})
