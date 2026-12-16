
import type { DirectiveKind, DirectivePayload, HeadEntry } from './types'

export function emitDirective(kind: 'head', entries: HeadEntry[]): void
export function emitDirective(kind: 'status', status: { code: number }): void
export function emitDirective(kind: DirectiveKind, payload: DirectivePayload): void {
  if (typeof window === 'undefined') {
    const host = globalThis.__ploykit_host__
    if (!host) {
      throw new Error(
        '[ploykit/runtime] 服务端渲染态缺少 __ploykit_host__ 指令宿主（指令应经 createSsrEntry 渲染发射）',
      )
    }
    host.directive(kind, JSON.stringify(payload))
    return
  }
  if (kind === 'head') upsertHeadEntries(payload as HeadEntry[])
  // 'status' 在浏览器端无意义（v1 仅服务端记录日志），静默忽略。
}



function upsertHeadEntries(entries: HeadEntry[]): void {
  for (const entry of entries) {
    if (isJsonLdScript(entry)) {
      upsertJsonLd(entry)
      continue
    }
    if (entry.tag === 'title') {
      
      document.title = entry.children ?? ''
      continue
    }
    if (entry.tag === 'meta' && keyedUpsertMeta(entry)) continue
    if (entry.tag === 'link' && (entry.attrs?.rel ?? '').trim().toLowerCase() === 'canonical') {
      upsertCanonical(entry)
      continue
    }
    upsertOther(entry)
  }
}

// JSON-LD is the one script head entry the renderer allows: a non-executable
// data block (<script type="application/ld+json">). It is a singleton per
// document like canonical — SPA navigation updates the existing element's text
// in place (hydration adopts the SSR-emitted script instead of appending a
// second one), and an empty body is the explicit clear convention
// (useJsonLd(false) / no schema on the current page).
function isJsonLdScript(entry: HeadEntry): boolean {
  if ((entry.tag ?? '').trim().toLowerCase() !== 'script') return false
  for (const [k, v] of Object.entries(entry.attrs ?? {})) {
    if (k.trim().toLowerCase() === 'type') {
      return (v ?? '').trim().toLowerCase() === 'application/ld+json'
    }
  }
  return false
}

function upsertJsonLd(entry: HeadEntry): void {
  const scripts: HTMLScriptElement[] = []
  const all = document.head.getElementsByTagName('script')
  for (let i = 0; i < all.length; i++) {
    if ((all[i].getAttribute('type') ?? '').trim().toLowerCase() === 'application/ld+json') {
      scripts.push(all[i])
    }
  }
  const body = entry.children ?? ''
  if (body.trim() === '') {
    for (const el of scripts) el.remove()
    return
  }
  if (scripts.length > 0) {
    scripts[0].textContent = body
    for (let i = 1; i < scripts.length; i++) scripts[i].remove()
    return
  }
  const el = document.createElement('script')
  el.setAttribute('type', 'application/ld+json')
  el.textContent = body
  document.head.appendChild(el)
}


// canonical is a singleton per document: emit updates the existing element's
// attributes in place (hydrating a document whose SSR head already carries a
// canonical adopts it rather than appending a duplicate). Semantics are
// sticky, like title/meta — emitting no canonical leaves the current one.
// An empty href is the explicit clear convention (useSEO canonical:false):
// remove the singleton instead of writing a canonical that points at "".
function upsertCanonical(entry: HeadEntry): void {
  const attrs = entry.attrs ?? {}
  if ((attrs.href ?? '').trim() === '') {
    const links = document.head.getElementsByTagName('link')
    for (let i = links.length - 1; i >= 0; i--) {
      if ((links[i].getAttribute('rel') ?? '').trim().toLowerCase() === 'canonical') {
        links[i].remove()
      }
    }
    return
  }
  const links = document.head.getElementsByTagName('link')
  for (let i = 0; i < links.length; i++) {
    if ((links[i].getAttribute('rel') ?? '').trim().toLowerCase() !== 'canonical') continue
    
    
    for (const [k, v] of Object.entries(attrs)) links[i].setAttribute(k, v)
    return
  }
  const el = document.createElement('link')
  for (const [k, v] of Object.entries(attrs)) el.setAttribute(k, v)
  document.head.appendChild(el)
}


function keyedUpsertMeta(entry: HeadEntry): boolean {
  const attrs = entry.attrs ?? {}
  const keyAttr = 'name' in attrs ? 'name' : 'property' in attrs ? 'property' : null
  if (!keyAttr) return false
  const wanted = attrs[keyAttr]
  // 清除约定（@ploykit/hooks useSEO robots:false）：空 content 的 robots 表示
  // "删除既有 robots meta"而不是写空标签——noindex 绝不能随 SPA 导航粘到下一
  // 页（SEO footgun）。只对 robots 生效；其它 meta 的粘性是既定语义。
  if (keyAttr === 'name' && wanted === 'robots' && (attrs.content ?? '') === '') {
    const metas = document.head.getElementsByTagName('meta')
    for (let i = metas.length - 1; i >= 0; i--) {
      if ((metas[i].getAttribute('name') ?? '').trim().toLowerCase() === 'robots') metas[i].remove()
    }
    return true
  }
  const metas = document.head.getElementsByTagName('meta')
  for (let i = 0; i < metas.length; i++) {
    if (metas[i].getAttribute(keyAttr) === wanted) {
      for (const [k, v] of Object.entries(attrs)) metas[i].setAttribute(k, v)
      return true
    }
  }
  const el = document.createElement('meta')
  for (const [k, v] of Object.entries(attrs)) el.setAttribute(k, v)
  document.head.appendChild(el)
  return true
}


function upsertOther(entry: HeadEntry): void {
  const attrs = entry.attrs ?? {}
  const exists = Array.from(document.head.children).some(
    (el) =>
      el.tagName.toLowerCase() === entry.tag &&
      Object.entries(attrs).every(([k, v]) => el.getAttribute(k) === v),
  )
  if (exists) return
  const el = document.createElement(entry.tag)
  for (const [k, v] of Object.entries(attrs)) el.setAttribute(k, v)
  if (entry.children !== undefined) el.textContent = entry.children
  document.head.appendChild(el)
}
