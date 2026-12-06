import { Link } from '@tanstack/react-router'
import {
  formatBlogDate,
  indexPath,
  pagePath,
  summariesFromPayload,
  tagPath,
  detailPath,
  type BlogSummary,
} from '../lib/blog'
import { SITE_NAME, useBlogHead } from './blog-seo'

const FOCUS_RING =
  'focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-blue-600'
const CARD_SHADOW =
  'shadow-[0_1px_2px_rgba(46,32,16,0.05),0_14px_30px_-20px_rgba(76,50,20,0.26)]'
const CARD_SHADOW_HOVER =
  'hover:shadow-[0_2px_4px_rgba(46,32,16,0.06),0_22px_44px_-20px_rgba(76,50,20,0.38)]'

export interface BlogIndexProps {
  posts?: unknown
  page?: unknown
  totalPages?: unknown
  lang?: unknown
  defaultLang?: unknown
  siteURL?: unknown
  siteLang?: unknown
  languages?: unknown
}

function langOf(props: BlogIndexProps, fallback = 'zh-CN'): string {
  return typeof props.lang === 'string' && props.lang !== '' ? props.lang : fallback
}

function defaultLangOf(props: BlogIndexProps, fallback = 'zh-CN'): string {
  return typeof props.defaultLang === 'string' && props.defaultLang !== ''
    ? props.defaultLang
    : fallback
}

function clampPage(v: unknown, fallback: number): number {
  return typeof v === 'number' && Number.isFinite(v) && v >= 1 ? Math.floor(v) : fallback
}

export function PostCard({
  post,
  lang,
  defaultLang,
}: {
  post: BlogSummary
  lang: string
  defaultLang: string
}) {
  const dateText = formatBlogDate(post.published_at)
  const href = detailPath(lang, post.slug, defaultLang)
  return (
    <article
      className={`group relative h-full overflow-hidden rounded-2xl border border-slate-200 bg-white transition-all hover:-translate-y-0.5 ${CARD_SHADOW} ${CARD_SHADOW_HOVER}`}
    >
      <Link to={href as never} aria-label={post.title} className={`absolute inset-0 ${FOCUS_RING}`} />
      <div className="pointer-events-none relative flex h-full flex-col">
        <div className="aspect-[16/10] w-full overflow-hidden bg-[#faf8f3]">
          {post.cover_url ? (
            <img
              src={post.cover_url}
              alt={post.title}
              loading="lazy"
              className="h-full w-full object-cover transition-transform duration-500 group-hover:scale-105"
            />
          ) : (
            <div
              aria-hidden="true"
              className="flex h-full w-full items-center justify-center bg-[radial-gradient(ellipse_60%_80%_at_50%_35%,rgba(139,92,246,0.07)_0%,transparent_65%)]"
            >
              <span className="text-3xl text-stone-300">✦</span>
            </div>
          )}
        </div>
        <div className="flex flex-1 flex-col gap-2 p-5">
          {post.tags.length > 0 ? (
            <div className="pointer-events-auto flex flex-wrap gap-1.5">
              {post.tags.map((tag) => (
                <Link
                  key={tag}
                  to={tagPath(lang, tag, defaultLang) as never}
                  className={`relative w-fit inline-flex items-center rounded-full bg-stone-100 px-2.5 py-1 text-xs font-semibold text-stone-600 transition-colors hover:bg-stone-200 hover:text-stone-900 ${FOCUS_RING}`}
                >
                  {tag}
                </Link>
              ))}
            </div>
          ) : null}
          <h2 className="text-base font-semibold leading-snug tracking-tight text-slate-900 group-hover:underline group-hover:underline-offset-4">
            {post.title}
          </h2>
          {post.excerpt ? (
            <p className="line-clamp-3 text-sm leading-6 text-slate-600">{post.excerpt}</p>
          ) : null}
          {dateText ? (
            <p className="mt-auto pt-1 text-xs text-slate-500">
              <time dateTime={post.published_at ?? undefined}>{dateText}</time>
            </p>
          ) : null}
        </div>
      </div>
    </article>
  )
}

