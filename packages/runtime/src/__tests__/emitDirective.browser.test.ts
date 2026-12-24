
import { beforeEach, describe, expect, it } from 'vitest'
import { emitDirective } from '../browser'

beforeEach(() => {
  document.title = ''
  document.head.querySelectorAll('meta[name],meta[property]').forEach((el) => el.remove())
})

describe('emitDirective（浏览器分支）', () => {
  it('title 写入 document.title；meta 按 name/property 落位', () => {
    emitDirective('head', [
      { tag: 'title', children: '首页' },
      { tag: 'meta', attrs: { name: 'description', content: '描述' } },
      { tag: 'meta', attrs: { property: 'og:image', content: '/og.png' } },
    ])
    expect(document.title).toBe('首页')
    expect(document.head.querySelector('meta[name="description"]')?.getAttribute('content')).toBe('描述')
    expect(document.head.querySelector('meta[property="og:image"]')?.getAttribute('content')).toBe('/og.png')
  })

  it('重复发射增量更新：同名 meta 不重复追加，content 原位更新', () => {
    emitDirective('head', [{ tag: 'meta', attrs: { name: 'description', content: 'v1' } }])
    emitDirective('head', [{ tag: 'meta', attrs: { name: 'description', content: 'v2' } }])
    const metas = document.head.querySelectorAll('meta[name="description"]')
    expect(metas.length).toBe(1)
    expect(metas[0].getAttribute('content')).toBe('v2')
  })

  it('SPA 导航换页：title 覆写不残留', () => {
    emitDirective('head', [{ tag: 'title', children: 'A页' }])
    emitDirective('head', [{ tag: 'title', children: 'B页' }])
    expect(document.title).toBe('B页')
  })

  it('status 在浏览器端静默忽略（v1 仅服务端记录）', () => {
    expect(() => emitDirective('status', { code: 404 })).not.toThrow()
  })
})

describe('P3-63 补测：upsertOther（link 等非身份键标签）', () => {
  it('link 首次追加、tag+attrs 全等去重、children 写入且不重复', () => {
    document.head.innerHTML = ''
    emitDirective('head', [{ tag: 'link', attrs: { rel: 'preload', as: 'font', href: '/x.woff2' } }])
    expect(document.head.querySelector('link[rel="preload"]')?.getAttribute('href')).toBe('/x.woff2')

    
    emitDirective('head', [{ tag: 'link', attrs: { rel: 'preload', as: 'font', href: '/x.woff2' } }])
    expect(document.head.querySelectorAll('link[rel="preload"]')).toHaveLength(1)

    
    emitDirective('head', [{ tag: 'link', attrs: { rel: 'preload', as: 'font', href: '/y.woff2' } }])
    expect(document.head.querySelectorAll('link[rel="preload"]')).toHaveLength(2)

    
    emitDirective('head', [{ tag: 'style', children: 'body{color:red}' }])
    expect(document.head.querySelector('style')?.textContent).toBe('body{color:red}')
  })

  it('<style> 正文更新：同 id 的 style 重发时原位更新，不保留旧规则', () => {
    document.head.innerHTML = ''
    emitDirective('head', [{ tag: 'style', attrs: { id: 's' }, children: '.a{color:red}' }])
    emitDirective('head', [{ tag: 'style', attrs: { id: 's' }, children: '.b{color:blue}' }])
    const styles = document.head.querySelectorAll('style')
    expect(styles).toHaveLength(1)
    expect(styles[0]!.textContent).toBe('.b{color:blue}')
  })

  it('meta 身份键大小写/空白无关：预置 Description 时原位更新而不重复追加', () => {
    document.head.innerHTML = '<meta name="Description" content="ssr-desc">'
    emitDirective('head', [{ tag: 'meta', attrs: { name: 'description', content: 'new-desc' } }])
    const metas = document.head.querySelectorAll('meta[name="description"],meta[name="Description"]')
    expect(metas).toHaveLength(1)
    expect(metas[0]!.getAttribute('content')).toBe('new-desc')
  })

  it('robots 清除对键名大小写/空白容错', () => {
    document.head.innerHTML = '<meta name=" Robots " content="noindex">'
    emitDirective('head', [{ tag: 'meta', attrs: { name: 'robots', content: '' } }])
    expect(document.head.querySelector('meta[name=" Robots "]')).toBeNull()
  })
})

