import { useSEO } from '@ploykit/hooks';
import { SiteFooter, SiteHeader } from '../components/SiteChrome';
import { absoluteUrl, SITE_NAME_EN } from '../lib/site';
import { jsonLd, WEBSITE_NODE } from '../lib/jsonld';

/**
 * 博客索引 /blog（SEO 工单 1 前置依赖：此前全站 0 内链指向 /blog/*，
 * 教程文不补这个路由就是孤儿页）。render: 'static' + Go Loader（renderx.go
 * 与 cmd/render 双侧注册，返回 { posts } = blog.ListSummaries 投影——索引页
 * 不消费正文，Loader 只搬 slug/title/excerpt/created_at 四列）。
 *
 * 结构照抄 GalleryPage 的声明式模式：零 hook 状态、真 <a href>，水合只为
 * useSEO 之后的客户端增强。日期不走 toLocaleDateString——SSR 沙箱（QuickJS）
 * 的 Intl 可用性不可依赖，ISO 前 10 位即 YYYY-MM-DD，两端一致。
 */
export interface BlogIndexItem {
  slug: string;
  title: string;
  excerpt: string;
  created_at?: string;
}

/**
 * 索引页结构化数据（2026-11-17）：Blog 节点 + blogPost 列表（headline / url /
 * datePublished）。空列表时不渲染——空 Blog 图对爬虫毫无信息量。
 * head 栅栏禁 script，只能放 body（与 TemplatePickPage/HomePage 同款）。
 */
function BlogIndexJsonLd({ posts }: { posts: BlogIndexItem[] }) {
  if (posts.length === 0) return null;
  return (
    <script
      type="application/ld+json"
      dangerouslySetInnerHTML={{
        __html: jsonLd({
          '@context': 'https://schema.org',
          '@graph': [
            WEBSITE_NODE,
            {
              '@type': 'Blog',
              '@id': `${absoluteUrl('/blog')}#blog`,
              name: `Sticker making guides · ${SITE_NAME_EN}`,
              url: absoluteUrl('/blog'),
              isPartOf: { '@id': '/#website' },
              inLanguage: 'en',
            },
            ...posts.map((p) => ({
              '@type': 'BlogPosting',
              headline: p.title,
              description: p.excerpt,
              url: absoluteUrl(`/blog/${p.slug}`),
              ...(p.created_at && /^\d{4}-\d{2}-\d{2}/.test(p.created_at)
                ? { datePublished: p.created_at.slice(0, 10) }
                : {}),
              isPartOf: { '@id': `${absoluteUrl('/blog')}#blog` },
            })),
          ],
        }),
      }}
    />
  );
}

export function BlogIndex({ posts }: { posts?: BlogIndexItem[] }) {
  const list = posts ?? [];

  useSEO({
    title: `Blog — DIY Sticker Guides & Tutorials · ${SITE_NAME_EN}`,
    description:
      'Step-by-step guides to make your own stickers at home: which sticker paper to pick, how to print and cut them, and the mistakes to avoid. Free, no sign-up.',
    canonical: '/blog',
    ogSiteName: SITE_NAME_EN,
    ogLocale: 'en_US',
    ogImage: '/templates/room_shell_A/og.jpg',
    ogImageAlt: `${SITE_NAME_EN} blog — sticker making guides`,
  });

  return (
    <div>
      <SiteHeader />
      <main className="mx-auto max-w-5xl px-6 py-12">
        <h1 className="mk-heading text-3xl sm:text-4xl">Sticker making guides</h1>
        <p className="mt-3 text-lg" style={{ color: 'var(--mk-ink-soft)' }}>
          Long-form, tested tutorials for making your own stickers with a
          regular printer — paper choices, print settings, cutting methods and
          the fixes for everything that goes wrong.
        </p>

        {list.length > 0 ? (
          <ul className="mt-8 grid gap-5 sm:grid-cols-2">
            {list.map((p) => (
              <li key={p.slug}>
                <a
                  href={`/blog/${p.slug}`}
                  className="mk-card block h-full no-underline"
                >
                  <div className="px-4 py-3.5">
                    {p.created_at && (
                      <p className="text-xs" style={{ color: 'var(--mk-ink-soft)' }}>
                        <time dateTime={p.created_at.slice(0, 10)}>
                          {p.created_at.slice(0, 10)}
                        </time>
                      </p>
                    )}
                    <h2
                      className="mk-heading mt-1 text-base"
                      style={{ color: 'var(--mk-ink)' }}
                    >
                      {p.title}
                    </h2>
                    <p className="mt-2 text-sm leading-6" style={{ color: 'var(--mk-ink-soft)' }}>
                      {p.excerpt}
                    </p>
                    <p className="mk-heading mt-3 text-sm" style={{ color: 'var(--mk-accent-deep)' }}>
                      Read the guide →
                    </p>
                  </div>
                </a>
              </li>
            ))}
          </ul>
        ) : (
          <div
            className="mt-8 rounded-2xl border-2 border-dashed p-10 text-center"
            style={{ borderColor: 'var(--mk-accent)', background: 'var(--mk-accent-soft)' }}
          >
            <p className="mk-heading text-xl" style={{ color: 'var(--mk-accent-deep)' }}>
              Guides are on the way
            </p>
            <p className="mx-auto mt-3 max-w-md text-sm" style={{ color: 'var(--mk-ink)' }}>
              Step-by-step sticker tutorials are being written and tested right
              now. In the meantime, every template is open in the free editor —
              you can make stickers while the library grows.
            </p>
            <div className="mt-5 flex flex-wrap items-center justify-center gap-3">
              <a href="/templates" className="mk-btn mk-btn-primary mk-btn-sm">
                Browse Templates
              </a>
              <a href="/editor" className="mk-btn mk-btn-ghost mk-btn-sm">
                Open the Editor
              </a>
            </div>
          </div>
        )}
      </main>
      <SiteFooter />
      <BlogIndexJsonLd posts={list} />
    </div>
  );
}
