import {
  ContentIndex,
  ContentIndexLang,
  ContentIndexLangPaged,
  ContentIndexPaged,
  type ContentIndexProps,
} from '@ploykit/ui/pages/content/ContentIndex'
import {
  ContentEntry,
  ContentEntryLang,
  type ContentEntryProps,
} from '@ploykit/ui/pages/content/ContentEntry'
import {
  ContentTag,
  ContentTagLang,
  type ContentTagProps,
} from '@ploykit/ui/pages/content/ContentTag'

const SITE_NAME = 'MyProduct'
const BLOG_DESCRIPTION = 'Guides, tutorials and product notes from the team.'

// Thin product wrappers around @ploykit/ui content pages. Each wrapper keeps a
// distinct component name so routeTable() derives the same stable pageIds as
// before (SSR props script / hydration anchors; props-on-navigation caches by
// URL pathname+search per parameter instance). The site name/description are
// presentation props; the framework pages carry no product copy.

export function BlogIndex(props: ContentIndexProps) {
  return <ContentIndex {...props} siteName={SITE_NAME} description={BLOG_DESCRIPTION} />
}

export function BlogIndexPaged(props: ContentIndexProps) {
  return <ContentIndexPaged {...props} siteName={SITE_NAME} description={BLOG_DESCRIPTION} />
}

export function BlogIndexLang(props: ContentIndexProps) {
  return <ContentIndexLang {...props} siteName={SITE_NAME} description={BLOG_DESCRIPTION} />
}

export function BlogIndexLangPaged(props: ContentIndexProps) {
  return <ContentIndexLangPaged {...props} siteName={SITE_NAME} description={BLOG_DESCRIPTION} />
}

export function BlogPost(props: ContentEntryProps) {
  return <ContentEntry {...props} siteName={SITE_NAME} />
}

export function BlogPostLang(props: ContentEntryProps) {
  return <ContentEntryLang {...props} siteName={SITE_NAME} />
}

export function BlogTag(props: ContentTagProps) {
  return <ContentTag {...props} siteName={SITE_NAME} />
}

export function BlogTagLang(props: ContentTagProps) {
  return <ContentTagLang {...props} siteName={SITE_NAME} />
}