describe('canonical 单例语义（SEO 身份标签）', () => {
  it('水合采纳既有 SSR 元素：head 预置 canonical 时原位更新，不追加第二份', () => {
    document.head.innerHTML = '<link rel="canonical" href="/ssr/a">'
    emitDirective('head', [{ tag: 'link', attrs: { rel: 'canonical', href: '/live/b' } }])
    const links = document.head.querySelectorAll('link[rel="canonical"]')
    expect(links).toHaveLength(1)
    expect(links[0].getAttribute('href')).toBe('/live/b')
  })

  it('canonical 首次追加、SPA 导航换页原位改 href 不重复', () => {
    document.head.innerHTML = ''
    emitDirective('head', [{ tag: 'link', attrs: { rel: 'canonical', href: '/a' } }])
    expect(document.head.querySelectorAll('link[rel="canonical"]')).toHaveLength(1)
    expect(document.head.querySelector('link[rel="canonical"]')?.getAttribute('href')).toBe('/a')

    
    emitDirective('head', [{ tag: 'link', attrs: { rel: 'canonical', href: '/b' } }])
    const links = document.head.querySelectorAll('link[rel="canonical"]')
    expect(links).toHaveLength(1)
    expect(links[0].getAttribute('href')).toBe('/b')

    
    emitDirective('head', [{ tag: 'link', attrs: { rel: 'Canonical', href: '/c' } }])
    expect(document.head.querySelectorAll('link[rel="canonical"],link[rel="Canonical"]')).toHaveLength(1)
  })

  it('空 href 删除 canonical 单例（404 页清除），不影响其它 link', () => {
    document.head.innerHTML =
      '<link rel="canonical" href="/article"><link rel="preload" href="/font.woff2">'
    emitDirective('head', [{ tag: 'link', attrs: { rel: 'canonical', href: '' } }])
    expect(document.head.querySelector('link[rel="canonical"]')).toBeNull()
    expect(document.head.querySelectorAll('link[rel="preload"]')).toHaveLength(1)
  })

  it('rel 匹配 trim：带空白的 rel 仍按 canonical 处理（与 Go 端 AuditSEO 口径一致）', () => {
    document.head.innerHTML = ''
    emitDirective('head', [{ tag: 'link', attrs: { rel: ' canonical ', href: '/x' } }])
    expect(document.head.querySelectorAll('link[rel="canonical"],link[rel=" canonical "]')).toHaveLength(1)
    emitDirective('head', [{ tag: 'link', attrs: { rel: 'canonical', href: '/y' } }])
    expect(document.head.querySelectorAll('link')).toHaveLength(1)
    expect(document.head.querySelector('link')?.getAttribute('href')).toBe('/y')
  })

  it('非 canonical 的 link 不受单例约束（preload 等仍按全等去重）', () => {
    document.head.innerHTML = ''
    emitDirective('head', [
      { tag: 'link', attrs: { rel: 'canonical', href: '/a' } },
      { tag: 'link', attrs: { rel: 'preload', href: '/f.woff2' } },
    ])
    emitDirective('head', [{ tag: 'link', attrs: { rel: 'preload', href: '/g.woff2' } }])
    expect(document.head.querySelectorAll('link[rel="canonical"]')).toHaveLength(1)
    expect(document.head.querySelectorAll('link[rel="preload"]')).toHaveLength(2)
  })
})

describe('JSON-LD 单例语义（结构化数据数据块）', () => {
  const jsonLd = (body: string) =>
    ({ tag: 'script', attrs: { type: 'application/ld+json' }, children: body }) as const

  it('首次追加：写入 head，type=application/ld+json，正文原样落为 textContent', () => {
    document.head.innerHTML = ''
    const body = '{"@context":"https://schema.org","@type":"WebSite","name":"A"}'
    emitDirective('head', [jsonLd(body)])
    const scripts = document.head.querySelectorAll('script[type="application/ld+json"]')
    expect(scripts).toHaveLength(1)
    expect(scripts[0].textContent).toBe(body)
  })

  it('水合采纳 SSR 元素：原位更新正文，不追加第二份；多余副本收口', () => {
    document.head.innerHTML =
      '<script type="application/ld+json">{"@type":"Old"}</script>' +
      '<script type="application/ld+json">{"@type":"Old2"}</script>'
    emitDirective('head', [jsonLd('{"@type":"New"}')])
    const scripts = document.head.querySelectorAll('script[type="application/ld+json"]')
    expect(scripts).toHaveLength(1)
    expect(scripts[0].textContent).toBe('{"@type":"New"}')
  })

  it('SPA 导航换页原位替换正文，不残留上一页结构化数据', () => {
    document.head.innerHTML = ''
    emitDirective('head', [jsonLd('{"@type":"Article"}')])
    emitDirective('head', [jsonLd('{"@type":"FAQPage"}')])
    const scripts = document.head.querySelectorAll('script[type="application/ld+json"]')
    expect(scripts).toHaveLength(1)
    expect(scripts[0].textContent).toBe('{"@type":"FAQPage"}')
  })

  it('空正文是显式清除约定（useJsonLd(false)），不影响其它 head 元素', () => {
    document.head.innerHTML =
      '<script type="application/ld+json">{"@type":"Old"}</script><meta name="description" content="d">'
    emitDirective('head', [jsonLd('')])
    expect(document.head.querySelector('script[type="application/ld+json"]')).toBeNull()
    expect(document.head.querySelector('meta[name="description"]')).not.toBeNull()
  })

  it('匹配 type 时 trim + 大小写不敏感（与 Go 端 head fence 口径一致）', () => {
    document.head.innerHTML = ''
    emitDirective('head', [
      { tag: 'SCRIPT', attrs: { Type: ' Application/LD+JSON ' }, children: '{"@type":"Thing"}' },
    ])
    const scripts = document.head.querySelectorAll('script')
    expect(scripts).toHaveLength(1)
    expect(scripts[0].getAttribute('type')).toBe('application/ld+json')
    expect(scripts[0].textContent).toBe('{"@type":"Thing"}')
  })
})
