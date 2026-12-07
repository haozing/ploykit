import { Suspense, lazy, useMemo, useState } from 'react'
import { isApiError } from '@ploykit/client'
import { Button } from '@ploykit/ui/components/ui/button'
import { apiErrorMessage } from '@ploykit/ui/lib/api-error'
import { apiFetch } from '@ploykit/client'
import { Link, useLocation, useNavigate } from '@tanstack/react-router'
import {
  absoluteURL,
  alternatesFromPayload,
  detailPath,
  formatBlogDate,
  indexPath,
  postFromPayload,
  tagPath,
} from '../lib/blog'
import { BLOG_ARTICLE_STYLES } from '../lib/blogArticleStyles'
import {
  AlternateLinks,
  BlogPostingJsonLd,
  BreadcrumbJsonLd,
  useBlogHead,
} from './blog-seo'

// 交互岛按需加载：弹层 + toast 框架（Base UI Dialog / sonner，约 88KB gzip）
// 只在用户点「收藏」时才需要，不该压在每个读者的首屏上。它们只在点击后
// 挂载（signInOpen 初值 false，两端一致），所以不影响水合。
const island = () => import('../blog-island')
const SignInDialog = lazy(() => island().then((m) => ({ default: m.SignInDialog })))

const FOCUS_RING =
  'focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-blue-600'

export interface BlogPostPageProps {
  post?: unknown
  ogImage?: unknown
  siteURL?: unknown
  lang?: unknown
  defaultLang?: unknown
  siteLang?: unknown
  alternates?: unknown
}

