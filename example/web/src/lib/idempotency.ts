/**
 * Idempotency key generation that survives non-secure contexts.
 *
 * `crypto.randomUUID()` is a `[SecureContext]` API: on an intranet HTTP
 * deployment (`http://192.168.x.x:8080`, plain internal hostname) `window.crypto`
 * exists but `randomUUID` is `undefined`, so calling it throws a synchronous
 * TypeError and the action 100% fails. Prefer randomUUID when available, fall
 * back to `getRandomValues` (available in non-secure contexts), and only then to
 * a Math.random + timestamp key.
 */
export function newIdempotencyKey(prefix = 'idem'): string {
  const c = globalThis.crypto as Crypto | undefined
  if (c && typeof c.randomUUID === 'function') return c.randomUUID()
  if (c && typeof c.getRandomValues === 'function') {
    const bytes = new Uint8Array(16)
    c.getRandomValues(bytes)
    const hex = Array.from(bytes, (b) => b.toString(16).padStart(2, '0')).join('')
    return `${prefix}-${Date.now().toString(36)}-${hex}`
  }
  return `${prefix}-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 12)}`
}
