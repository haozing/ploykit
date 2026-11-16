
import { Suspense, lazy, useState } from 'react'
import { useSEO } from '@ploykit/hooks'
import { isApiError } from '@ploykit/client'
import { Button, apiErrorMessage } from '@ploykit/ui'
import { apiFetch } from '@ploykit/client'
import { Link, useLocation, useNavigate } from '@tanstack/react-router'
import { parseBlogContent, parseInline, type Inline } from '../lib/blogContent'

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
}

// 正文渲染：种子长文是 markdown 子集（语法清单与解析实现见
// lib/blogContent.ts），块 → JSX 全部走 React 文本节点——React 转义即消毒，
// raw HTML 永不解释。此前的 whitespace-pre-line 纯文本渲染只够中文 demo
// 段落，撑不起教程文的表格/分步/CTA 链接（SEO 工单 1 的结构化深度要求）。
function renderInline(tokens: Inline[]) {
  return tokens.map((t, i) => {
    if (t.type === 'bold') return <strong key={i}>{t.value}</strong>
    if (t.type === 'link')
      return (
        <a key={i} href={t.href} className="underline underline-offset-2 hover:text-gray-900">
          {t.text}
        </a>
      )
    return <span key={i}>{t.value}</span>
  })
}

function BlogBlocks({ content }: { content: string }) {
  const blocks = parseBlogContent(content)
  return (
    <div className="mt-8 text-base leading-7 text-gray-700">
      {blocks.map((b, i) => {
        if (b.kind === 'h2')
          return (
            <h2 key={i} className="mt-10 text-2xl font-bold text-gray-900 tracking-tight">
              {b.text}
            </h2>
          )
        if (b.kind === 'h3')
          return (
            <h3 key={i} className="mt-8 text-lg font-semibold text-gray-900">
              {b.text}
            </h3>
          )
        if (b.kind === 'ul')
          return (
            <ul key={i} className="mt-4 list-disc space-y-1.5 pl-6">
              {b.items.map((item, j) => (
                <li key={j}>{renderInline(parseInline(item))}</li>
              ))}
            </ul>
          )
        if (b.kind === 'table')
          return (
            <div key={i} className="mt-6 overflow-x-auto">
              <table className="w-full border-collapse text-sm">
                <thead>
                  <tr>
                    {b.header.map((h, j) => (
                      <th
                        key={j}
                        className="border border-gray-300 bg-gray-50 px-3 py-2 text-left font-semibold text-gray-900"
                      >
                        {h}
                      </th>
                    ))}
                  </tr>
                </thead>
                <tbody>
                  {b.rows.map((row, r) => (
                    <tr key={r}>
                      {row.map((cell, c) => (
                        <td key={c} className="border border-gray-300 px-3 py-2 align-top">
                          {/* 表格单元格同样走行内解析——材料清单里的链接
                              （[text](/path)）此前被原样输出为死文本，教程文
                              的两个转化链接都在表格里（2026-11-16 修复） */}
                          {renderInline(parseInline(cell))}
                        </td>
                      ))}
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )
        return <p key={i} className="mt-4">{renderInline(parseInline(b.text))}</p>
      })}
    </div>
  )
}

export function BlogPost({ post }: { post: BlogPostData }) {
  useSEO({
    title: post.title,
    description: post.excerpt,
    canonical: `/blog/${post.slug}`,
    ogSiteName: 'MyProduct',
    ogLocale: 'en_US',
    ogType: 'article',
  })

  // ---- In-flow sign-in（框架 SignInModal 的产品接线）----
  // 「收藏到任务列表」是登录后动作。未登录点收藏不跳走（保住阅读上下文）：
  // 服务端 401 E_UNAUTHENTICATED 时就地弹 SignInModal。以服务端错误为唯一
  // 判定（useAuth 在公开页首帧 loading，拿它判定有匿名/已登录竞态）。
  const navigate = useNavigate()
  const { pathname } = useLocation()
  const [signInOpen, setSignInOpen] = useState(false)
  const [saving, setSaving] = useState(false)
  const [saved, setSaved] = useState(false)

  const collect = async () => {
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
    <main className="min-h-screen bg-white">
      <article className="max-w-3xl mx-auto px-4 py-16">
        <p className="text-sm text-gray-400 mb-2">
          <Link to="/" className="hover:text-gray-600">← Back to home</Link>
          <span aria-hidden="true"> · </span>
          {/* 博客索引入口（SEO 工单 1）：此前详情页只有回首页一条链，索引页
              挂上后这里是站内博客动线的第二跳。 */}
          <Link to="/blog" className="hover:text-gray-600">More sticker guides</Link>
        </p>
        <h1 className="text-4xl font-bold text-gray-900 tracking-tight">{post.title}</h1>
        <p className="mt-4 text-lg text-gray-500">{post.excerpt}</p>
        <BlogBlocks content={post.content} />
        <div className="mt-10 pt-6 border-t border-border">
          <Button onClick={() => void collect()} disabled={saving || saved}>
            {saved ? 'Saved' : saving ? 'Saving…' : 'Save to task list'}
          </Button>
        </div>
      </article>
      {signInOpen && (
        <Suspense fallback={null}>
          <SignInDialog open={signInOpen} onOpenChange={setSignInOpen} />
        </Suspense>
      )}
    </main>
  )
}
