import { useSEO } from '@ploykit/hooks';
import { SiteFooter, SiteHeader } from '../components/SiteChrome';
import { SITE_NAME_EN } from '../lib/site';

/**
 * 全站 404 页（2026-11-23）：路由表 '/*' 兜底此前是 `<Navigate to="/" replace />`
 * ——未知 URL 硬载时 Go 侧返回 404 + CSR 壳，客户端却立刻跳回首页：用户既看不到
 * 404 页，URL 也被改写。改成真 404 页；HTTP 404 状态仍由 Go 侧 mux 兜底给出。
 *
 * 本页只在客户端渲染（未知路径不进 renderx SSR，也不参与 prerender SEO 体检），
 * 因此不声明 canonical（404 文档不应携带规范链接；运行时 canonical 是单例，
 * 从带 canonical 的页面 SPA 导航过来时也不把它清掉——404 状态码本身就是权威信号）。
 */
export function NotFoundPage() {
  useSEO({
    title: `Page not found · ${SITE_NAME_EN}`,
    description:
      'This page does not exist or has been moved. Browse printable sticker templates, finished sticker scenes and sticker-making guides instead.',
    ogSiteName: SITE_NAME_EN,
    ogLocale: 'en_US',
  });

  return (
    <div>
      <SiteHeader />
      <main className="mx-auto max-w-3xl px-6 py-16">
        <p className="mk-pill">404</p>
        <h1 className="mk-heading mt-4 text-4xl">Page not found</h1>
        <p className="mt-4 text-lg" style={{ color: 'var(--mk-ink-soft)' }}>
          The page you are looking for does not exist or has been moved. Try one
          of these instead:
        </p>
        <div className="mt-6 flex flex-wrap gap-3">
          <a href="/" className="mk-btn mk-btn-primary">
            Back to home
          </a>
          <a href="/templates" className="mk-btn mk-btn-ghost">
            Browse templates
          </a>
          <a href="/gallery" className="mk-btn mk-btn-ghost">
            See the gallery
          </a>
          <a href="/blog" className="mk-btn mk-btn-ghost">
            Read the guides
          </a>
        </div>
      </main>
      <SiteFooter />
    </div>
  );
}
