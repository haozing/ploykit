import '@testing-library/jest-dom/vitest'
import { render } from '@testing-library/react'
import { afterEach, describe, expect, it } from 'vitest'
import { useJsonLd, type JsonLdInput } from '../useJsonLd'

function Probe({ data }: { data?: JsonLdInput }) {
  useJsonLd(data)
  return <p>probe</p>
}

afterEach(() => {
  document.head.querySelectorAll('script[type="application/ld+json"]').forEach((el) => el.remove())
})

describe('useJsonLd（经 @ploykit/runtime 指令通道）', () => {
  it('对象序列化为单个 application/ld+json script，JSON.parse 可还原', () => {
    const schema = {
      '@context': 'https://schema.org',
      '@type': 'WebSite',
      name: 'Example',
      url: 'https://example.com',
    }
    render(<Probe data={schema} />)
    const scripts = document.head.querySelectorAll('script[type="application/ld+json"]')
    expect(scripts).toHaveLength(1)
    expect(JSON.parse(scripts[0].textContent ?? '')).toEqual(schema)
  })

  it('数组序列化为一个 JSON-LD 数组文档（多节点共用一条 script）', () => {
    const nodes = [
      { '@context': 'https://schema.org', '@type': 'WebSite', name: 'A' },
      { '@context': 'https://schema.org', '@type': 'Organization', name: 'B' },
    ]
    render(<Probe data={nodes} />)
    const scripts = document.head.querySelectorAll('script[type="application/ld+json"]')
    expect(scripts).toHaveLength(1)
    expect(JSON.parse(scripts[0].textContent ?? '')).toEqual(nodes)
  })

  it('重渲染（SPA 导航语义）：原位替换正文，不追加第二份', () => {
    const { rerender } = render(<Probe data={{ '@type': 'Article', headline: 'A' }} />)
    rerender(<Probe data={{ '@type': 'FAQPage' }} />)
    const scripts = document.head.querySelectorAll('script[type="application/ld+json"]')
    expect(scripts).toHaveLength(1)
    expect(JSON.parse(scripts[0].textContent ?? '')).toEqual({ '@type': 'FAQPage' })
  })

  it('缺省 / false / null / 空数组都清除既有 JSON-LD，不粘到下一页', () => {
    const { rerender } = render(<Probe data={{ '@type': 'Article' }} />)
    expect(document.head.querySelectorAll('script[type="application/ld+json"]')).toHaveLength(1)

    for (const clear of [undefined, false, null, []] as const) {
      rerender(<Probe data={{ '@type': 'Article' }} />)
      expect(document.head.querySelectorAll('script[type="application/ld+json"]')).toHaveLength(1)
      rerender(<Probe data={clear} />)
      expect(document.head.querySelectorAll('script[type="application/ld+json"]')).toHaveLength(0)
    }
  })

  it('转义 `<`：正文含 </script> 时不会闭合标签，JSON.parse 还原原值', () => {
    const schema = { '@type': 'Thing', name: '</script><script>alert(1)</script>' }
    render(<Probe data={schema} />)
    const script = document.head.querySelector('script[type="application/ld+json"]')
    expect(script).not.toBeNull()
    expect(script?.textContent).not.toContain('</script>')
    expect(script?.textContent).toContain('\\u003c/script>')
    expect(JSON.parse(script?.textContent ?? '')).toEqual(schema)
  })

  it('已有 SSR 预置 JSON-LD 时水合采纳并原位更新，不追加第二份', () => {
    const preset = document.createElement('script')
    preset.setAttribute('type', 'application/ld+json')
    preset.textContent = '{"@type":"Old"}'
    document.head.appendChild(preset)

    render(<Probe data={{ '@type': 'New' }} />)
    const scripts = document.head.querySelectorAll('script[type="application/ld+json"]')
    expect(scripts).toHaveLength(1)
    expect(JSON.parse(scripts[0].textContent ?? '')).toEqual({ '@type': 'New' })
  })
})
