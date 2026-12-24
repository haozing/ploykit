import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useRef,
  useState,
  type ComponentType,
  type ReactNode,
} from 'react'
import type { ConfirmDialogState } from './ConfirmDialogBody'

/**
 * ConfirmProvider -- global confirmation dialog (Promise-based useConfirm).
 *
 * **Why the dialog body is lazy-loaded**: behind it is Base UI's AlertDialog primitive, measured at
 * 23.0 KB gzip. This Provider sits on the root Provider chain, so a static import would make every
 * page (all hydrated pages besides landing pages) pay those 23KB -- while the confirmation dialog
 * only appears after the user clicks a destructive action such as "delete/reset/transfer".
 *
 * Division of labor:
 * - **Stays in the entry**: context + call queue (a few lines, no dependencies).
 * - **Loaded on demand**: the whole AlertDialog primitive set (first confirm() triggers the import).
 *
 * Callers are completely unaffected: `useConfirm()` still returns a `Promise<boolean>` synchronously,
 * and the dialog appears by itself once the module is ready. Three details keep behavior intact:
 * 1. `confirm()` calls `setState` immediately (records the request) while the dialog module and state
 *    load in parallel;
 * 2. render null during loading -- the dialog is an overlay, the user still sees the page that
 *    triggered it, so there is no layout shift;
 * 3. when the sub-chunk fails to load, settle as "cancel" and log the error: otherwise the Promise
 *    never resolves and everything after `await confirm()` in the caller (including button reset) hangs.
 *
 * Deliberately no `React.lazy` here: its failure state is **memoized** (after one chunk load failure,
 * the same lazy component rethrows the same error on every render), so one network blip would make the
 * confirmation dialog permanently unusable for the session. Importing on mount makes every confirm() a
 * fresh attempt -- success hits the module cache and costs almost nothing.
 *
 * **Pre-render safe**: no SSR branch (`state` starts null, the server renders no dialog and triggers no
 * dynamic import), so it works for both static and csr pages.
 */

interface ConfirmOptions {
  title: string
  description?: string
  confirmText?: string
  cancelText?: string
  danger?: boolean
}

type PendingConfirm = ConfirmOptions & { resolve: (v: boolean) => void }

type DialogComponent = ComponentType<{
  state: ConfirmDialogState
  onClose: (result: boolean) => void
}>

// The default value must be null + useConfirm fail-fast (matching the hooks package useAuthCtx behavior):
// the old default was `async () => false`, so a product that forgot ConfirmProvider got a silent
// false from confirm; buttons like "Reset Key" did nothing with no error and wasted huge debugging effort.
const ConfirmContext = createContext<((opts: ConfirmOptions) => Promise<boolean>) | null>(null)

export function ConfirmProvider({ children }: { children: ReactNode }) {
  const [state, setState] = useState<PendingConfirm | null>(null)
  // The settle path reads the ref instead of state in a closure: handleClose must be a stable reference
  // (the Host's load effect must not rerun), while settling must still get the current request's resolve.
  //
  // Writing must happen synchronously inside confirm(), not via useEffect state sync: the submodule
  // load failure catch is a microtask that may flush before passive effects, at which point
  // ref is still null and the settlement is lost -- exactly the deadlock this fallback prevents.
  const stateRef = useRef<PendingConfirm | null>(null)

  const confirm = useCallback((opts: ConfirmOptions) => {
    return new Promise<boolean>((resolve) => {
      let settled = false
      const pending: PendingConfirm = {
        ...opts,
        resolve: (v: boolean) => {
          if (settled) return
          settled = true
          stateRef.current = null
          resolve(v)
        },
      }
      // Only one dialog can exist at a time. If a second confirm() overwrote state directly, the first
      // Promise would never settle -- code after `await confirm()` in the caller (including button reset)
      // would hang forever. Settle it as "cancel", then replace with the new request.
      stateRef.current?.resolve(false)
      stateRef.current = pending
      setState(pending)
    })
  }, [])

  const handleClose = useCallback((result: boolean) => {
    stateRef.current?.resolve(result)
    setState(null)
  }, [])

  return (
    <ConfirmContext.Provider value={confirm}>
      {children}
      {state && <ConfirmDialogHost state={state} onClose={handleClose} />}
    </ConfirmContext.Provider>
  )
}

/**
 * Retry loading the dialog module on every appearance. Render null until success (overlay, no layout
 * impact); on failure settle as "cancel". The `alive` guard prevents async results from hitting the
 * screen after the dialog has closed.
 */
function ConfirmDialogHost({
  state,
  onClose,
}: {
  state: ConfirmDialogState
  onClose: (result: boolean) => void
}) {
  const [Dialog, setDialog] = useState<DialogComponent | null>(null)

  useEffect(() => {
    let alive = true
    import('./ConfirmDialogBody')
      .then((m) => {
        if (alive) setDialog(() => m.default)
      })
      .catch((err: unknown) => {
        if (!alive) return
        console.error('[ploykit/ui] 确认弹窗模块加载失败，已按「取消」处理', err)
        onClose(false)
      })
    return () => {
      alive = false
    }
    // Load only on mount: onClose is a useCallback stable reference, and state changes must not re-fetch the module.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  if (!Dialog) return null
  return <Dialog state={state} onClose={onClose} />
}

export function useConfirm() {
  const confirm = useContext(ConfirmContext)
  if (!confirm) throw new Error('useConfirm must be used within ConfirmProvider')
  return confirm
}