export function BlogIndex(props: BlogIndexProps) {
  const posts = summariesFromPayload(props.posts)
  const lang = langOf(props)
  const defaultLang = defaultLangOf(props)
  const page = clampPage(props.page, 1)
  const totalPages = Math.max(clampPage(props.totalPages, 1), 1)
  const languages = Array.isArray(props.languages)
    ? props.languages.filter((x): x is string => typeof x === 'string' && x !== '')
    : [defaultLang]

  const canonical = page > 1 ? pagePath(lang, page, defaultLang) : indexPath(lang, defaultLang)
  useBlogHead({
    title: page > 1 ? `Blog — Page ${page} | ${SITE_NAME}` : `Blog | ${SITE_NAME}`,
    description: 'Guides, tutorials and product notes from the team.',
    canonical,
    robots: 'index, follow',
    lang,
    siteURL: typeof props.siteURL === 'string' ? props.siteURL : '',
    siteLang: typeof props.siteLang === 'string' ? props.siteLang : undefined,
  })

  const newerTo = page === 2 ? indexPath(lang, defaultLang) : pagePath(lang, page - 1, defaultLang)
  const olderTo = pagePath(lang, page + 1, defaultLang)
  const showPager = totalPages > 1

  return (
    <main className="mx-auto w-full max-w-7xl flex-1 px-4">
      <header className="relative overflow-hidden border-b border-slate-200/70">
        <div
          aria-hidden="true"
          className="pointer-events-none absolute inset-0"
          style={{
            background:
              'radial-gradient(ellipse 55% 70% at 78% 25%, rgba(139,92,246,0.08) 0%, transparent 62%), radial-gradient(ellipse 45% 55% at 10% 90%, rgba(99,102,241,0.05) 0%, transparent 60%)',
          }}
        />
        <div className="relative py-14 text-center">
          <h1 className="text-3xl font-bold tracking-tight text-slate-900 md:text-4xl">Blog</h1>
          <p className="mx-auto mt-4 max-w-2xl text-sm leading-7 text-slate-600 md:text-base">
            Guides, tutorials and product notes from the team.
          </p>
          {languages.length > 1 ? (
            <nav aria-label="Languages" className="mt-5 flex justify-center gap-3 text-sm">
              {languages.map((l) => (
                <Link
                  key={l}
                  to={indexPath(l, defaultLang) as never}
                  className={
                    l === lang
                      ? 'font-semibold text-slate-900'
                      : `text-slate-500 hover:text-slate-900 ${FOCUS_RING}`
                  }
                >
                  {l}
                </Link>
              ))}
            </nav>
          ) : null}
        </div>
      </header>

      {posts.length === 0 ? (
        <p className="py-20 text-center text-sm text-slate-500">No posts yet — check back soon.</p>
      ) : (
        <ul className="grid gap-6 py-12 sm:grid-cols-2 lg:grid-cols-3">
          {posts.map((post) => (
            <li key={post.slug}>
              <PostCard post={post} lang={lang} defaultLang={defaultLang} />
            </li>
          ))}
        </ul>
      )}

      {showPager ? (
        <nav aria-label="Blog pagination" className="flex items-center justify-between border-t border-slate-200 py-8">
          {page > 1 ? (
            <Link
              to={newerTo as never}
              className={`inline-flex h-10 items-center rounded-xl border border-slate-200 bg-white px-5 text-sm font-semibold text-slate-700 transition-colors hover:border-amber-300 hover:text-amber-900 ${FOCUS_RING}`}
            >
              ← Newer
            </Link>
          ) : (
            <span aria-hidden="true" />
          )}
          <span className="text-xs tabular-nums text-slate-500">
            Page {page} of {totalPages}
          </span>
          {page < totalPages ? (
            <Link
              to={olderTo as never}
              className={`inline-flex h-10 items-center rounded-xl border border-slate-200 bg-white px-5 text-sm font-semibold text-slate-700 transition-colors hover:border-amber-300 hover:text-amber-900 ${FOCUS_RING}`}
            >
              Older →
            </Link>
          ) : (
            <span aria-hidden="true" />
          )}
        </nav>
      ) : null}
    </main>
  )
}

// Distinct component names give each route a stable pageId. The props-on-
// navigation bridge keys by pageId, so sharing one component across four
// routes would make their props collide.
export function BlogIndexPaged(props: BlogIndexProps) {
  return <BlogIndex {...props} />
}

export function BlogIndexLang(props: BlogIndexProps) {
  return <BlogIndex {...props} />
}

export function BlogIndexLangPaged(props: BlogIndexProps) {
  return <BlogIndex {...props} />
}
