import { Suspense, lazy, useMemo, useState } from 'react'
import { useSEO } from '@ploykit/hooks'
import { isApiError } from '@ploykit/client'
import { Button, apiErrorMessage } from '@ploykit/ui'
import { apiFetch } from '@ploykit/client'
import { useLocation, useNavigate } from '@tanstack/react-router'
import {
  blogToc,
  groupFaqSections,
  parseBlogContent,
  parseInline,
  type Block,
  type Inline,
} from '../lib/blogContent'
import { blogImageMeta, firstBlogImage } from '../lib/blogImages'
import { absoluteUrl, SITE_NAME_EN } from '../lib/site'
import { jsonLd, WEBSITE_NODE } from '../lib/jsonld'
import { SiteFooter, SiteHeader } from '../components/SiteChrome'

// 交互岛按需加载：弹层 + toast 框架（Base UI Dialog / sonner，约 88KB gzip）
// 只在用户点「收藏」时才需要，不该压在每个读者的首屏上。它们只在点击后
// 挂载（signInOpen 初值 false，两端一致），所以不影响水合。
const island = () => import('../blog-island')
const SignInDialog = lazy(() => island().then((m) => ({ default: m.SignInDialog })))


export interface BlogPostData {
  slug: string
  title: string
  excerpt: string
  content: string
  /** RFC3339（Go time.Time 的 JSON 形态）。缺省时不渲染日期、JSON-LD 略过
   *  datePublished——索引页已有同源字段，此处只补齐详情页缺失的那一份。 */
  created_at?: string
}

/** 正文渲染：种子长文是 markdown 子集（语法清单与解析实现见
 * lib/blogContent.ts），块 → JSX 全部走 React 文本节点——React 转义即消毒，
 * raw HTML 永不解释。 */
function renderInline(tokens: Inline[]) {
  return tokens.map((t, i) => {
    if (t.type === 'bold') return <strong key={i}>{t.value}</strong>
    if (t.type === 'link')
      return (
        <a key={i} href={t.href} className="hover:opacity-80">
          {t.text}
        </a>
      )
    return <span key={i}>{t.value}</span>
  })
}

/** 块级图片：figure + img + figcaption。宽高从注册表取（markdown 不带尺寸，
 * 缺 width/height 会 CLS）；未登记的 src 降级为不带尺寸但仍渲染。 */
function BlogImage({ src, alt }: { src: string; alt: string }) {
  const meta = blogImageMeta(src)
  return (
    <figure>
      <img
        src={src}
        alt={alt}
        width={meta?.width}
        height={meta?.height}
        loading="lazy"
        decoding="async"
      />
      <figcaption>{alt}</figcaption>
    </figure>
  )
}

