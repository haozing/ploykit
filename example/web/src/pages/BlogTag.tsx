import { Link } from '@tanstack/react-router'
import {
  indexPath,
  summariesFromPayload,
  tagPath,
  type BlogSummary,
} from '../lib/blog'
import { SITE_NAME, useBlogHead } from './blog-seo'
import { PostCard } from './BlogIndex'

const FOCUS_RING =
  'focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-blue-600'

export interface BlogTagProps {
  tag?: unknown
  posts?: unknown
  count?: unknown
  lang?: unknown
  defaultLang?: unknown
  siteURL?: unknown
  siteLang?: unknown
  languages?: unknown
}

function BlogTagView(props: BlogTagProps) {
  const tag = typeof props.tag === 'string' ? props.tag : ''
  const lang = typeof props.lang === 'string' && props.lang !== '' ? props.lang : 'zh-CN'
  const defaultLang =
    typeof props.defaultLang === 'string' && props.defaultLang !== '' ? props.defaultLang : lang
  const posts = summariesFromPayload(props.posts)
  const count = typeof props.count === 'number' && props.count > 0 ? props.count : posts.length
  const languages = Array.isArray(props.languages)
    ? props.languages.filter((x): x is string => typeof x === 'string' && x !== '')
    : []

  useBlogHead({
    title: `Tag: ${tag} | ${SITE_NAME}`,
    description: `Posts tagged ${tag}.`,
    canonical: tagPath(lang, tag, defaultLang),
    // Thin tag pages are noindexed; always pass an explicit value because the
    // robots tag is sticky across SPA navigation.
    robots: count < 2 ? 'noindex, follow' : 'index, follow',
    lang,
    siteURL: typeof props.siteURL === 'string' ? props.siteURL : '',
    siteLang: typeof props.siteLang === 'string' ? props.siteLang : undefined,
  })

  return (
    <main className="mx-auto w-full max-w-7xl flex-1 px-4">
      <header className="border-b border-slate-200/70 py-12">
        <p className="text-sm text-slate-500">
          <Link
            to={indexPath(lang, defaultLang) as never}
            className={`underline-offset-4 hover:text-slate-900 hover:underline ${FOCUS_RING}`}
          >
            ← Blog
          </Link>
        </p>
        <h1 className="mt-3 text-3xl font-bold tracking-tight text-slate-900 md:text-4xl">
          Tag: {tag}
        </h1>
        <p className="mt-3 text-sm text-slate-600">{count} post{count === 1 ? '' : 's'}</p>
        {languages.length > 1 ? (
          <nav aria-label="Languages" className="mt-4 flex gap-3 text-sm">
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
      </header>

      {posts.length === 0 ? (
        <p className="py-20 text-center text-sm text-slate-500">No posts with this tag yet.</p>
      ) : (
        <ul className="grid gap-6 py-12 sm:grid-cols-2 lg:grid-cols-3">
          {posts.map((post: BlogSummary) => (
            <li key={post.slug}>
              <PostCard post={post} lang={lang} defaultLang={defaultLang} />
            </li>
          ))}
        </ul>
      )}
    </main>
  )
}

export function BlogTag(props: BlogTagProps) {
  return <BlogTagView {...props} />
}

export function BlogTagLang(props: BlogTagProps) {
  return <BlogTagView {...props} />
}
