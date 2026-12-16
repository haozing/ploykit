import { describe, expect, it } from 'vitest'
import {
  detailPath,
  indexPath,
  normalizeBasePath,
  pagePath,
  tagPath,
} from '../content-url'

describe('content path helpers', () => {
  it('keeps the default language unprefixed and prefixes the rest', () => {
    expect(detailPath('/blog', 'zh-CN', 'hello', 'zh-CN')).toBe('/blog/hello')
    expect(detailPath('/blog', 'en', 'hello', 'zh-CN')).toBe('/blog/lang/en/hello')
    expect(indexPath('/blog', 'zh-CN', 'zh-CN')).toBe('/blog')
    expect(indexPath('/blog', 'en', 'zh-CN')).toBe('/blog/lang/en')
    expect(pagePath('/blog', 'zh-CN', 2, 'zh-CN')).toBe('/blog/page/2')
    expect(pagePath('/blog', 'en', 2, 'zh-CN')).toBe('/blog/lang/en/page/2')
    expect(tagPath('/blog', 'zh-CN', 'guides', 'zh-CN')).toBe('/blog/tag/guides')
    expect(tagPath('/blog', 'en', 'guides', 'zh-CN')).toBe('/blog/lang/en/tag/guides')
  })

  it('works for arbitrary collection base paths', () => {
    expect(detailPath('/guides', 'en', 'a', 'en')).toBe('/guides/a')
    expect(indexPath('/docs/guides', 'ja', 'en')).toBe('/docs/guides/lang/ja')
    expect(pagePath('/notes', 'en', 3, 'en')).toBe('/notes/page/3')
    expect(tagPath('/notes', 'fr', 'seo', 'en')).toBe('/notes/lang/fr/tag/seo')
  })

  it('normalizes trailing slashes and missing leading slashes', () => {
    expect(normalizeBasePath('/blog/')).toBe('/blog')
    expect(normalizeBasePath('blog')).toBe('/blog')
    expect(normalizeBasePath('  /docs/guides///  ')).toBe('/docs/guides')
    expect(normalizeBasePath('')).toBe('')
    expect(normalizeBasePath('/')).toBe('')
    expect(detailPath('/blog/', 'en', 'x', 'zh-CN')).toBe('/blog/lang/en/x')
  })

  it('handles a root/empty base without double slashes', () => {
    expect(detailPath('', 'en', 'hello', 'en')).toBe('/hello')
    expect(detailPath('/', 'ja', 'hello', 'en')).toBe('/lang/ja/hello')
    expect(indexPath('', 'en', 'en')).toBe('/')
    expect(indexPath('', 'ja', 'en')).toBe('/lang/ja')
    expect(pagePath('', 'en', 2, 'en')).toBe('/page/2')
    expect(tagPath('', 'en', 'seo', 'en')).toBe('/tag/seo')
  })
})