function BlogBlocks({ blocks }: { blocks: Block[] }) {
  return (
    <div className="mk-prose mt-8">
      {blocks.map((b, i) => {
        if (b.kind === 'h2')
          return (
            <h2 key={i} id={b.id}>
              {b.text}
            </h2>
          )
        if (b.kind === 'h3')
          return (
            <h3 key={i} id={b.id}>
              {b.text}
            </h3>
          )
        if (b.kind === 'ul')
          return (
            <ul key={i}>
              {b.items.map((item, j) => (
                <li key={j}>{renderInline(parseInline(item))}</li>
              ))}
            </ul>
          )
        if (b.kind === 'ol')
          return (
            <ol key={i} start={b.start === 1 ? undefined : b.start}>
              {b.items.map((item, j) => (
                <li key={j}>{renderInline(parseInline(item))}</li>
              ))}
            </ol>
          )
        if (b.kind === 'image') return <BlogImage key={i} src={b.src} alt={b.alt} />
        if (b.kind === 'faq')
          return (
            <div key={i} className="mt-4 space-y-2">
              {b.items.map((item) => (
                // summary 与 details 同 id：TOC 挂的是 h2「FAQ」，而段内问题
                // 自己的 h3 id 在这里落成 details 的锚点（顶栏跳转直达单问）。
                <details key={item.q.id} id={item.q.id}>
                  <summary>{item.q.text}</summary>
                  {item.ps.map((p, j) => (
                    <p key={j}>{renderInline(parseInline(p))}</p>
                  ))}
                </details>
              ))}
            </div>
          )
        if (b.kind === 'table')
          return (
            <div key={i} className="mt-6 overflow-x-auto">
              <table>
                <thead>
                  <tr>
                    {/* 表头也走行内解析（2026-11-17 消除与表体的不对称：
                        表头里的 [text](/path) 此前会被原样输出成死文本） */}
                    {b.header.map((h, j) => (
                      <th key={j}>{renderInline(parseInline(h))}</th>
                    ))}
                  </tr>
                </thead>
                <tbody>
                  {b.rows.map((row, r) => (
                    <tr key={r}>
                      {row.map((cell, c) => (
                        <td key={c}>{renderInline(parseInline(cell))}</td>
                      ))}
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )
        return <p key={i}>{renderInline(parseInline(b.text))}</p>
      })}
    </div>
  )
}

/** 目录：只取 h2，真 <a href> 零 JS（预渲染 HTML 里直接可点）。少于 3 个 h2
 * 时不渲染（短文没有目录的意义，避免变成视觉噪音）。 */
function BlogToc({ blocks }: { blocks: Block[] }) {
  const toc = blogToc(blocks)
  if (toc.length < 3) return null
  return (
    <nav aria-label="On this page" className="mk-toc mt-8">
      <p className="mk-toc-title">On this page</p>
      <ol>
        {toc.map((h) => (
          <li key={h.id}>
            <a href={`#${h.id}`}>{h.text}</a>
          </li>
        ))}
      </ol>
    </nav>
  )
}

/** 日期：ISO 前 10 位即 YYYY-MM-DD（不走 toLocaleDateString——SSR 沙箱的
 * Intl 不可依赖，BlogIndex 同款纪律）。 */
function publishedDate(iso?: string): string | null {
  if (!iso || iso.length < 10) return null
  const d = iso.slice(0, 10)
  return /^\d{4}-\d{2}-\d{2}$/.test(d) ? d : null
}

/** 站点默认分享卡（文章无已登记配图时的回落，1200×630）。 */
const DEFAULT_OG_IMAGE = '/templates/room_shell_B/og.jpg'

/** 详情页结构化数据：WebSite + BlogPosting +（可选）ImageObject + BreadcrumbList。
 *  head 栅栏禁 script（renderx denyTags），只能放 body。 */
function BlogJsonLd({ post, image }: { post: BlogPostData; image: { src: string; width: number; height: number } | null }) {
  const url = `/blog/${post.slug}`
  const date = publishedDate(post.created_at)
  const graph: Record<string, unknown>[] = [
    WEBSITE_NODE,
    {
      '@type': 'BlogPosting',
      '@id': `${absoluteUrl(url)}#article`,
      headline: post.title,
      description: post.excerpt,
      url: absoluteUrl(url),
      mainEntityOfPage: { '@type': 'WebPage', '@id': absoluteUrl(url) },
      // isPartOf 引用 '/#website' 必须同页内联 WEBSITE_NODE（GEO 审计实锤）。
      isPartOf: { '@id': '/#website' },
      inLanguage: 'en',
      // 不编造作者实体：站点即出版方，作者名与站点名同源。
      author: { '@type': 'Organization', name: SITE_NAME_EN, url: absoluteUrl('/') },
      publisher: { '@type': 'Organization', name: SITE_NAME_EN, url: absoluteUrl('/') },
      ...(date ? { datePublished: date, dateModified: date } : {}),
    },
    {
      '@type': 'BreadcrumbList',
      '@id': `${absoluteUrl(url)}#breadcrumbs`,
      itemListElement: [
        { '@type': 'ListItem', position: 1, name: 'Home', item: absoluteUrl('/') },
        { '@type': 'ListItem', position: 2, name: 'Blog', item: absoluteUrl('/blog') },
        { '@type': 'ListItem', position: 3, name: post.title, item: absoluteUrl(url) },
      ],
    },
  ]
  if (image)
    graph.push({
      '@type': 'ImageObject',
      name: post.title,
      contentUrl: absoluteUrl(image.src),
      width: image.width,
      height: image.height,
      encodingFormat: image.src.endsWith('.webp') ? 'image/webp' : 'image/jpeg',
    })
  return (
    <script
      type="application/ld+json"
      dangerouslySetInnerHTML={{ __html: jsonLd({ '@context': 'https://schema.org', '@graph': graph }) }}
    />
  )
}

export function BlogPost({ post }: { post?: BlogPostData | null }) {
  // 正文解析一次：TOC / 图片 / JSON-LD / 渲染共用同一份块序列（且标题 id
  // 只在这里生成一次——两处各自 parse 会拿到不同的去重结果）。
  // post 可缺省（2026-11-23）：未知 slug / 客户端导航拿不到 Loader props 时，
  // 旧实现裸解构 post.content → TypeError → 被路由级默认错误组件接住成
  // 「Something went wrong! Show Error」一句话，没有 404 页。
  const content = post?.content ?? ''
  const blocks = useMemo(() => groupFaqSections(parseBlogContent(content)), [content])
  const heroImage = useMemo(() => firstBlogImage(blocks), [blocks])
  const date = post ? publishedDate(post.created_at) : null

  useSEO(
    post
      ? {
          title: post.title,
          description: post.excerpt,
          canonical: `/blog/${post.slug}`,
          ogSiteName: SITE_NAME_EN,
          ogLocale: 'en_US',
          ogType: 'article',
          // 详情页分享卡：优先用正文首张已登记配图（真实文章配图比站点通用卡更
          // 贴题），无配图时回落到站点默认 og.jpg。
          ogImage: heroImage?.src ?? DEFAULT_OG_IMAGE,
          ogImageAlt: heroImage ? post.title : `${SITE_NAME_EN} — free printable sticker templates`,
          ogImageWidth: heroImage?.width ?? 1200,
          ogImageHeight: heroImage?.height ?? 630,
        }
      : {
          // not-found 空态：404 由服务端状态码承担，canonical 指回索引页。
          title: `Article not found · ${SITE_NAME_EN}`,
          description:
            'This article does not exist or is no longer published. Browse the sticker-making guides instead.',
          canonical: '/blog',
          ogSiteName: SITE_NAME_EN,
          ogLocale: 'en_US',
        },
  )

  // ---- In-flow sign-in（框架 SignInModal 的产品接线）----
  // 「收藏到任务列表」是登录后动作。未登录点收藏不跳走（保住阅读上下文）：
  // 服务端 401 E_UNAUTHENTICATED 时就地弹 SignInModal。以服务端错误为唯一
  // 判定（useAuth 在公开页首帧 loading，拿它判定有匿名/已登录竞态）。
  const navigate = useNavigate()
  const { pathname } = useLocation()
  const [signInOpen, setSignInOpen] = useState(false)
  const [saving, setSaving] = useState(false)
  const [saved, setSaved] = useState(false)

  // 全部 hooks 之后早退（rules of hooks）：与 GalleryDetailPage 同款 not-found 空态。
  if (!post) {
    return (
      <div className="min-h-screen bg-[var(--mk-paper)]">
        <SiteHeader />
        <main className="mx-auto max-w-3xl px-6 py-16">
          <p className="mk-pill">404</p>
          <h1 className="mk-heading mt-4 text-3xl sm:text-4xl">Article not found</h1>
          <p className="mt-4 text-lg" style={{ color: 'var(--mk-ink-soft)' }}>
            This article does not exist or is no longer published. Browse the
            sticker-making guides instead.
          </p>
          <div className="mt-6 flex flex-wrap gap-3">
            <a href="/blog" className="mk-btn mk-btn-primary">
              All sticker guides
            </a>
            <a href="/" className="mk-btn mk-btn-ghost">
              Back to home
            </a>
          </div>
        </main>
        <SiteFooter />
      </div>
    )
  }

  const collect = async () => {
    if (!post) return
    setSaving(true)
    try {
      await apiFetch('/api/tasks', {
        method: 'POST',
        body: { title: `Read article: ${post.title}` },
      })
      setSaved(true)
      void island().then((m) => m.toast.success('Saved to your task list'))
    } catch (err: unknown) {
      if (isApiError(err, 'E_UNAUTHENTICATED')) {
        // SignInModal 成功后整页硬跳转 location.state.from（loginRedirectTarget
        // 守卫，缺省 /app）。原地 replace 写入 from（URL 与路由匹配不变、组件
        // 不重挂），登录后回到本文页 —— 与全站 Protected/Navigate 的 from 约定一致。
        await navigate({
          to: pathname,
          state: { from: pathname } as never, // TanStack ParsedHistoryState 受键约束，同 routes.tsx 的 as never
          replace: true,
        })
        setSignInOpen(true)
        return
      }
      const msg = apiErrorMessage(err, 'Could not save it. Please try again later')
      void island().then((m) => m.toast.error(msg))
    } finally {
      setSaving(false)
    }
  }

  return (
    <div className="min-h-screen bg-[var(--mk-paper)]">
      {/* 2026-11-17：详情页此前是裸 <article>，全站没有任何导航出口（读完
          只能靠正文内链）。补 SiteHeader/SiteFooter——营销面 chrome 唯一真相源。 */}
      <SiteHeader />
      <main>
        <article className="mx-auto max-w-3xl px-6 py-12">
          <p className="text-sm" style={{ color: 'var(--mk-ink-soft)' }}>
            <a href="/" className="hover:underline">← Back to home</a>
            <span aria-hidden="true"> · </span>
            <a href="/blog" className="hover:underline">More sticker guides</a>
          </p>
          <h1
            className="mk-heading mt-4 text-3xl sm:text-4xl"
            style={{ color: 'var(--mk-ink)' }}
          >
            {post.title}
          </h1>
          {date && (
            <p className="mt-3 text-sm" style={{ color: 'var(--mk-ink-soft)' }}>
              <time dateTime={date}>{date}</time>
            </p>
          )}
          <p className="mt-3 text-lg" style={{ color: 'var(--mk-ink-soft)' }}>
            {post.excerpt}
          </p>
          <BlogToc blocks={blocks} />
          <BlogBlocks blocks={blocks} />
          <div
            className="mt-10 border-t-2 pt-6"
            style={{ borderColor: 'var(--mk-line)' }}
          >
            <Button onClick={() => void collect()} disabled={saving || saved}>
              {saved ? 'Saved' : saving ? 'Saving…' : 'Save to task list'}
            </Button>
          </div>
        </article>
      </main>
      <SiteFooter />
      <BlogJsonLd post={post} image={heroImage} />
      {signInOpen && (
        <Suspense fallback={null}>
          <SignInDialog open={signInOpen} onOpenChange={setSignInOpen} />
        </Suspense>
      )}
    </div>
  )
}
