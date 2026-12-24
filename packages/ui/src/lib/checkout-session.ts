/**
 * Pending external-checkout handoff across the full-page redirect.
 *
 * BillingPage leaves the SPA for the payment gateway (`window.location.href =
 * action_url`), so the success page boots with an empty in-memory QueryClient.
 * Remembering the checkout's `order_id` + start time in sessionStorage lets the
 * success page confirm THIS payment from the order's own status instead of
 * inferring it from an in-memory pre-payment baseline that no longer exists.
 */
export interface PendingCheckout {
  orderId: string
  startedAt: number
  wsId: string
}

const STORAGE_KEY = 'ploykit:billing:pendingCheckout'

export function rememberPendingCheckout(info: PendingCheckout): void {
  if (typeof sessionStorage === 'undefined') return
  try {
    sessionStorage.setItem(STORAGE_KEY, JSON.stringify(info))
  } catch {
    // Storage disabled / private mode: the success page falls back to the
    // baseline flow (still bounded by the wall-clock timeout).
  }
}

export function readPendingCheckout(): PendingCheckout | null {
  if (typeof sessionStorage === 'undefined') return null
  try {
    const raw = sessionStorage.getItem(STORAGE_KEY)
    if (!raw) return null
    const parsed = JSON.parse(raw) as Partial<PendingCheckout> | null
    if (!parsed || typeof parsed.orderId !== 'string' || typeof parsed.startedAt !== 'number') {
      return null
    }
    return {
      orderId: parsed.orderId,
      startedAt: parsed.startedAt,
      wsId: typeof parsed.wsId === 'string' ? parsed.wsId : '',
    }
  } catch {
    return null
  }
}

export function clearPendingCheckout(): void {
  if (typeof sessionStorage === 'undefined') return
  try {
    sessionStorage.removeItem(STORAGE_KEY)
  } catch {
    // ignore
  }
}

/** `?order_id=` on the success URL (supported when the product's payment
 * SuccessURL carries it). */
export function checkoutOrderIdFromLocation(): string | null {
  if (typeof window === 'undefined') return null
  try {
    const id = new URLSearchParams(window.location.search).get('order_id')
    const trimmed = id?.trim()
    return trimmed ? trimmed : null
  } catch {
    return null
  }
}
