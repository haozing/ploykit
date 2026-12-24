import { emitDirective, type HeadEntry } from '@ploykit/runtime'

/** One JSON-LD node object (e.g. a schema.org `WebSite` or `FAQPage`). */
export type JsonLdObject = Record<string, unknown>

/**
 * Page structured data: one node object or several node objects serialized as
 * a JSON-LD array document. `false` / `null` clears the current JSON-LD.
 */
export type JsonLdInput = JsonLdObject | readonly JsonLdObject[] | false | null

const JSONLD_TYPE = 'application/ld+json'

/**
 * Emit the page's structured data as the document's single
 * `<script type="application/ld+json">` head element, through the same
 * directive channel as useSEO, so SSR HTML and SPA navigation agree.
 *
 * - Pass an object or an array of objects (an array serializes as one JSON-LD
 *   document; wrap multiple nodes in `@graph` if your consumers expect it).
 * - Clearing is the default for an absent value: `undefined`, `null`, `false`
 *   and `[]` all emit the clear marker, so a page without schema (or a shared
 *   SEO wrapper calling this hook unconditionally) removes the previous
 *   route's structured data. Pages that do not call the hook at all leave the
 *   element alone, like the rest of the sticky head directives.
 * - JSON is serialized with `<` escaped as `\u003c`, so a `</script>` inside
 *   a value cannot break out of the element; `JSON.parse(textContent)`
 *   returns the original value.
 *
 * SSR renders the entry inside `<head>`; the browser runtime upserts the
 * singleton in place (the renderer allows this one script shape and denies
 * executable scripts).
 */
export function useJsonLd(data?: JsonLdInput): void {
  let children = ''
  if (data !== undefined && data !== null && data !== false) {
    if (!(Array.isArray(data) && data.length === 0)) {
      children = JSON.stringify(data).replace(/</g, '\\u003c')
    }
  }
  const entries: HeadEntry[] = [
    { tag: 'script', attrs: { type: JSONLD_TYPE }, children },
  ]
  emitDirective('head', entries)
}