function BlogPostView(props: BlogPostPageProps) {
  const post = useMemo(() => postFromPayload(props.post), [props.post])
  const alternates = alternatesFromPayload(props.alternates)
  const defaultLang =
    typeof props.defaultLang === 'string' && props.defaultLang !== ''
      ? props.defaultLang
      : post?.lang || 'zh-CN'
  const lang = post?.lang || (typeof props.lang === 'string' ? props.lang : defaultLang)
  const siteURL = typeof props.siteURL === 'string' ? props.siteURL : ''

  const navigate = useNavigate()
  const { pathname } = useLocation()
  const [signInOpen, setSignInOpen] = useState(false)
  const [saving, setSaving] = useState(false)
  const [saved, setSaved] = useState(false)

  const canonical = post ? detailPath(lang, post.slug, defaultLang) : ''
  const title = post ? post.seo_title || post.title : 'Blog'
  const description = post ? post.description || post.excerpt : ''

  useBlogHead({
    title,
    description,
    canonical,
    robots: post ? 'index, follow' : 'noindex, follow',
    lang,
    siteURL,
    siteLang: typeof props.siteLang === 'string' ? props.siteLang : undefined,
    article: true,
    keywords: post?.keywords,
    ogImage: post?.cover_url,
    publishedTime: post?.published_at,
    modifiedTime: post?.updated_at,
  })

  const collect = async () => {
    if (!post) return
    setSaving(true)
    try {
      await apiFetch('/api/tasks', {
        method: 'POST',
        body: { title: `阅读文章：${post.title}` },
      })
      setSaved(true)
      void island().then((m) => m.toast.success('已收藏到任务列表'))
    } catch (err: unknown) {
      if (isApiError(err, 'E_UNAUTHENTICATED')) {
        await navigate({
          to: pathname,
          state: { from: pathname } as never,
          replace: true,
        })
        setSignInOpen(true)
        return
      }
      const msg = apiErrorMessage(err, '收藏失败，请稍后重试')
      void island().then((m) => m.toast.error(msg))
    } finally {
      setSaving(false)
    }
  }

  if (!post) {
    return (
      <main className="mx-auto w-full max-w-2xl flex-1 px-4 py-16 text-center">
        <h1 className="text-3xl font-bold tracking-tight text-slate-900">Post not found</h1>
        <p className="mx-auto mt-4 max-w-md text-sm leading-7 text-slate-600">
          This post may have been removed, or the link is incorrect.
        </p>
        <Link
          to={indexPath(lang, defaultLang) as never}
          className={`mt-8 inline-flex h-11 items-center justify-center rounded-xl border border-blue-600 bg-blue-600 px-6 text-sm font-semibold !text-white shadow-sm hover:opacity-90 ${FOCUS_RING}`}
        >
          Back to the blog
        </Link>
      </main>
    )
  }

  const dateText = formatBlogDate(post.published_at)
  const postURL = siteURL ? absoluteURL(canonical, siteURL) : canonical
  const imageURL = absoluteURL(post.cover_url, siteURL)

  return (
    <main className="mx-auto w-full max-w-3xl flex-1 px-4 py-10">
      <header>
        <p className="text-sm text-slate-500">
          <Link
            to={indexPath(lang, defaultLang) as never}
            className={`underline-offset-4 hover:text-slate-900 hover:underline ${FOCUS_RING}`}
          >
            ← Blog
          </Link>
        </p>
        {post.tags.length > 0 ? (
          <div className="mt-4 flex flex-wrap gap-1.5">
            {post.tags.map((tag) => (
              <Link
                key={tag}
                to={tagPath(lang, tag, defaultLang) as never}
                className={`w-fit inline-flex items-center rounded-full bg-stone-100 px-2.5 py-1 text-xs font-semibold text-stone-600 transition-colors hover:bg-stone-200 hover:text-stone-900 ${FOCUS_RING}`}
              >
                {tag}
              </Link>
            ))}
          </div>
        ) : null}
        <h1 className="mt-4 text-3xl font-bold leading-tight tracking-tight text-slate-900 md:text-4xl">
          {post.title}
        </h1>
        {dateText ? (
          <p className="mt-3 text-sm text-slate-500">
            <time dateTime={post.published_at ?? undefined}>{dateText}</time>
          </p>
        ) : null}
        {alternates.length > 1 ? (
          <nav aria-label="Languages" className="mt-4 flex gap-3 text-sm">
            {alternates.map((a) => (
              <Link
                key={a.lang}
                to={a.url as never}
                className={
                  a.lang === lang
                    ? 'font-semibold text-slate-900'
                    : `text-slate-500 hover:text-slate-900 ${FOCUS_RING}`
                }
              >
                {a.lang}
              </Link>
            ))}
          </nav>
        ) : null}
      </header>

      {post.cover_url ? (
        <img
          src={post.cover_url}
          alt={post.title}
          fetchPriority="high"
          className="mt-6 w-full rounded-xl object-cover"
        />
      ) : null}

      <div className="blog-article mt-8" dangerouslySetInnerHTML={{ __html: post.content_html }} />

      <div className="mt-10 border-t border-slate-200 pt-6">
        <Button onClick={() => void collect()} disabled={saving || saved}>
          {saved ? '已收藏' : saving ? '收藏中…' : '收藏到任务列表'}
        </Button>
      </div>

      <style dangerouslySetInnerHTML={{ __html: BLOG_ARTICLE_STYLES }} />
      <BlogPostingJsonLd
        headline={title}
        description={description}
        url={postURL}
        image={imageURL}
        datePublished={post.published_at}
        dateModified={post.updated_at}
        lang={lang}
      />
      <BreadcrumbJsonLd
        items={[
          { name: 'Home', url: siteURL ? absoluteURL('/', siteURL) : '/' },
          {
            name: 'Blog',
            url: siteURL
              ? absoluteURL(indexPath(lang, defaultLang), siteURL)
              : indexPath(lang, defaultLang),
          },
          { name: title, url: postURL },
        ]}
      />
      <AlternateLinks alternates={alternates} siteURL={siteURL} defaultLang={defaultLang} />

      {signInOpen && (
        <Suspense fallback={null}>
          <SignInDialog open={signInOpen} onOpenChange={setSignInOpen} />
        </Suspense>
      )}
    </main>
  )
}

export function BlogPost(props: BlogPostPageProps) {
  return <BlogPostView {...props} />
}

export function BlogPostLang(props: BlogPostPageProps) {
  return <BlogPostView {...props} />
}
