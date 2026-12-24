// router-tanstack 子路径的版本钉死回归哨兵：本文件锁住 renderx PoC 验证过的
// 全部脆弱面（VERDICT.md「fragility register」）——
//   1. populateSync 依赖的 router 内部（matchRoutes/stores/_committed/batch）
//      —— tanstack 升级改名时这里先红，而不是所有产品的 SSR 白屏；
//   2. package.json 的精确 pin（无 caret）；
//   3. 组装器对两条路由渲染出各自命中的内容 + matchTanstackPage 的 pathname
//      → pageId 映射（镜像 router-react-router 的 router 无关测试风格）。
// 注意：本文件 import '@tanstack/react-router' 是被测面本身，不受主桶
// router 无关哨兵（router-agnostic.test.tsx）约束。
import { act } from 'react'
import { createRoot } from 'react-dom/client'
import { readFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { renderToString } from 'react-dom/server'
import { describe, expect, it, vi } from 'vitest'
import { routeTable } from '../routes'
import {
  clearTanstackSsrLocation,
  ESBUILD_ALIASES,
  matchTanstackPage,
  PRELUDE_SHIMS,
  setTanstackSsrLocation,
  SSR_LOCATION_KEY,
  tanstackAssembler,
  TANSTACK_PINNED_VERSION,
} from '../router-tanstack'

const srcDir = join(dirname(fileURLToPath(import.meta.url)), '..')

// React 19：jsdom 测试环境默认未声明 act 环境，act() 每次调用都会告警。
;(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true

function Home({ marker }: { marker?: string }) {
  return (
    <h1>
      home-content{marker ? <i data-marker={marker}>:{marker}</i> : null}
    </h1>
  )
}

function Work({ marker }: { marker?: string }) {
  return (
    <p>
      work-page-content{marker ? <i data-marker={marker}>:{marker}</i> : null}
    </p>
  )
}

const table = routeTable(
  {
    '/': { component: Home, render: 'static' },
    '/works/:slug': { component: Work, render: 'static' },
  },
  tanstackAssembler(),
)

// createSsrEntry 的真实接线顺序：routes 元素先建，wrap 记录 SSR 位置，然后
// 才 renderToString（TanstackRouterMount 在渲染期读取）。这里复刻该顺序。
function ssrRender(routesElement: React.ReactNode, location: string): string {
  setTanstackSsrLocation(location) // = entry-server 的 wrap(children, loc)
  return renderToString(routesElement)
}

describe('@ploykit/runtime/router-tanstack（版本钉死哨兵）', () => {
  it('package.json 以 peerDependency 精确 pin @tanstack/react-router，避免消费方出现第二份实例', () => {
    const manifest = JSON.parse(readFileSync(join(srcDir, '..', 'package.json'), 'utf8')) as {
      dependencies?: Record<string, string>
      peerDependencies?: Record<string, string>
    }
    expect(TANSTACK_PINNED_VERSION).toBe('1.170.45')
    expect(manifest.peerDependencies?.['@tanstack/react-router']).toBe(TANSTACK_PINNED_VERSION)
    expect(manifest.dependencies?.['@tanstack/react-router']).toBeUndefined()
  })

  it('组装器 routes() 对 / 渲染首页内容（loader 无关路由同步出匹配链）', () => {
    const html = ssrRender(table.routes(), '/')
    expect(html).toContain('home-content')
    expect(html).not.toContain('work-page-content')
  })

  it('组装器 routes() 对 /works/xxx 渲染参数页内容（路由互斥，非逐页平铺）', () => {
    const html = ssrRender(table.routes(), '/works/xxx')
    expect(html).toContain('work-page-content')
    expect(html).not.toContain('home-content')
  })

  it('matchTanstackPage：pathname → 拥页 pageId（字面量 path 模式，压缩后两端一致）', () => {
    expect(table.pages.map((p) => p.pageId)).toEqual(['home', 'work'])
    expect(matchTanstackPage('/', table.pages)).toBe('home')
    expect(matchTanstackPage('/works/hello', table.pages)).toBe('work')
    expect(matchTanstackPage('/nope', table.pages)).toBeNull()
  })

  it('propsByPageId 按 pageId 注入对应页面（水合数据通道）', () => {
    const html = ssrRender(table.routes({ home: { marker: 'from-ssr' } }), '/')
    expect(html).toContain('data-marker="from-ssr"')
  })

  it('连续两次渲染互不串味（memory-history router 每渲染新建，PoC longevity 断言）', () => {
    expect(ssrRender(table.routes(), '/works/one')).toContain('work-page-content')
    expect(ssrRender(table.routes(), '/')).toContain('home-content')
    expect(ssrRender(table.routes(), '/works/two')).toContain('work-page-content')
  })

  // 回归：lazyPage 的 preload 钩子必须转发（否则 defaultPreload 静默失效），
  // 但转发行为本身会让 router-core 的 routeNeedsLoad 认定该路由"需要加载"，
  // match 状态变 pending → Match 渲染 pending 分支（无 pendingComponent 即空白）
  // → 整页白屏、路由 chunk 从不被请求。两件事必须同时成立：
  // 钩子可达 + 首帧照常渲染。这条锁住后者。
  it('带 preload 钩子的懒组件仍能同步渲染出内容（不得落入 pending 分支）', () => {
    const LazyLike = () => <p>lazy-like-content</p>
    ;(LazyLike as typeof LazyLike & { preload?: () => void }).preload = () => {}

    const preloadTable = routeTable(
      { '/lazy': { component: LazyLike, render: 'static' } },
      tanstackAssembler(),
    )
    expect(ssrRender(preloadTable.routes(), '/lazy')).toContain('lazy-like-content')
  })

  it('ESBUILD_ALIASES 把 router-core 的 isServer 重定向到 server 变体（沙箱 window 探针消除）', () => {
    expect(ESBUILD_ALIASES['@tanstack/router-core/isServer']).toContain('/isServer/server')
  })

  it('PRELUDE_SHIMS：URLSearchParams + AbortController 两个 shim，均带 typeof 守卫与 PoC 语义', () => {
    expect(PRELUDE_SHIMS).toContain("typeof globalThis.URLSearchParams === 'undefined'")
    expect(PRELUDE_SHIMS).toContain("typeof globalThis.AbortController === 'undefined'")
    expect(PRELUDE_SHIMS).toContain('AbortController.prototype.abort')
    // 无 backtick：Go 侧 raw string 镜像（example/internal/webrender）可直接内嵌
    expect(PRELUDE_SHIMS).not.toContain('`')
  })

  it('SSR 位置通道：未设置时回落 /，设置后全局可读（单线程同步渲染下安全）', () => {
    delete (globalThis as Record<string, unknown>)[SSR_LOCATION_KEY]
    setTanstackSsrLocation('/x')
    expect((globalThis as Record<string, unknown>)[SSR_LOCATION_KEY]).toBe('/x')
  })
})

// TanStack's default search serializer JSON-quotes digit-only values
// (?mpage=%222%22) — pagination silently breaks on the first interaction.
// The assembler wires the plain-string pair into every router it creates;
// these helpers are exported so host applications can wire the same contract.
describe('plain-string search serialization', () => {
  it('numeric values serialize without JSON quotes', async () => {
    const { rawStringifySearch, rawParseSearch } = await import('../router-tanstack')
    expect(rawStringifySearch({ mpage: 2, q: 'x' })).toBe('?mpage=2&q=x')
    expect(rawStringifySearch({ page: '3' })).toBe('?page=3')
    expect(rawStringifySearch({})).toBe('')
    expect(rawParseSearch('?mpage=2')).toEqual({ mpage: '2' })
    // round-trip
    expect(rawParseSearch(rawStringifySearch({ page: 7 }))).toEqual({ page: '7' })
    // the old default would have produced %22-quoted digits
    expect(rawStringifySearch({ mpage: 2 })).not.toContain('%22')
  })

  it('畸形 % 查询串不抛 URIError（保留原始串），__proto__ 成为自有无害键', async () => {
    const { rawParseSearch } = await import('../router-tanstack')
    expect(rawParseSearch('?q=100%')).toEqual({ q: '100%' })
    expect(rawParseSearch('?q=%ZZ')).toEqual({ q: '%ZZ' })
    expect(rawParseSearch('?a=%E0%A4%A&b=1+2&c=%E4%B8%AD')).toEqual({
      a: '%E0%A4%A',
      b: '1 2',
      c: '中',
    })
    const parsed = rawParseSearch('?__proto__=x&ok=1')
    expect(Object.prototype.hasOwnProperty.call(parsed, '__proto__')).toBe(true)
    expect(parsed.ok).toBe('1')
    expect(({} as { x?: unknown }).x).toBeUndefined()
  })

  it('SSR 渲染路径遇到畸形 % 查询串不抛错（正常输出页面内容）', () => {
    const html = ssrRender(table.routes(), '/works/one?q=100%&discount=50%')
    expect(html).toContain('work-page-content')
  })
})

// 客户端水合同构回归（shuijing 生产实锤 2026-10-27：React #418 整树重建，
// LCP 3.9s / element render delay 2.5s，预渲染 DOM 全作废）。走真
// renderToString → jsdom hydrateRoot 全链，且分两阶段各自装载模块，精确
// 模拟生产的不对称：SSR 阶段 mock '@tanstack/router-core/isServer' 为
// server 变体（= renderx ESBUILD_ALIASES 的效果），客户端阶段用真实（client
// 变体）模块。断言无水合恢复错误、服务端的 Suspense 标记注释被原地接管
// （整树重建的签名 = 注释节点清零）。失配机理与修复见 router-tanstack.tsx
// TanstackRouterMount 内 [hydration parity] 注释（fragility register）。
describe('客户端水合同构（#418 整树重建回归）', () => {
  it('SSR(aliased) HTML 经 hydrateRoot 接管：无恢复错误、服务端注释标记保留', async () => {
    const { renderToString: ssr } = await import('react-dom/server')
    const { hydrateRoot } = await import('react-dom/client')

    function Home2() {
      return <div>home-content</div>
    }

    // —— SSR 阶段：isServer=server 变体（模拟 renderx 沙箱别名）——
    vi.resetModules()
    vi.doMock('@tanstack/router-core/isServer', () => ({ isServer: true }))
    const ssrMod = await import('../router-tanstack')
    const routesMod = await import('../routes')
    const ssrTable = routesMod.routeTable(
      { '/': { component: Home2, render: 'static' } },
      ssrMod.tanstackAssembler(),
    )
    ssrMod.setTanstackSsrLocation('/')
    const html = ssr(ssrTable.routes())
    // Outlet 根路由的唯一边界标记必须在（单对 = 无多余 Matches 边界）
    expect(html).toContain('<!--$-->')

    // —— 客户端阶段：真实 client 变体模块（无 mock）——
    vi.doUnmock('@tanstack/router-core/isServer')
    vi.resetModules()
    const clientMod = await import('../router-tanstack')
    const clientRoutesMod = await import('../routes')
    const clientTable = clientRoutesMod.routeTable(
      { '/': { component: Home2, render: 'static' } },
      clientMod.tanstackAssembler(),
    )

    document.body.innerHTML = `<div id="root">${html}</div>`
    const rootEl = document.getElementById('root') as HTMLElement

    const recoverable: string[] = []
    const consoleErrors: string[] = []
    const errSpy = vi.spyOn(console, 'error').mockImplementation((...a: unknown[]) => {
      consoleErrors.push(a.map(String).join(' '))
    })
    try {
      const root = hydrateRoot(rootEl, clientTable.routes(), {
        onRecoverableError: (err: unknown) => recoverable.push(String(err)),
      })
      await new Promise((r) => setTimeout(r, 60))

      // 水合成功：不出现「Hydration failed」/「#418」恢复错误
      const allErrors = [...recoverable, ...consoleErrors].join('\n')
      expect(allErrors).not.toContain('Hydration failed')
      expect(allErrors).not.toContain('#418')

      // 服务端 DOM 被接管而非重建：Suspense 标记注释仍在原地
      const comments: string[] = []
      const walker = document.createTreeWalker(rootEl, NodeFilter.SHOW_COMMENT)
      while (walker.nextNode()) comments.push(walker.currentNode.nodeValue ?? '')
      expect(comments).toContain('$')

      root.unmount()
    } finally {
      errSpy.mockRestore()
    }
  })
})

// ---------------------------------------------------------------------------
// 2026-11-23 三项欠账：错误/404 兜底组件 + props-on-nav
// ---------------------------------------------------------------------------

describe('tanstackAssembler 兜底组件（defaultErrorComponent / defaultNotFoundComponent）', () => {
  it('路由渲染错误 → 产品错误组件（不再是 TanStack 默认 "Something went wrong"）', async () => {
    clearTanstackSsrLocation() // 浏览器模式：CatchBoundary 的默认错误 UI 就在这里出现
    window.history.replaceState({}, '', '/boom')
    const Boom = () => {
      throw new Error('boom')
    }
    const boomTable = routeTable(
      { '/boom': { component: Boom, render: 'static' } },
      tanstackAssembler({
        defaultErrorComponent: ({ error }: { error: unknown }) => (
          <p>custom-error:{String((error as Error)?.message ?? error)}</p>
        ),
      }),
    )
    const errSpy = vi.spyOn(console, 'error').mockImplementation(() => {})
    const el = document.createElement('div')
    document.body.appendChild(el)
    const root = createRoot(el)
    try {
      await act(async () => {
        root.render(boomTable.routes())
      })
      expect(el.textContent).toContain('custom-error:boom')
      expect(el.textContent).not.toContain('Something went wrong')
    } finally {
      root.unmount()
      el.remove()
      errSpy.mockRestore()
      window.history.replaceState({}, '', '/')
    }
  })

  it('无匹配路由 → 产品 404 组件', () => {
    const nfTable = routeTable(
      { '/': { component: Home, render: 'static' } },
      tanstackAssembler({ defaultNotFoundComponent: () => <p>custom-not-found</p> }),
    )
    const html = ssrRender(nfTable.routes(), '/missing')
    expect(html).toContain('custom-not-found')
  })
})

describe('props-on-nav（SPA 导航补 Loader props）', () => {
  it('导航到缺 props 的页面 → loadProps 拉取并按 pageId 原地重渲染；首屏不触发', async () => {
    clearTanstackSsrLocation() // 浏览器模式
    window.history.replaceState({}, '', '/')
    const loadProps = vi.fn(async (pathname: string) => {
      if (pathname === '/works/one') return { marker: 'from-nav' }
      return undefined
    })
    const navTable = routeTable(
      {
        '/': { component: Home, render: 'static' },
        '/works/:slug': { component: Work, render: 'static' },
      },
      tanstackAssembler({ loadProps }),
    )

    const el = document.createElement('div')
    document.body.appendChild(el)
    const root = createRoot(el)
    try {
      await act(async () => {
        root.render(navTable.routes({ home: { marker: 'from-ssr' } }))
      })
      expect(el.textContent).toContain('home-content:from-ssr')
      // 首屏（= hydrate 的那一页）不触发网络
      expect(loadProps).not.toHaveBeenCalled()

      await act(async () => {
        window.history.pushState({}, '', '/works/one')
        window.dispatchEvent(new PopStateEvent('popstate'))
        await new Promise((r) => setTimeout(r, 0))
      })

      expect(loadProps).toHaveBeenCalledWith('/works/one')
      expect(el.textContent).toContain('work-page-content:from-nav')
    } finally {
      root.unmount()
      el.remove()
    }
  })

  it('同 pageId 参数换参（/works/one → /works/two）→ 按新 URL 重新拉取并渲染新内容，不残留旧 props', async () => {
    clearTanstackSsrLocation()
    window.history.replaceState({}, '', '/works/one')
    const loadProps = vi.fn(async (pathname: string) => {
      if (pathname === '/works/two') return { marker: 'two' }
      return undefined
    })
    const navTable = routeTable(
      {
        '/': { component: Home, render: 'static' },
        '/works/:slug': { component: Work, render: 'static' },
      },
      tanstackAssembler({ loadProps }),
    )

    const el = document.createElement('div')
    document.body.appendChild(el)
    const root = createRoot(el)
    try {
      await act(async () => {
        root.render(navTable.routes({ work: { marker: 'one' } }))
      })
      expect(el.textContent).toContain('work-page-content:one')
      expect(loadProps).not.toHaveBeenCalled()

      await act(async () => {
        window.history.pushState({}, '', '/works/two')
        window.dispatchEvent(new PopStateEvent('popstate'))
        await new Promise((r) => setTimeout(r, 0))
      })

      expect(loadProps).toHaveBeenCalledWith('/works/two')
      expect(el.textContent).toContain('work-page-content:two')
      expect(el.textContent).not.toContain(':one')
    } finally {
      root.unmount()
      el.remove()
    }
  })

  it('离开首屏后回访首屏 pageId 的另一参数实例 → 仍会拉取（跳过只作用于首屏那一次）', async () => {
    clearTanstackSsrLocation()
    window.history.replaceState({}, '', '/works/one')
    const loadProps = vi.fn(async (pathname: string) => {
      if (pathname === '/works/two') return { marker: 'two' }
      return undefined
    })
    const navTable = routeTable(
      {
        '/': { component: Home, render: 'static' },
        '/works/:slug': { component: Work, render: 'static' },
      },
      tanstackAssembler({ loadProps }),
    )

    const el = document.createElement('div')
    document.body.appendChild(el)
    const root = createRoot(el)
    try {
      await act(async () => {
        root.render(navTable.routes({ work: { marker: 'one' } }))
      })
      expect(el.textContent).toContain('work-page-content:one')

      await act(async () => {
        window.history.pushState({}, '', '/')
        window.dispatchEvent(new PopStateEvent('popstate'))
        await new Promise((r) => setTimeout(r, 0))
      })
      expect(el.textContent).toContain('home-content')

      await act(async () => {
        window.history.pushState({}, '', '/works/two')
        window.dispatchEvent(new PopStateEvent('popstate'))
        await new Promise((r) => setTimeout(r, 0))
      })
      expect(loadProps).toHaveBeenCalledWith('/works/two')
      expect(el.textContent).toContain('work-page-content:two')
      expect(el.textContent).not.toContain(':one')
    } finally {
      root.unmount()
      el.remove()
    }
  })

  it('并发换参：旧参数的迟到响应不覆盖新参数（inflight 按 URL 隔离）', async () => {
    clearTanstackSsrLocation()
    window.history.replaceState({}, '', '/')
    const resolvers = new Map<string, (v: Record<string, unknown> | undefined) => void>()
    const loadProps = vi.fn(
      (pathname: string) =>
        new Promise<Record<string, unknown> | undefined>((resolve) => {
          resolvers.set(pathname, resolve)
        }),
    )
    const navTable = routeTable(
      {
        '/': { component: Home, render: 'static' },
        '/works/:slug': { component: Work, render: 'static' },
      },
      tanstackAssembler({ loadProps }),
    )

    const el = document.createElement('div')
    document.body.appendChild(el)
    const root = createRoot(el)
    try {
      await act(async () => {
        root.render(navTable.routes({ home: { marker: 'from-ssr' } }))
      })
      await act(async () => {
        window.history.pushState({}, '', '/works/slow')
        window.dispatchEvent(new PopStateEvent('popstate'))
        await new Promise((r) => setTimeout(r, 0))
      })
      await act(async () => {
        window.history.pushState({}, '', '/works/fast')
        window.dispatchEvent(new PopStateEvent('popstate'))
        await new Promise((r) => setTimeout(r, 0))
      })
      expect(loadProps).toHaveBeenCalledWith('/works/slow')
      expect(loadProps).toHaveBeenCalledWith('/works/fast')

      await act(async () => {
        resolvers.get('/works/fast')?.({ marker: 'fast' })
        await new Promise((r) => setTimeout(r, 0))
      })
      expect(el.textContent).toContain('work-page-content:fast')

      await act(async () => {
        resolvers.get('/works/slow')?.({ marker: 'slow' })
        await new Promise((r) => setTimeout(r, 0))
      })
      expect(el.textContent).toContain('work-page-content:fast')
      expect(el.textContent).not.toContain(':slow')
    } finally {
      root.unmount()
      el.remove()
    }
  })

  it('仅 query 变化（同 pathname）复用已缓存的 props：不白屏、不重复请求', async () => {
    clearTanstackSsrLocation()
    window.history.replaceState({}, '', '/')
    const loadProps = vi.fn(async (pathname: string) =>
      pathname === '/works/one' ? { marker: 'one' } : undefined,
    )
    const navTable = routeTable(
      {
        '/': { component: Home, render: 'static' },
        '/works/:slug': { component: Work, render: 'static' },
      },
      tanstackAssembler({ loadProps }),
    )

    const el = document.createElement('div')
    document.body.appendChild(el)
    const root = createRoot(el)
    try {
      await act(async () => {
        root.render(navTable.routes({ home: { marker: 'from-ssr' } }))
      })
      await act(async () => {
        window.history.pushState({}, '', '/works/one')
        window.dispatchEvent(new PopStateEvent('popstate'))
        await new Promise((r) => setTimeout(r, 0))
      })
      expect(loadProps).toHaveBeenCalledTimes(1)
      expect(el.textContent).toContain('work-page-content:one')

      // props are loaded per pathname (PropsHandler reads only ?path=): a
      // filter/tab/pagination click must neither blank the page nor refetch.
      await act(async () => {
        window.history.pushState({}, '', '/works/one?tab=2')
        window.dispatchEvent(new PopStateEvent('popstate'))
        await new Promise((r) => setTimeout(r, 0))
      })
      expect(loadProps).toHaveBeenCalledTimes(1)
      expect(el.textContent).toContain('work-page-content:one')
    } finally {
      root.unmount()
      el.remove()
    }
  })

  it('props 拉取失败：已知的 loader 页照常渲染（空态）而不是永久白屏，再次到访时重试', async () => {
    clearTanstackSsrLocation()
    window.history.replaceState({}, '', '/')
    let failOne = true
    const loadProps = vi.fn(async (pathname: string) => {
      if (pathname === '/works/two') return { marker: 'two' }
      if (pathname === '/works/one') {
        if (failOne) throw new Error('props fetch failed: HTTP 500')
        return { marker: 'recovered' }
      }
      return undefined
    })
    const navTable = routeTable(
      {
        '/': { component: Home, render: 'static' },
        '/works/:slug': { component: Work, render: 'static' },
      },
      tanstackAssembler({ loadProps }),
    )
    const errSpy = vi.spyOn(console, 'error').mockImplementation(() => {})
    const navigate = (to: string) =>
      act(async () => {
        window.history.pushState({}, '', to)
        window.dispatchEvent(new PopStateEvent('popstate'))
        await new Promise((r) => setTimeout(r, 0))
      })

    const el = document.createElement('div')
    document.body.appendChild(el)
    const root = createRoot(el)
    try {
      await act(async () => {
        root.render(navTable.routes({ home: { marker: 'from-ssr' } }))
      })
      // Make 'work' a KNOWN loader page first, so the next failure exercises
      // the "wait for this key's props" branch of the route component.
      await navigate('/works/two')
      expect(el.textContent).toContain('work-page-content:two')

      await navigate('/works/one')
      // Not blank: the page renders its own empty state (undefined props).
      expect(el.textContent).toContain('work-page-content')
      expect(el.textContent).not.toContain(':one')

      failOne = false
      await navigate('/')
      expect(el.textContent).toContain('home-content')
      await navigate('/works/one')
      expect(loadProps).toHaveBeenCalledTimes(3) // two + one(failed) + one(retry)
      expect(el.textContent).toContain('work-page-content:recovered')
    } finally {
      root.unmount()
      el.remove()
      errSpy.mockRestore()
    }
  })
})
