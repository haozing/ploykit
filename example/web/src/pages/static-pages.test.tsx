import { render } from '@testing-library/react'
import { afterEach, describe, expect, it } from 'vitest'
import { Pricing } from './StaticPages'

afterEach(() => {
  document.head.querySelectorAll('script[type="application/ld+json"]').forEach((el) => el.remove())
})

describe('StaticPages pricing JSON-LD', () => {
  it('emits FAQPage structured data mirroring the visible FAQ', () => {
    render(<Pricing />)
    const script = document.head.querySelector('script[type="application/ld+json"]')
    expect(script).not.toBeNull()
    const data = JSON.parse(script?.textContent ?? '')
    expect(data['@type']).toBe('FAQPage')
    expect(data.mainEntity).toHaveLength(2)
    expect(document.body.textContent).toContain(data.mainEntity[0].name)
  })
})
