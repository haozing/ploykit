/**
 * Browser-translation DOM compatibility guard.
 *
 * Chrome / Edge auto-translate rewrites text nodes in place, moving nodes out
 * from under React's committed tree. React then calls removeChild /
 * insertBefore with a node whose parent is no longer the expected container
 * and crashes the commit with NotFoundError (React #11538). The guard turns
 * those two mismatch cases into safe no-ops that return the input node;
 * normal DOM behavior is untouched.
 *
 * Safe in any environment (SSR / QuickJS have no Node) and idempotent.
 */
const GUARDED_KEY = '__ploykitDomCompatGuard__'
let warned = false

export function installDomCompatGuard(): void {
  if (typeof Node === 'undefined') return
  const proto = Node.prototype as unknown as Record<string, unknown>
  if (proto[GUARDED_KEY]) return
  Object.defineProperty(Node.prototype, GUARDED_KEY, {
    value: true,
    enumerable: false,
    configurable: false,
  })

  const originalRemoveChild = Node.prototype.removeChild
  Node.prototype.removeChild = function <T extends Node>(this: Node, child: T): T {
    if (child.parentNode !== this) {
      warnOnce('removeChild')
      return child
    }
    return originalRemoveChild.call(this, child) as T
  }

  const originalInsertBefore = Node.prototype.insertBefore
  Node.prototype.insertBefore = function <T extends Node>(
    this: Node,
    node: T,
    child: Node | null,
  ): T {
    if (child && child.parentNode !== this) {
      warnOnce('insertBefore')
      return node
    }
    return originalInsertBefore.call(this, node, child) as T
  }
}

function warnOnce(operation: string): void {
  if (warned) return
  warned = true
  if (typeof console !== 'undefined' && typeof console.warn === 'function') {
    console.warn(
      `[ploykit/runtime] DOM was mutated outside React (browser auto-translate?); skipped a mismatched ${operation} instead of throwing.`,
    )
  }
}
