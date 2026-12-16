/**
 * Content URL helpers mirroring the Go routes in content/props.go
 * (DetailPath / IndexPath / PagePath / TagPath).
 *
 * Default-language pages stay unprefixed (<base>/<slug>, <base>,
 * <base>/page/<n>, <base>/tag/<tag>); other languages live under
 * <base>/lang/<lang>/.... Page 1 is always the index (never /page/1).
 */

/**
 * Normalize a collection base path the same way the Go side does: trim
 * whitespace and trailing slashes, and guarantee a leading slash. A root or
 * empty base collapses to '' so callers can build `/slug` instead of `//slug`.
 */
export function normalizeBasePath(base: unknown): string {
  const raw = typeof base === 'string' ? base.trim() : ''
  if (raw === '') return ''
  const stripped = raw.replace(/\/+$/, '')
  if (stripped === '') return ''
  return stripped.startsWith('/') ? stripped : `/${stripped}`
}

export function detailPath(
  base: string,
  lang: string,
  slug: string,
  defaultLang: string,
): string {
  const b = normalizeBasePath(base)
  if (lang === defaultLang) return `${b}/${slug}`
  return `${b}/lang/${lang}/${slug}`
}

export function indexPath(base: string, lang: string, defaultLang: string): string {
  const b = normalizeBasePath(base)
  if (lang === defaultLang) return b || '/'
  return `${b}/lang/${lang}`
}

export function pagePath(
  base: string,
  lang: string,
  n: number,
  defaultLang: string,
): string {
  const b = normalizeBasePath(base)
  if (lang === defaultLang) return `${b}/page/${n}`
  return `${b}/lang/${lang}/page/${n}`
}

export function tagPath(
  base: string,
  lang: string,
  tag: string,
  defaultLang: string,
): string {
  const b = normalizeBasePath(base)
  if (lang === defaultLang) return `${b}/tag/${tag}`
  return `${b}/lang/${lang}/tag/${tag}`
}
