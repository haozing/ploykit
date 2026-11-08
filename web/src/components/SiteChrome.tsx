import { SITE_NAME_EN, SITE_NAV_TOP, SITE_NAV_FOOTER } from '../lib/site';

/**
 * 营销面（英文页）公共站头/站脚（docs/12 §1 转化漏斗 + 任务 G）。
 *
 * render: 'static' 同步渲染——零 hook、零客户端状态，全部真 <a href>：
 * 预渲染 HTML 里直接可用，不依赖水合后的路由（HomePage 原注释同款判据）。
 * ploykit 壳的 AppShell（shell.tsx）是登录后产品壳，与营销面无关——营销页
 * 从未挂过公共站头，本组件是它们的第一个。
 *
 * 样式只用 site.css 的 mk- 类 + Tailwind 原子类；不触碰 ploykit 既有 token。
 */

/** 顶部薄站头：品牌字标 + 三个词簇入口 + 编辑器转化口。 */
export function SiteHeader() {
  return (
    <header className="border-b-2 border-[var(--mk-line)] bg-white">
      <div className="mx-auto flex max-w-5xl items-center justify-between gap-4 px-6 py-3">
        <a
          href="/"
          className="mk-heading text-lg no-underline"
          style={{ color: 'var(--mk-accent-deep)' }}
        >
          🏠 {SITE_NAME_EN}
        </a>
        <nav aria-label="Site" className="flex items-center gap-4">
          {SITE_NAV_TOP.map((l) => (
            <a
              key={l.to}
              href={l.to}
              className="mk-heading text-sm no-underline hover:opacity-70"
              style={{ color: 'var(--mk-ink)' }}
            >
              {l.label}
            </a>
          ))}
          <a href="/editor" className="mk-btn mk-btn-primary mk-btn-sm">
            Open Editor
          </a>
        </nav>
      </div>
    </header>
  );
}

/** 站脚：全站导航兜底（About/Docs/Privacy/Terms 只在这里）+ 版权。 */
export function SiteFooter() {
  return (
    <footer className="mt-16 border-t-2 border-[var(--mk-line)] pt-6 pb-10">
      <nav
        aria-label="Footer"
        className="mx-auto flex max-w-5xl flex-wrap items-center gap-x-5 gap-y-2 px-6"
      >
        {SITE_NAV_FOOTER.map((l) => (
          <a
            key={l.to}
            href={l.to}
            className="text-sm no-underline hover:underline"
            style={{ color: 'var(--mk-ink-soft)' }}
          >
            {l.label}
          </a>
        ))}
      </nav>
      <p className="mx-auto mt-4 max-w-5xl px-6 text-sm" style={{ color: 'var(--mk-ink-soft)' }}>
        © 2026 {SITE_NAME_EN}. All rights reserved.
      </p>
    </footer>
  );
}
