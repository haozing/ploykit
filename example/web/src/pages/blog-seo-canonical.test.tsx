import { render } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { useBlogHead } from './blog-seo'

// Deliberately does NOT mock @ploykit/hooks or @ploykit/runtime: the bug this
// guards is the real interaction between useSEO's sticky canonical and the
// browser runtime. The sibling blog-seo.test.tsx mocks both, so it cannot see
// the previous article's canonical surviving a 404 navigation.
vi.mock('@tanstack/react-router', () => ({
  useLocation: () => ({ pathname: '/blog/lang/en/a' }),
}))

function Probe(props: Parameters<typeof useBlogHead>[0]) {
  useBlogHead(props)
  return null
}

const article = {
  title: 'Article A',
  canonical: '/blog/lang/en/a',
  robots: 'index, follow' as const,
  lang: 'en',
  article: true,
}

beforeEach(() => {
  document.head
    .querySelectorAll('link[rel="canonical"],meta[name="robots"]')
    .forEach((el) => el.remove())
})

afterEach(() => {
  document.head
    .querySelectorAll('link[rel="canonical"],meta[name="robots"]')
    .forEach((el) => el.remove())
})

describe('useBlogHead canonical across SPA navigation', () => {
  it('article -> 404 removes the sticky canonical', () => {
    const view = render(<Probe {...article} />)
    expect(document.head.querySelector('link[rel="canonical"]')).toHaveAttribute(
      'href',
      '/blog/lang/en/a',
    )

    view.rerender(
      <Probe
        title="Not found"
        canonical=""
        robots="noindex, follow"
        lang="en"
        article={false}
      />,
    )
    expect(document.head.querySelector('link[rel="canonical"]')).toBeNull()
    expect(document.head.querySelector('meta[name="robots"]')).toHaveAttribute(
      'content',
      'noindex, follow',
    )
  })

  it('404 -> another article restores a canonical', () => {
    const view = render(
      <Probe title="Not found" canonical="" robots="noindex, follow" lang="en" article={false} />,
    )
    expect(document.head.querySelector('link[rel="canonical"]')).toBeNull()

    view.rerender(<Probe {...article} title="Article B" canonical="/blog/lang/en/b" />)
    expect(document.head.querySelector('link[rel="canonical"]')).toHaveAttribute(
      'href',
      '/blog/lang/en/b',
    )
  })
})
